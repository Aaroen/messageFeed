package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"messagefeed/internal/fetcher"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
)

// NewHTTPClient 返回供应商请求使用的 HTTP 客户端。
// 默认拒绝内网与回环地址，仅在显式允许时才使用普通 transport。
func NewHTTPClient(timeout time.Duration, allowPrivate bool) *http.Client {
	if allowPrivate {
		return &http.Client{Timeout: timeout, Transport: otelhttp.NewTransport(http.DefaultTransport)}
	}
	return fetcher.NewPublicHTTPClient(timeout)
}

type Model struct {
	ID                       string   `json:"id"`
	OwnedBy                  string   `json:"owned_by,omitempty"`
	ContextLength            int      `json:"context_length,omitempty"`
	ReasoningLevels          []string `json:"reasoning_levels,omitempty"`
	SupportedReasoningLevels []struct {
		Effort string `json:"effort"`
	} `json:"supported_reasoning_levels,omitempty"`
}

func FetchModels(ctx context.Context, baseURL, apiKey string, allowPrivate bool) ([]Model, error) {
	if baseURL == "" {
		baseURL = defaultOpenAIBaseURL
	}
	parsed, err := url.Parse(baseURL)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return nil, fmt.Errorf("模型供应商地址无效")
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(baseURL, "/")+"/models", nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Authorization", "Bearer "+apiKey)
	request.Header.Set("Accept", "application/json")
	request.Header.Set("User-Agent", DefaultUserAgent)
	client := NewHTTPClient(30*time.Second, allowPrivate)
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("供应商模型目录读取失败，HTTP %d", response.StatusCode)
	}
	return decodeModelCatalog(response.Body)
}

func decodeModelCatalog(reader io.Reader) ([]Model, error) {
	data, err := io.ReadAll(io.LimitReader(reader, (4<<20)+1))
	if err != nil {
		return nil, err
	}
	if len(data) > 4<<20 {
		return nil, fmt.Errorf("供应商模型目录超过大小限制")
	}
	var result struct {
		Data []Model `json:"data"`
	}
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, err
	}
	if result.Data == nil {
		return nil, fmt.Errorf("供应商模型目录缺少 data 数组")
	}
	seen := map[string]bool{}
	for index := range result.Data {
		model := &result.Data[index]
		if strings.TrimSpace(model.ID) != model.ID || model.ID == "" || len(model.ID) > 512 || seen[model.ID] {
			return nil, fmt.Errorf("供应商模型目录包含空白或重复标识")
		}
		seen[model.ID] = true
		if model.ReasoningLevels == nil {
			for _, level := range model.SupportedReasoningLevels {
				model.ReasoningLevels = append(model.ReasoningLevels, level.Effort)
			}
		}
	}
	return result.Data, nil
}
