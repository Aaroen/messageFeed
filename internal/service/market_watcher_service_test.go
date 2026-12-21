package service

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"messagefeed/internal/domain"
	"messagefeed/internal/market"
	"messagefeed/internal/notifier"
)

type fakeMarketAlertRuleStore struct {
	mu         sync.Mutex
	rules      map[int64]domain.MarketAlertRule
	nextID     int64
	enabledCnt int64
}

func newFakeMarketAlertRuleStore() *fakeMarketAlertRuleStore {
	return &fakeMarketAlertRuleStore{rules: map[int64]domain.MarketAlertRule{}, nextID: 1}
}

func (f *fakeMarketAlertRuleStore) ListEnabledMarketAlertRules(_ context.Context, limit int) ([]domain.MarketAlertRule, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]domain.MarketAlertRule, 0, len(f.rules))
	for id := int64(1); id < f.nextID; id++ {
		rule, ok := f.rules[id]
		if ok && rule.Enabled {
			out = append(out, rule)
		}
	}
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (f *fakeMarketAlertRuleStore) CreateMarketAlertRule(_ context.Context, rule domain.MarketAlertRule) (domain.MarketAlertRule, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	rule.ID = f.nextID
	f.nextID++
	f.rules[rule.ID] = rule
	return rule, nil
}

func (f *fakeMarketAlertRuleStore) GetMarketAlertRule(_ context.Context, userID int64, ruleID int64) (domain.MarketAlertRule, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	rule, ok := f.rules[ruleID]
	if !ok || rule.UserID != userID {
		return domain.MarketAlertRule{}, domain.ErrNotFound
	}
	return rule, nil
}

func (f *fakeMarketAlertRuleStore) ListMarketAlertRulesByUser(_ context.Context, userID int64, _ int) ([]domain.MarketAlertRule, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]domain.MarketAlertRule, 0, len(f.rules))
	for id := int64(1); id < f.nextID; id++ {
		rule, ok := f.rules[id]
		if ok && rule.UserID == userID {
			out = append(out, rule)
		}
	}
	return out, nil
}

func (f *fakeMarketAlertRuleStore) UpdateMarketAlertRule(_ context.Context, rule domain.MarketAlertRule) (domain.MarketAlertRule, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.rules[rule.ID]; !ok {
		return domain.MarketAlertRule{}, domain.ErrNotFound
	}
	f.rules[rule.ID] = rule
	return rule, nil
}

func (f *fakeMarketAlertRuleStore) DeleteMarketAlertRule(_ context.Context, userID int64, ruleID int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	rule, ok := f.rules[ruleID]
	if !ok || rule.UserID != userID {
		return domain.ErrNotFound
	}
	delete(f.rules, ruleID)
	return nil
}

func (f *fakeMarketAlertRuleStore) CountEnabledMarketAlertRulesByUser(_ context.Context, userID int64) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.enabledCnt > 0 {
		return f.enabledCnt, nil
	}
	var count int64
	for _, rule := range f.rules {
		if rule.UserID == userID && rule.Enabled {
			count++
		}
	}
	return count, nil
}

type fakeMarketQuoteProvider struct {
	mu     sync.Mutex
	quotes map[string]market.Quote
	calls  [][]string
}

func (f *fakeMarketQuoteProvider) GetQuotes(_ context.Context, queries []string) ([]market.Quote, []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	call := append([]string(nil), queries...)
	f.calls = append(f.calls, call)
	var out []market.Quote
	for _, q := range queries {
		if quote, ok := f.quotes[strings.ToUpper(strings.TrimSpace(q))]; ok {
			out = append(out, quote)
		}
	}
	return out, nil
}

type fakeProactivePushSender struct {
	mu       sync.Mutex
	userIDs  []int64
	idemKeys []string
	messages []string
	err      error
}

