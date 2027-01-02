package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"sort"
	"strings"
	"sync"
	"time"

	"messagefeed/internal/domain"
	"messagefeed/internal/market"
	"messagefeed/internal/notifier"
)

const (
	marketAlertQuoteBatchSize         = 10
	marketAlertDefaultHysteresis      = 0.1
	marketAlertDefaultCooldownMinutes = 30
	proactiveAsyncDispatchTimeout     = 5 * time.Minute
	proactiveAsyncDispatchConcurrency = 4
)

type proactiveAsyncDispatcher struct {
	sem chan struct{}
	wg  sync.WaitGroup
}

func newProactiveAsyncDispatcher() *proactiveAsyncDispatcher {
	return &proactiveAsyncDispatcher{sem: make(chan struct{}, proactiveAsyncDispatchConcurrency)}
}

func (d *proactiveAsyncDispatcher) Go(ctx context.Context, fn func(context.Context)) {
	d.wg.Add(1)
	go func() {
		defer d.wg.Done()
		d.sem <- struct{}{}
		defer func() { <-d.sem }()
		asyncCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), proactiveAsyncDispatchTimeout)
		defer cancel()
		fn(asyncCtx)
	}()
}

func (d *proactiveAsyncDispatcher) Wait() {
	if d != nil {
		d.wg.Wait()
	}
}

func sendProactiveFallback(ctx context.Context, router *ProactiveDeliveryRouter, sender ProactivePushSender, userID int64, idempotencyKey string, turnRes ProactivePrimaryTurnResult) {
	if turnRes.Notified || turnRes.SkippedNoPush {
		return
	}
	reply := strings.TrimSpace(turnRes.Reply)
	if reply == "" {
		return
	}
	if router != nil {
		if _, err := router.Deliver(ctx, ProactiveDeliveryRequest{
			UserID:         userID,
			IdempotencyKey: idempotencyKey,
			Text:           reply,
		}); err != nil {
			slog.WarnContext(ctx, "主动轮次兜底推送失败", "user_id", userID, "error", err)
		}
		return
	}
	if sender == nil {
		return
	}
	if _, _, err := sender.SendProactive(ctx, userID, "", idempotencyKey, reply); err != nil {
		slog.WarnContext(ctx, "主动轮次兜底微信推送失败", "user_id", userID, "error", err)
	}
}

type MarketAlertRuleStore interface {
	ListEnabledMarketAlertRules(ctx context.Context, limit int) ([]domain.MarketAlertRule, error)
	CreateMarketAlertRule(ctx context.Context, rule domain.MarketAlertRule) (domain.MarketAlertRule, error)
	GetMarketAlertRule(ctx context.Context, userID int64, ruleID int64) (domain.MarketAlertRule, error)
	ListMarketAlertRulesByUser(ctx context.Context, userID int64, limit int) ([]domain.MarketAlertRule, error)
	UpdateMarketAlertRule(ctx context.Context, rule domain.MarketAlertRule) (domain.MarketAlertRule, error)
	DeleteMarketAlertRule(ctx context.Context, userID int64, ruleID int64) error
	CountEnabledMarketAlertRulesByUser(ctx context.Context, userID int64) (int64, error)
}

type MarketQuoteProvider interface {
	GetQuotes(ctx context.Context, queries []string) ([]market.Quote, []string)
}

type ProactivePushSender interface {
	SendProactive(ctx context.Context, userID int64, toUserID string, idempotencyKey string, text string) (notifier.ChannelSendResult, int, error)
}

type MarketWatcherTaskLocker interface {
	WithLock(ctx context.Context, name string, ttl time.Duration, run func(context.Context) error) error
}

type MarketWatcherServiceOptions struct {
	Store          MarketAlertRuleStore
	Quotes         MarketQuoteProvider
	WeChatSender   ProactivePushSender
	DeliveryRouter *ProactiveDeliveryRouter
	Conversation   ProactivePrimaryTurnRunner
	TaskLocker     MarketWatcherTaskLocker
	Now            func() time.Time
}

type MarketWatcherService struct {
	store          MarketAlertRuleStore
	quotes         MarketQuoteProvider
	wechatSender   ProactivePushSender
	deliveryRouter *ProactiveDeliveryRouter
	conversation   ProactivePrimaryTurnRunner
	taskLocker     MarketWatcherTaskLocker
	now            func() time.Time
	async          *proactiveAsyncDispatcher
}

func NewMarketWatcherService(options MarketWatcherServiceOptions) *MarketWatcherService {
	nowFn := options.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	return &MarketWatcherService{
		store:          options.Store,
		quotes:         options.Quotes,
		wechatSender:   options.WeChatSender,
		deliveryRouter: options.DeliveryRouter,
		conversation:   options.Conversation,
		taskLocker:     options.TaskLocker,
		now:            nowFn,
		async:          newProactiveAsyncDispatcher(),
	}
}

