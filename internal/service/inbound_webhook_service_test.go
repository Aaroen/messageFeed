package service

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"messagefeed/internal/domain"
)

type fakeInboundWebhookStore struct {
	mu       sync.Mutex
	triggers map[int64]domain.InboundWebhookTrigger
	nextID   int64
}

func newFakeInboundWebhookStore() *fakeInboundWebhookStore {
	return &fakeInboundWebhookStore{triggers: map[int64]domain.InboundWebhookTrigger{}, nextID: 1}
}

func (f *fakeInboundWebhookStore) CreateInboundWebhookTrigger(_ context.Context, trigger domain.InboundWebhookTrigger) (domain.InboundWebhookTrigger, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	trigger.ID = f.nextID
	f.nextID++
	f.triggers[trigger.ID] = trigger
	return trigger, nil
}

func (f *fakeInboundWebhookStore) GetInboundWebhookTrigger(_ context.Context, userID int64, triggerID int64) (domain.InboundWebhookTrigger, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	trigger, ok := f.triggers[triggerID]
	if !ok || trigger.UserID != userID {
		return domain.InboundWebhookTrigger{}, domain.ErrNotFound
	}
	return trigger, nil
}

func (f *fakeInboundWebhookStore) FindInboundWebhookTriggerByTokenHash(_ context.Context, tokenHash string) (domain.InboundWebhookTrigger, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, trigger := range f.triggers {
		if trigger.TokenHash == tokenHash {
			return trigger, nil
		}
	}
	return domain.InboundWebhookTrigger{}, domain.ErrNotFound
}

func (f *fakeInboundWebhookStore) ListInboundWebhookTriggersByUser(_ context.Context, userID int64, _ int) ([]domain.InboundWebhookTrigger, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]domain.InboundWebhookTrigger, 0, len(f.triggers))
	for id := int64(1); id < f.nextID; id++ {
		trigger, ok := f.triggers[id]
		if ok && trigger.UserID == userID {
			out = append(out, trigger)
		}
	}
	return out, nil
}

func (f *fakeInboundWebhookStore) CountInboundWebhookTriggersByUser(_ context.Context, userID int64) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var count int64
	for _, trigger := range f.triggers {
		if trigger.UserID == userID {
			count++
		}
	}
	return count, nil
}

func (f *fakeInboundWebhookStore) UpdateInboundWebhookTrigger(_ context.Context, trigger domain.InboundWebhookTrigger) (domain.InboundWebhookTrigger, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.triggers[trigger.ID]; !ok {
		return domain.InboundWebhookTrigger{}, domain.ErrNotFound
	}
	f.triggers[trigger.ID] = trigger
	return trigger, nil
}

func (f *fakeInboundWebhookStore) DeleteInboundWebhookTrigger(_ context.Context, userID int64, triggerID int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	trigger, ok := f.triggers[triggerID]
	if !ok || trigger.UserID != userID {
		return domain.ErrNotFound
	}
	delete(f.triggers, triggerID)
	return nil
}

func TestInboundWebhookCreateTriggerStoresOnlyHash(t *testing.T) {
	now := time.Date(2026, 6, 23, 15, 0, 0, 0, time.UTC)
	store := newFakeInboundWebhookStore()
	svc := NewInboundWebhookService(InboundWebhookServiceOptions{Store: store, Now: func() time.Time { return now }})

	trigger, token, err := svc.CreateTrigger(context.Background(), 1, CreateInboundWebhookTriggerInput{Name: "TradingView 提醒"})
	if err != nil {
		t.Fatalf("CreateTrigger() error = %v", err)
	}
	if len(token) != 64 {
		t.Fatalf("token length = %d, want 64 hex chars", len(token))
	}
	if strings.ContainsAny(token, "ghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ") {
		t.Fatalf("token is not lowercase hex: %q", token)
	}
	if trigger.TokenHash == token || trigger.TokenHash != HashInboundWebhookToken(token) {
		t.Fatalf("stored token hash = %q, want sha256(token)", trigger.TokenHash)
	}
	if len(trigger.TokenHash) != 64 {
		t.Fatalf("token hash length = %d, want 64", len(trigger.TokenHash))
	}
	if trigger.SourceKind != domain.InboundWebhookSourceGeneric || trigger.ActionMode != domain.MarketAlertActionDirectPush ||
		trigger.CooldownSeconds != 60 || !trigger.Enabled {
		t.Fatalf("trigger defaults = %#v", trigger)
	}
	stored := store.triggers[trigger.ID]
	if stored.TokenHash != trigger.TokenHash {
		t.Fatalf("stored trigger = %#v", stored)
	}

	other, otherToken, err := svc.CreateTrigger(context.Background(), 1, CreateInboundWebhookTriggerInput{Name: "另一个"})
	if err != nil {
		t.Fatalf("CreateTrigger() second error = %v", err)
	}
	if other.ID == trigger.ID || otherToken == token {
		t.Fatalf("second trigger must use a fresh token: %#v %q", other, otherToken)
	}
}