func (f *fakeProactivePushSender) SendProactive(_ context.Context, userID int64, _ string, idempotencyKey string, text string) (notifier.ChannelSendResult, int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return notifier.ChannelSendResult{}, 0, f.err
	}
	f.userIDs = append(f.userIDs, userID)
	f.idemKeys = append(f.idemKeys, idempotencyKey)
	f.messages = append(f.messages, text)
	return notifier.ChannelSendResult{MessageID: "msg-1"}, 1, nil
}

type fakeWatcherConversation struct {
	mu     sync.Mutex
	inputs []ProactivePrimaryTurnInput
	err    error
}

func (f *fakeWatcherConversation) RunProactivePrimaryTurn(_ context.Context, input ProactivePrimaryTurnInput) (ProactivePrimaryTurnResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return ProactivePrimaryTurnResult{}, f.err
	}
	f.inputs = append(f.inputs, input)
	return ProactivePrimaryTurnResult{SessionID: 1, TurnID: 2, Reply: "ok"}, nil
}

func TestEvaluateMarketAlertRuleEdgeCrossingAndHysteresis(t *testing.T) {
	now := time.Date(2026, 6, 23, 15, 0, 0, 0, time.UTC)
	rule := domain.MarketAlertRule{
		ConditionType:   domain.MarketAlertConditionPriceGTE,
		Threshold:       100,
		Hysteresis:      1,
		CooldownMinutes: 0,
	}

	eval := EvaluateMarketAlertRule(rule, market.Quote{Price: 99}, now)
	if eval.Triggered || eval.State.Active {
		t.Fatalf("price below threshold must not trigger: %#v", eval)
	}

	eval = EvaluateMarketAlertRule(rule, market.Quote{Price: 100}, now)
	if !eval.Triggered || eval.Level != 1 || !eval.State.Active {
		t.Fatalf("crossing threshold must trigger: %#v", eval)
	}
	rule.LastState = eval.State

	eval = EvaluateMarketAlertRule(rule, market.Quote{Price: 101}, now)
	if eval.Triggered || eval.Reason != "already_active" {
		t.Fatalf("staying above threshold must not retrigger: %#v", eval)
	}
	if !eval.State.Active {
		t.Fatalf("state must stay active above threshold: %#v", eval.State)
	}

	eval = EvaluateMarketAlertRule(rule, market.Quote{Price: 99.5}, now)
	if eval.Triggered || !eval.State.Active {
		t.Fatalf("price inside hysteresis band must keep active state: %#v", eval)
	}

	eval = EvaluateMarketAlertRule(rule, market.Quote{Price: 98.9}, now)
	if eval.Triggered || eval.State.Active || eval.State.Level != 0 {
		t.Fatalf("retreat beyond hysteresis must rearm rule: %#v", eval)
	}
	rule.LastState = eval.State

	eval = EvaluateMarketAlertRule(rule, market.Quote{Price: 100.5}, now)
	if !eval.Triggered || eval.Level != 1 {
		t.Fatalf("second crossing must trigger again: %#v", eval)
	}
}

func TestEvaluateMarketAlertRuleStepLevelsResetByTradingDay(t *testing.T) {
	dayOne := time.Date(2026, 6, 23, 15, 0, 0, 0, time.UTC)
	dayTwo := dayOne.Add(24 * time.Hour)
	rule := domain.MarketAlertRule{
		ConditionType:   domain.MarketAlertConditionChangePctAbsGTE,
		Threshold:       3,
		StepPct:         1,
		Hysteresis:      0.2,
		CooldownMinutes: 0,
	}

	eval := EvaluateMarketAlertRule(rule, market.Quote{ChangePct: -3.2, Price: 100, PrevClose: 97}, dayOne)
	if !eval.Triggered || eval.Level != 1 {
		t.Fatalf("first step level must trigger: %#v", eval)
	}
	rule.LastState = eval.State

	eval = EvaluateMarketAlertRule(rule, market.Quote{ChangePct: 3.5, Price: 100, PrevClose: 97}, dayOne)
	if eval.Triggered || eval.Reason != "already_active" {
		t.Fatalf("same step level must not retrigger: %#v", eval)
	}

	eval = EvaluateMarketAlertRule(rule, market.Quote{ChangePct: 4.1, Price: 100, PrevClose: 97}, dayOne)
	if !eval.Triggered || eval.Level != 2 {
		t.Fatalf("higher step level must trigger: %#v", eval)
	}
	rule.LastState = eval.State

	eval = EvaluateMarketAlertRule(rule, market.Quote{ChangePct: 3.1, Price: 100, PrevClose: 97}, dayTwo)
	if !eval.Triggered || eval.Level != 1 || eval.TradingDay != "2026-06-24" {
		t.Fatalf("new trading day must reset step level: %#v", eval)
	}
}

