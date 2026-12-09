package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"messagefeed/internal/agent"
)

func TestSearXNGAndTavilyAndJinaProviders(t *testing.T) {
	searxServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/search" || r.URL.Query().Get("format") != "json" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"results": []map[string]any{
				{
					"title":   "Go 1.26 Release Notes",
					"url":     "https://go.dev/doc/go1.26",
					"content": "Compiler and runtime updates.",
					"engine":  "google",
				},
				{
					"title": "Blocked Localhost",
					"url":   "http://127.0.0.1:8080/secret",
				},
			},
		})
	}))
	defer searxServer.Close()

	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	exec := agentP0CapabilityExecutor{
		now:     func() time.Time { return now },
		searXNG: newSearXNGSearchProvider(searxServer.URL),
	}
	res, err := exec.webSearch(context.Background(), agent.MCPCallToolInput{
		Capability:   agent.Capability{Key: "web.search"},
		Message:      "Go 1.26 有什么更新",
		RawArguments: `{"query":"Go 1.26 release notes","limit":5}`,
	})
	if err != nil {
		t.Fatalf("webSearch() error = %v", err)
	}
	if res.Observation.Status != "succeeded" || res.Observation.Metadata["provider"] != "searxng" {
		t.Fatalf("unexpected observation = %#v", res.Observation)
	}
	if !strings.Contains(res.TextContent(), "https://go.dev/doc/go1.26") || strings.Contains(res.TextContent(), "Blocked Localhost") {
		t.Fatalf("unexpected search content: %q", res.TextContent())
	}

	// Test Tavily fallback when SearXNG returns empty
	emptySearx := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"results": []any{}})
	}))
	defer emptySearx.Close()

	tavilyServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"results": []map[string]any{
				{"title": "Tavily Hit", "url": "https://example.org/news", "content": "Fresh summary"},
			},
		})
	}))
	defer tavilyServer.Close()

	tavily := newTavilySearchProvider("tvly-test")
	tavily.endpoint = tavilyServer.URL
	exec2 := agentP0CapabilityExecutor{
		now:     func() time.Time { return now },
		searXNG: newSearXNGSearchProvider(emptySearx.URL),
		tavily:  tavily,
	}
	res2, err := exec2.webSearch(context.Background(), agent.MCPCallToolInput{
		Capability:   agent.Capability{Key: "web.search"},
		Message:      "example news",
		RawArguments: `{"query":"example news"}`,
	})
	if err != nil || res2.Observation.Metadata["provider"] != "tavily" || !strings.Contains(res2.TextContent(), "Tavily Hit") {
		t.Fatalf("tavily fallback failed: err=%v res=%#v", err, res2)
	}

	// Test Jina Reader fallback when raw HTML is sparse
	jinaServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("Title: Example SPA\n\n" + strings.Repeat("Full clean markdown article content. ", 10)))
	}))
	defer jinaServer.Close()

	exec3 := agentP0CapabilityExecutor{
		now:               func() time.Time { return now },
		jinaReaderEnabled: true,
		jinaReaderURL:     jinaServer.URL,
		webFetcher: func(context.Context, string) ([]byte, string, int, string, error) {
			return []byte(`<html><body><div id="app">Loading...</div></body></html>`), "https://example.com/app", 200, "text/html", nil
		},
	}
	res3, err := exec3.webExtractPage(context.Background(), agent.MCPCallToolInput{
		Capability:   agent.Capability{Key: "web.extract_page"},
		Message:      "总结这个网页",
		RawArguments: `{"url":"https://example.com/app"}`,
	})
	if err != nil || res3.Observation.Status != "succeeded" || !strings.Contains(res3.TextContent(), "Full clean markdown article content.") {
		t.Fatalf("jina reader fallback failed: err=%v res=%#v", err, res3)
	}
}