func (s *MarketWatcherService) Wait() {
	if s != nil && s.async != nil {
		s.async.Wait()
	}
}

type MarketWatcherPollResult struct {
	CheckedCount    int `json:"checked_count"`
	QuoteCount      int `json:"quote_count"`
	TriggeredCount  int `json:"triggered_count"`
	PushedCount     int `json:"pushed_count"`
	WokenCount      int `json:"woken_count"`
	SuppressedCount int `json:"suppressed_count"`
	FailedCount     int `json:"failed_count"`
}

type MarketAlertEvaluation struct {
	Triggered  bool
	Suppressed bool
	Reason     string
	Level      int
	TradingDay string
	State      domain.MarketAlertRuleState
}

// EvaluateMarketAlertRule 是纯函数，按边缘穿越、迟滞防抖、交易日阶梯档位与冷却规则判断是否触发。
func marketAlertExchangeLocation(symbol string) *time.Location {
	u := strings.ToUpper(strings.TrimSpace(symbol))
	switch {
	case strings.HasSuffix(u, ".SS"), strings.HasSuffix(u, ".SZ"), strings.HasSuffix(u, ".HK"),
		u == "^HSI", u == "^HSCE", u == "HSTECH.HK", u == "^TWII":
		if loc, err := time.LoadLocation("Asia/Shanghai"); err == nil {
			return loc
		}
		return time.FixedZone("CST", 8*3600)
	case u == "^N225", u == "^KS11":
		if loc, err := time.LoadLocation("Asia/Tokyo"); err == nil {
			return loc
		}
		return time.FixedZone("JST", 9*3600)
	case strings.HasPrefix(u, "^"):
		if loc, err := time.LoadLocation("America/New_York"); err == nil {
			return loc
		}
		return time.UTC
	default:
		return time.UTC
	}
}

func EvaluateMarketAlertRule(rule domain.MarketAlertRule, quote market.Quote, now time.Time) MarketAlertEvaluation {
	now = now.UTC()
	tradingDay := now.Format("2006-01-02")
	asOfRaw := strings.TrimSpace(quote.AsOf)
	var asOfTime time.Time
	hasAsOf := false
	if asOfRaw != "" {
		if parsed, err := time.Parse(time.RFC3339, asOfRaw); err == nil {
			asOfTime = parsed.UTC()
			hasAsOf = true
			tradingDay = asOfTime.In(marketAlertExchangeLocation(firstNonEmpty(quote.Symbol, rule.Symbol))).Format("2006-01-02")
		}
	}
	isChangePct := rule.ConditionType == domain.MarketAlertConditionChangePctAbsGTE ||
		rule.ConditionType == domain.MarketAlertConditionChangePctGTE ||
		rule.ConditionType == domain.MarketAlertConditionChangePctLTE
	if quote.Price <= 0 || (isChangePct && quote.PrevClose <= 0) {
		return MarketAlertEvaluation{Reason: "incomplete_quote", TradingDay: tradingDay, State: rule.LastState}
	}
	if hasAsOf {
		state := rule.LastState
		isStale := (state.LastTriggeredQuoteAsOf != "" && state.LastTriggeredQuoteAsOf == asOfRaw) ||
			(quote.AssetClass != "crypto" && quote.AssetClass != "perp" && now.Sub(asOfTime) > 18*time.Hour)
		if isStale {
			evaluatedAt := now
			state.LastQuoteAsOf = asOfRaw
			state.LastEvaluatedAt = &evaluatedAt
			return MarketAlertEvaluation{Reason: "skipped_stale", TradingDay: tradingDay, State: state}
		}
	}
	state := rule.LastState
	if state.TradingDay != tradingDay {
		state.TradingDay = tradingDay
		if isChangePct {
			state.Level = 0
		}
	}

	var value float64
	var distance float64
	isPriceCondition := false
	switch rule.ConditionType {
	case domain.MarketAlertConditionChangePctAbsGTE:
		value = math.Abs(quote.ChangePct)
		distance = value - rule.Threshold
	case domain.MarketAlertConditionChangePctGTE:
		value = quote.ChangePct
		distance = value - rule.Threshold
	case domain.MarketAlertConditionChangePctLTE:
		value = quote.ChangePct
		distance = rule.Threshold - value
	case domain.MarketAlertConditionPriceGTE:
		isPriceCondition = true
		value = quote.Price
		distance = value - rule.Threshold
	case domain.MarketAlertConditionPriceLTE:
		isPriceCondition = true
		value = quote.Price
		distance = rule.Threshold - value
	default:
		state.LastPrice = quote.Price
		state.LastChangePct = quote.ChangePct
		evaluatedAt := now
		state.LastEvaluatedAt = &evaluatedAt
		return MarketAlertEvaluation{Reason: "unsupported_condition", TradingDay: tradingDay, State: state}
	}

	hysteresis := rule.Hysteresis
	if hysteresis < 0 {
		hysteresis = 0
	}
	step := rule.StepPct
	if isPriceCondition {
		if hysteresis <= 0 {
			hysteresis = math.Abs(rule.Threshold) * 0.001
		}
		if step > 0 {
			step = math.Abs(rule.Threshold) * rule.StepPct / 100
		} else {
			step = 0
		}
	}

	if state.Active && distance < -hysteresis {
		state.Active = false
		state.Level = 0
	}

	level := 0
	triggered := false
	suppressed := false
	reason := "below_threshold"
	if distance >= 0 {
		level = 1
		if step > 0 {
			level = int(math.Floor(distance/step)) + 1
		}
		reason = "reached_level"
		if level > state.Level {
			if rule.CooldownMinutes > 0 && rule.LastTriggeredAt != nil &&
				now.Sub(rule.LastTriggeredAt.UTC()) < time.Duration(rule.CooldownMinutes)*time.Minute {
				suppressed = true
				reason = "cooldown"
			} else {
				triggered = true
				reason = "triggered"
				state.Active = true
				state.Level = level
				if hasAsOf {
					state.LastTriggeredQuoteAsOf = asOfRaw
				}
			}
		} else {
			reason = "already_active"
		}
	}

	state.LastPrice = quote.Price
	state.LastChangePct = quote.ChangePct
	if hasAsOf {
		state.LastQuoteAsOf = asOfRaw
	}
	evaluatedAt := now
	state.LastEvaluatedAt = &evaluatedAt

	return MarketAlertEvaluation{
		Triggered:  triggered,
		Suppressed: suppressed,
		Reason:     reason,
		Level:      level,
		TradingDay: tradingDay,
		State:      state,
	}
}