func TestEvaluateMarketAlertRuleCooldownSuppressesThenAllows(t *testing.T) {
	now := time.Date(2026, 6, 23, 15, 0, 0, 0, time.UTC)
	lastTriggered := now
	rule := domain.MarketAlertRule{
		ConditionType:   domain.MarketAlertConditionPriceGTE,
		Threshold:       100,
		Hysteresis:      0,
		CooldownMinutes: 30,
		LastTriggeredAt: &lastTriggered,
	}

	eval := EvaluateMarketAlertRule(rule, market.Quote{Price: 105}, now.Add(5*time.Minute))
	if eval.Triggered || !eval.Suppressed || eval.Reason != "cooldown" {
		t.Fatalf("trigger within cooldown must be suppressed: %#v", eval)
	}
	if eval.State.Active || eval.State.Level != 0 {
		t.Fatalf("suppressed trigger must not consume active state: %#v", eval.State)
	}

	eval = EvaluateMarketAlertRule(rule, market.Quote{Price: 105}, now.Add(31*time.Minute))
	if !eval.Triggered || eval.Reason != "triggered" {
		t.Fatalf("trigger after cooldown must fire: %#v", eval)
	}
}

func TestEvaluateMarketAlertRuleLTEConditions(t *testing.T) {
	now := time.Date(2026, 6, 23, 15, 0, 0, 0, time.UTC)
	rule := domain.MarketAlertRule{ConditionType: domain.MarketAlertConditionChangePctLTE, Threshold: -5, Hysteresis: 0.5}
	eval := EvaluateMarketAlertRule(rule, market.Quote{ChangePct: -5.2, Price: 100, PrevClose: 105}, now)
	if !eval.Triggered {
		t.Fatalf("change_pct_lte must trigger at -5.2: %#v", eval)
	}
	rule.LastState = eval.State
	eval = EvaluateMarketAlertRule(rule, market.Quote{ChangePct: -4.7, Price: 100, PrevClose: 105}, now)
	if eval.Triggered || !eval.State.Active {
		t.Fatalf("value inside lte hysteresis band must stay active: %#v", eval)
	}
	eval = EvaluateMarketAlertRule(rule, market.Quote{ChangePct: -4.4, Price: 100, PrevClose: 105}, now)
	if eval.Triggered || eval.State.Active {
		t.Fatalf("value above lte hysteresis band must rearm: %#v", eval)
	}

	priceRule := domain.MarketAlertRule{ConditionType: domain.MarketAlertConditionPriceLTE, Threshold: 90, Hysteresis: 1}
	eval = EvaluateMarketAlertRule(priceRule, market.Quote{Price: 89.5}, now)
	if !eval.Triggered {
		t.Fatalf("price_lte must trigger: %#v", eval)
	}
}

