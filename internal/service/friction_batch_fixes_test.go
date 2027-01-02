package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"messagefeed/internal/domain"
	"messagefeed/internal/keenable"
	"messagefeed/internal/market"
	"messagefeed/internal/notifier"
)

func TestKeenableTargetBlockedDoesNotTripCircuitAndErrorsAreExplicit(t *testing.T) {
	// 1. target_blocked must NOT record auth_error / trip circuit
	apiErr := &keenable.APIError{Kind: keenable.ErrorKindTargetBlocked, StatusCode: 403, Code: "target_blocked", Message: "The target server denied access to this URL"}
	res := keenableToolErrorResult(PiToolKeenableFetch, keenableFetchCapabilityKey, apiErr)
	if res.Error != "keenable_target_blocked" || !strings.Contains(res.Content, "http_status=403") || !strings.Contains(res.Content, "credits_charged=false") {
		t.Fatalf("unexpected target_blocked result: %+v", res)
	}

	// 2. keenable_auth_error AppError must NOT degrade to generic keenable_error
	authAppErr := domain.NewAppError(domain.ErrorKindForbidden, "keenable_auth_error", "auth failed", "keenable.execute", false, nil)
	authRes := keenableToolErrorResult(PiToolKeenableSearch, keenableSearchCapabilityKey, authAppErr)
	if authRes.Error != "keenable_auth_error" || !strings.Contains(authRes.Content, "error_code=keenable_auth_error") || !strings.Contains(authRes.Content, "credits_charged=false") {
		t.Fatalf("unexpected auth_error result: %+v", authRes)
	}

	// 3. invalid_response must include keenable_invalid_response and HTTP status
	invRes := keenableToolErrorResult(PiToolKeenableFetch, keenableFetchCapabilityKey, &keenable.APIError{Kind: keenable.ErrorKindInvalidResponse, StatusCode: 200, Message: "bad json"})
	if invRes.Error != "keenable_invalid_response" || !strings.Contains(invRes.Content, "http_status=200") || !strings.Contains(invRes.Content, "credits_charged=unknown") {
		t.Fatalf("unexpected invalid_response result: %+v", invRes)
	}

	// 4. Client classifies 403 target_blocked correctly and captures body preview on 200 invalid JSON
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/fetch":
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"code":"target_blocked","message":"The target server denied access to this URL"}`))
		case "/v1/search":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`<html>not json secret-key-123</html>`))
		}
	}))
	defer srv.Close()
	client, err := keenable.NewClient("secret-key-123", keenable.WithBaseURL(srv.URL), keenable.WithHTTPClient(srv.Client()))
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	if _, fetchErr := client.Fetch(context.Background(), keenable.FetchRequest{URLs: []string{"https://93.184.216.34/a"}}); !keenable.IsTargetBlocked(fetchErr) {
		t.Fatalf("expected IsTargetBlocked(err)=true, got %v", fetchErr)
	}
	_, searchErr := client.Search(context.Background(), keenable.SearchRequest{Query: "test"})
	if searchErr == nil || !strings.Contains(searchErr.Error(), "not json") || strings.Contains(searchErr.Error(), "secret-key-123") {
		t.Fatalf("expected sanitized body preview in decode error, got %v", searchErr)
	}
}

func TestMarketWatcherSkipsStaleAndDuplicateAsOfAcrossUTCMidnight(t *testing.T) {
	rule := domain.MarketAlertRule{
		ID:            1,
		Symbol:        "^TWII",
		ConditionType: domain.MarketAlertConditionChangePctAbsGTE,
		Threshold:     2.0,
		StepPct:       1.0,
		LastState: domain.MarketAlertRuleState{
			Active:                 true,
			Level:                  1,
			TradingDay:             "2026-12-29",
			LastTriggeredQuoteAsOf: "2026-12-29T05:30:00Z",
		},
	}
	staleQuote := market.Quote{Symbol: "^TWII", AssetClass: "index", Price: 38800, PrevClose: 37890, ChangePct: 2.4, AsOf: "2026-12-29T05:30:00Z"}
	// Next UTC day 00:05Z with the exact same stale yesterday AsOf.
	eval := EvaluateMarketAlertRule(rule, staleQuote, time.Date(2026, 12, 30, 0, 5, 0, 0, time.UTC))
	if eval.Triggered || eval.Reason != "skipped_stale" || eval.State.Level != 1 {
		t.Fatalf("expected skipped_stale preserving level=1, got %+v", eval)
	}
	// Even without LastTriggeredQuoteAsOf, >18h stale non-24/7 quote must be skipped.
	rule.LastState.LastTriggeredQuoteAsOf = ""
	evalOld := EvaluateMarketAlertRule(rule, staleQuote, time.Date(2026, 12, 30, 1, 0, 0, 0, time.UTC))
	if evalOld.Triggered || evalOld.Reason != "skipped_stale" {
		t.Fatalf("expected >18h quote skipped_stale, got %+v", evalOld)
	}
}

func TestFeedRecentDedupeAndSequentialNumbering(t *testing.T) {
	items := dedupeAgentItems([]domain.Item{
		{ID: 1, SourceID: 10, Title: "Alpha Story", URL: "https://example.com/a?utm_source=rss"},
		{ID: 2, SourceID: 10, Title: "Alpha Story", URL: "https://example.com/a"},
		{ID: 3, SourceID: 10, Title: "Beta Story", URL: "https://example.com/b"},
	})
	if len(items) != 2 {
		t.Fatalf("expected 2 deduped items, got %d", len(items))
	}
	blocks := agentItemContextBlocks(items, "feed.query_recent_items", time.Now().UTC())
	if !strings.HasPrefix(blocks[0].Content, "1. ") || !strings.HasPrefix(blocks[1].Content, "2. ") {
		t.Fatalf("expected sequential numbering 1. / 2., got %q / %q", blocks[0].Content, blocks[1].Content)
	}
}

func TestSlackManageDeduplicatesTrailingTableRowAndReportsCount(t *testing.T) {
	op := &fakeSlackOperator{postResult: notifier.SlackSendResult{Channel: "C1", TS: "1798.9"}}
	svc := NewAgentConversationService(nil, WithAgentConversationOwnerChecker(ownerCheckerFor(1)), WithAgentConversationSlackSender(op), WithAgentConversationSlackDefaultChannel("C1"))
	rawArgs := `{
		"action": "post",
		"channel": "C1",
		"blocks": [{
			"type": "table",
			"rows": [
				[{"type":"raw_text","text":"板块"},{"type":"raw_text","text":"涨跌"}],
				[{"type":"raw_text","text":"半导体"},{"type":"raw_text","text":"+1.2%"}],
				[{"type":"raw_text","text":"银行"},{"type":"raw_text","text":"-0.3%"}],
				[{"type":"raw_text","text":"银行"},{"type":"raw_text","text":"-0.3%"}]
			]
		}]
	}`
	res, err := svc.ExecuteInternalTool(context.Background(), ExecuteInternalToolInput{
		UserID: 1, Tool: PiToolSlackManage, Arguments: json.RawMessage(rawArgs),
	})
	if err != nil || !res.OK {
		t.Fatalf("slack_manage post failed: err=%v res=%+v", err, res)
	}
	if !strings.Contains(res.Content, "3 行") || !strings.Contains(res.Content, "去除 1 条") {
		t.Fatalf("expected table row count & dedup notice, got %q", res.Content)
	}
	sentRows, _ := op.posts[0].Blocks[0]["rows"].([]any)
	if len(sentRows) != 3 {
		t.Fatalf("expected duplicate trailing row removed before send (3 rows), got %d", len(sentRows))
	}
}

func TestProactiveNonRetryableChannelErrorSkipsTwoMinuteRetry(t *testing.T) {
	if !isNonRetryableProactiveChannelError("个人微信消息发送被通道拒绝: code=0 ret=-2 msg=prepare failed") {
		t.Fatal("expected prepare failed to be non-retryable")
	}
	if !isNonRetryableProactiveChannelError("session timeout") {
		t.Fatal("expected session timeout to be non-retryable")
	}
	if isNonRetryableProactiveChannelError("temporary network reset") {
		t.Fatal("expected generic network error to remain retryable")
	}
}
