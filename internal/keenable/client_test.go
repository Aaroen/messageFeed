package keenable

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestClientSearchSendsRequestAndParsesResponse(t *testing.T) {
	const apiKey = "sk-keenable-search-key"
	var seen map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/search" {
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("X-API-Key"); got != apiKey {
			t.Fatalf("unexpected api key header: %q", got)
		}
		if got := r.Header.Get("Content-Type"); !strings.HasPrefix(got, "application/json") {
			t.Fatalf("unexpected content type: %q", got)
		}
		if err := json.NewDecoder(r.Body).Decode(&seen); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"results": []map[string]any{{
				"title":        "Example title",
				"url":          "https://example.com/a",
				"snippet":      "Example snippet",
				"published_at": "2026-01-01T00:00:00Z",
				"acquired_at":  "2026-01-02T00:00:00Z",
			}},
			"usage": map[string]any{"credits_remaining": 12.5},
		})
	}))
	defer server.Close()

	client, err := NewClient(apiKey, WithBaseURL(server.URL), WithHTTPClient(server.Client()))
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	response, err := client.Search(context.Background(), SearchRequest{
		Query:            "  golang news  ",
		MaxResults:       5,
		PublishedAfter:   "2026-01-01",
		SnippetMaxLength: 200,
	})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if seen["query"] != "golang news" || seen["mode"] != "pro" {
		t.Fatalf("unexpected request body: %#v", seen)
	}
	if seen["max_results"] != float64(5) || seen["published_after"] != "2026-01-01" || seen["snippet_max_length"] != float64(200) {
		t.Fatalf("unexpected optional request fields: %#v", seen)
	}
	if len(response.Results) != 1 || response.Results[0].Title != "Example title" || response.Results[0].URL != "https://example.com/a" {
		t.Fatalf("unexpected search results: %#v", response.Results)
	}
	if response.Results[0].Snippet != "Example snippet" || response.Results[0].PublishedAt == "" || response.Results[0].AcquiredAt == "" {
		t.Fatalf("unexpected search result fields: %#v", response.Results[0])
	}
	if response.Usage.CreditsRemaining == nil || *response.Usage.CreditsRemaining != 12.5 {
		t.Fatalf("unexpected usage: %#v", response.Usage)
	}
}

func TestClientSearchDefaultsAndValidation(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["mode"] != "pro" || body["max_results"] != float64(defaultSearchMaxResults) {
			t.Fatalf("unexpected default body: %#v", body)
		}
		_, _ = w.Write([]byte(`{"results":[]}`))
	}))
	defer server.Close()
	client, err := NewClient("key-123456", WithBaseURL(server.URL), WithHTTPClient(server.Client()))
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	if _, err := client.Search(context.Background(), SearchRequest{Query: "hello"}); err != nil {
		t.Fatalf("Search defaults: %v", err)
	}
	if requests != 1 {
		t.Fatalf("expected one request, got %d", requests)
	}
	if _, err := client.Search(context.Background(), SearchRequest{Query: "hello", Mode: "fast"}); err == nil {
		t.Fatalf("expected invalid mode error")
	}
	if _, err := client.Search(context.Background(), SearchRequest{Query: ""}); err == nil {
		t.Fatalf("expected empty query error")
	}
	if _, err := client.Search(context.Background(), SearchRequest{Query: "hello", MaxResults: 51}); err == nil {
		t.Fatalf("expected max_results error")
	}
	if _, err := client.Search(context.Background(), SearchRequest{Query: "hello", SnippetMaxLength: -1}); err == nil {
		t.Fatalf("expected snippet_max_length error")
	}
	if requests != 1 {
		t.Fatalf("invalid requests must not hit server, got %d", requests)
	}
}