func TestMarketWatcherPollOnceDedupSymbolsAndDispatch(t *testing.T) {
	now := time.Date(2026, 6, 23, 15, 0, 0, 0, time.UTC)
	store := newFakeMarketAlertRuleStore()
	pushRule := domain.MarketAlertRule{UserID: 1, Name: "涨幅提醒", Symbol: "AAPL", ConditionType: domain.MarketAlertConditionChangePctAbsGTE, Threshold: 3, Hysteresis: 0.1, CooldownMinutes: 30, ActionMode: domain.MarketAlertActionDirectPush, Enabled: true}
	agentRule := domain.MarketAlertRule{UserID: 1, Name: "价格提醒", Symbol: "aapl", ConditionType: domain.MarketAlertConditionPriceGTE, Threshold: 100, Hysteresis: 0.1, CooldownMinutes: 30, ActionMode: domain.MarketAlertActionWakeAgent, Enabled: true}
	missingRule := domain.MarketAlertRule{UserID: 2, Name: "缺失报价", Symbol: "MSFT", ConditionType: domain.MarketAlertConditionPriceGTE, Threshold: 10, Hysteresis: 0.1, CooldownMinutes: 30, ActionMode: domain.MarketAlertActionDirectPush, Enabled: true}
	for _, rule := range []domain.MarketAlertRule{pushRule, agentRule, missingRule} {
		if _, err := store.CreateMarketAlertRule(context.Background(), rule); err != nil {
			t.Fatalf("create rule error = %v", err)
		}
	}
	quotes := &fakeMarketQuoteProvider{quotes: map[string]market.Quote{
		"AAPL": {Symbol: "AAPL", Price: 120, PrevClose: 115, ChangePct: 5.5},
	}}
	sender := &fakeProactivePushSender{}
	conversation := &fakeWatcherConversation{}
	svc := NewMarketWatcherService(MarketWatcherServiceOptions{
		Store: store, Quotes: quotes, WeChatSender: sender, Conversation: conversation, Now: func() time.Time { return now },
	})

	result, err := svc.PollOnce(context.Background())
	if err != nil {
		t.Fatalf("PollOnce() error = %v", err)
	}
	if len(quotes.calls) != 1 || len(quotes.calls[0]) != 2 || quotes.calls[0][0] != "AAPL" || quotes.calls[0][1] != "MSFT" {
		t.Fatalf("quotes calls = %#v, want deduped AAPL and MSFT query", quotes.calls)
	}
	if result.CheckedCount != 3 || result.QuoteCount != 1 || result.TriggeredCount != 2 || result.PushedCount != 1 || result.WokenCount != 1 {
		t.Fatalf("result = %#v", result)
	}
	if len(sender.messages) != 1 || !strings.Contains(sender.messages[0], "AAPL") || !strings.Contains(sender.messages[0], "涨幅提醒") || !strings.Contains(sender.messages[0], "前收 115.0000") {
		t.Fatalf("direct push messages = %#v", sender.messages)
	}
	if len(conversation.inputs) != 1 {
		t.Fatalf("conversation inputs = %#v", conversation.inputs)
	}
	input := conversation.inputs[0]
	if input.TriggerKind != domain.MarketAlertTriggerKind || input.TargetChannel != "wechat" || input.RuleName != "价格提醒" {
		t.Fatalf("conversation input = %#v", input)
	}
	if !strings.Contains(input.Prompt, "AAPL") || !strings.Contains(input.Prompt, "前收 115.0000") {
		t.Fatalf("conversation prompt = %q", input.Prompt)
	}
	for id := int64(1); id <= 2; id++ {
		rule := store.rules[id]
		if rule.TriggerCount != 1 || rule.LastTriggeredAt == nil || !rule.LastTriggeredAt.Equal(now) {
			t.Fatalf("rule %d not updated with trigger info: %#v", id, rule)
		}
	}
	if store.rules[3].TriggerCount != 0 {
		t.Fatalf("rule without quote must not be updated: %#v", store.rules[3])
	}
}

