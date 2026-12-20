package fetcher

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"messagefeed/internal/domain"
)

func TestFetchSharesCacheAcrossSourcesWithDifferentValidators(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		w.Header().Set("Content-Type", "application/rss+xml")
		w.Header().Set("ETag", `"shared-etag"`)
		w.Header().Set("Last-Modified", "Mon, 21 Dec 2026 09:00:00 GMT")
		_, _ = w.Write([]byte(`<rss version="2.0"><channel><title>Feed</title><item><title>Item</title><link>https://example.com/item</link></item></channel></rss>`))
	}))
	defer server.Close()

	current := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	client := NewClient(WithHTTPClient(server.Client()), WithNow(func() time.Time { return current }))
	feedURL := server.URL + "/shared.xml"

	first, err := client.Fetch(context.Background(), domain.Source{
		ID:            1,
		URL:           feedURL,
		NormalizedURL: feedURL,
		ETag:          `"etag-user-1"`,
		LastModified:  "Sun, 20 Dec 2026 09:00:00 GMT",
	})
	if err != nil || len(first.Items) != 1 || first.Items[0].SourceID != 1 {
		t.Fatalf("first Fetch = %+v err=%v", first, err)
	}
	second, err := client.Fetch(context.Background(), domain.Source{
		ID:            2,
		URL:           feedURL,
		NormalizedURL: feedURL,
		ETag:          `"etag-user-2"`,
		LastModified:  "Sat, 19 Dec 2026 09:00:00 GMT",
	})
	if err != nil {
		t.Fatalf("second Fetch error: %v", err)
	}
	if len(second.Items) != 1 || second.Items[0].SourceID != 2 {
		t.Fatalf("second items = %+v, want SourceID rewritten", second.Items)
	}
	if second.ETag != `"shared-etag"` || second.LastModified != "Mon, 21 Dec 2026 09:00:00 GMT" {
		t.Fatalf("second validators = %q / %q, want cached validators", second.ETag, second.LastModified)
	}
	if got := requests.Load(); got != 1 {
		t.Fatalf("upstream requests = %d, want 1 shared across sources", got)
	}
}

func TestFetchDoesNotCacheNotModifiedResponse(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Header.Get("If-None-Match") == `"etag-1"` {
			w.Header().Set("ETag", `"etag-1"`)
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("Content-Type", "application/rss+xml")
		w.Header().Set("ETag", `"etag-1"`)
		_, _ = w.Write([]byte(`<rss version="2.0"><channel><title>Feed</title><item><title>Item</title><link>https://example.com/item</link></item></channel></rss>`))
	}))
	defer server.Close()

	client := NewClient(WithHTTPClient(server.Client()))
	feedURL := server.URL + "/conditional.xml"

	notModified, err := client.Fetch(context.Background(), domain.Source{
		ID:            1,
		URL:           feedURL,
		NormalizedURL: feedURL,
		ETag:          `"etag-1"`,
	})
	if err != nil || !notModified.NotModified {
		t.Fatalf("expected 304 result, got %+v err=%v", notModified, err)
	}
	full, err := client.Fetch(context.Background(), domain.Source{
		ID:            2,
		URL:           feedURL,
		NormalizedURL: feedURL,
	})
	if err != nil {
		t.Fatalf("second Fetch error: %v", err)
	}
	if full.NotModified || len(full.Items) != 1 || full.Items[0].SourceID != 2 {
		t.Fatalf("second Fetch must fetch full feed after 304 was not cached, got %+v", full)
	}
	if got := requests.Load(); got != 2 {
		t.Fatalf("upstream requests = %d, want 2", got)
	}
}
