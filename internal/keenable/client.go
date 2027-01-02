package keenable

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"messagefeed/internal/fetcher"
)

const (
	defaultBaseURL          = "https://api.keenable.ai"
	defaultTimeout          = 30 * time.Second
	maxResponseBytes        = 8 * 1024 * 1024
	maxFetchURLCount        = 20
	maxFetchURLLength       = 8192
	defaultSearchMaxResults = 10
)

type Option func(*Client)
type ClientOption = Option

type Client struct {
	apiKey     string
	baseURL    string
	httpClient *http.Client
	timeout    time.Duration
}

func WithBaseURL(baseURL string) Option {
	return func(client *Client) {
		client.baseURL = strings.TrimSpace(baseURL)
	}
}

func WithHTTPClient(httpClient *http.Client) Option {
	return func(client *Client) {
		client.httpClient = httpClient
	}
}

func WithTimeout(timeout time.Duration) Option {
	return func(client *Client) {
		if timeout > 0 {
			client.timeout = timeout
		}
	}
}

func NewClient(apiKey string, options ...Option) (*Client, error) {
	client := &Client{
		apiKey:  strings.TrimSpace(apiKey),
		baseURL: defaultBaseURL,
		timeout: defaultTimeout,
	}
	for _, option := range options {
		if option != nil {
			option(client)
		}
	}
	if client.apiKey == "" {
		return nil, &APIError{Kind: ErrorKindInvalidRequest, Message: "keenable api key is required"}
	}
	client.baseURL = strings.TrimRight(strings.TrimSpace(client.baseURL), "/")
	if client.baseURL == "" {
		client.baseURL = defaultBaseURL
	}
	parsed, err := url.Parse(client.baseURL)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.User != nil {
		return nil, &APIError{Kind: ErrorKindInvalidRequest, Message: "invalid keenable base url"}
	}
	if client.httpClient == nil {
		client.httpClient = &http.Client{
			Timeout:   client.timeout,
			Transport: fetcher.NewSafeTransport(),
		}
	}
	return client, nil
}

type Usage struct {
	CreditsRemaining *float64 `json:"credits_remaining,omitempty"`
}