func (s *MarketWatcherService) PollOnce(ctx context.Context) (MarketWatcherPollResult, error) {
	if s == nil || s.store == nil || s.quotes == nil {
		return MarketWatcherPollResult{}, domain.NewAppError(domain.ErrorKindUnavailable, "market_watcher_unavailable", "market watcher service is unavailable", "service.market_watcher.poll", true, nil)
	}
	if s.taskLocker == nil {
		return s.pollOnceUnlocked(ctx)
	}
	var result MarketWatcherPollResult
	err := s.taskLocker.WithLock(ctx, "market_watcher_poll", 55*time.Second, func(lockCtx context.Context) error {
		var pollErr error
		result, pollErr = s.pollOnceUnlocked(lockCtx)
		return pollErr
	})
	if err != nil {
		if isMarketWatcherLockBusy(err) {
			return MarketWatcherPollResult{}, nil
		}
		return MarketWatcherPollResult{}, err
	}
	return result, nil
}

func isMarketWatcherLockBusy(err error) bool {
	var appErr *domain.AppError
	return errors.As(err, &appErr) && appErr.Code == "TASK_LOCK_BUSY"
}

func (s *MarketWatcherService) pollOnceUnlocked(ctx context.Context) (MarketWatcherPollResult, error) {
	rules, err := s.store.ListEnabledMarketAlertRules(ctx, 500)
	if err != nil {
		return MarketWatcherPollResult{}, err
	}
	result := MarketWatcherPollResult{CheckedCount: len(rules)}
	if len(rules) == 0 {
		return result, nil
	}

	symbols := make([]string, 0, len(rules))
	seen := map[string]struct{}{}
	for _, rule := range rules {
		key := canonicalMarketAlertSymbol(rule.Symbol)
		if key == "" {
			continue
		}
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		symbols = append(symbols, key)
	}
	quotesBySymbol := map[string]market.Quote{}
	for start := 0; start < len(symbols); start += marketAlertQuoteBatchSize {
		end := start + marketAlertQuoteBatchSize
		if end > len(symbols) {
			end = len(symbols)
		}
		quotes, _ := s.quotes.GetQuotes(ctx, symbols[start:end])
		for _, quote := range quotes {
			key := canonicalMarketAlertSymbol(quote.Symbol)
			if key == "" {
				continue
			}
			quotesBySymbol[key] = quote
			result.QuoteCount++
		}
	}

	now := s.now().UTC()
	for _, rule := range rules {
		quote, ok := quotesBySymbol[canonicalMarketAlertSymbol(rule.Symbol)]
		if !ok {
			continue
		}
		evaluation := EvaluateMarketAlertRule(rule, quote, now)
		if !evaluation.Triggered {
			if evaluation.Suppressed {
				result.SuppressedCount++
			}
			if !marketAlertStateEqual(rule.LastState, evaluation.State) {
				updated := rule
				updated.LastState = evaluation.State
				updated.UpdatedAt = now
				if _, err := s.store.UpdateMarketAlertRule(ctx, updated); err != nil {
					result.FailedCount++
					continue
				}
				rule = updated
			}
			continue
		}

		if rule.ActionMode == domain.MarketAlertActionWakeAgent {
			if s.conversation == nil {
				result.FailedCount++
				continue
			}
			updated := rule
			updated.LastState = evaluation.State
			updated.LastTriggeredAt = &now
			updated.TriggerCount = rule.TriggerCount + 1
			updated.UpdatedAt = now
			if _, err := s.store.UpdateMarketAlertRule(ctx, updated); err != nil {
				result.FailedCount++
				continue
			}
			result.TriggeredCount++
			result.WokenCount++
			s.enqueueMarketAlertWakeAgent(ctx, updated, quote, evaluation, now)
			continue
		}
		if err := s.dispatchMarketAlert(ctx, rule, quote, evaluation, now); err != nil {
			result.FailedCount++
			continue
		}
		result.TriggeredCount++
		result.PushedCount++
		updated := rule
		updated.LastState = evaluation.State
		updated.LastTriggeredAt = &now
		updated.TriggerCount = rule.TriggerCount + 1
		updated.UpdatedAt = now
		if _, err := s.store.UpdateMarketAlertRule(ctx, updated); err != nil {
			result.FailedCount++
			continue
		}
	}
	return result, nil
}