func TestClientFetchSendsDedupedPublicURLsAndParsesResults(t *testing.T) {
	const apiKey = "sk-keenable-fetch-key"
	var body map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/fetch" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		if got := r.Header.Get("X-API-Key"); got != apiKey {
			t.Fatalf("unexpected api key header: %q", got)
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"results": []map[string]any{
				{
					"url":         "https://93.184.216.34/a",
					"title":       "A",
					"content":     "content-a",
					"status":      "ok",
					"truncated":   false,
					"total_chars": 9,
					"usage":       map[string]any{"credits": 9},
				},
				{
					"url":         "https://93.184.216.34/b",
					"title":       "B",
					"content":     "",
					"status":      "error",
					"error":       "timeout",
					"truncated":   true,
					"total_chars": 100,
					"usage":       map[string]any{"balance": 7.5},
				},
			},
		})
	}))
	defer server.Close()
	client, err := NewClient(apiKey, WithBaseURL(server.URL), WithHTTPClient(server.Client()))
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	response, err := client.Fetch(context.Background(), FetchRequest{
		URLs: []string{
			"https://93.184.216.34/a",
			"https://93.184.216.34/a",
			"https://93.184.216.34/b",
		},
		Content: &FetchContent{MaxChars: 500},
		Prompt:  "  summarize  ",
	})
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	urls, _ := body["urls"].([]any)
	if len(urls) != 2 || urls[0] != "https://93.184.216.34/a" || urls[1] != "https://93.184.216.34/b" {
		t.Fatalf("unexpected deduped urls: %#v", body["urls"])
	}
	content, _ := body["content"].(map[string]any)
	if content["max_chars"] != float64(500) || body["prompt"] != "summarize" {
		t.Fatalf("unexpected fetch body: %#v", body)
	}
	if len(response.Results) != 2 {
		t.Fatalf("unexpected results count: %d", len(response.Results))
	}
	if response.Results[0].Status != "ok" || response.Results[0].TotalChars != 9 || response.Results[0].Title != "A" {
		t.Fatalf("unexpected first result: %#v", response.Results[0])
	}
	if response.Results[1].Status != "error" || response.Results[1].Error != "timeout" || !response.Results[1].Truncated || response.Results[1].TotalChars != 100 {
		t.Fatalf("unexpected second result: %#v", response.Results[1])
	}
	if remaining := response.EffectiveCreditsRemaining(); remaining == nil || *remaining != 7.5 {
		t.Fatalf("unexpected effective credits: %v", remaining)
	}
}

func TestClientFetchEffectiveCreditsRemainingPrefersTopLevelUsage(t *testing.T) {
	var response FetchResponse
	if err := json.Unmarshal([]byte(`{
		"results": [
			{"url":"https://example.com/a","usage":{"credits":9}},
			{"url":"https://example.com/b","usage":{"paid":7.5}},
			{"url":"https://example.com/c","usage":{"credits_remaining":null}}
		],
		"usage": {"balance": 6}
	}`), &response); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if remaining := response.EffectiveCreditsRemaining(); remaining == nil || *remaining != 6 {
		t.Fatalf("expected top-level usage 6, got %v", remaining)
	}
}

func TestClientFetchRejectsUnsafeAndInvalidURLs(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		_, _ = w.Write([]byte(`{"results":[]}`))
	}))
	defer server.Close()
	client, err := NewClient("key-123456", WithBaseURL(server.URL), WithHTTPClient(server.Client()))
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	longURL := "https://93.184.216.34/" + strings.Repeat("a", maxFetchURLLength)
	cases := []struct {
		name string
		urls []string
	}{
		{name: "empty list", urls: nil},
		{name: "empty url", urls: []string{""}},
		{name: "relative url", urls: []string{"/relative"}},
		{name: "file scheme", urls: []string{"file:///etc/passwd"}},
		{name: "userinfo", urls: []string{"https://user@93.184.216.34/a"}},
		{name: "loopback", urls: []string{"http://127.0.0.1/a"}},
		{name: "private", urls: []string{"http://10.0.0.1/a"}},
		{name: "metadata", urls: []string{"http://169.254.169.254/latest/meta-data"}},
		{name: "ipv6 loopback", urls: []string{"http://[::1]/a"}},
		{name: "localhost", urls: []string{"http://localhost/a"}},
		{name: "too long", urls: []string{longURL}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := client.Fetch(context.Background(), FetchRequest{URLs: tc.urls}); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}
	tooMany := make([]string, 0, maxFetchURLCount+1)
	for i := 0; i < maxFetchURLCount+1; i++ {
		tooMany = append(tooMany, "https://93.184.216.34/"+strings.Repeat("a", i+1))
	}
	if _, err := client.Fetch(context.Background(), FetchRequest{URLs: tooMany}); err == nil {
		t.Fatalf("expected error for too many urls")
	}
	if requests != 0 {
		t.Fatalf("unsafe requests must not hit server, got %d", requests)
	}
}