func (u *Usage) UnmarshalJSON(data []byte) error {
	if len(bytes.TrimSpace(data)) == 0 || string(bytes.TrimSpace(data)) == "null" {
		return nil
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	for _, key := range []string{"credits_remaining", "credits", "paid", "balance"} {
		value, ok := raw[key]
		if !ok {
			continue
		}
		trimmed := strings.TrimSpace(string(value))
		if trimmed == "" || trimmed == "null" {
			continue
		}
		var number float64
		if err := json.Unmarshal(value, &number); err == nil {
			copied := number
			u.CreditsRemaining = &copied
			return nil
		}
		var text string
		if err := json.Unmarshal(value, &text); err == nil {
			if parsed, parseErr := strconv.ParseFloat(strings.TrimSpace(text), 64); parseErr == nil {
				u.CreditsRemaining = &parsed
				return nil
			}
		}
	}
	return nil
}

type SearchRequest struct {
	Query            string `json:"query"`
	Mode             string `json:"mode,omitempty"`
	MaxResults       int    `json:"max_results,omitempty"`
	PublishedAfter   string `json:"published_after,omitempty"`
	SnippetMaxLength int    `json:"snippet_max_length,omitempty"`
}

type SearchResult struct {
	Title       string `json:"title"`
	URL         string `json:"url"`
	Snippet     string `json:"snippet"`
	PublishedAt string `json:"published_at"`
	AcquiredAt  string `json:"acquired_at"`
}

type SearchResponse struct {
	Results []SearchResult `json:"results"`
	Usage   Usage          `json:"usage"`
}

type FetchContent struct {
	MaxChars int `json:"max_chars,omitempty"`
}

type FetchContentOptions = FetchContent

type FetchRequest struct {
	URLs    []string      `json:"urls"`
	Content *FetchContent `json:"content,omitempty"`
	Prompt  string        `json:"prompt,omitempty"`
}

type FetchResult struct {
	URL        string `json:"url"`
	Title      string `json:"title"`
	Content    string `json:"content"`
	Status     string `json:"status"`
	Error      string `json:"error"`
	Truncated  bool   `json:"truncated"`
	TotalChars int    `json:"total_chars"`
	Usage      Usage  `json:"usage"`
}

type FetchResponse struct {
	Results []FetchResult `json:"results"`
	Usage   Usage         `json:"usage"`
}

func (r FetchResponse) EffectiveCreditsRemaining() *float64 {
	var remaining *float64
	for _, result := range r.Results {
		if result.Usage.CreditsRemaining != nil {
			value := *result.Usage.CreditsRemaining
			remaining = &value
		}
	}
	if r.Usage.CreditsRemaining != nil {
		value := *r.Usage.CreditsRemaining
		remaining = &value
	}
	return remaining
}

func (c *Client) Search(ctx context.Context, request SearchRequest) (SearchResponse, error) {
	if c == nil || c.httpClient == nil {
		return SearchResponse{}, &APIError{Kind: ErrorKindInvalidRequest, Message: "keenable client is unavailable"}
	}
	query := strings.TrimSpace(request.Query)
	if query == "" {
		return SearchResponse{}, &APIError{Kind: ErrorKindInvalidRequest, Message: "query is required"}
	}
	mode := strings.ToLower(strings.TrimSpace(request.Mode))
	if mode == "" {
		mode = "pro"
	}
	if mode != "pro" && mode != "realtime" {
		return SearchResponse{}, &APIError{Kind: ErrorKindInvalidRequest, Message: "mode must be realtime or pro"}
	}
	maxResults := request.MaxResults
	if maxResults == 0 {
		maxResults = defaultSearchMaxResults
	}
	if maxResults < 1 || maxResults > 50 {
		return SearchResponse{}, &APIError{Kind: ErrorKindInvalidRequest, Message: "max_results must be between 1 and 50"}
	}
	if request.SnippetMaxLength < 0 {
		return SearchResponse{}, &APIError{Kind: ErrorKindInvalidRequest, Message: "snippet_max_length must be non-negative"}
	}
	payload := SearchRequest{
		Query:            query,
		Mode:             mode,
		MaxResults:       maxResults,
		PublishedAfter:   strings.TrimSpace(request.PublishedAfter),
		SnippetMaxLength: request.SnippetMaxLength,
	}
	var response SearchResponse
	if err := c.doJSON(ctx, "/v1/search", payload, &response); err != nil {
		return SearchResponse{}, err
	}
	return response, nil
}

func (c *Client) Fetch(ctx context.Context, request FetchRequest) (FetchResponse, error) {
	if c == nil || c.httpClient == nil {
		return FetchResponse{}, &APIError{Kind: ErrorKindInvalidRequest, Message: "keenable client is unavailable"}
	}
	if len(request.URLs) == 0 {
		return FetchResponse{}, &APIError{Kind: ErrorKindInvalidRequest, Message: "urls is required"}
	}
	seen := map[string]struct{}{}
	urls := make([]string, 0, len(request.URLs))
	for _, rawURL := range request.URLs {
		trimmed := strings.TrimSpace(rawURL)
		if trimmed == "" {
			return FetchResponse{}, &APIError{Kind: ErrorKindInvalidRequest, Message: "url must not be empty"}
		}
		if len(trimmed) > maxFetchURLLength {
			return FetchResponse{}, &APIError{Kind: ErrorKindInvalidRequest, Message: "url exceeds 8192 characters"}
		}
		parsedInput, err := url.Parse(trimmed)
		if err != nil || parsedInput.Scheme == "" || parsedInput.Host == "" {
			return FetchResponse{}, &APIError{Kind: ErrorKindInvalidRequest, Message: "url must be absolute http/https url"}
		}
		preliminary := parsedInput.String()
		if _, exists := seen[preliminary]; exists {
			continue
		}
		validated, err := fetcher.ValidatePublicURL(ctx, trimmed)
		if err != nil {
			return FetchResponse{}, &APIError{Kind: ErrorKindInvalidRequest, Message: c.sanitize("url is not allowed: " + err.Error())}
		}
		canonical := validated.String()
		if len(canonical) > maxFetchURLLength {
			return FetchResponse{}, &APIError{Kind: ErrorKindInvalidRequest, Message: "url exceeds 8192 characters"}
		}
		if _, exists := seen[canonical]; exists {
			continue
		}
		seen[canonical] = struct{}{}
		urls = append(urls, canonical)
		if len(urls) > maxFetchURLCount {
			return FetchResponse{}, &APIError{Kind: ErrorKindInvalidRequest, Message: "urls must contain at most 20 unique entries"}
		}
	}
	if len(urls) == 0 {
		return FetchResponse{}, &APIError{Kind: ErrorKindInvalidRequest, Message: "urls is required"}
	}
	var content *FetchContent
	if request.Content != nil {
		if request.Content.MaxChars < 0 {
			return FetchResponse{}, &APIError{Kind: ErrorKindInvalidRequest, Message: "max_chars must be non-negative"}
		}
		if request.Content.MaxChars > 0 {
			value := FetchContent{MaxChars: request.Content.MaxChars}
			content = &value
		}
	}
	payload := FetchRequest{
		URLs:    urls,
		Content: content,
		Prompt:  strings.TrimSpace(request.Prompt),
	}
	var response FetchResponse
	if err := c.doJSON(ctx, "/v1/fetch", payload, &response); err != nil {
		return FetchResponse{}, err
	}
	return response, nil
}

func (c *Client) doJSON(ctx context.Context, path string, payload any, out any) error {
	if ctx == nil {
		ctx = context.Background()
	}
	rawPayload, err := json.Marshal(payload)
	if err != nil {
		return &APIError{Kind: ErrorKindInvalidRequest, Message: "failed to encode keenable request", Err: err}
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+path, bytes.NewReader(rawPayload))
	if err != nil {
		return &APIError{Kind: ErrorKindInvalidRequest, Message: c.sanitize("failed to create keenable request: " + err.Error()), Err: err}
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")
	request.Header.Set("User-Agent", "messageFeed-keenable/1.0")
	request.Header.Set("X-API-Key", c.apiKey)
	response, err := c.httpClient.Do(request)
	if err != nil {
		return &APIError{Kind: ErrorKindNetworkError, Message: c.sanitize("keenable request failed: " + err.Error()), Err: err}
	}
	defer response.Body.Close()
	rawBody, err := readLimited(response.Body, maxResponseBytes)
	if err != nil {
		if errors.Is(err, errResponseTooLarge) {
			return &APIError{Kind: ErrorKindInvalidResponse, StatusCode: response.StatusCode, Message: "keenable response exceeds 8MB limit"}
		}
		return &APIError{Kind: ErrorKindNetworkError, StatusCode: response.StatusCode, Message: c.sanitize("failed to read keenable response: " + err.Error()), Err: err}
	}
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		code, message := parseKeenableErrorPayload(rawBody)
		return c.apiErrorFromResponse(response, code, message)
	}
	if err := json.Unmarshal(rawBody, out); err != nil {
		preview := c.sanitize(truncateUTF8Preview(strings.TrimSpace(string(rawBody)), 200))
		return &APIError{
			Kind:       ErrorKindInvalidResponse,
			StatusCode: response.StatusCode,
			Message:    fmt.Sprintf("failed to decode keenable response: %v (body=%q)", err, preview),
			Err:        err,
		}
	}
	return nil
}

var errResponseTooLarge = errors.New("response too large")

func readLimited(reader io.Reader, limit int64) ([]byte, error) {
	raw, err := io.ReadAll(io.LimitReader(reader, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > limit {
		return nil, errResponseTooLarge
	}
	return raw, nil
}

func (c *Client) apiErrorFromResponse(response *http.Response, code, message string) error {
	normalizedCode := strings.ToLower(strings.TrimSpace(code))
	kind := ErrorKindInvalidRequest
	var retryAfter time.Duration
	switch {
	case response.StatusCode == http.StatusPaymentRequired || normalizedCode == "insufficient_credits":
		kind = ErrorKindInsufficientCredits
	case response.StatusCode == http.StatusTooManyRequests:
		kind = ErrorKindRateLimited
		retryAfter = parseRetryAfter(response.Header.Get("Retry-After"), time.Now().UTC())
	case response.StatusCode == http.StatusUnauthorized:
		kind = ErrorKindUnauthorized
	case response.StatusCode == http.StatusForbidden:
		if isTargetBlockedForbidden(normalizedCode, message) {
			kind = ErrorKindTargetBlocked
		} else {
			kind = ErrorKindForbidden
		}
	case response.StatusCode >= http.StatusInternalServerError:
		kind = ErrorKindServerError
	}
	if strings.TrimSpace(message) == "" {
		message = strings.TrimSpace(code)
	}
	if strings.TrimSpace(message) == "" {
		message = http.StatusText(response.StatusCode)
	}
	return &APIError{
		Kind:       kind,
		StatusCode: response.StatusCode,
		Code:       strings.TrimSpace(code),
		Message:    c.sanitize(message),
		RetryAfter: retryAfter,
	}
}

func parseRetryAfter(raw string, now time.Time) time.Duration {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return 0
	}
	if seconds, err := strconv.Atoi(trimmed); err == nil {
		if seconds <= 0 {
			return 0
		}
		return time.Duration(seconds) * time.Second
	}
	if parsed, err := http.ParseTime(trimmed); err == nil {
		delay := parsed.Sub(now)
		if delay > 0 {
			return delay
		}
	}
	return 0
}

func parseKeenableErrorPayload(rawBody []byte) (string, string) {
	if len(bytes.TrimSpace(rawBody)) == 0 {
		return "", ""
	}
	var payload map[string]any
	if err := json.Unmarshal(rawBody, &payload); err != nil {
		return "", strings.TrimSpace(string(rawBody))
	}
	code := firstNonEmptyString(payload, "code", "error_code")
	message := firstNonEmptyString(payload, "message", "detail", "error_description")
	for _, key := range []string{"error", "code", "error_code"} {
		value, ok := payload[key]
		if !ok {
			continue
		}
		switch typed := value.(type) {
		case string:
			if code == "" {
				code = typed
			}
			if message == "" && key == "error" {
				message = typed
			}
		case map[string]any:
			if nestedCode, ok := typed["code"].(string); ok && code == "" {
				code = nestedCode
			}
			if nestedMessage, ok := typed["message"].(string); ok && message == "" {
				message = nestedMessage
			}
		}
	}
	return strings.TrimSpace(code), strings.TrimSpace(message)
}

func firstNonEmptyString(payload map[string]any, keys ...string) string {
	for _, key := range keys {
		if value, ok := payload[key].(string); ok && strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func (c *Client) sanitize(text string) string {
	text = strings.TrimSpace(text)
	if c != nil && c.apiKey != "" {
		text = strings.ReplaceAll(text, c.apiKey, "***")
	}
	if len(text) > 500 {
		runes := []rune(text)
		if len(runes) > 500 {
			text = string(runes[:500])
		}
	}
	return text
}

func (c *Client) String() string {
	if c == nil {
		return "keenable.Client(nil)"
	}
	return fmt.Sprintf("keenable.Client(baseURL=%s)", c.baseURL)
}

func isTargetBlockedForbidden(normalizedCode, message string) bool {
	switch normalizedCode {
	case "target_blocked", "blocked", "robots_blocked", "domain_blocked", "fetch_forbidden", "access_denied_by_target":
		return true
	}
	lowerMsg := strings.ToLower(strings.TrimSpace(message))
	for _, marker := range []string{
		"target server denied",
		"target blocked",
		"blocked by target",
		"denied access to this url",
	} {
		if strings.Contains(lowerMsg, marker) {
			return true
		}
	}
	return false
}

func truncateUTF8Preview(s string, maxBytes int) string {
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s
	}
	var b strings.Builder
	for _, r := range s {
		if b.Len()+len(string(r)) > maxBytes {
			break
		}
		b.WriteRune(r)
	}
	return b.String()
}