func (s *MarketWatcherService) dispatchMarketAlert(ctx context.Context, rule domain.MarketAlertRule, quote market.Quote, evaluation MarketAlertEvaluation, now time.Time) error {
	vars := marketAlertTemplateVars(rule, quote, evaluation, now)
	switch rule.ActionMode {
	case domain.MarketAlertActionWakeAgent:
		return s.runMarketAlertWakeAgent(ctx, rule, quote, evaluation, now)
	case domain.MarketAlertActionDirectPush:
		text := strings.TrimSpace(rule.PromptTemplate)
		if text == "" {
			text = defaultMarketAlertPushText
		}
		rendered := renderAlertTemplate(text, vars)
		idemKey := fmt.Sprintf("market-alert:%d:%s:L%d:%d", rule.ID, evaluation.TradingDay, evaluation.Level, rule.TriggerCount+1)
		if s.deliveryRouter != nil {
			_, err := s.deliveryRouter.Deliver(ctx, ProactiveDeliveryRequest{
				UserID:         rule.UserID,
				IdempotencyKey: idemKey,
				Text:           rendered,
			})
			return err
		}
		if s.wechatSender == nil {
			return domain.NewAppError(domain.ErrorKindUnavailable, "market_alert_push_unavailable", "proactive push sender is unavailable", "service.market_watcher.dispatch", true, nil)
		}
		_, _, err := s.wechatSender.SendProactive(ctx, rule.UserID, "", idemKey, rendered)
		return err
	default:
		return fmt.Errorf("%w: unsupported action_mode %q", domain.ErrInvalidInput, rule.ActionMode)
	}
}

func (s *MarketWatcherService) enqueueMarketAlertWakeAgent(ctx context.Context, rule domain.MarketAlertRule, quote market.Quote, evaluation MarketAlertEvaluation, now time.Time) {
	s.async.Go(ctx, func(asyncCtx context.Context) {
		if err := s.runMarketAlertWakeAgent(asyncCtx, rule, quote, evaluation, now); err != nil {
			slog.WarnContext(asyncCtx, "行情告警唤醒 Agent 失败", "rule_id", rule.ID, "user_id", rule.UserID, "error", err)
		}
	})
}

