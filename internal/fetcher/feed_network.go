package fetcher

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
)

var nonPublicFeedNetworks = [...]netip.Prefix{
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("64:ff9b:1::/48"),
	netip.MustParsePrefix("2001::/23"),
	netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("2002::/16"),
}

func publicFeedAddress(address netip.Addr) bool {
	address = address.Unmap()
	if !address.IsGlobalUnicast() || address.IsPrivate() {
		return false
	}
	for _, network := range nonPublicFeedNetworks {
		if network.Contains(address) {
			return false
		}
	}
	return true
}

// ValidatePublicURL 校验 URL 使用 http/https、无用户信息，且主机解析后的全部地址均为公网地址。
func ValidatePublicURL(ctx context.Context, rawURL string) (*url.URL, error) {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return nil, fmt.Errorf("URL 不能为空")
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return nil, fmt.Errorf("URL 格式无效: %w", err)
	}
	if parsed.User != nil {
		return nil, fmt.Errorf("URL 不允许包含用户信息")
	}
	scheme := strings.ToLower(strings.TrimSpace(parsed.Scheme))
	if scheme != "http" && scheme != "https" {
		return nil, fmt.Errorf("URL 仅支持 http/https")
	}
	host := strings.TrimSpace(parsed.Hostname())
	if host == "" {
		return nil, fmt.Errorf("URL 缺少主机名")
	}
	lowerHost := strings.ToLower(host)
	if lowerHost == "localhost" || strings.HasSuffix(lowerHost, ".localhost") {
		return nil, fmt.Errorf("URL 不允许指向本机地址")
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		if !publicFeedAddress(ip) {
			return nil, fmt.Errorf("URL 必须使用公网地址")
		}
		return parsed, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	addresses, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, fmt.Errorf("URL 主机解析失败: %w", err)
	}
	if len(addresses) == 0 {
		return nil, fmt.Errorf("URL 主机没有可用地址")
	}
	for _, address := range addresses {
		if !publicFeedAddress(address) {
			return nil, fmt.Errorf("URL 必须使用公网地址")
		}
	}
	return parsed, nil
}

// NewSafeTransport 返回带公网地址校验的 HTTP transport，供其他出站请求复用。
func NewSafeTransport() *http.Transport {
	return newFeedTransport()
}

func newFeedTransport() *http.Transport {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.MaxIdleConns = 100
	transport.MaxIdleConnsPerHost = 8
	transport.MaxConnsPerHost = 6
	transport.IdleConnTimeout = 60 * time.Second
	transport.TLSHandshakeTimeout = 10 * time.Second
	transport.ResponseHeaderTimeout = 15 * time.Second
	dialer := net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	transport.DialContext = func(ctx context.Context, network, target string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(target)
		if err != nil {
			return nil, err
		}
		addresses, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		if err != nil {
			return nil, err
		}
		if len(addresses) == 0 {
			return nil, fmt.Errorf("订阅来源没有可用的地址")
		}
		for _, address := range addresses {
			if !publicFeedAddress(address) {
				return nil, fmt.Errorf("订阅来源必须使用公网地址")
			}
		}
		var dialErr error
		for _, address := range addresses {
			connection, err := dialer.DialContext(ctx, network, net.JoinHostPort(address.String(), port))
			if err == nil {
				return connection, nil
			}
			dialErr = err
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
		}
		return nil, dialErr
	}
	return transport
}
