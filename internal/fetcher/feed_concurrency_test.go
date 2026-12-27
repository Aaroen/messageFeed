package fetcher

import (
	"context"
	"fmt"
	"messagefeed/internal/domain"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestNewFeedTransportConnectionLimits(t *testing.T) {
	tr := newFeedTransport()
	if tr.MaxIdleConnsPerHost < 8 {
		t.Fatalf("expected MaxIdleConnsPerHost >= 8, got %d", tr.MaxIdleConnsPerHost)
	}
	if tr.MaxConnsPerHost <= 0 {
		t.Fatalf("expected MaxConnsPerHost > 0, got %d", tr.MaxConnsPerHost)
	}
	if tr.ResponseHeaderTimeout <= 0 {
		t.Fatalf("expected ResponseHeaderTimeout > 0, got %v", tr.ResponseHeaderTimeout)
	}
}

func TestFeedFetcherSingleflightDetachesCallerCancel(t *testing.T) {
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		time.Sleep(120 * time.Millisecond)
		w.Header().Set("Content-Type", "application/rss+xml")
		_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?><rss version="2.0"><channel><title>Demo</title><item><title>Hello</title><link>https://example.com/1</link><guid>1</guid></item></channel></rss>`))
	}))
	defer server.Close()

	client := NewClient(WithHTTPClient(server.Client()))
	source := domain.Source{ID: 1, Name: "demo", URL: server.URL + "/feed.xml"}

	ctxA, cancelA := context.WithTimeout(context.Background(), 35*time.Millisecond)
	defer cancelA()
	ctxB, cancelB := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancelB()

	var (
		wg   sync.WaitGroup
		errA error
		resB domain.FeedFetchResult
		errB error
	)
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, errA = client.Fetch(ctxA, source)
	}()
	time.Sleep(10 * time.Millisecond)
	go func() {
		defer wg.Done()
		resB, errB = client.Fetch(ctxB, source)
	}()
	wg.Wait()

	if errA == nil {
		t.Fatalf("expected short caller A to time out")
	}
	if errB != nil {
		t.Fatalf("expected background caller B to succeed despite caller A cancel, got %v", errB)
	}
	if len(resB.Items) != 1 || resB.Items[0].Title != "Hello" {
		t.Fatalf("unexpected feed items for caller B: %+v", resB.Items)
	}
	if hits.Load() != 1 {
		t.Fatalf("expected single coalesced upstream hit, got %d", hits.Load())
	}
}

func TestFeedFetcherPerHostConcurrencyLimit(t *testing.T) {
	var inFlight atomic.Int32
	var maxSeen atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cur := inFlight.Add(1)
		for {
			prev := maxSeen.Load()
			if cur <= prev || maxSeen.CompareAndSwap(prev, cur) {
				break
			}
		}
		time.Sleep(40 * time.Millisecond)
		inFlight.Add(-1)
		w.Header().Set("Content-Type", "application/rss+xml")
		_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?><rss version="2.0"><channel><title>Demo</title><item><title>Item</title><link>https://example.com/a</link><guid>a</guid></item></channel></rss>`))
	}))
	defer server.Close()

	client := NewClient(WithHTTPClient(server.Client()))
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := client.Fetch(context.Background(), domain.Source{
				ID:   int64(i + 1),
				Name: fmt.Sprintf("s%d", i),
				URL:  fmt.Sprintf("%s/feed-%d.xml", server.URL, i),
			})
			if err != nil {
				t.Errorf("fetch %d failed: %v", i, err)
			}
		}()
	}
	wg.Wait()
	if maxSeen.Load() > feedMaxConcurrencyPerHost {
		t.Fatalf("expected max per-host concurrency <= %d, got %d", feedMaxConcurrencyPerHost, maxSeen.Load())
	}
}

func TestArticleDateCacheEvictsSmoothlyWithoutFullClear(t *testing.T) {
	client := NewClient()
	base := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
	for i := 0; i < articleDateCacheMaxEntries+5; i++ {
		client.storeArticleDateCache(fmt.Sprintf("https://example.com/%d", i), base, base.Add(time.Duration(i)*time.Second))
	}
	client.articleMu.Lock()
	size := len(client.articleDates)
	client.articleMu.Unlock()
	if size < articleDateCacheMaxEntries/2 || size > articleDateCacheMaxEntries {
		t.Fatalf("expected smooth partial eviction retaining majority of entries, got size=%d", size)
	}
}