func (s *MarketWatcherService) runMarketAlertWakeAgent(ctx context.Context, rule domain.MarketAlertRule, quote market.Quote, evaluation MarketAlertEvaluation, now time.Time) error {
	if s.conversation == nil {
		return domain.NewAppError(domain.ErrorKindUnavailable, "market_alert_conversation_unavailable", "agent conversation service is unavailable", "service.market_watcher.dispatch", true, nil)
	}
	vars := marketAlertTemplateVars(rule, quote, evaluation, now)
	prompt := strings.TrimSpace(rule.PromptTemplate)
	if prompt == "" {
		prompt = defaultMarketAlertAgentPrompt
	}
	targetChannel := domain.AgentProviderWeChatILink
	if s.deliveryRouter != nil {
		route := s.deliveryRouter.ResolveRoute(ctx, rule.UserID, "", "", "")
		if route.PrimaryChannel == domain.AgentPushChannelSlack {
			if ch, rErr := s.deliveryRouter.ResolveSlackChannel(ctx, rule.UserID, route.PrimaryTarget); rErr == nil && ch != "" {
				targetChannel = ch
			} else {
				targetChannel = domain.AgentPushChannelSlack
			}
		} else if route.PrimaryChannel != "" {
			targetChannel = route.PrimaryChannel
		}
	}
	turnRes, err := s.conversation.RunProactivePrimaryTurn(ctx, ProactivePrimaryTurnInput{
		UserID:        rule.UserID,
		RuleID:        rule.ID,
		RuleName:      marketAlertDisplayName(rule),
		TriggerKind:   domain.MarketAlertTriggerKind,
		TargetChannel: targetChannel,
		Prompt:        renderAlertTemplate(prompt, vars),
	})
	if err != nil {
		return err
	}
	idemKey := fmt.Sprintf("market-alert-agent-fallback:%d:%s:L%d:%d", rule.ID, evaluation.TradingDay, evaluation.Level, rule.TriggerCount)
	sendProactiveFallback(ctx, s.deliveryRouter, s.wechatSender, rule.UserID, idemKey, turnRes)
	return nil
}

const (
	defaultMarketAlertPushText    = "行情告警：{{symbol}} 现价 {{price}} / 前收 {{prev_close}} / 当日涨跌幅 {{change_pct}}%，触发规则「{{name}}」（{{condition}} 阈值 {{threshold}}，档位 {{level}}）。"
	defaultMarketAlertAgentPrompt = "行情告警规则「{{name}}」触发：{{symbol}} 现价 {{price}} / 前收 {{prev_close}} / 当日涨跌幅 {{change_pct}}%，条件 {{condition}}，阈值 {{threshold}}，档位 {{level}}。请结合最新行情与相关资讯判断是否需要向用户解读并推送。"
)

func marketAlertTemplateVars(rule domain.MarketAlertRule, quote market.Quote, evaluation MarketAlertEvaluation, now time.Time) map[string]string {
	symbol := strings.TrimSpace(quote.Symbol)
	if symbol == "" {
		symbol = strings.TrimSpace(rule.Symbol)
	}
	return map[string]string{
		"symbol":      symbol,
		"name":        marketAlertDisplayName(rule),
		"price":       fmt.Sprintf("%.4f", quote.Price),
		"prev_close":  fmt.Sprintf("%.4f", quote.PrevClose),
		"change_pct":  fmt.Sprintf("%+.2f", quote.ChangePct),
		"threshold":   fmt.Sprintf("%g", rule.Threshold),
		"step_pct":    fmt.Sprintf("%g", rule.StepPct),
		"condition":   string(rule.ConditionType),
		"level":       fmt.Sprintf("%d", evaluation.Level),
		"trading_day": evaluation.TradingDay,
		"time":        now.UTC().Format(time.RFC3339),
	}
}

func marketAlertDisplayName(rule domain.MarketAlertRule) string {
	if name := strings.TrimSpace(rule.Name); name != "" {
		return name
	}
	return strings.TrimSpace(rule.Symbol)
}