func TestMarketWatcherPollOnceBatchesQuoteRequests(t *testing.T) {
	store := newFakeMarketAlertRuleStore()
	for i := 0; i < 12; i++ {
		symbol := string(rune('A'+i)) + "SYM"
		if _, err := store.CreateMarketAlertRule(context.Background(), domain.MarketAlertRule{
			UserID: 1, Symbol: symbol, ConditionType: domain.MarketAlertConditionPriceGTE, Threshold: 1000, Hysteresis: 0.1, CooldownMinutes: 30, ActionMode: domain.MarketAlertActionDirectPush, Enabled: true,
		}); err != nil {
			t.Fatalf("create rule error = %v", err)
		}
	}
	quotes := &fakeMarketQuoteProvider{quotes: map[string]market.Quote{}}
	svc := NewMarketWatcherService(MarketWatcherServiceOptions{Store: store, Quotes: quotes, Now: time.Now})
	if _, err := svc.PollOnce(context.Background()); err != nil {
		t.Fatalf("PollOnce() error = %v", err)
	}
	if len(quotes.calls) != 2 || len(quotes.calls[0]) != 10 || len(quotes.calls[1]) != 2 {
		t.Fatalf("quote batch calls = %#v, want 10 + 2", quotes.calls)
	}
}

func TestMarketWatcherPollOnceSendFailureDoesNotAdvanceState(t *testing.T) {
	now := time.Date(2026, 6, 23, 15, 0, 0, 0, time.UTC)
	store := newFakeMarketAlertRuleStore()
	rule, _ := store.CreateMarketAlertRule(context.Background(), domain.MarketAlertRule{
		UserID: 1, Name: "推送失败", Symbol: "AAPL", ConditionType: domain.MarketAlertConditionPriceGTE, Threshold: 100, Hysteresis: 0.1, CooldownMinutes: 30, ActionMode: domain.MarketAlertActionDirectPush, Enabled: true,
	})
	quotes := &fakeMarketQuoteProvider{quotes: map[string]market.Quote{"AAPL": {Symbol: "AAPL", Price: 120}}}
	sender := &fakeProactivePushSender{err: errors.New("send failed")}
	svc := NewMarketWatcherService(MarketWatcherServiceOptions{Store: store, Quotes: quotes, WeChatSender: sender, Now: func() time.Time { return now }})

	result, err := svc.PollOnce(context.Background())
	if err != nil {
		t.Fatalf("PollOnce() error = %v", err)
	}
	if result.FailedCount != 1 || result.TriggeredCount != 0 {
		t.Fatalf("result = %#v", result)
	}
	stored := store.rules[rule.ID]
	if stored.TriggerCount != 0 || stored.LastTriggeredAt != nil || stored.LastState.Active {
		t.Fatalf("failed dispatch must not advance rule state: %#v", stored)
	}
}

func TestMarketWatcherServiceCreateRuleValidationAndLimit(t *testing.T) {
	now := time.Date(2026, 6, 23, 15, 0, 0, 0, time.UTC)
	store := newFakeMarketAlertRuleStore()
	svc := NewMarketWatcherService(MarketWatcherServiceOptions{Store: store, Now: func() time.Time { return now }})

	if _, err := svc.CreateRule(context.Background(), 1, CreateMarketAlertRuleInput{Symbol: "AAPL"}); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("missing condition error = %v, want ErrInvalidInput", err)
	}
	if _, err := svc.CreateRule(context.Background(), 1, CreateMarketAlertRuleInput{Symbol: "", ConditionType: "price_gte"}); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("missing symbol error = %v, want ErrInvalidInput", err)
	}
	if _, err := svc.CreateRule(context.Background(), 1, CreateMarketAlertRuleInput{Symbol: "AAPL", ConditionType: "price_gte", ActionMode: "bad"}); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("invalid action mode error = %v, want ErrInvalidInput", err)
	}

	created, err := svc.CreateRule(context.Background(), 1, CreateMarketAlertRuleInput{Symbol: " aapl ", ConditionType: "price_gte", Threshold: 100})
	if err != nil {
		t.Fatalf("CreateRule() error = %v", err)
	}
	if created.Symbol != "AAPL" || created.Hysteresis != 0.1 || created.CooldownMinutes != 30 || created.ActionMode != domain.MarketAlertActionDirectPush || !created.Enabled {
		t.Fatalf("created defaults = %#v", created)
	}

	store.enabledCnt = domain.MaxMarketAlertRulesPerUser
	if _, err := svc.CreateRule(context.Background(), 1, CreateMarketAlertRuleInput{Symbol: "MSFT", ConditionType: "price_gte", Threshold: 10}); err == nil {
		t.Fatal("CreateRule() at limit error = nil")
	}
	disabled := false
	if _, err := svc.CreateRule(context.Background(), 1, CreateMarketAlertRuleInput{Symbol: "MSFT", ConditionType: "price_gte", Threshold: 10, Enabled: &disabled}); err != nil {
		t.Fatalf("disabled rule at limit error = %v", err)
	}
}

