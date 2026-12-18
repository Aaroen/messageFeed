package wechat

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"messagefeed/internal/fetcher"
)

var allowedMediaHosts = []string{
	"weixin.qq.com",
	"wx.qq.com",
	"qpic.cn",
}

type ClientOptions struct {
	BaseURL       string
	CDNBaseURL    string
	HTTPClient    *http.Client
	PollClient    *http.Client
	MediaClient   *http.Client
	AllowLoopback bool
}

type Client struct {
	baseURL       string
	cdnBaseURL    string
	httpClient    *http.Client
	pollClient    *http.Client
	mediaClient   *http.Client
	allowLoopback bool
}

func NewClient(opts ClientOptions) *Client {
	baseURL := strings.TrimRight(strings.TrimSpace(opts.BaseURL), "/")
	if baseURL == "" {
		baseURL = DefaultBaseURL
	}
	cdnBaseURL := strings.TrimRight(strings.TrimSpace(opts.CDNBaseURL), "/")
	if cdnBaseURL == "" {
		cdnBaseURL = DefaultCDNBaseURL
	}
	newDefaultHTTPClient := func(timeout time.Duration) *http.Client {
		if opts.AllowLoopback {
			return &http.Client{Timeout: timeout}
		}
		return &http.Client{Timeout: timeout, Transport: fetcher.NewSafeTransport()}
	}
	httpClient := opts.HTTPClient
	if httpClient == nil {
		httpClient = newDefaultHTTPClient(25 * time.Second)
	}
	pollClient := opts.PollClient
	if pollClient == nil {
		pollClient = newDefaultHTTPClient(DefaultPollTimeout)
	}
	mediaClient := opts.MediaClient
	if mediaClient == nil {
		mediaClient = newDefaultHTTPClient(90 * time.Second)
	}
	return &Client{
		baseURL:       baseURL,
		cdnBaseURL:    cdnBaseURL,
		httpClient:    httpClient,
		pollClient:    pollClient,
		mediaClient:   mediaClient,
		allowLoopback: opts.AllowLoopback,
	}
}

func (c *Client) WithBaseURL(baseURL string) *Client {
	trimmed := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if trimmed == "" || trimmed == c.baseURL {
		return c
	}
	clone := *c
	clone.baseURL = trimmed
	return &clone
}

func randomWeChatUIN() string {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		return base64.StdEncoding.EncodeToString([]byte(strconv.FormatInt(time.Now().UnixNano()&0xFFFFFFFF, 10)))
	}
	v := binary.BigEndian.Uint32(b[:])
	return base64.StdEncoding.EncodeToString([]byte(strconv.FormatUint(uint64(v), 10)))
}

func (c *Client) doJSON(ctx context.Context, client *http.Client, method, path string, body any, token string, out any) error {
	targetURL := strings.TrimRight(c.baseURL, "/") + "/" + strings.TrimLeft(path, "/")
	if err := c.validateAPIURL(targetURL); err != nil {
		return err
	}
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, method, targetURL, reader)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("AuthorizationType", "ilink_bot_token")
	req.Header.Set("X-WECHAT-UIN", randomWeChatUIN())
	req.Header.Set("iLink-App-ClientVersion", "1")
	if trimmed := strings.TrimSpace(token); trimmed != "" {
		req.Header.Set("Authorization", "Bearer "+trimmed)
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode >= http.StatusBadRequest {
		return fmt.Errorf("ilink http status %d", resp.StatusCode)
	}
	if out != nil && len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("decode ilink response: %w", err)
		}
	}
	return nil
}

func (c *Client) validateAPIURL(raw string) error {
	if c.allowLoopback {
		parsed, err := url.Parse(strings.TrimSpace(raw))
		if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
			return fmt.Errorf("%w: invalid url", ErrDisallowed)
		}
		return nil
	}
	return ValidateAllowedURL(raw, []string{"weixin.qq.com"})
}

