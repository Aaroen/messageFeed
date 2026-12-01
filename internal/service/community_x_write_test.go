package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"messagefeed/internal/agent"
)

func TestXSubscriptionListAndWriteOperations(t *testing.T) {
	sourceURL, route, name, err := xSubscription("list:123456789")
	if err != nil {
		t.Fatalf("xSubscription list: %v", err)
	}
	if sourceURL != "https://x.com/i/lists/123456789" || route != "/twitter/list/123456789" || name != "X List #123456789" {
		t.Fatalf("unexpected list subscription: %q %q %q", sourceURL, route, name)
	}

	var mu sync.Mutex
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		calls = append(calls, r.Method+" "+r.URL.Path+":"+body["handle"])
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(XWriteResult{
			OK:             true,
			Action:         strings.TrimPrefix(r.URL.Path, "/x/"),
			Handle:         body["handle"],
			UserID:         "u-42",
			ListID:         body["list_id"],
			Following:      r.URL.Path == "/x/follow",
			DailyRemaining: 9,
		})
	}))
	defer srv.Close()

	bindings, _ := json.Marshal(map[int64]string{1: srv.URL})
	connector, err := NewXConnector(string(bindings))
	if err != nil {
		t.Fatalf("NewXConnector: %v", err)
	}

	res, err := connector.FollowUser(context.Background(), 1, "@OpenAI")
	if err != nil {
		t.Fatalf("FollowUser: %v", err)
	}
	if !res.OK || res.Handle != "openai" || res.UserID != "u-42" || res.DailyRemaining != 9 {
		t.Fatalf("unexpected follow result: %+v", res)
	}

	res, err = connector.UnfollowUser(context.Background(), 1, "openai")
	if err != nil {
		t.Fatalf("UnfollowUser: %v", err)
	}
	if !res.OK || res.Following {
		t.Fatalf("unexpected unfollow result: %+v", res)
	}

	if _, err := connector.AddListMember(context.Background(), 1, "12345", "openai"); err != nil {
		t.Fatalf("AddListMember: %v", err)
	}
	if _, err := connector.RemoveListMember(context.Background(), 1, "12345", "openai"); err != nil {
		t.Fatalf("RemoveListMember: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(calls) != 4 {
		t.Fatalf("expected 4 bridge calls, got %v", calls)
	}
}

func TestAgentXFollowToolRequiresConfirmationAndAudits(t *testing.T) {
	called := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called++
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(XWriteResult{
			OK:             true,
			Action:         "follow",
			Handle:         "karpathy",
			UserID:         "u-99",
			Following:      true,
			DailyRemaining: 8,
		})
	}))
	defer srv.Close()

	bindings, _ := json.Marshal(map[int64]string{1: srv.URL})
	connector, err := NewXConnector(string(bindings))
	if err != nil {
		t.Fatalf("NewXConnector: %v", err)
	}
	repo := newFakeAgentConversationRepository()
	executor := agentP0CapabilityExecutor{
		repository: repo,
		xConnector: connector,
		now:        func() time.Time { return time.Date(2026, 12, 1, 13, 0, 0, 0, time.UTC) },
	}

	// 1. Unconfirmed call must NOT touch X bridge
	unconfirmed, err := executor.executeXFollowAction(context.Background(), agent.MCPCallToolInput{
		UserID:       1,
		SessionID:    10,
		TurnID:       20,
		RawArguments: `{"handle":"@karpathy","confirmed":false}`,
	}, true)
	if err != nil {
		t.Fatalf("unconfirmed executeXFollowAction: %v", err)
	}
	if unconfirmed.Observation.Status != "requires_confirmation" || called != 0 {
		t.Fatalf("expected requires_confirmation with 0 calls, got status=%s called=%d", unconfirmed.Observation.Status, called)
	}

	// 2. Confirmed call executes follow and writes audit log
	confirmed, err := executor.executeXFollowAction(context.Background(), agent.MCPCallToolInput{
		UserID:       1,
		SessionID:    10,
		TurnID:       20,
		RawArguments: `{"handle":"@karpathy","confirmed":true}`,
	}, true)
	if err != nil {
		t.Fatalf("confirmed executeXFollowAction: %v", err)
	}
	if confirmed.Observation.Status != "succeeded" || called != 1 {
		t.Fatalf("expected succeeded with 1 call, got status=%s called=%d", confirmed.Observation.Status, called)
	}
	if len(repo.audits) != 1 || repo.audits[0].EventType != "x.follow_user" || repo.audits[0].Status != "succeeded" {
		t.Fatalf("expected x.follow_user audit log, got %+v", repo.audits)
	}
}