func TestMarketWatcherServiceUpdateEnabledEnforcesLimit(t *testing.T) {
	store := newFakeMarketAlertRuleStore()
	rule, _ := store.CreateMarketAlertRule(context.Background(), domain.MarketAlertRule{
		UserID: 1, Symbol: "AAPL", ConditionType: domain.MarketAlertConditionPriceGTE, Threshold: 100, Enabled: false, ActionMode: domain.MarketAlertActionDirectPush,
	})
	store.enabledCnt = domain.MaxMarketAlertRulesPerUser
	svc := NewMarketWatcherService(MarketWatcherServiceOptions{Store: store})
	if _, err := svc.UpdateRuleEnabled(context.Background(), 1, rule.ID, true); err == nil {
		t.Fatal("UpdateRuleEnabled() at limit error = nil")
	}
	store.enabledCnt = domain.MaxMarketAlertRulesPerUser - 1
	updated, err := svc.UpdateRuleEnabled(context.Background(), 1, rule.ID, true)
	if err != nil || !updated.Enabled {
		t.Fatalf("UpdateRuleEnabled() = %#v, %v", updated, err)
	}
	if err := svc.DeleteRule(context.Background(), 1, rule.ID); err != nil {
		t.Fatalf("DeleteRule() error = %v", err)
	}
	if err := svc.DeleteRule(context.Background(), 1, rule.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("DeleteRule() second error = %v, want ErrNotFound", err)
	}
}

func TestEvaluateMarketAlertRuleSkipsIncompleteQuote(t *testing.T) {
	now := time.Date(2026, 6, 23, 15, 0, 0, 0, time.UTC)
	priorState := domain.MarketAlertRuleState{Active: true, Level: 2, TradingDay: "2026-06-23", LastPrice: 101}
	conditions := []domain.MarketAlertConditionType{
		domain.MarketAlertConditionChangePctAbsGTE,
		domain.MarketAlertConditionChangePctGTE,
		domain.MarketAlertConditionChangePctLTE,
	}
	for _, condition := range conditions {
		rule := domain.MarketAlertRule{ConditionType: condition, Threshold: 1, Hysteresis: 0.1, LastState: priorState}
		for _, quote := range []market.Quote{
			{Price: 0, PrevClose: 100, ChangePct: 5},
			{Price: 110, PrevClose: 0, ChangePct: 5},
		} {
			eval := EvaluateMarketAlertRule(rule, quote, now)
			if eval.Triggered || eval.Reason != "incomplete_quote" {
				t.Fatalf("condition=%s quote=%#v eval=%#v, want skipped incomplete_quote", condition, quote, eval)
			}
			if !marketAlertStateEqual(eval.State, priorState) {
				t.Fatalf("incomplete quote must not mutate state: got %#v want %#v", eval.State, priorState)
			}
		}
	}
}