func renderAlertTemplate(template string, vars map[string]string) string {
	keys := make([]string, 0, len(vars))
	for key := range vars {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	pairs := make([]string, 0, len(keys)*2)
	for _, key := range keys {
		pairs = append(pairs, "{{"+key+"}}", vars[key])
	}
	return strings.NewReplacer(pairs...).Replace(template)
}

func marketAlertStateEqual(a domain.MarketAlertRuleState, b domain.MarketAlertRuleState) bool {
	return a.Active == b.Active && a.Level == b.Level && a.TradingDay == b.TradingDay &&
		a.LastPrice == b.LastPrice && a.LastChangePct == b.LastChangePct
}

func canonicalMarketAlertSymbol(symbol string) string {
	trimmed := strings.TrimSpace(symbol)
	if trimmed == "" {
		return ""
	}
	if normalized, _, ok := market.NormalizeSymbol(trimmed); ok {
		return normalized
	}
	return strings.ToUpper(trimmed)
}

type CreateMarketAlertRuleInput struct {
	Name            string   `json:"name"`
	Symbol          string   `json:"symbol"`
	ConditionType   string   `json:"condition_type"`
	Threshold       float64  `json:"threshold"`
	StepPct         float64  `json:"step_pct"`
	Hysteresis      *float64 `json:"hysteresis"`
	CooldownMinutes *int     `json:"cooldown_minutes"`
	ActionMode      string   `json:"action_mode"`
	PromptTemplate  string   `json:"prompt_template"`
	Enabled         *bool    `json:"enabled"`
}

func (s *MarketWatcherService) CreateRule(ctx context.Context, userID int64, input CreateMarketAlertRuleInput) (domain.MarketAlertRule, error) {
	if s == nil || s.store == nil {
		return domain.MarketAlertRule{}, domain.NewAppError(domain.ErrorKindUnavailable, "market_watcher_unavailable", "market watcher service is unavailable", "service.market_watcher.create", true, nil)
	}
	if userID < 1 {
		return domain.MarketAlertRule{}, fmt.Errorf("%w: user_id is required", domain.ErrInvalidInput)
	}
	now := s.now().UTC()
	rule, err := normalizeNewMarketAlertRule(userID, input, now)
	if err != nil {
		return domain.MarketAlertRule{}, err
	}
	if rule.Enabled {
		count, err := s.store.CountEnabledMarketAlertRulesByUser(ctx, userID)
		if err != nil {
			return domain.MarketAlertRule{}, err
		}
		if count >= domain.MaxMarketAlertRulesPerUser {
			return domain.MarketAlertRule{}, domain.NewAppError(domain.ErrorKindConflict, "market_alert_rule_limit", fmt.Sprintf("每个用户最多启用 %d 条行情告警规则", domain.MaxMarketAlertRulesPerUser), "service.market_watcher.create", false, nil)
		}
	}
	return s.store.CreateMarketAlertRule(ctx, rule)
}

func (s *MarketWatcherService) ListRules(ctx context.Context, userID int64, limit int) ([]domain.MarketAlertRule, error) {
	if s == nil || s.store == nil {
		return nil, domain.NewAppError(domain.ErrorKindUnavailable, "market_watcher_unavailable", "market watcher service is unavailable", "service.market_watcher.list", true, nil)
	}
	if userID < 1 {
		return nil, fmt.Errorf("%w: user_id is required", domain.ErrInvalidInput)
	}
	return s.store.ListMarketAlertRulesByUser(ctx, userID, limit)
}

func (s *MarketWatcherService) GetRule(ctx context.Context, userID int64, ruleID int64) (domain.MarketAlertRule, error) {
	if s == nil || s.store == nil {
		return domain.MarketAlertRule{}, domain.NewAppError(domain.ErrorKindUnavailable, "market_watcher_unavailable", "market watcher service is unavailable", "service.market_watcher.get", true, nil)
	}
	if userID < 1 || ruleID < 1 {
		return domain.MarketAlertRule{}, fmt.Errorf("%w: user_id and rule_id are required", domain.ErrInvalidInput)
	}
	return s.store.GetMarketAlertRule(ctx, userID, ruleID)
}

type UpdateMarketAlertRuleInput struct {
	Name            *string  `json:"name"`
	Symbol          *string  `json:"symbol"`
	ConditionType   *string  `json:"condition_type"`
	Threshold       *float64 `json:"threshold"`
	StepPct         *float64 `json:"step_pct"`
	Hysteresis      *float64 `json:"hysteresis"`
	CooldownMinutes *int     `json:"cooldown_minutes"`
	ActionMode      *string  `json:"action_mode"`
	PromptTemplate  *string  `json:"prompt_template"`
	Enabled         *bool    `json:"enabled"`
}

func (s *MarketWatcherService) UpdateRule(ctx context.Context, userID int64, ruleID int64, input UpdateMarketAlertRuleInput) (domain.MarketAlertRule, error) {
	if s == nil || s.store == nil {
		return domain.MarketAlertRule{}, domain.NewAppError(domain.ErrorKindUnavailable, "market_watcher_unavailable", "market watcher service is unavailable", "service.market_watcher.update", true, nil)
	}
	if userID < 1 || ruleID < 1 {
		return domain.MarketAlertRule{}, fmt.Errorf("%w: user_id and rule_id are required", domain.ErrInvalidInput)
	}
	rule, err := s.store.GetMarketAlertRule(ctx, userID, ruleID)
	if err != nil {
		return domain.MarketAlertRule{}, err
	}
	resetState := false
	if input.Name != nil {
		name := strings.TrimSpace(*input.Name)
		if len(name) > 120 {
			return domain.MarketAlertRule{}, fmt.Errorf("%w: name is too long", domain.ErrInvalidInput)
		}
		rule.Name = name
	}
	if input.Symbol != nil {
		symbol := canonicalMarketAlertSymbol(*input.Symbol)
		if symbol == "" {
			return domain.MarketAlertRule{}, fmt.Errorf("%w: symbol is required", domain.ErrInvalidInput)
		}
		if symbol != rule.Symbol {
			resetState = true
		}
		rule.Symbol = symbol
	}
	if input.ConditionType != nil {
		condition := domain.MarketAlertConditionType(strings.TrimSpace(*input.ConditionType))
		if !condition.Valid() {
			return domain.MarketAlertRule{}, fmt.Errorf("%w: unsupported condition_type %q", domain.ErrInvalidInput, *input.ConditionType)
		}
		if condition != rule.ConditionType {
			resetState = true
		}
		rule.ConditionType = condition
	}
	if input.Threshold != nil {
		if math.IsNaN(*input.Threshold) || math.IsInf(*input.Threshold, 0) {
			return domain.MarketAlertRule{}, fmt.Errorf("%w: threshold must be finite", domain.ErrInvalidInput)
		}
		if *input.Threshold != rule.Threshold {
			resetState = true
		}
		rule.Threshold = *input.Threshold
	}
	if input.StepPct != nil {
		if math.IsNaN(*input.StepPct) || math.IsInf(*input.StepPct, 0) || *input.StepPct < 0 {
			return domain.MarketAlertRule{}, fmt.Errorf("%w: step_pct must be non-negative", domain.ErrInvalidInput)
		}
		if *input.StepPct != rule.StepPct {
			resetState = true
		}
		rule.StepPct = *input.StepPct
	}
	if input.Hysteresis != nil {
		if math.IsNaN(*input.Hysteresis) || math.IsInf(*input.Hysteresis, 0) || *input.Hysteresis < 0 {
			return domain.MarketAlertRule{}, fmt.Errorf("%w: hysteresis must be non-negative", domain.ErrInvalidInput)
		}
		if *input.Hysteresis != rule.Hysteresis {
			resetState = true
		}
		rule.Hysteresis = *input.Hysteresis
	}
	if input.CooldownMinutes != nil {
		if *input.CooldownMinutes < 0 {
			return domain.MarketAlertRule{}, fmt.Errorf("%w: cooldown_minutes must be non-negative", domain.ErrInvalidInput)
		}
		rule.CooldownMinutes = *input.CooldownMinutes
	}
	if input.ActionMode != nil {
		actionMode := domain.MarketAlertActionMode(strings.TrimSpace(*input.ActionMode))
		if !actionMode.Valid() {
			return domain.MarketAlertRule{}, fmt.Errorf("%w: unsupported action_mode %q", domain.ErrInvalidInput, *input.ActionMode)
		}
		rule.ActionMode = actionMode
	}
	if input.PromptTemplate != nil {
		rule.PromptTemplate = strings.TrimSpace(*input.PromptTemplate)
	}
	if input.Enabled != nil {
		wasEnabled := rule.Enabled
		if *input.Enabled && !rule.Enabled {
			count, err := s.store.CountEnabledMarketAlertRulesByUser(ctx, userID)
			if err != nil {
				return domain.MarketAlertRule{}, err
			}
			if count >= domain.MaxMarketAlertRulesPerUser {
				return domain.MarketAlertRule{}, domain.NewAppError(domain.ErrorKindConflict, "market_alert_rule_limit", fmt.Sprintf("每个用户最多启用 %d 条行情告警规则", domain.MaxMarketAlertRulesPerUser), "service.market_watcher.update", false, nil)
			}
		}
		rule.Enabled = *input.Enabled
		if !wasEnabled && rule.Enabled {
			resetState = true
		}
	}
	if resetState {
		rule.LastState = domain.MarketAlertRuleState{}
	}
	rule.UpdatedAt = s.now().UTC()
	return s.store.UpdateMarketAlertRule(ctx, rule)
}

func (s *MarketWatcherService) UpdateRuleEnabled(ctx context.Context, userID int64, ruleID int64, enabled bool) (domain.MarketAlertRule, error) {
	if s == nil || s.store == nil {
		return domain.MarketAlertRule{}, domain.NewAppError(domain.ErrorKindUnavailable, "market_watcher_unavailable", "market watcher service is unavailable", "service.market_watcher.update", true, nil)
	}
	if userID < 1 || ruleID < 1 {
		return domain.MarketAlertRule{}, fmt.Errorf("%w: user_id and rule_id are required", domain.ErrInvalidInput)
	}
	rule, err := s.store.GetMarketAlertRule(ctx, userID, ruleID)
	if err != nil {
		return domain.MarketAlertRule{}, err
	}
	wasEnabled := rule.Enabled
	if enabled && !rule.Enabled {
		count, err := s.store.CountEnabledMarketAlertRulesByUser(ctx, userID)
		if err != nil {
			return domain.MarketAlertRule{}, err
		}
		if count >= domain.MaxMarketAlertRulesPerUser {
			return domain.MarketAlertRule{}, domain.NewAppError(domain.ErrorKindConflict, "market_alert_rule_limit", fmt.Sprintf("每个用户最多启用 %d 条行情告警规则", domain.MaxMarketAlertRulesPerUser), "service.market_watcher.update", false, nil)
		}
	}
	rule.Enabled = enabled
	if !wasEnabled && rule.Enabled {
		rule.LastState = domain.MarketAlertRuleState{}
	}
	rule.UpdatedAt = s.now().UTC()
	return s.store.UpdateMarketAlertRule(ctx, rule)
}

func (s *MarketWatcherService) DeleteRule(ctx context.Context, userID int64, ruleID int64) error {
	if s == nil || s.store == nil {
		return domain.NewAppError(domain.ErrorKindUnavailable, "market_watcher_unavailable", "market watcher service is unavailable", "service.market_watcher.delete", true, nil)
	}
	if userID < 1 || ruleID < 1 {
		return fmt.Errorf("%w: user_id and rule_id are required", domain.ErrInvalidInput)
	}
	return s.store.DeleteMarketAlertRule(ctx, userID, ruleID)
}

func normalizeNewMarketAlertRule(userID int64, input CreateMarketAlertRuleInput, now time.Time) (domain.MarketAlertRule, error) {
	symbol := canonicalMarketAlertSymbol(input.Symbol)
	if symbol == "" {
		return domain.MarketAlertRule{}, fmt.Errorf("%w: symbol is required", domain.ErrInvalidInput)
	}
	name := strings.TrimSpace(input.Name)
	if len(name) > 120 {
		return domain.MarketAlertRule{}, fmt.Errorf("%w: name is too long", domain.ErrInvalidInput)
	}
	condition := domain.MarketAlertConditionType(strings.TrimSpace(input.ConditionType))
	if !condition.Valid() {
		return domain.MarketAlertRule{}, fmt.Errorf("%w: unsupported condition_type %q", domain.ErrInvalidInput, input.ConditionType)
	}
	if math.IsNaN(input.Threshold) || math.IsInf(input.Threshold, 0) {
		return domain.MarketAlertRule{}, fmt.Errorf("%w: threshold must be finite", domain.ErrInvalidInput)
	}
	if math.IsNaN(input.StepPct) || math.IsInf(input.StepPct, 0) || input.StepPct < 0 {
		return domain.MarketAlertRule{}, fmt.Errorf("%w: step_pct must be non-negative", domain.ErrInvalidInput)
	}
	actionMode := domain.MarketAlertActionMode(strings.TrimSpace(input.ActionMode))
	if actionMode == "" {
		actionMode = domain.MarketAlertActionDirectPush
	}
	if !actionMode.Valid() {
		return domain.MarketAlertRule{}, fmt.Errorf("%w: unsupported action_mode %q", domain.ErrInvalidInput, input.ActionMode)
	}
	hysteresis := marketAlertDefaultHysteresis
	if input.Hysteresis != nil {
		hysteresis = *input.Hysteresis
	} else if condition == domain.MarketAlertConditionPriceGTE || condition == domain.MarketAlertConditionPriceLTE {
		hysteresis = math.Abs(input.Threshold) * 0.001
	}
	if math.IsNaN(hysteresis) || math.IsInf(hysteresis, 0) || hysteresis < 0 {
		return domain.MarketAlertRule{}, fmt.Errorf("%w: hysteresis must be non-negative", domain.ErrInvalidInput)
	}
	cooldown := marketAlertDefaultCooldownMinutes
	if input.CooldownMinutes != nil {
		cooldown = *input.CooldownMinutes
	}
	if cooldown < 0 {
		return domain.MarketAlertRule{}, fmt.Errorf("%w: cooldown_minutes must be non-negative", domain.ErrInvalidInput)
	}
	enabled := true
	if input.Enabled != nil {
		enabled = *input.Enabled
	}
	return domain.MarketAlertRule{
		UserID:          userID,
		Name:            name,
		Symbol:          symbol,
		ConditionType:   condition,
		Threshold:       input.Threshold,
		StepPct:         input.StepPct,
		Hysteresis:      hysteresis,
		CooldownMinutes: cooldown,
		ActionMode:      actionMode,
		PromptTemplate:  strings.TrimSpace(input.PromptTemplate),
		Enabled:         enabled,
		CreatedAt:       now,
		UpdatedAt:       now,
	}, nil
}
