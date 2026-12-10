package service

import (
	"context"
	"encoding/json"
	"io"
	"messagefeed/internal/domain"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeEdgeRecReader struct {
	result ListItemsResult
}

func (f fakeEdgeRecReader) ListRecommendations(_ context.Context, _ ListRecommendationsInput) (ListItemsResult, error) {
	return f.result, nil
}

type fakeEdgeTimelineReader struct {
	result ListItemsResult
}

func (f fakeEdgeTimelineReader) ListItems(_ context.Context, _ ListItemsInput) (ListItemsResult, error) {
	return f.result, nil
}

func TestEdgeSnapshotPublisherUploadsBothKindsAndTruncatesHTML(t *testing.T) {
	now := time.Date(2026, 12, 10, 7, 30, 0, 0, time.UTC)
	var mu sync.Mutex
	received := map[string]edgeSnapshotPayload{}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut {
			t.Fatalf("method = %s, want PUT", r.Method)
		}
		if r.Header.Get("Authorization") != "Bearer secret-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatalf("read body: %v", err)
		}
		var payload edgeSnapshotPayload
		if err := json.Unmarshal(body, &payload); err != nil {
			t.Fatalf("unmarshal payload: %v", err)
		}
		mu.Lock()
		received[r.URL.Path] = payload
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	longSnippet := strings.Repeat("a", edgeSnapshotMaxHTMLRunes+100)
	pub := NewEdgeSnapshotPublisher(
		fakeEdgeRecReader{result: ListItemsResult{
			Total: 1,
			Items: []domain.Item{{ID: 101, SourceID: 2, SourceName: "FeedA", Title: "Rec 1", URL: "https://a.example/1", ContentSnippet: longSnippet, FetchedAt: now}},
		}},
		fakeEdgeTimelineReader{result: ListItemsResult{
			Total: 1,
			Items: []domain.Item{{ID: 202, SourceID: 3, SourceName: "FeedB", Title: "Sub 1", URL: "https://b.example/1", Summary: "Short", FetchedAt: now}},
		}},
		srv.URL+"/api/snapshot",
		"secret-token",
		30,
		srv.Client(),
	)
	pub.now = func() time.Time { return now }

	summary, err := pub.PublishDetailed(context.Background())
	if err != nil {
		t.Fatalf("PublishDetailed() error = %v", err)
	}
	if summary.RecommendationsCount != 1 || summary.SubscriptionsCount != 1 {
		t.Fatalf("unexpected PublishDetailed summary: %#v", summary)
	}

	mu.Lock()
	defer mu.Unlock()
	rec := received["/api/snapshot/recommendations"]
	if rec.Kind != "recommendations" || len(rec.Items) != 1 || len([]rune(rec.Items[0].ContentSnippet)) != edgeSnapshotMaxHTMLRunes {
		t.Fatalf("unexpected recommendations snapshot: %#v", rec)
	}
	sub := received["/api/snapshot/subscriptions"]
	if sub.Kind != "subscriptions" || len(sub.Items) != 1 || sub.Items[0].Title != "Sub 1" {
		t.Fatalf("unexpected subscriptions snapshot: %#v", sub)
	}
}