func TestInboundWebhookCreateTriggerValidationAndLimit(t *testing.T) {
	store := newFakeInboundWebhookStore()
	for i := 0; i < domain.MaxInboundWebhookTriggersPerUser; i++ {
		if _, _, err := NewInboundWebhookService(InboundWebhookServiceOptions{Store: store}).CreateTrigger(
			context.Background(), 1, CreateInboundWebhookTriggerInput{Name: "触发" + string(rune('A'+i))}); err != nil {
			t.Fatalf("seed trigger %d error = %v", i, err)
		}
	}
	svc := NewInboundWebhookService(InboundWebhookServiceOptions{Store: store})
	if _, _, err := svc.CreateTrigger(context.Background(), 1, CreateInboundWebhookTriggerInput{Name: "超限"}); err == nil {
		t.Fatal("CreateTrigger() at limit error = nil")
	}
	if _, _, err := svc.CreateTrigger(context.Background(), 2, CreateInboundWebhookTriggerInput{Name: "  "}); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("blank name error = %v, want ErrInvalidInput", err)
	}
	if _, _, err := svc.CreateTrigger(context.Background(), 2, CreateInboundWebhookTriggerInput{Name: "x", SourceKind: "unknown"}); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("invalid source kind error = %v, want ErrInvalidInput", err)
	}
	if _, _, err := svc.CreateTrigger(context.Background(), 2, CreateInboundWebhookTriggerInput{Name: "x", ActionMode: "unknown"}); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("invalid action mode error = %v, want ErrInvalidInput", err)
	}
	negative := -1
	if _, _, err := svc.CreateTrigger(context.Background(), 2, CreateInboundWebhookTriggerInput{Name: "x", CooldownSeconds: &negative}); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("negative cooldown error = %v, want ErrInvalidInput", err)
	}
}

func TestInboundWebhookHandleDirectPushTradingView(t *testing.T) {
	now := time.Date(2026, 6, 23, 15, 0, 0, 0, time.UTC)
	store := newFakeInboundWebhookStore()
	sender := &fakeProactivePushSender{}
	conversation := &fakeWatcherConversation{}
	svc := NewInboundWebhookService(InboundWebhookServiceOptions{
		Store: store, WeChatSender: sender, Conversation: conversation, Now: func() time.Time { return now },
	})
	trigger, token, err := svc.CreateTrigger(context.Background(), 7, CreateInboundWebhookTriggerInput{
		Name: "TV 突破", SourceKind: "tradingview", ActionMode: "direct_push", CooldownSeconds: intPtr(0),
	})
	if err != nil {
		t.Fatalf("CreateTrigger() error = %v", err)
	}
	payload := []byte(`{"symbol":"AAPL","price":123.45,"change_pct":2.5,"condition":"crossing"}`)
	result, err := svc.HandleInbound(context.Background(), token, payload, "application/json")
	if err != nil {
		t.Fatalf("HandleInbound() error = %v", err)
	}
	if !result.Triggered || result.ActionMode != domain.MarketAlertActionDirectPush {
		t.Fatalf("result = %#v", result)
	}
	if len(sender.messages) != 1 || !strings.Contains(sender.messages[0], "AAPL") || !strings.Contains(sender.messages[0], "123.45") {
		t.Fatalf("pushed messages = %#v", sender.messages)
	}
	if len(conversation.inputs) != 0 {
		t.Fatalf("direct_push must not wake agent: %#v", conversation.inputs)
	}
	stored := store.triggers[trigger.ID]
	if stored.TriggerCount != 1 || stored.LastTriggeredAt == nil || !stored.LastTriggeredAt.Equal(now) {
		t.Fatalf("trigger stats = %#v", stored)
	}
}

func TestInboundWebhookHandleWakeAgentGrafanaWithTemplate(t *testing.T) {
	now := time.Date(2026, 6, 23, 15, 0, 0, 0, time.UTC)
	store := newFakeInboundWebhookStore()
	sender := &fakeProactivePushSender{}
	conversation := &fakeWatcherConversation{}
	svc := NewInboundWebhookService(InboundWebhookServiceOptions{
		Store: store, WeChatSender: sender, Conversation: conversation, Now: func() time.Time { return now },
	})
	_, token, err := svc.CreateTrigger(context.Background(), 9, CreateInboundWebhookTriggerInput{
		Name: "Grafana 告警", SourceKind: "grafana", ActionMode: "wake_agent",
		PromptTemplate: "请分析告警：{{name}} | {{payload}}", CooldownSeconds: intPtr(0),
	})
	if err != nil {
		t.Fatalf("CreateTrigger() error = %v", err)
	}
	payload := []byte(`{"status":"firing","title":"CPU 高","message":"cpu > 90"}`)
	result, err := svc.HandleInbound(context.Background(), token, payload, "application/json")
	if err != nil {
		t.Fatalf("HandleInbound() error = %v", err)
	}
	if !result.Triggered || result.ActionMode != domain.MarketAlertActionWakeAgent {
		t.Fatalf("result = %#v", result)
	}
	if len(sender.messages) != 0 {
		t.Fatalf("wake_agent must not direct push: %#v", sender.messages)
	}
	if len(conversation.inputs) != 1 {
		t.Fatalf("conversation inputs = %#v", conversation.inputs)
	}
	input := conversation.inputs[0]
	if input.TriggerKind != domain.InboundWebhookTriggerKind || input.TargetChannel != "wechat" || input.RuleName != "Grafana 告警" {
		t.Fatalf("conversation input = %#v", input)
	}
	if !strings.HasPrefix(input.Prompt, "请分析告警：Grafana 告警 | ") || !strings.Contains(input.Prompt, "firing") {
		t.Fatalf("prompt = %q", input.Prompt)
	}
}

