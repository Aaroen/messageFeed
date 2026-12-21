package service

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"messagefeed/internal/domain"
)

func newTestMarketWatcherService(store *fakeMarketAlertRuleStore, now time.Time) *MarketWatcherService {
	return NewMarketWatcherService(MarketWatcherServiceOptions{
		Store: store,
		Now:   func() time.Time { return now },
	})
}

func TestMarketAlertManageToolLifecycleAndUserIsolation(t *testing.T) {
	store := newFakeMarketAlertRuleStore()
	watcher := newTestMarketWatcherService(store, time.Date(2026, 6, 23, 15, 0, 0, 0, time.UTC))
	conversation := NewAgentConversationService(newFakeAgentConversationRepository(), WithAgentConversationMarketAlertService(watcher))

	createRes, err := conversation.ExecuteInternalTool(context.Background(), ExecuteInternalToolInput{
		UserID:    1,
		Tool:      PiToolMarketAlertManage,
		Arguments: json.RawMessage(`{"action":"create","name":"AAPL 涨跌","symbol":"aapl","condition_type":"change_pct_abs_gte","threshold":3,"step_pct":1,"hysteresis":0.2,"cooldown_minutes":15,"action_mode":"direct_push","user_id":2}`),
	})
	if err != nil {
		t.Fatalf("create ExecuteInternalTool error = %v", err)
	}
	if !createRes.OK || createRes.Capability != "market.manage_alerts" {
		t.Fatalf("create result = %#v", createRes)
	}
	created, ok := store.rules[1]
	if !ok {
		t.Fatalf("rule not stored: %#v", store.rules)
	}
	if created.UserID != 1 || created.Symbol != "AAPL" || created.StepPct != 1 || created.Hysteresis != 0.2 || created.CooldownMinutes != 15 {
		t.Fatalf("created rule = %#v", created)
	}

	listRes, err := conversation.ExecuteInternalTool(context.Background(), ExecuteInternalToolInput{
		UserID: 1, Tool: PiToolMarketAlertManage, Arguments: json.RawMessage(`{"action":"list"}`),
	})
	if err != nil || !listRes.OK || !strings.Contains(listRes.Content, "AAPL 涨跌") {
		t.Fatalf("list result = %#v err=%v", listRes, err)
	}
	otherListRes, err := conversation.ExecuteInternalTool(context.Background(), ExecuteInternalToolInput{
		UserID: 2, Tool: PiToolMarketAlertManage, Arguments: json.RawMessage(`{"action":"list"}`),
	})
	if err != nil || !otherListRes.OK || strings.Contains(otherListRes.Content, "AAPL 涨跌") {
		t.Fatalf("other user list leaked rule: %#v err=%v", otherListRes, err)
	}

	otherUpdateRes, err := conversation.ExecuteInternalTool(context.Background(), ExecuteInternalToolInput{
		UserID: 2, Tool: PiToolMarketAlertManage, Arguments: json.RawMessage(`{"action":"update","id":1,"threshold":9}`),
	})
	if err != nil {
		t.Fatalf("other update ExecuteInternalTool error = %v", err)
	}
	if otherUpdateRes.OK {
		t.Fatalf("other user update must fail: %#v", otherUpdateRes)
	}
	if store.rules[1].Threshold != 3 {
		t.Fatalf("other user mutated rule: %#v", store.rules[1])
	}

	updateRes, err := conversation.ExecuteInternalTool(context.Background(), ExecuteInternalToolInput{
		UserID: 1, Tool: PiToolMarketAlertManage, Arguments: json.RawMessage(`{"action":"update","id":1,"threshold":5,"action_mode":"wake_agent"}`),
	})
	if err != nil || !updateRes.OK {
		t.Fatalf("update result = %#v err=%v", updateRes, err)
	}
	if updated := store.rules[1]; updated.Threshold != 5 || updated.ActionMode != domain.MarketAlertActionWakeAgent {
		t.Fatalf("updated rule = %#v", updated)
	}

	toggleRes, err := conversation.ExecuteInternalTool(context.Background(), ExecuteInternalToolInput{
		UserID: 1, Tool: PiToolMarketAlertManage, Arguments: json.RawMessage(`{"action":"toggle","id":1}`),
	})
	if err != nil || !toggleRes.OK {
		t.Fatalf("toggle result = %#v err=%v", toggleRes, err)
	}
	if store.rules[1].Enabled {
		t.Fatalf("toggle must disable rule: %#v", store.rules[1])
	}
	if _, err := conversation.ExecuteInternalTool(context.Background(), ExecuteInternalToolInput{
		UserID: 1, Tool: PiToolMarketAlertManage, Arguments: json.RawMessage(`{"action":"toggle","id":1,"enabled":true}`),
	}); err != nil {
		t.Fatalf("toggle enable error = %v", err)
	}
	if !store.rules[1].Enabled {
		t.Fatalf("toggle explicit enable must enable rule: %#v", store.rules[1])
	}

	otherDeleteRes, err := conversation.ExecuteInternalTool(context.Background(), ExecuteInternalToolInput{
		UserID: 2, Tool: PiToolMarketAlertManage, Arguments: json.RawMessage(`{"action":"delete","id":1}`),
	})
	if err != nil || otherDeleteRes.OK {
		t.Fatalf("other user delete must fail: %#v err=%v", otherDeleteRes, err)
	}
	deleteRes, err := conversation.ExecuteInternalTool(context.Background(), ExecuteInternalToolInput{
		UserID: 1, Tool: PiToolMarketAlertManage, Arguments: json.RawMessage(`{"action":"delete","id":1}`),
	})
	if err != nil || !deleteRes.OK {
		t.Fatalf("delete result = %#v err=%v", deleteRes, err)
	}
	if len(store.rules) != 0 {
		t.Fatalf("rule not deleted: %#v", store.rules)
	}
}

