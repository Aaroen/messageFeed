package service

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"messagefeed/internal/agent"
	"messagefeed/internal/domain"
	"messagefeed/internal/metrics"
)

const (
	defaultJinaReaderBaseURL = "https://r.jina.ai"
	defaultTavilySearchURL   = "https://api.tavily.com/search"
	jinaReaderMaxBytes       = 64 * 1024
	sparseExtractMinRunes    = 180
)

type searxngSearchProvider struct {
	baseURL    string
	httpClient *http.Client
}

const defaultSearXNGTimeout = 12 * time.Second

func newSearXNGSearchProvider(baseURL string, timeout ...time.Duration) *searxngSearchProvider {
	reqTimeout := defaultSearXNGTimeout
	if len(timeout) > 0 && timeout[0] > 0 {
		reqTimeout = timeout[0]
	}
	headerTimeout := reqTimeout - time.Second
	if headerTimeout < 2*time.Second {
		headerTimeout = reqTimeout
	}
	transport := &http.Transport{
		DialContext:           (&net.Dialer{Timeout: 2 * time.Second}).DialContext,
		TLSHandshakeTimeout:   3 * time.Second,
		ResponseHeaderTimeout: headerTimeout,
	}
	return &searxngSearchProvider{
		baseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		httpClient: &http.Client{
			Timeout:   reqTimeout,
			Transport: transport,
		},
	}
}

