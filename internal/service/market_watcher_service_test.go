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
	mu          sync.Mutex
	rules       map[int64]domain.MarketAlertRule
	nextID      int64
	enabledCnt  int64
	updateCalls int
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
	f.updateCalls++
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
	mu      sync.Mutex
	inputs  []ProactivePrimaryTurnInput
	err     error
	result  *ProactivePrimaryTurnResult
	started chan struct{}
	release chan struct{}
}

func (f *fakeWatcherConversation) RunProactivePrimaryTurn(_ context.Context, input ProactivePrimaryTurnInput) (ProactivePrimaryTurnResult, error) {
	if f.started != nil {
		select {
		case f.started <- struct{}{}:
		default:
		}
	}
	if f.release != nil {
		<-f.release
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return ProactivePrimaryTurnResult{}, f.err
	}
	f.inputs = append(f.inputs, input)
	if f.result != nil {
		return *f.result, nil
	}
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
	conversation := &fakeWatcherConversation{result: &ProactivePrimaryTurnResult{SessionID: 1, TurnID: 2, Reply: "ok", Notified: true}}
	svc := NewMarketWatcherService(MarketWatcherServiceOptions{
		Store: store, Quotes: quotes, WeChatSender: sender, Conversation: conversation, Now: func() time.Time { return now },
	})

	result, err := svc.PollOnce(context.Background())
	if err != nil {
		t.Fatalf("PollOnce() error = %v", err)
	}
	svc.Wait()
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
	if input.TriggerKind != domain.MarketAlertTriggerKind || input.TargetChannel != domain.AgentProviderWeChatILink || input.RuleName != "价格提醒" {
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
		domain.MarketAlertConditionPriceGTE,
		domain.MarketAlertConditionPriceLTE,
	}
	for _, condition := range conditions {
		rule := domain.MarketAlertRule{ConditionType: condition, Threshold: 1, Hysteresis: 0.1, LastState: priorState}
		quotes := []market.Quote{{Price: 0, PrevClose: 100, ChangePct: 5}}
		if condition == domain.MarketAlertConditionChangePctAbsGTE || condition == domain.MarketAlertConditionChangePctGTE || condition == domain.MarketAlertConditionChangePctLTE {
			quotes = append(quotes, market.Quote{Price: 110, PrevClose: 0, ChangePct: 5})
		}
		for _, quote := range quotes {
			eval := EvaluateMarketAlertRule(rule, quote, now)
			if eval.Triggered || eval.Reason != "incomplete_quote" {
				t.Fatalf("condition=%s quote=%#v eval=%#v, want skipped incomplete_quote", condition, quote, eval)
			}
			if !marketAlertStateEqual(eval.State, priorState) {
				t.Fatalf("incomplete quote must not mutate state: got %#v want %#v", eval.State, priorState)
			}
		}
	}
	priceRule := domain.MarketAlertRule{ConditionType: domain.MarketAlertConditionPriceLTE, Threshold: 10, Hysteresis: 1}
	if eval := EvaluateMarketAlertRule(priceRule, market.Quote{Price: 0}, now); eval.Triggered || eval.Reason != "incomplete_quote" {
		t.Fatalf("zero price price_lte must not trigger: %#v", eval)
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

func TestEvaluateMarketAlertRulePriceStepPctAndRelativeHysteresis(t *testing.T) {
	now := time.Date(2026, 6, 23, 15, 0, 0, 0, time.UTC)
	stepRule := domain.MarketAlertRule{
		ConditionType: domain.MarketAlertConditionPriceGTE, Threshold: 100, StepPct: 5, Hysteresis: 0, CooldownMinutes: 0,
	}
	eval := EvaluateMarketAlertRule(stepRule, market.Quote{Price: 110}, now)
	if !eval.Triggered || eval.Level != 3 {
		t.Fatalf("price step_pct 5%% threshold 100 at 110 must trigger level 3: %#v", eval)
	}

	relative := domain.MarketAlertRule{ConditionType: domain.MarketAlertConditionPriceGTE, Threshold: 10000, CooldownMinutes: 0}
	eval = EvaluateMarketAlertRule(relative, market.Quote{Price: 10000}, now)
	if !eval.Triggered || !eval.State.Active {
		t.Fatalf("price threshold crossing must trigger: %#v", eval)
	}
	relative.LastState = eval.State
	eval = EvaluateMarketAlertRule(relative, market.Quote{Price: 9991}, now)
	if eval.Triggered || !eval.State.Active {
		t.Fatalf("default 0.1%% price hysteresis must keep active within 9 points: %#v", eval)
	}
	relative.LastState = eval.State
	eval = EvaluateMarketAlertRule(relative, market.Quote{Price: 9989}, now)
	if eval.Triggered || eval.State.Active {
		t.Fatalf("default 0.1%% price hysteresis must rearm beyond 10 points: %#v", eval)
	}

	explicit := domain.MarketAlertRule{ConditionType: domain.MarketAlertConditionPriceGTE, Threshold: 10000, Hysteresis: 2, CooldownMinutes: 0}
	eval = EvaluateMarketAlertRule(explicit, market.Quote{Price: 10000}, now)
	explicit.LastState = eval.State
	eval = EvaluateMarketAlertRule(explicit, market.Quote{Price: 9997}, now)
	if eval.State.Active {
		t.Fatalf("explicit hysteresis 2 must rearm at 3 points below threshold: %#v", eval)
	}
}

func TestEvaluateMarketAlertRulePriceStatePersistsAcrossTradingDay(t *testing.T) {
	dayOne := time.Date(2026, 6, 23, 15, 0, 0, 0, time.UTC)
	dayTwo := dayOne.Add(24 * time.Hour)
	rule := domain.MarketAlertRule{
		ConditionType: domain.MarketAlertConditionPriceGTE, Threshold: 100, StepPct: 10, Hysteresis: 1, CooldownMinutes: 0,
	}
	eval := EvaluateMarketAlertRule(rule, market.Quote{Price: 110}, dayOne)
	if !eval.Triggered || eval.Level != 2 || eval.State.Level != 2 {
		t.Fatalf("day one price step level must trigger: %#v", eval)
	}
	rule.LastState = eval.State
	eval = EvaluateMarketAlertRule(rule, market.Quote{Price: 110}, dayTwo)
	if eval.Triggered || !eval.State.Active || eval.State.Level != 2 || eval.Reason != "already_active" {
		t.Fatalf("price rule must keep level across UTC day: %#v", eval)
	}
}

func TestMarketWatcherPollOnceDoesNotWriteUnchangedState(t *testing.T) {
	now := time.Date(2026, 6, 23, 15, 0, 0, 0, time.UTC)
	store := newFakeMarketAlertRuleStore()
	rule, _ := store.CreateMarketAlertRule(context.Background(), domain.MarketAlertRule{
		UserID: 1, Name: "无变动", Symbol: "AAPL", ConditionType: domain.MarketAlertConditionPriceGTE, Threshold: 100,
		Hysteresis: 1, CooldownMinutes: 30, ActionMode: domain.MarketAlertActionDirectPush, Enabled: true,
	})
	quotes := &fakeMarketQuoteProvider{quotes: map[string]market.Quote{
		"AAPL": {Symbol: "AAPL", Price: 90, PrevClose: 88, ChangePct: 2.27},
	}}
	currentNow := now
	svc := NewMarketWatcherService(MarketWatcherServiceOptions{Store: store, Quotes: quotes, Now: func() time.Time { return currentNow }})
	if _, err := svc.PollOnce(context.Background()); err != nil {
		t.Fatalf("PollOnce() first error = %v", err)
	}
	if store.updateCalls != 1 {
		t.Fatalf("first poll update calls = %d, want 1", store.updateCalls)
	}
	currentNow = now.Add(time.Minute)
	if _, err := svc.PollOnce(context.Background()); err != nil {
		t.Fatalf("PollOnce() second error = %v", err)
	}
	if store.updateCalls != 1 {
		t.Fatalf("unchanged state must not write: update calls = %d", store.updateCalls)
	}
	if stored := store.rules[rule.ID]; stored.TriggerCount != 0 || stored.LastState.Active {
		t.Fatalf("unchanged rule = %#v", stored)
	}
}

func TestMarketWatcherCanonicalSymbolNormalizationAndLegacyMatch(t *testing.T) {
	now := time.Date(2026, 6, 23, 15, 0, 0, 0, time.UTC)
	store := newFakeMarketAlertRuleStore()
	sender := &fakeProactivePushSender{}
	svc := NewMarketWatcherService(MarketWatcherServiceOptions{Store: store, WeChatSender: sender, Now: func() time.Time { return now }})
	cases := []struct{ raw, want string }{
		{"btc", "BTC-USD"},
		{"000001", "000001.SZ"},
		{"usdcny", "USDCNY=X"},
		{"黄金", "GC=F"},
	}
	var firstID int64
	for _, tc := range cases {
		created, err := svc.CreateRule(context.Background(), 1, CreateMarketAlertRuleInput{
			Name: tc.raw, Symbol: tc.raw, ConditionType: "price_gte", Threshold: 100,
		})
		if err != nil {
			t.Fatalf("CreateRule(%q) error = %v", tc.raw, err)
		}
		if created.Symbol != tc.want {
			t.Fatalf("CreateRule(%q).Symbol = %q, want %q", tc.raw, created.Symbol, tc.want)
		}
		if firstID == 0 {
			firstID = created.ID
		}
	}
	updatedSymbol := "黄金"
	updated, err := svc.UpdateRule(context.Background(), 1, firstID, UpdateMarketAlertRuleInput{Symbol: &updatedSymbol})
	if err != nil || updated.Symbol != "GC=F" {
		t.Fatalf("UpdateRule symbol = %#v, err=%v", updated, err)
	}

	legacyStore := newFakeMarketAlertRuleStore()
	legacyQuotes := map[string]market.Quote{}
	for _, tc := range cases {
		if tc.raw == "btc" {
			legacyQuotes["BTC-USD"] = market.Quote{Symbol: "BTC-USD", Price: 150, PrevClose: 140, ChangePct: 7.14}
			continue
		}
		legacyQuotes[tc.want] = market.Quote{Symbol: tc.want, Price: 150, PrevClose: 140, ChangePct: 7.14}
	}
	for _, tc := range cases {
		if _, err := legacyStore.CreateMarketAlertRule(context.Background(), domain.MarketAlertRule{
			UserID: 1, Name: tc.raw, Symbol: tc.raw, ConditionType: domain.MarketAlertConditionPriceGTE, Threshold: 100,
			Hysteresis: 1, CooldownMinutes: 0, ActionMode: domain.MarketAlertActionDirectPush, Enabled: true, CreatedAt: now, UpdatedAt: now,
		}); err != nil {
			t.Fatalf("seed legacy rule error = %v", err)
		}
	}
	quotes := &fakeMarketQuoteProvider{quotes: legacyQuotes}
	legacySender := &fakeProactivePushSender{}
	legacySvc := NewMarketWatcherService(MarketWatcherServiceOptions{Store: legacyStore, Quotes: quotes, WeChatSender: legacySender, Now: func() time.Time { return now }})
	res, err := legacySvc.PollOnce(context.Background())
	if err != nil {
		t.Fatalf("PollOnce() legacy error = %v", err)
	}
	if res.TriggeredCount != 4 || len(legacySender.messages) != 4 {
		t.Fatalf("legacy canonical matching result=%#v messages=%d", res, len(legacySender.messages))
	}
}

func TestMarketWatcherWakeAgentPersistsBeforeAsyncDispatchAndFallback(t *testing.T) {
	now := time.Date(2026, 6, 23, 15, 0, 0, 0, time.UTC)
	store := newFakeMarketAlertRuleStore()
	rule, _ := store.CreateMarketAlertRule(context.Background(), domain.MarketAlertRule{
		UserID: 1, Name: "解读提醒", Symbol: "AAPL", ConditionType: domain.MarketAlertConditionPriceGTE, Threshold: 100,
		Hysteresis: 1, CooldownMinutes: 30, ActionMode: domain.MarketAlertActionWakeAgent, Enabled: true,
	})
	quotes := &fakeMarketQuoteProvider{quotes: map[string]market.Quote{
		"AAPL": {Symbol: "AAPL", Price: 120, PrevClose: 110, ChangePct: 9.09},
	}}
	sender := &fakeProactivePushSender{}
	release := make(chan struct{})
	conversation := &fakeWatcherConversation{
		started: make(chan struct{}, 1),
		release: release,
		result:  &ProactivePrimaryTurnResult{SessionID: 1, TurnID: 2, Reply: "触发解读结果"},
	}
	svc := NewMarketWatcherService(MarketWatcherServiceOptions{Store: store, Quotes: quotes, WeChatSender: sender, Conversation: conversation, Now: func() time.Time { return now }})
	res, err := svc.PollOnce(context.Background())
	if err != nil {
		t.Fatalf("PollOnce() error = %v", err)
	}
	select {
	case <-conversation.started:
	case <-time.After(time.Second):
		t.Fatal("async wake agent did not start")
	}
	stored := store.rules[rule.ID]
	if stored.TriggerCount != 1 || stored.LastTriggeredAt == nil || !stored.LastTriggeredAt.Equal(now) || !stored.LastState.Active {
		t.Fatalf("rule state must persist before async dispatch: %#v", stored)
	}
	if len(conversation.inputs) != 0 {
		t.Fatalf("dispatch must still be blocked: %#v", conversation.inputs)
	}
	close(release)
	svc.Wait()
	if res.TriggeredCount != 1 || res.WokenCount != 1 {
		t.Fatalf("result = %#v", res)
	}
	if len(conversation.inputs) != 1 {
		t.Fatalf("conversation inputs = %#v", conversation.inputs)
	}
	input := conversation.inputs[0]
	if input.TargetChannel != domain.AgentProviderWeChatILink || input.TriggerKind != domain.MarketAlertTriggerKind || !strings.Contains(input.Prompt, "AAPL") || !strings.Contains(input.Prompt, "前收 110.0000") {
		t.Fatalf("conversation input = %#v", input)
	}
	if len(sender.messages) != 1 || sender.messages[0] != "触发解读结果" {
		t.Fatalf("fallback messages = %#v", sender.messages)
	}
	if len(sender.idemKeys) != 1 || !strings.HasPrefix(sender.idemKeys[0], "market-alert-agent-fallback:1:2026-06-23:L1:1") {
		t.Fatalf("fallback idempotency keys = %#v", sender.idemKeys)
	}
}

func TestMarketWatcherWakeAgentFallbackSkipsNotifiedAndNoPush(t *testing.T) {
	cases := []struct {
		name     string
		result   ProactivePrimaryTurnResult
		wantSend int
	}{
		{name: "fallback", result: ProactivePrimaryTurnResult{Reply: "解读内容"}, wantSend: 1},
		{name: "notified", result: ProactivePrimaryTurnResult{Reply: "解读内容", Notified: true}, wantSend: 0},
		{name: "no_push", result: ProactivePrimaryTurnResult{Reply: "NO_PUSH: 无变化", SkippedNoPush: true}, wantSend: 0},
		{name: "empty", result: ProactivePrimaryTurnResult{Reply: "   "}, wantSend: 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Date(2026, 6, 23, 15, 0, 0, 0, time.UTC)
			store := newFakeMarketAlertRuleStore()
			_, _ = store.CreateMarketAlertRule(context.Background(), domain.MarketAlertRule{
				UserID: 1, Name: "推送判断", Symbol: "AAPL", ConditionType: domain.MarketAlertConditionPriceGTE, Threshold: 100,
				Hysteresis: 1, CooldownMinutes: 0, ActionMode: domain.MarketAlertActionWakeAgent, Enabled: true,
			})
			quotes := &fakeMarketQuoteProvider{quotes: map[string]market.Quote{"AAPL": {Symbol: "AAPL", Price: 120, PrevClose: 110, ChangePct: 9.09}}}
			sender := &fakeProactivePushSender{}
			result := tc.result
			conversation := &fakeWatcherConversation{result: &result}
			svc := NewMarketWatcherService(MarketWatcherServiceOptions{Store: store, Quotes: quotes, WeChatSender: sender, Conversation: conversation, Now: func() time.Time { return now }})
			if _, err := svc.PollOnce(context.Background()); err != nil {
				t.Fatalf("PollOnce() error = %v", err)
			}
			svc.Wait()
			if len(sender.messages) != tc.wantSend {
				t.Fatalf("fallback sends = %d, want %d (%#v)", len(sender.messages), tc.wantSend, sender.messages)
			}
		})
	}
}

type fakeMarketWatcherTaskLocker struct {
	mu    sync.Mutex
	calls []string
	ttls  []time.Duration
	err   error
}

func (l *fakeMarketWatcherTaskLocker) WithLock(ctx context.Context, name string, ttl time.Duration, run func(context.Context) error) error {
	l.mu.Lock()
	l.calls = append(l.calls, name)
	l.ttls = append(l.ttls, ttl)
	err := l.err
	l.mu.Unlock()
	if err != nil {
		return err
	}
	return run(ctx)
}

func TestMarketWatcherPollOnceTaskLockBusySkipsQuietly(t *testing.T) {
	store := newFakeMarketAlertRuleStore()
	quotes := &fakeMarketQuoteProvider{quotes: map[string]market.Quote{}}
	locker := &fakeMarketWatcherTaskLocker{err: domain.NewAppError(domain.ErrorKindUnavailable, "TASK_LOCK_BUSY", "task lock is busy", "repository.task_lock.acquire", true, nil)}
	svc := NewMarketWatcherService(MarketWatcherServiceOptions{Store: store, Quotes: quotes, TaskLocker: locker})
	result, err := svc.PollOnce(context.Background())
	if err != nil {
		t.Fatalf("PollOnce() busy error = %v, want nil", err)
	}
	if result.CheckedCount != 0 || result.TriggeredCount != 0 {
		t.Fatalf("busy PollOnce result = %#v, want zero", result)
	}
	locker.mu.Lock()
	defer locker.mu.Unlock()
	if len(locker.calls) != 1 || locker.calls[0] != "market_watcher_poll" || locker.ttls[0] != 55*time.Second {
		t.Fatalf("lock calls=%v ttls=%v", locker.calls, locker.ttls)
	}
	if len(quotes.calls) != 0 {
		t.Fatalf("busy lock must skip quote polling: %#v", quotes.calls)
	}
}

func TestMarketWatcherPollOnceRunsInsideTaskLock(t *testing.T) {
	now := time.Date(2026, 6, 23, 15, 0, 0, 0, time.UTC)
	store := newFakeMarketAlertRuleStore()
	_, _ = store.CreateMarketAlertRule(context.Background(), domain.MarketAlertRule{
		UserID: 1, Name: "锁内执行", Symbol: "AAPL", ConditionType: domain.MarketAlertConditionPriceGTE, Threshold: 100,
		Hysteresis: 1, CooldownMinutes: 0, ActionMode: domain.MarketAlertActionDirectPush, Enabled: true,
	})
	quotes := &fakeMarketQuoteProvider{quotes: map[string]market.Quote{"AAPL": {Symbol: "AAPL", Price: 120, PrevClose: 110, ChangePct: 9.09}}}
	sender := &fakeProactivePushSender{}
	locker := &fakeMarketWatcherTaskLocker{}
	svc := NewMarketWatcherService(MarketWatcherServiceOptions{Store: store, Quotes: quotes, WeChatSender: sender, TaskLocker: locker, Now: func() time.Time { return now }})
	result, err := svc.PollOnce(context.Background())
	if err != nil || result.TriggeredCount != 1 || len(sender.messages) != 1 {
		t.Fatalf("PollOnce result=%#v err=%v messages=%d", result, err, len(sender.messages))
	}
	locker.mu.Lock()
	defer locker.mu.Unlock()
	if len(locker.calls) != 1 || locker.calls[0] != "market_watcher_poll" || locker.ttls[0] != 55*time.Second {
		t.Fatalf("lock calls=%v ttls=%v", locker.calls, locker.ttls)
	}
}