func TestMarketWatcherPollOnceSkipsIncompleteQuote(t *testing.T) {
	now := time.Date(2026, 6, 23, 15, 0, 0, 0, time.UTC)
	store := newFakeMarketAlertRuleStore()
	rule, _ := store.CreateMarketAlertRule(context.Background(), domain.MarketAlertRule{
		UserID: 1, Name: "残缺行情", Symbol: "AAPL", ConditionType: domain.MarketAlertConditionChangePctAbsGTE, Threshold: 3, Hysteresis: 0.1, CooldownMinutes: 30, ActionMode: domain.MarketAlertActionDirectPush, Enabled: true,
	})
	quotes := &fakeMarketQuoteProvider{quotes: map[string]market.Quote{
		"AAPL": {Symbol: "AAPL", Price: 120, PrevClose: 0, ChangePct: 5.5},
	}}
	sender := &fakeProactivePushSender{}
	svc := NewMarketWatcherService(MarketWatcherServiceOptions{Store: store, Quotes: quotes, WeChatSender: sender, Now: func() time.Time { return now }})
	result, err := svc.PollOnce(context.Background())
	if err != nil {
		t.Fatalf("PollOnce() error = %v", err)
	}
	if result.TriggeredCount != 0 || result.PushedCount != 0 || len(sender.messages) != 0 {
		t.Fatalf("incomplete quote must not trigger: result=%#v messages=%#v", result, sender.messages)
	}
	stored := store.rules[rule.ID]
	if stored.TriggerCount != 0 || stored.LastTriggeredAt != nil || stored.LastState.Active {
		t.Fatalf("incomplete quote must not update state: %#v", stored)
	}
}

func TestMarketWatcherUpdateRuleReenableResetsState(t *testing.T) {
	store := newFakeMarketAlertRuleStore()
	rule, _ := store.CreateMarketAlertRule(context.Background(), domain.MarketAlertRule{
		UserID: 1, Name: "重新启用", Symbol: "AAPL", ConditionType: domain.MarketAlertConditionChangePctAbsGTE, Threshold: 3,
		Hysteresis: 0.1, CooldownMinutes: 30, ActionMode: domain.MarketAlertActionDirectPush, Enabled: false,
		LastState: domain.MarketAlertRuleState{Active: true, Level: 3, TradingDay: "2026-06-20", LastPrice: 120, LastChangePct: 4.2},
	})
	svc := NewMarketWatcherService(MarketWatcherServiceOptions{Store: store})
	enabled := true
	updated, err := svc.UpdateRule(context.Background(), 1, rule.ID, UpdateMarketAlertRuleInput{Enabled: &enabled})
	if err != nil {
		t.Fatalf("UpdateRule() error = %v", err)
	}
	if !updated.Enabled {
		t.Fatalf("rule should be enabled: %#v", updated)
	}
	if updated.LastState.Active || updated.LastState.Level != 0 || updated.LastState.TradingDay != "" || updated.LastState.LastPrice != 0 || updated.LastState.LastChangePct != 0 || updated.LastState.LastEvaluatedAt != nil {
		t.Fatalf("re-enabling must reset LastState: %#v", updated.LastState)
	}

	toggled, _ := store.CreateMarketAlertRule(context.Background(), domain.MarketAlertRule{
		UserID: 1, Name: "开关启用", Symbol: "MSFT", ConditionType: domain.MarketAlertConditionChangePctAbsGTE, Threshold: 3,
		Hysteresis: 0.1, CooldownMinutes: 30, ActionMode: domain.MarketAlertActionDirectPush, Enabled: false,
		LastState: domain.MarketAlertRuleState{Active: true, Level: 1, TradingDay: "2026-06-20"},
	})
	updatedToggle, err := svc.UpdateRuleEnabled(context.Background(), 1, toggled.ID, true)
	if err != nil {
		t.Fatalf("UpdateRuleEnabled() error = %v", err)
	}
	if updatedToggle.LastState.Active || updatedToggle.LastState.Level != 0 || updatedToggle.LastState.TradingDay != "" {
		t.Fatalf("UpdateRuleEnabled must reset LastState: %#v", updatedToggle.LastState)
	}
}