func (p *searxngSearchProvider) search(ctx context.Context, query string, limit int) ([]agentWebSearchResult, error) {
	if p == nil || p.baseURL == "" {
		return nil, fmt.Errorf("searxng provider not configured")
	}
	endpoint := fmt.Sprintf("%s/search?%s", p.baseURL, url.Values{
		"q":        []string{query},
		"format":   []string{"json"},
		"language": []string{"auto"},
	}.Encode())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "messageFeed-agent/0.2")
	resp, err := p.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= http.StatusBadRequest {
		return nil, fmt.Errorf("searxng http status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
	if err != nil {
		return nil, err
	}
	var payload struct {
		Results []struct {
			Title         string `json:"title"`
			URL           string `json:"url"`
			Content       string `json:"content"`
			PublishedDate string `json:"publishedDate"`
			Engine        string `json:"engine"`
		} `json:"results"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, err
	}
	results := make([]agentWebSearchResult, 0, minInt(limit, len(payload.Results)))
	seen := make(map[string]bool, len(payload.Results))
	for _, item := range payload.Results {
		parsed, err := validateAgentWebURL(item.URL)
		if err != nil || parsed.User != nil || seen[parsed.String()] {
			continue
		}
		seen[parsed.String()] = true
		published := strings.TrimSpace(item.PublishedDate)
		if published != "" {
			if _, ok := parseAgentPublishedDate(published, agentTimeLocation()); !ok {
				published = ""
			}
		}
		results = append(results, agentWebSearchResult{
			Title:       safeSummary(firstNonEmptyString(item.Title, parsed.Hostname()), 200),
			URL:         parsed.String(),
			Snippet:     safeSummary(sanitizeAgentReportText(item.Content), 500),
			Source:      firstNonEmptyString(parsed.Hostname(), item.Engine),
			PublishedAt: published,
		})
		if len(results) >= limit {
			break
		}
	}
	return results, nil
}

type tavilySearchProvider struct {
	apiKey     string
	endpoint   string
	httpClient *http.Client
}

func newTavilySearchProvider(apiKey string) *tavilySearchProvider {
	return &tavilySearchProvider{
		apiKey:   strings.TrimSpace(apiKey),
		endpoint: defaultTavilySearchURL,
		httpClient: &http.Client{
			Timeout: 12 * time.Second,
		},
	}
}

func (p *tavilySearchProvider) search(ctx context.Context, query string, limit int) ([]agentWebSearchResult, error) {
	if p == nil || p.apiKey == "" {
		return nil, fmt.Errorf("tavily provider not configured")
	}
	bodyBytes, err := json.Marshal(map[string]any{
		"api_key":             p.apiKey,
		"query":               query,
		"search_depth":        "basic",
		"max_results":         limit,
		"include_raw_content": false,
	})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := p.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= http.StatusBadRequest {
		return nil, fmt.Errorf("tavily http status %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
	if err != nil {
		return nil, err
	}
	var payload struct {
		Results []struct {
			Title         string `json:"title"`
			URL           string `json:"url"`
			Content       string `json:"content"`
			PublishedDate string `json:"published_date"`
		} `json:"results"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, err
	}
	results := make([]agentWebSearchResult, 0, minInt(limit, len(payload.Results)))
	seen := make(map[string]bool, len(payload.Results))
	for _, item := range payload.Results {
		parsed, err := validateAgentWebURL(item.URL)
		if err != nil || parsed.User != nil || seen[parsed.String()] {
			continue
		}
		seen[parsed.String()] = true
		published := strings.TrimSpace(item.PublishedDate)
		if published != "" {
			if _, ok := parseAgentPublishedDate(published, agentTimeLocation()); !ok {
				published = ""
			}
		}
		results = append(results, agentWebSearchResult{
			Title:       safeSummary(firstNonEmptyString(item.Title, parsed.Hostname()), 200),
			URL:         parsed.String(),
			Snippet:     safeSummary(sanitizeAgentReportText(item.Content), 500),
			Source:      parsed.Hostname(),
			PublishedAt: published,
		})
		if len(results) >= limit {
			break
		}
	}
	return results, nil
}

func fetchWebMarkdownWithJinaReader(ctx context.Context, jinaBaseURL string, targetURL string) (agentWebExtractedPage, error) {
	parsed, err := validateAgentWebURL(targetURL)
	if err != nil {
		return agentWebExtractedPage{}, err
	}
	base := strings.TrimRight(firstNonEmptyString(jinaBaseURL, defaultJinaReaderBaseURL), "/")
	endpoint := base + "/" + parsed.String()
	client := &http.Client{Timeout: 12 * time.Second}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return agentWebExtractedPage{}, err
	}
	req.Header.Set("Accept", "text/plain")
	req.Header.Set("X-Return-Format", "markdown")
	req.Header.Set("User-Agent", "messageFeed-agent/0.2")
	resp, err := client.Do(req)
	if err != nil {
		return agentWebExtractedPage{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= http.StatusBadRequest {
		return agentWebExtractedPage{}, fmt.Errorf("jina reader http status %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, jinaReaderMaxBytes))
	if err != nil {
		return agentWebExtractedPage{}, err
	}
	text := strings.TrimSpace(sanitizeAgentReportText(string(raw)))
	if text == "" {
		return agentWebExtractedPage{}, fmt.Errorf("jina reader returned empty content")
	}
	title := parsed.Hostname()
	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "Title:") {
			if t := strings.TrimSpace(strings.TrimPrefix(trimmed, "Title:")); t != "" {
				title = safeSummary(t, 200)
				break
			}
		} else if strings.HasPrefix(trimmed, "# ") {
			title = safeSummary(strings.TrimSpace(strings.TrimPrefix(trimmed, "# ")), 200)
			break
		}
	}
	return agentWebExtractedPage{
		Title:    title,
		SiteName: parsed.Hostname(),
		Summary:  safeSummary(text, 4000),
	}, nil
}

func (e agentP0CapabilityExecutor) executeConfiguredSearchProvider(
	ctx context.Context,
	providerName string,
	endpoint string,
	query string,
	userMessage string,
	capabilityKey string,
	searchFn func(context.Context) ([]agentWebSearchResult, error),
) (agent.MCPCallToolResult, bool) {
	now := e.currentTime()
	results, err := searchFn(ctx)
	if err != nil {
		metrics.SearchRequestsTotal.WithLabelValues(providerName, "http_error").Inc()
		metrics.SearchValidResultsCount.WithLabelValues(providerName).Observe(0)
		return agent.MCPCallToolResult{}, false
	}
	rawCount := len(results)
	cleaned := cleanSearchResults(query, results)
	filtered, temporalCounts := filterAgentWebSearchResultsByTemporalEvidence(query, userMessage, now, cleaned)
	metrics.SearchValidResultsCount.WithLabelValues(providerName).Observe(float64(len(filtered)))
	if len(filtered) == 0 {
		status := "empty"
		if rawCount > 0 {
			status = "soft_block"
		}
		metrics.SearchRequestsTotal.WithLabelValues(providerName, status).Inc()
		return agent.MCPCallToolResult{}, false
	}
	metrics.SearchRequestsTotal.WithLabelValues(providerName, "ok").Inc()
	observation := agent.CapabilityObservation{
		Capability: capabilityKey,
		Decision:   string(agent.PolicyDecisionAllow),
		Status:     "succeeded",
		Summary:    fmt.Sprintf("%s 返回 %d 条搜索结果。", providerName, len(filtered)),
		Metadata: domain.AgentJSON{
			"provider":     providerName,
			"result_count": len(filtered),
		},
	}
	content := formatWebSearchResult(query, endpoint, http.StatusOK, "application/json", now, filtered, temporalCounts)
	return agent.NewMCPTextCallToolResult(content, false, observation), true
}

func isSparseWebExtract(page agentWebExtractedPage) bool {
	return utf8.RuneCountInString(strings.TrimSpace(page.Summary)) < sparseExtractMinRunes
}