func TestMarketAlertManageToolValidationAndCapability(t *testing.T) {
	store := newFakeMarketAlertRuleStore()
	watcher := newTestMarketWatcherService(store, time.Date(2026, 6, 23, 15, 0, 0, 0, time.UTC))
	conversation := NewAgentConversationService(newFakeAgentConversationRepository(), WithAgentConversationMarketAlertService(watcher))

	invalidCondition, err := conversation.ExecuteInternalTool(context.Background(), ExecuteInternalToolInput{
		UserID: 1, Tool: PiToolMarketAlertManage, Arguments: json.RawMessage(`{"action":"create","symbol":"AAPL","condition_type":"bogus","threshold":3}`),
	})
	if err != nil {
		t.Fatalf("invalid condition error = %v", err)
	}
	if invalidCondition.OK {
		t.Fatalf("invalid condition must fail argument validation: %#v", invalidCondition)
	}

	invalidAction, err := conversation.ExecuteInternalTool(context.Background(), ExecuteInternalToolInput{
		UserID: 1, Tool: PiToolMarketAlertManage, Arguments: json.RawMessage(`{"action":"unknown"}`),
	})
	if err != nil {
		t.Fatalf("invalid action error = %v", err)
	}
	if invalidAction.OK {
		t.Fatalf("unknown action must fail: %#v", invalidAction)
	}

	missingThreshold, err := conversation.ExecuteInternalTool(context.Background(), ExecuteInternalToolInput{
		UserID: 1, Tool: PiToolMarketAlertManage, Arguments: json.RawMessage(`{"action":"create","symbol":"AAPL","condition_type":"price_gte"}`),
	})
	if err != nil {
		t.Fatalf("missing threshold error = %v", err)
	}
	if missingThreshold.OK {
		t.Fatalf("missing threshold must fail: %#v", missingThreshold)
	}

	mapping, ok := resolvePhase1PiToolCapability(PiToolMarketAlertManage)
	if !ok || mapping.CapabilityKey != "market.manage_alerts" {
		t.Fatalf("tool mapping = %#v ok=%v", mapping, ok)
	}
	tools := piInteractiveToolsForWebSearchMode("", false, false)
	found := false
	for _, name := range tools {
		if name == PiToolMarketAlertManage {
			found = true
		}
	}
	if !found {
		t.Fatalf("interactive tools missing %s: %#v", PiToolMarketAlertManage, tools)
	}
}