func TestInboundWebhookHandlePlainTextAndCooldown(t *testing.T) {
	now := time.Date(2026, 6, 23, 15, 0, 0, 0, time.UTC)
	store := newFakeInboundWebhookStore()
	sender := &fakeProactivePushSender{}
	svc := NewInboundWebhookService(InboundWebhookServiceOptions{
		Store: store, WeChatSender: sender, Now: func() time.Time { return now },
	})
	trigger, token, err := svc.CreateTrigger(context.Background(), 3, CreateInboundWebhookTriggerInput{Name: "通用", CooldownSeconds: intPtr(60)})
	if err != nil {
		t.Fatalf("CreateTrigger() error = %v", err)
	}
	result, err := svc.HandleInbound(context.Background(), " "+token+" ", []byte("  hello plain text  "), "text/plain")
	if err != nil {
		t.Fatalf("HandleInbound() error = %v", err)
	}
	if !result.Triggered || !strings.Contains(result.Message, "hello plain text") {
		t.Fatalf("result = %#v", result)
	}
	if len(sender.messages) != 1 {
		t.Fatalf("pushed messages = %#v", sender.messages)
	}

	result, err = svc.HandleInbound(context.Background(), token, []byte("again"), "text/plain")
	if err != nil {
		t.Fatalf("HandleInbound() second error = %v", err)
	}
	if result.Triggered || !result.Skipped || result.SkipReason != "cooldown" {
		t.Fatalf("second result = %#v", result)
	}
	if len(sender.messages) != 1 || store.triggers[trigger.ID].TriggerCount != 1 {
		t.Fatalf("cooldown must suppress dispatch: messages=%d trigger=%#v", len(sender.messages), store.triggers[trigger.ID])
	}
}

func TestInboundWebhookHandleRejectsUnknownDisabledAndOversized(t *testing.T) {
	store := newFakeInboundWebhookStore()
	sender := &fakeProactivePushSender{}
	svc := NewInboundWebhookService(InboundWebhookServiceOptions{Store: store, WeChatSender: sender})
	if _, err := svc.HandleInbound(context.Background(), "unknown-token", []byte("x"), "text/plain"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("unknown token error = %v, want ErrNotFound", err)
	}
	disabled := false
	_, token, err := svc.CreateTrigger(context.Background(), 1, CreateInboundWebhookTriggerInput{Name: "禁用", Enabled: &disabled})
	if err != nil {
		t.Fatalf("CreateTrigger() error = %v", err)
	}
	result, err := svc.HandleInbound(context.Background(), token, []byte("x"), "text/plain")
	if err != nil {
		t.Fatalf("HandleInbound() disabled error = %v", err)
	}
	if result.Triggered || !result.Skipped || result.SkipReason != "disabled" {
		t.Fatalf("disabled result = %#v", result)
	}
	if len(sender.messages) != 0 {
		t.Fatalf("disabled trigger must not send: %#v", sender.messages)
	}
	oversized := make([]byte, inboundWebhookMaxBodyBytes+1)
	if _, err := svc.HandleInbound(context.Background(), token, oversized, "text/plain"); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("oversized payload error = %v, want ErrInvalidInput", err)
	}
}

func TestInboundWebhookListUpdateAndDeleteTrigger(t *testing.T) {
	store := newFakeInboundWebhookStore()
	svc := NewInboundWebhookService(InboundWebhookServiceOptions{Store: store, Now: func() time.Time { return time.Date(2026, 6, 23, 15, 0, 0, 0, time.UTC) }})
	trigger, _, err := svc.CreateTrigger(context.Background(), 1, CreateInboundWebhookTriggerInput{Name: "列表"})
	if err != nil {
		t.Fatalf("CreateTrigger() error = %v", err)
	}
	list, err := svc.ListTriggers(context.Background(), 1, 10)
	if err != nil || len(list) != 1 {
		t.Fatalf("ListTriggers() = %#v, %v", list, err)
	}
	updated, err := svc.UpdateTriggerEnabled(context.Background(), 1, trigger.ID, false)
	if err != nil || updated.Enabled {
		t.Fatalf("UpdateTriggerEnabled() = %#v, %v", updated, err)
	}
	if err := svc.DeleteTrigger(context.Background(), 1, trigger.ID); err != nil {
		t.Fatalf("DeleteTrigger() error = %v", err)
	}
	if err := svc.DeleteTrigger(context.Background(), 1, trigger.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("DeleteTrigger() second error = %v, want ErrNotFound", err)
	}
}

func intPtr(value int) *int {
	return &value
}