func ValidateAllowedURL(raw string, allowedSuffixes []string) error {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.HasPrefix(trimmed, "//") {
		return fmt.Errorf("%w: empty or protocol-relative url", ErrDisallowed)
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrDisallowed, err)
	}
	if parsed.Scheme != "https" || parsed.User != nil {
		return fmt.Errorf("%w: scheme and credentials check failed", ErrDisallowed)
	}
	if port := parsed.Port(); port != "" && port != "443" {
		return fmt.Errorf("%w: non-443 port rejected", ErrDisallowed)
	}
	host := strings.ToLower(strings.TrimSuffix(parsed.Hostname(), "."))
	if host == "" {
		return fmt.Errorf("%w: empty host", ErrDisallowed)
	}
	matched := false
	for _, suffix := range allowedSuffixes {
		s := strings.ToLower(strings.TrimPrefix(suffix, "."))
		if host == s || strings.HasSuffix(host, "."+s) {
			matched = true
			break
		}
	}
	if !matched {
		return fmt.Errorf("%w: host %s not in allowlist", ErrDisallowed, host)
	}
	return nil
}

func (c *Client) GetBotQRCode(ctx context.Context) (QRCodePayload, error) {
	var out QRCodePayload
	if err := c.doJSON(ctx, c.httpClient, http.MethodGet, "ilink/bot/get_bot_qrcode?bot_type=3", nil, "", &out); err != nil {
		return QRCodePayload{}, err
	}
	if strings.TrimSpace(out.QRCode) == "" {
		return QRCodePayload{}, fmt.Errorf("qrcode response missing qrcode field")
	}
	if img, err := EncodeQRDataURI(out.QRCodeImgContent); err == nil {
		out.ImageDataURI = img
	} else if img, err := EncodeQRDataURI(out.QRCode); err == nil {
		out.ImageDataURI = img
	}
	return out, nil
}

func (c *Client) GetQRCodeStatus(ctx context.Context, qrCode string, verifyCode string) (QRStatusPayload, error) {
	path := "ilink/bot/get_qrcode_status?qrcode=" + url.QueryEscape(strings.TrimSpace(qrCode))
	if vc := strings.TrimSpace(verifyCode); vc != "" {
		path += "&verify_code=" + url.QueryEscape(vc)
	}
	var out QRStatusPayload
	if err := c.doJSON(ctx, c.pollClient, http.MethodGet, path, nil, "", &out); err != nil {
		return QRStatusPayload{}, err
	}
	redirect := strings.TrimSpace(out.Redirect)
	if redirect == "" {
		redirect = strings.TrimSpace(out.RedirectURL)
	}
	if redirect != "" {
		if followed, ok := c.followLoginRedirect(ctx, redirect); ok && followed.Status == "confirmed" && strings.TrimSpace(followed.BotToken) != "" {
			return followed, nil
		}
	}
	return out, nil
}

func (c *Client) followLoginRedirect(ctx context.Context, redirect string) (QRStatusPayload, bool) {
	if strings.HasPrefix(redirect, "//") {
		return QRStatusPayload{}, false
	}
	if strings.HasPrefix(redirect, "http") {
		if !c.allowLoopback {
			if err := ValidateAllowedURL(redirect, []string{"ilinkai.weixin.qq.com"}); err != nil {
				return QRStatusPayload{}, false
			}
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, redirect, nil)
		if err != nil {
			return QRStatusPayload{}, false
		}
		resp, err := c.pollClient.Do(req)
		if err != nil {
			return QRStatusPayload{}, false
		}
		defer resp.Body.Close()
		var out QRStatusPayload
		if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out); err != nil {
			return QRStatusPayload{}, false
		}
		return out, true
	}
	var out QRStatusPayload
	if err := c.doJSON(ctx, c.pollClient, http.MethodGet, redirect, nil, "", &out); err != nil {
		return QRStatusPayload{}, false
	}
	return out, true
}

func (c *Client) GetUpdates(ctx context.Context, token string, cursor string) (GetUpdatesResponse, error) {
	body := map[string]any{
		"get_updates_buf": cursor,
		"base_info":       map[string]any{"channel_version": ChannelVersion},
	}
	var out GetUpdatesResponse
	if err := c.doJSON(ctx, c.pollClient, http.MethodPost, "ilink/bot/getupdates", body, token, &out); err != nil {
		return GetUpdatesResponse{}, err
	}
	return out, nil
}