func TestClientErrorClassificationAndKeyRedaction(t *testing.T) {
	const apiKey = "sk-secret-key-should-never-leak"
	cases := []struct {
		name   string
		status int
		body   string
		header map[string]string
		check  func(t *testing.T, err error)
	}{
		{
			name:   "insufficient credits",
			status: http.StatusPaymentRequired,
			body:   `{"error":"insufficient_credits","message":"key ` + apiKey + ` has no credits"}`,
			check: func(t *testing.T, err error) {
				if !IsInsufficientCredits(err) {
					t.Fatalf("expected insufficient credits, got %v", err)
				}
				var apiErr *APIError
				if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusPaymentRequired || apiErr.Code != "insufficient_credits" {
					t.Fatalf("unexpected api error: %#v", apiErr)
				}
			},
		},
		{
			name:   "rate limited with retry after",
			status: http.StatusTooManyRequests,
			body:   `{"error":"rate_limited"}`,
			header: map[string]string{"Retry-After": "7"},
			check: func(t *testing.T, err error) {
				if !IsRateLimited(err) {
					t.Fatalf("expected rate limited, got %v", err)
				}
				var apiErr *APIError
				if !errors.As(err, &apiErr) || apiErr.RetryAfter != 7*time.Second {
					t.Fatalf("unexpected retry after: %#v", apiErr)
				}
			},
		},
		{
			name:   "unauthorized",
			status: http.StatusUnauthorized,
			body:   `{"message":"bad key ` + apiKey + `"}`,
			check: func(t *testing.T, err error) {
				if !IsUnauthorized(err) {
					t.Fatalf("expected unauthorized, got %v", err)
				}
			},
		},
		{
			name:   "forbidden",
			status: http.StatusForbidden,
			body:   `{"error":"forbidden"}`,
			check: func(t *testing.T, err error) {
				if !IsForbidden(err) {
					t.Fatalf("expected forbidden, got %v", err)
				}
			},
		},
		{
			name:   "server error",
			status: http.StatusInternalServerError,
			body:   `{"message":"upstream failed for ` + apiKey + `"}`,
			check: func(t *testing.T, err error) {
				if !IsServerError(err) {
					t.Fatalf("expected server error, got %v", err)
				}
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				for key, value := range tc.header {
					w.Header().Set(key, value)
				}
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer server.Close()
			client, err := NewClient(apiKey, WithBaseURL(server.URL), WithHTTPClient(server.Client()))
			if err != nil {
				t.Fatalf("NewClient: %v", err)
			}
			_, err = client.Search(context.Background(), SearchRequest{Query: "hello"})
			if err == nil {
				t.Fatalf("expected error")
			}
			if strings.Contains(err.Error(), apiKey) {
				t.Fatalf("api key leaked in error: %v", err)
			}
			tc.check(t, err)
		})
	}
}

type keenableRoundTripFunc func(*http.Request) (*http.Response, error)

func (f keenableRoundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}

func TestClientNetworkErrorAndResponseLimit(t *testing.T) {
	client, err := NewClient("key-123456", WithBaseURL("https://api.keenable.ai"), WithHTTPClient(&http.Client{
		Transport: keenableRoundTripFunc(func(*http.Request) (*http.Response, error) {
			return nil, errors.New("dial failed for key-123456")
		}),
	}))
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	_, err = client.Search(context.Background(), SearchRequest{Query: "hello"})
	if !IsNetworkError(err) {
		t.Fatalf("expected network error, got %v", err)
	}
	if strings.Contains(err.Error(), "key-123456") {
		t.Fatalf("api key leaked in network error: %v", err)
	}

	largeClient, err := NewClient("key-123456", WithBaseURL("https://api.keenable.ai"), WithHTTPClient(&http.Client{
		Transport: keenableRoundTripFunc(func(*http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(strings.Repeat("x", maxResponseBytes+1))),
			}, nil
		}),
	}))
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	_, err = largeClient.Search(context.Background(), SearchRequest{Query: "hello"})
	if err == nil || !strings.Contains(err.Error(), "8MB") {
		t.Fatalf("expected response size error, got %v", err)
	}
}

func TestClientRejectsInvalidConfiguration(t *testing.T) {
	if _, err := NewClient(""); err == nil {
		t.Fatalf("expected empty api key error")
	}
	if _, err := NewClient("key", WithBaseURL("ftp://api.keenable.ai")); err == nil {
		t.Fatalf("expected invalid base url error")
	}
	if _, err := NewClient("key", WithBaseURL("https://user@api.keenable.ai")); err == nil {
		t.Fatalf("expected userinfo base url error")
	}
}