func (c *Client) SendMessage(ctx context.Context, token, toUserID, contextToken, clientID string, items []map[string]any) (SendMessageResult, error) {
	msg := map[string]any{
		"from_user_id":  "",
		"to_user_id":    toUserID,
		"client_id":     clientID,
		"message_type":  2,
		"message_state": 2,
		"item_list":     items,
	}
	if strings.TrimSpace(contextToken) != "" {
		msg["context_token"] = strings.TrimSpace(contextToken)
	}
	body := map[string]any{
		"msg":       msg,
		"base_info": map[string]any{"channel_version": ChannelVersion},
	}
	var out SendMessageResult
	if err := c.doJSON(ctx, c.httpClient, http.MethodPost, "ilink/bot/sendmessage", body, token, &out); err != nil {
		return SendMessageResult{}, err
	}
	return out, nil
}

func (c *Client) SendText(ctx context.Context, token, toUserID, contextToken, clientID, text string) (SendMessageResult, error) {
	return c.SendMessage(ctx, token, toUserID, contextToken, clientID, []map[string]any{
		{"type": ItemTypeText, "text_item": map[string]any{"text": text}},
	})
}

func (c *Client) GetConfig(ctx context.Context, token, toUserID, contextToken string) (string, error) {
	body := map[string]any{
		"ilink_user_id": toUserID,
		"context_token": contextToken,
		"base_info":     map[string]any{"channel_version": ChannelVersion},
	}
	var out struct {
		Ret          int    `json:"ret"`
		Code         int    `json:"code"`
		TypingTicket string `json:"typing_ticket"`
	}
	if err := c.doJSON(ctx, c.httpClient, http.MethodPost, "ilink/bot/getconfig", body, token, &out); err != nil {
		return "", err
	}
	return strings.TrimSpace(out.TypingTicket), nil
}

func (c *Client) SendTyping(ctx context.Context, token, toUserID, ticket string, status int) error {
	body := map[string]any{
		"ilink_user_id": toUserID,
		"typing_ticket": ticket,
		"status":        status,
		"base_info":     map[string]any{"channel_version": ChannelVersion},
	}
	var out struct {
		Ret  int `json:"ret"`
		Code int `json:"code"`
	}
	if err := c.doJSON(ctx, c.httpClient, http.MethodPost, "ilink/bot/sendtyping", body, token, &out); err != nil {
		return err
	}
	if out.Ret != 0 || out.Code != 0 {
		return fmt.Errorf("sendtyping failed ret=%d code=%d", out.Ret, out.Code)
	}
	return nil
}

func (c *Client) GetUploadURL(ctx context.Context, token string, req GetUploadURLRequest) (GetUploadURLResponse, error) {
	body := map[string]any{
		"filekey":       req.FileKey,
		"media_type":    req.MediaType,
		"to_user_id":    req.ToUserID,
		"rawsize":       req.RawSize,
		"rawfilemd5":    req.RawFileMD5,
		"filesize":      req.FileSize,
		"aeskey":        req.AESKeyHex,
		"no_need_thumb": true,
		"base_info":     map[string]any{"channel_version": ChannelVersion},
	}
	var out GetUploadURLResponse
	if err := c.doJSON(ctx, c.httpClient, http.MethodPost, "ilink/bot/getuploadurl", body, token, &out); err != nil {
		return GetUploadURLResponse{}, err
	}
	if out.Code == -14 {
		return out, ErrTokenExpired
	}
	if out.Code != 0 || out.Ret != 0 {
		return out, fmt.Errorf("getuploadurl failed code=%d ret=%d msg=%s", out.Code, out.Ret, out.ErrMsg)
	}
	return out, nil
}

func ClassifySendResponse(res SendMessageResult, requireMessageID bool) SendOutcome {
	if res.Code == -14 {
		return SendOutcomeTokenExpired
	}
	if res.Code != 0 {
		return SendOutcomeAppError
	}
	if requireMessageID && strings.TrimSpace(res.MessageID.String()) == "" {
		return SendOutcomeAppError
	}
	return SendOutcomeOK
}

func NeedsTokenlessRetry(res SendMessageResult) bool {
	if strings.TrimSpace(res.MessageID.String()) != "" {
		return false
	}
	if res.Code == -14 {
		return false
	}
	if res.Code != 0 {
		return false
	}
	if res.Ret == -2 || strings.Contains(strings.ToLower(res.ErrMsg), "prepare failed") {
		return true
	}
	return strings.TrimSpace(res.MessageID.String()) == ""
}
