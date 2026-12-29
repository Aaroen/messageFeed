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

type fakeProactiveStore struct {
	mu         sync.Mutex
	rules      map[int64]domain.AgentProactiveRule
	runs       []domain.AgentProactiveRun
	nextRuleID int64
	nextRunID  int64
	pref       domain.AgentNotificationPreference
}

func newFakeProactiveStore(pref domain.AgentNotificationPreference) *fakeProactiveStore {
	return &fakeProactiveStore{
		rules:      map[int64]domain.AgentProactiveRule{},
		nextRuleID: 1,
		nextRunID:  1,
		pref:       pref,
	}
}

func (f *fakeProactiveStore) CreateAgentProactiveRule(_ context.Context, rule domain.AgentProactiveRule) (domain.AgentProactiveRule, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	rule.ID = f.nextRuleID
	f.nextRuleID++
	f.rules[rule.ID] = rule
	return rule, nil
}

func (f *fakeProactiveStore) GetAgentProactiveRule(_ context.Context, userID int64, ruleID int64) (domain.AgentProactiveRule, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	rule, ok := f.rules[ruleID]
	if !ok || rule.UserID != userID {
		return domain.AgentProactiveRule{}, domain.ErrNotFound
	}
	return rule, nil
}

func (f *fakeProactiveStore) ListAgentProactiveRules(_ context.Context, userID int64, _ int) ([]domain.AgentProactiveRule, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []domain.AgentProactiveRule
	for _, r := range f.rules {
		if r.UserID == userID {
			out = append(out, r)
		}
	}
	return out, nil
}

func (f *fakeProactiveStore) ListDueAgentProactiveRules(_ context.Context, now time.Time, _ int) ([]domain.AgentProactiveRule, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []domain.AgentProactiveRule
	for _, r := range f.rules {
		if r.Enabled && r.TriggerKind == domain.AgentProactiveTriggerSchedule && r.NextRunAt != nil && !r.NextRunAt.After(now) {
			out = append(out, r)
		}
	}
	return out, nil
}

func (f *fakeProactiveStore) ListEnabledEventProactiveRules(_ context.Context, _ int) ([]domain.AgentProactiveRule, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []domain.AgentProactiveRule
	for _, r := range f.rules {
		if r.Enabled && r.TriggerKind == domain.AgentProactiveTriggerEvent {
			out = append(out, r)
		}
	}
	return out, nil
}

func (f *fakeProactiveStore) UpdateAgentProactiveRule(_ context.Context, rule domain.AgentProactiveRule) (domain.AgentProactiveRule, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.rules[rule.ID]; !ok {
		return domain.AgentProactiveRule{}, domain.ErrNotFound
	}
	f.rules[rule.ID] = rule
	return rule, nil
}

func (f *fakeProactiveStore) DeleteAgentProactiveRule(_ context.Context, userID int64, ruleID int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	r, ok := f.rules[ruleID]
	if !ok || r.UserID != userID {
		return domain.ErrNotFound
	}
	delete(f.rules, ruleID)
	return nil
}

func (f *fakeProactiveStore) CreateAgentProactiveRun(_ context.Context, run domain.AgentProactiveRun) (domain.AgentProactiveRun, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	run.ID = f.nextRunID
	f.nextRunID++
	f.runs = append(f.runs, run)
	return run, nil
}

func (f *fakeProactiveStore) UpdateAgentProactiveRun(_ context.Context, run domain.AgentProactiveRun) (domain.AgentProactiveRun, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := range f.runs {
		if f.runs[i].ID == run.ID {
			f.runs[i] = run
		}
	}
	return run, nil
}

func (f *fakeProactiveStore) ListAgentProactiveRuns(_ context.Context, userID int64, _ int) ([]domain.AgentProactiveRun, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []domain.AgentProactiveRun
	for _, run := range f.runs {
		if run.UserID == userID {
			out = append(out, run)
		}
	}
	return out, nil
}

func (f *fakeProactiveStore) GetAgentNotificationPreference(_ context.Context, _ int64) (domain.AgentNotificationPreference, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.pref, nil
}

type fakeProactiveTurnRunner struct {
	calls  int
	result ProactivePrimaryTurnResult
	err    error
}

func (f *fakeProactiveTurnRunner) RunProactivePrimaryTurn(_ context.Context, _ ProactivePrimaryTurnInput) (ProactivePrimaryTurnResult, error) {
	f.calls++
	return f.result, f.err
}

type fakeProactiveItemLister struct {
	items []domain.Item
}

func (f *fakeProactiveItemLister) ListByUser(_ context.Context, _ domain.ItemListOptions) (domain.ItemListResult, error) {
	return domain.ItemListResult{Items: f.items}, nil
}

func TestAgentProactiveServiceQuietHoursNoPushAndSlackDelivery(t *testing.T) {
	shanghai, _ := time.LoadLocation("Asia/Shanghai")

	t.Run("defers schedule trigger during quiet hours without calling LLM", func(t *testing.T) {
		now := time.Date(2026, 12, 10, 23, 30, 0, 0, shanghai).UTC()
		store := newFakeProactiveStore(domain.AgentNotificationPreference{
			UserID:             1,
			QuietHoursEnabled:  true,
			QuietHoursStart:    "23:00",
			QuietHoursEnd:      "08:00",
			QuietHoursTimezone: "Asia/Shanghai",
		})
		dueAt := now.Add(-time.Minute)
		_, _ = store.CreateAgentProactiveRule(context.Background(), domain.AgentProactiveRule{
			UserID:       1,
			Name:         "每小时 AI 盯盘",
			RuleType:     domain.AgentProactiveRuleTypeTopicWatch,
			TriggerKind:  domain.AgentProactiveTriggerSchedule,
			SkillName:    "proactive-watch",
			ScheduleCron: "every:1h",
			Timezone:     "Asia/Shanghai",
			Enabled:      true,
			NextRunAt:    &dueAt,
		})

		runner := &fakeProactiveTurnRunner{}
		slack := &fakeSlackSender{}
		svc := NewAgentProactiveService(AgentProactiveServiceOptions{
			OwnerChecker:        ownerCheckerFor(1),
			Store:               store,
			Conversation:        runner,
			SlackSender:         slack,
			SlackDefaultChannel: "C_PROACTIVE",
			Now:                 func() time.Time { return now },
		})

		res, err := svc.RunDueOnce(context.Background(), 10)
		if err != nil {
			t.Fatalf("RunDueOnce error: %v", err)
		}
		if res.DeferredCount != 1 || runner.calls != 0 || len(slack.snapshot()) != 0 {
			t.Fatalf("expected quiet hours deferral without LLM or Slack calls: res=%+v runnerCalls=%d slack=%d", res, runner.calls, len(slack.snapshot()))
		}
		rule := store.rules[1]
		wantResume := time.Date(2026, 12, 11, 8, 0, 0, 0, shanghai).UTC()
		if rule.NextRunAt == nil || !rule.NextRunAt.Equal(wantResume) {
			t.Fatalf("expected NextRunAt deferred to %v, got %v", wantResume, rule.NextRunAt)
		}
	})

	t.Run("skips Slack push cleanly on NO_PUSH reply", func(t *testing.T) {
		now := time.Date(2026, 12, 11, 10, 0, 0, 0, shanghai).UTC()
		store := newFakeProactiveStore(domain.AgentNotificationPreference{UserID: 1, QuietHoursEnabled: false})
		dueAt := now.Add(-time.Minute)
		_, _ = store.CreateAgentProactiveRule(context.Background(), domain.AgentProactiveRule{
			UserID:       1,
			Name:         "定时巡检",
			RuleType:     domain.AgentProactiveRuleTypeTopicWatch,
			TriggerKind:  domain.AgentProactiveTriggerSchedule,
			SkillName:    "proactive-watch",
			ScheduleCron: "every:2h",
			Timezone:     "Asia/Shanghai",
			Enabled:      true,
			NextRunAt:    &dueAt,
		})
		runner := &fakeProactiveTurnRunner{
			result: ProactivePrimaryTurnResult{SkippedNoPush: true, SkipReason: "no new updates"},
		}
		slack := &fakeSlackSender{}
		svc := NewAgentProactiveService(AgentProactiveServiceOptions{
			OwnerChecker:        ownerCheckerFor(1),
			Store:               store,
			Conversation:        runner,
			SlackSender:         slack,
			SlackDefaultChannel: "C_PROACTIVE",
			Now:                 func() time.Time { return now },
		})

		res, err := svc.RunDueOnce(context.Background(), 10)
		if err != nil {
			t.Fatalf("RunDueOnce error: %v", err)
		}
		if res.NoPushCount != 1 || len(slack.snapshot()) != 0 {
			t.Fatalf("expected NO_PUSH skip without Slack message: res=%+v slack=%d", res, len(slack.snapshot()))
		}
	})

	t.Run("event rule filters in Go first and pushes Slack briefing when matched", func(t *testing.T) {
		now := time.Date(2026, 12, 11, 10, 0, 0, 0, shanghai).UTC()
		store := newFakeProactiveStore(domain.AgentNotificationPreference{UserID: 1, QuietHoursEnabled: false})
		_, _ = store.CreateAgentProactiveRule(context.Background(), domain.AgentProactiveRule{
			UserID:          1,
			Name:            "OpenAI 发布追踪",
			RuleType:        domain.AgentProactiveRuleTypeTopicWatch,
			TriggerKind:     domain.AgentProactiveTriggerEvent,
			SkillName:       "proactive-watch",
			Keywords:        []string{"GPT-5"},
			CooldownMinutes: 60,
			Enabled:         true,
		})
		runner := &fakeProactiveTurnRunner{
			result: ProactivePrimaryTurnResult{TurnID: 88, Reply: "GPT-5 新版已发布，支持多模态长推理。"},
		}
		slack := &fakeSlackSender{}
		lister := &fakeProactiveItemLister{
			items: []domain.Item{
				{ID: 1, Title: "OpenAI launches GPT-5 update", SourceName: "OpenAI News", URL: "https://openai.com/news", FetchedAt: now.Add(-5 * time.Minute)},
			},
		}
		svc := NewAgentProactiveService(AgentProactiveServiceOptions{
			OwnerChecker:        ownerCheckerFor(1),
			Store:               store,
			Conversation:        runner,
			ItemLister:          lister,
			SlackSender:         slack,
			SlackDefaultChannel: "C_PROACTIVE",
			Now:                 func() time.Time { return now },
		})

		res, err := svc.RunDueOnce(context.Background(), 10)
		if err != nil {
			t.Fatalf("RunDueOnce error: %v", err)
		}
		sent := slack.snapshot()
		if res.PushedCount != 1 || len(sent) != 1 || sent[0].Channel != "C_PROACTIVE" {
			t.Fatalf("expected 1 Slack push, got res=%+v sent=%+v", res, sent)
		}
	})

	t.Run("HandleToolCall supports create list toggle delete", func(t *testing.T) {
		now := time.Date(2026, 12, 11, 10, 0, 0, 0, shanghai).UTC()
		store := newFakeProactiveStore(domain.AgentNotificationPreference{UserID: 1})
		svc := NewAgentProactiveService(AgentProactiveServiceOptions{
			OwnerChecker: ownerCheckerFor(1),
			Store:        store,
			Now:          func() time.Time { return now },
		})

		text, _, err := svc.HandleToolCall(context.Background(), 1, `{"action":"create","name":"每日精选","rule_type":"daily_digest","schedule_cron":"0 8 * * *"}`)
		if err != nil || text == "" {
			t.Fatalf("create failed: text=%q err=%v", text, err)
		}
		listText, _, err := svc.HandleToolCall(context.Background(), 1, `{"action":"list"}`)
		if err != nil || len(store.rules) != 1 {
			t.Fatalf("list failed: text=%q err=%v", listText, err)
		}
		if _, _, err := svc.HandleToolCall(context.Background(), 1, `{"action":"toggle","rule_id":1,"enabled":false}`); err != nil {
			t.Fatalf("toggle failed: %v", err)
		}
		if store.rules[1].Enabled {
			t.Fatal("expected rule disabled after toggle")
		}
		if _, _, err := svc.HandleToolCall(context.Background(), 1, `{"action":"delete","rule_id":1}`); err != nil {
			t.Fatalf("delete failed: %v", err)
		}
		if len(store.rules) != 0 {
			t.Fatal("expected rule deleted")
		}
	})
}

func TestAgentProactiveSlackChannelFallbackAndManualRunPreservesNextRunAt(t *testing.T) {
	shanghai, _ := time.LoadLocation("Asia/Shanghai")
	now := time.Date(2026, 12, 11, 14, 0, 0, 0, shanghai).UTC()
	futureScheduled := time.Date(2026, 12, 12, 8, 0, 0, 0, shanghai).UTC()

	t.Run("falls back to SlackChannelResolver and preserves future NextRunAt on manual run_now", func(t *testing.T) {
		store := newFakeProactiveStore(domain.AgentNotificationPreference{UserID: 1})
		_, _ = store.CreateAgentProactiveRule(context.Background(), domain.AgentProactiveRule{
			UserID:       1,
			Name:         "每日新闻日报",
			RuleType:     domain.AgentProactiveRuleTypeDailyDigest,
			TriggerKind:  domain.AgentProactiveTriggerSchedule,
			SkillName:    "daily-digest",
			ScheduleCron: "daily:08:00",
			Timezone:     "Asia/Shanghai",
			Enabled:      true,
			NextRunAt:    &futureScheduled,
		})
		runner := &fakeProactiveTurnRunner{
			result: ProactivePrimaryTurnResult{TurnID: 99, Reply: "今日订阅精选..."},
		}
		slack := &fakeSlackSender{}
		svc := NewAgentProactiveService(AgentProactiveServiceOptions{
			OwnerChecker: ownerCheckerFor(1),
			Store:        store,
			Conversation: runner,
			SlackSender:  slack,
			SlackChannelResolver: func(_ context.Context, userID int64) (string, error) {
				if userID == 1 {
					return "D_USER_FALLBACK", nil
				}
				return "", nil
			},
			Now: func() time.Time { return now },
		})

		run, err := svc.RunRuleNow(context.Background(), CurrentAuth{Authenticated: true, User: domain.User{ID: 1}}, 1)
		if err != nil {
			t.Fatalf("RunRuleNow error: %v", err)
		}
		if run.Status != domain.AgentProactiveRunStatusPushed {
			t.Fatalf("expected pushed status, got %q (err=%q)", run.Status, run.ErrorMessage)
		}
		if run.SlackChannel != "D_USER_FALLBACK" {
			t.Fatalf("expected fallback channel D_USER_FALLBACK, got %q", run.SlackChannel)
		}
		updated := store.rules[1]
		if updated.NextRunAt == nil || !updated.NextRunAt.Equal(futureScheduled) {
			t.Fatalf("expected manual run_now to preserve future NextRunAt %v, got %v", futureScheduled, updated.NextRunAt)
		}
	})

	t.Run("HandleToolCall run_now surfaces error_message when Slack channel cannot be resolved", func(t *testing.T) {
		store := newFakeProactiveStore(domain.AgentNotificationPreference{UserID: 1})
		_, _ = store.CreateAgentProactiveRule(context.Background(), domain.AgentProactiveRule{
			UserID:       1,
			Name:         "每日新闻日报",
			RuleType:     domain.AgentProactiveRuleTypeDailyDigest,
			TriggerKind:  domain.AgentProactiveTriggerSchedule,
			SkillName:    "daily-digest",
			ScheduleCron: "daily:08:00",
			Timezone:     "Asia/Shanghai",
			Enabled:      true,
			NextRunAt:    &futureScheduled,
		})
		runner := &fakeProactiveTurnRunner{
			result: ProactivePrimaryTurnResult{TurnID: 100, Reply: "今日订阅精选..."},
		}
		slack := &fakeSlackSender{}
		svc := NewAgentProactiveService(AgentProactiveServiceOptions{
			OwnerChecker: ownerCheckerFor(1),
			Store:        store,
			Conversation: runner,
			SlackSender:  slack,
			Now:          func() time.Time { return now },
		})

		msg, out, err := svc.HandleToolCall(context.Background(), 1, `{"action":"run_now","rule_id":1}`)
		if err != nil {
			t.Fatalf("HandleToolCall error: %v", err)
		}
		runResp, ok := out["run"].(AgentProactiveRunResponse)
		if !ok || runResp.Status != domain.AgentProactiveRunStatusFailed {
			t.Fatalf("expected failed AgentProactiveRunResponse, got %#v", out["run"])
		}
		if runResp.ErrorMessage == "" || !strings.Contains(msg, "失败原因=") {
			t.Fatalf("expected non-empty ErrorMessage and tool msg containing 失败原因, got msg=%q err=%q", msg, runResp.ErrorMessage)
		}
	})
}

type blockingProactiveTurnRunner struct {
	entered chan struct{}
	release chan struct{}
	done    chan struct{}
	result  ProactivePrimaryTurnResult
}

func (r *blockingProactiveTurnRunner) RunProactivePrimaryTurn(ctx context.Context, _ ProactivePrimaryTurnInput) (ProactivePrimaryTurnResult, error) {
	select {
	case <-r.entered:
	default:
		close(r.entered)
	}
	select {
	case <-r.release:
		return r.result, nil
	case <-ctx.Done():
		return ProactivePrimaryTurnResult{}, ctx.Err()
	}
}

func TestHandleToolCallRunNowInsideActiveTurnQueuesAsync(t *testing.T) {
	now := time.Date(2026, 12, 19, 15, 37, 0, 0, time.UTC)
	store := newFakeProactiveStore(domain.AgentNotificationPreference{UserID: 1})
	_, _ = store.CreateAgentProactiveRule(context.Background(), domain.AgentProactiveRule{
		UserID:        1,
		Name:          "每日晚报",
		RuleType:      domain.AgentProactiveRuleTypeDailyDigest,
		TriggerKind:   domain.AgentProactiveTriggerSchedule,
		SkillName:     "daily-digest",
		ScheduleCron:  "daily:21:00",
		Timezone:      "Asia/Shanghai",
		TargetChannel: "C_TEST",
		Enabled:       true,
	})
	runner := &blockingProactiveTurnRunner{
		entered: make(chan struct{}),
		release: make(chan struct{}),
		done:    make(chan struct{}),
		result:  ProactivePrimaryTurnResult{TurnID: 304, Reply: "异步晚报内容"},
	}
	slack := &fakeSlackSender{}
	svc := NewAgentProactiveService(AgentProactiveServiceOptions{
		OwnerChecker: ownerCheckerFor(1),
		Store:        store,
		Conversation: runner,
		SlackSender:  slack,
		Now:          func() time.Time { return now },
	})

	start := time.Now()
	msg, out, err := svc.HandleToolCall(withActiveAgentTurn(context.Background(), 303), 1, `{"action":"run_now","rule_id":1}`)
	if err != nil {
		t.Fatalf("HandleToolCall inside active turn failed: %v", err)
	}
	if elapsed := time.Since(start); elapsed >= time.Second {
		t.Fatalf("expected async run_now to return immediately, took %v", elapsed)
	}
	if queued, _ := out["queued"].(bool); !queued {
		t.Fatalf("expected queued=true, got %#v", out)
	}
	if !strings.Contains(msg, "后台立即执行") {
		t.Fatalf("unexpected tool message: %q", msg)
	}

	select {
	case <-runner.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("background executeRule did not start")
	}
	close(runner.release)

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		runs, _ := store.ListAgentProactiveRuns(context.Background(), 1, 5)
		if len(runs) > 0 && runs[0].Status == domain.AgentProactiveRunStatusPushed {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	runs, _ := store.ListAgentProactiveRuns(context.Background(), 1, 5)
	t.Fatalf("expected background proactive run to finish with pushed status, got %#v", runs)
}

func TestAgentProactiveSkipsFallbackPushWhenNotificationToolAlreadySent(test *testing.T) {
	shanghai, _ := time.LoadLocation("Asia/Shanghai")
	now := time.Date(2026, 12, 12, 10, 0, 0, 0, shanghai).UTC()

	test.Run("tool already pushed -> framework skips fallback forward", func(t *testing.T) {
		store := newFakeProactiveStore(domain.AgentNotificationPreference{UserID: 1, QuietHoursEnabled: false})
		dueAt := now.Add(-time.Minute)
		_, _ = store.CreateAgentProactiveRule(context.Background(), domain.AgentProactiveRule{
			UserID:        1,
			Name:          "定时巡检",
			RuleType:      domain.AgentProactiveRuleTypeTopicWatch,
			TriggerKind:   domain.AgentProactiveTriggerSchedule,
			SkillName:     "proactive-watch",
			ScheduleCron:  "every:2h",
			Timezone:      "Asia/Shanghai",
			TargetChannel: "C_RULE",
			Enabled:       true,
			NextRunAt:     &dueAt,
		})
		runner := &fakeProactiveTurnRunner{result: ProactivePrimaryTurnResult{
			TurnID:        91,
			Reply:         "已在工具内推送本次简报，二维码源出现 429 告警，建议降低抓取频率。",
			Notified:      true,
			NotifyChannel: "C_RULE",
			NotifyTS:      "1700000111.000200",
		}}
		slack := &fakeSlackSender{}
		svc := NewAgentProactiveService(AgentProactiveServiceOptions{
			OwnerChecker:        ownerCheckerFor(1),
			Store:               store,
			Conversation:        runner,
			SlackSender:         slack,
			SlackDefaultChannel: "C_PROACTIVE",
			Now:                 func() time.Time { return now },
		})

		res, err := svc.RunDueOnce(context.Background(), 10)
		if err != nil {
			t.Fatalf("RunDueOnce error: %v", err)
		}
		if sent := slack.snapshot(); len(sent) != 0 {
			t.Fatalf("模型已推送时不允许再兜底转发，实际发送 %d 条", len(sent))
		}
		if res.PushedCount != 1 {
			t.Fatalf("expected 1 pushed run, got %+v", res)
		}
		if len(store.runs) != 1 {
			t.Fatalf("expected 1 run, got %d", len(store.runs))
		}
		run := store.runs[0]
		if run.Status != domain.AgentProactiveRunStatusPushed || run.SlackChannel != "C_RULE" || run.SlackTS != "1700000111.000200" {
			t.Fatalf("unexpected run record: %+v", run)
		}
		if !strings.Contains(run.Summary, "429") {
			t.Fatalf("回复正文应保留在主会话，实际 summary=%q", run.Summary)
		}
		rule := store.rules[1]
		if rule.LastPushedAt == nil || rule.LastStatus != domain.AgentProactiveRunStatusPushed {
			t.Fatalf("expected rule marked pushed, got %+v", rule)
		}
	})

	test.Run("tool not called -> framework keeps fallback forward", func(t *testing.T) {
		store := newFakeProactiveStore(domain.AgentNotificationPreference{UserID: 1, QuietHoursEnabled: false})
		dueAt := now.Add(-time.Minute)
		_, _ = store.CreateAgentProactiveRule(context.Background(), domain.AgentProactiveRule{
			UserID:       1,
			Name:         "定时巡检",
			RuleType:     domain.AgentProactiveRuleTypeTopicWatch,
			TriggerKind:  domain.AgentProactiveTriggerSchedule,
			SkillName:    "proactive-watch",
			ScheduleCron: "every:2h",
			Timezone:     "Asia/Shanghai",
			Enabled:      true,
			NextRunAt:    &dueAt,
		})
		runner := &fakeProactiveTurnRunner{result: ProactivePrimaryTurnResult{TurnID: 92, Reply: "今日三条重要进展。"}}
		slack := &fakeSlackSender{}
		svc := NewAgentProactiveService(AgentProactiveServiceOptions{
			OwnerChecker:        ownerCheckerFor(1),
			Store:               store,
			Conversation:        runner,
			SlackSender:         slack,
			SlackDefaultChannel: "C_PROACTIVE",
			Now:                 func() time.Time { return now },
		})

		res, err := svc.RunDueOnce(context.Background(), 10)
		if err != nil {
			t.Fatalf("RunDueOnce error: %v", err)
		}
		sent := slack.snapshot()
		if res.PushedCount != 1 || len(sent) != 1 || sent[0].Channel != "C_PROACTIVE" {
			t.Fatalf("expected fallback push to default channel, res=%+v sent=%+v", res, sent)
		}
		if store.runs[0].SlackChannel != "C_PROACTIVE" || store.runs[0].SlackTS == "" {
			t.Fatalf("unexpected run record: %+v", store.runs[0])
		}
	})
}

func TestProactiveNotificationTrackingAndChannelInheritance(test *testing.T) {
	now := time.Date(2026, 12, 12, 11, 0, 0, 0, time.UTC)
	slack := &fakeSlackSender{}
	svc := &AgentConversationService{ownerChecker: ownerCheckerFor(1), slackSender: slack, slackDefaultChannel: "C_DEFAULT", now: func() time.Time { return now }}

	svc.setProactiveTurnDefaults(7, "C_RULE")
	result, err := svc.executeNotificationSend(context.Background(), ExecuteInternalToolInput{
		UserID: 1, SessionID: 7, Provider: "proactive",
	}, `{"message":"早报正文"}`)
	if err != nil {
		test.Fatalf("executeNotificationSend error: %v", err)
	}
	if !result.OK {
		test.Fatalf("expected OK, got %+v", result)
	}
	sent := slack.snapshot()
	if len(sent) != 1 || sent[0].Channel != "C_RULE" {
		test.Fatalf("主动轮次未传 channel 时应继承规则 channel，实际 %+v", sent)
	}
	record, found := svc.takeProactiveNotification(7, now.Add(time.Minute))
	if !found || record.Channel != "slack" || record.TS == "" {
		test.Fatalf("expected recorded proactive notification, got %+v found=%v", record, found)
	}
	if _, foundAgain := svc.takeProactiveNotification(7, now.Add(time.Minute)); foundAgain {
		test.Fatal("通知记录取出后必须清除")
	}
	svc.setProactiveTurnDefaults(8, "C_RULE")
	if _, stale := svc.takeProactiveNotification(8, now.Add(proactiveNotificationTTL+time.Minute)); stale {
		test.Fatal("超过有效期的通知记录必须被忽略")
	}
	if got := svc.proactiveChannelFor(8); got != "C_RULE" {
		test.Fatalf("unexpected inherited channel: %q", got)
	}
	svc.clearProactiveTurnState(8)
	if got := svc.proactiveChannelFor(8); got != "" {
		test.Fatalf("轮次结束后应清理继承频道，实际 %q", got)
	}
}

func TestAgentProactiveFailureRetryAndAlert(t *testing.T) {
	shanghai, _ := time.LoadLocation("Asia/Shanghai")
	t0 := time.Date(2026, 12, 19, 9, 0, 0, 0, shanghai).UTC()
	now := t0
	dueAt := t0.Add(-time.Second)

	store := newFakeProactiveStore(domain.AgentNotificationPreference{UserID: 1, QuietHoursEnabled: false})
	rule, _ := store.CreateAgentProactiveRule(context.Background(), domain.AgentProactiveRule{
		UserID:        1,
		Name:          "每日早报",
		RuleType:      domain.AgentProactiveRuleTypeDailyDigest,
		TriggerKind:   domain.AgentProactiveTriggerSchedule,
		SkillName:     "daily-digest",
		ScheduleCron:  "0 9 * * *",
		Timezone:      "Asia/Shanghai",
		TargetChannel: domain.AgentProviderWeChatILink,
		Enabled:       true,
		NextRunAt:     &dueAt,
	})
	runner := &fakeProactiveTurnRunner{err: errors.New("pi timeout")}
	wechat := &fakeWeChatILinkSender{}
	svc := NewAgentProactiveService(AgentProactiveServiceOptions{
		OwnerChecker: ownerCheckerFor(1),
		Store:        store,
		Conversation: runner,
		WeChatSender: wechat,
		Now:          func() time.Time { return now },
	})

	// 1st failure: schedule retry in +2m, no alert yet.
	res1, err := svc.RunDueOnce(context.Background(), 10)
	if err != nil || res1.FailedCount != 1 {
		t.Fatalf("expected 1st failure, res=%+v err=%v", res1, err)
	}
	r1, _ := store.GetAgentProactiveRule(context.Background(), 1, rule.ID)
	wantRetry := now.Add(2 * time.Minute)
	if r1.NextRunAt == nil || !r1.NextRunAt.Equal(wantRetry) {
		t.Fatalf("expected retry NextRunAt %v, got %v", wantRetry, r1.NextRunAt)
	}
	if len(wechat.proactive) != 0 {
		t.Fatalf("expected no alert on first failure, got %+v", wechat.proactive)
	}

	// 2nd failure after 2m: advance to next cron day and send WeChat alert.
	now = wantRetry
	res2, err := svc.RunDueOnce(context.Background(), 10)
	if err != nil || res2.FailedCount != 1 {
		t.Fatalf("expected 2nd failure, res=%+v err=%v", res2, err)
	}
	r2, _ := store.GetAgentProactiveRule(context.Background(), 1, rule.ID)
	wantNextDay := time.Date(2026, 12, 20, 9, 0, 0, 0, shanghai).UTC()
	if r2.NextRunAt == nil || !r2.NextRunAt.Equal(wantNextDay) {
		t.Fatalf("expected next day NextRunAt %v, got %v", wantNextDay, r2.NextRunAt)
	}
	if len(wechat.proactive) != 1 || !containsText(wechat.proactive[0].Text, "每日早报") {
		t.Fatalf("expected failure alert on WeChat after retry exhaustion, got %+v", wechat.proactive)
	}

	// Recovery resets retry state: next failure retries in +2m again.
	now = wantNextDay
	runner.err = nil
	runner.result = ProactivePrimaryTurnResult{TurnID: 100, Notified: true, NotifyChannel: domain.AgentProviderWeChatILink}
	if _, err := svc.RunDueOnce(context.Background(), 10); err != nil {
		t.Fatalf("recovery RunDueOnce error: %v", err)
	}
	now = now.Add(24 * time.Hour)
	runner.err = errors.New("transient error")
	if _, err := svc.RunDueOnce(context.Background(), 10); err != nil {
		t.Fatalf("post-recovery failure RunDueOnce error: %v", err)
	}
	r3, _ := store.GetAgentProactiveRule(context.Background(), 1, rule.ID)
	if r3.NextRunAt == nil || !r3.NextRunAt.Equal(now.Add(2*time.Minute)) {
		t.Fatalf("expected retry reset after recovery, got %v", r3.NextRunAt)
	}
	if len(wechat.proactive) != 1 {
		t.Fatalf("expected no second alert on fresh first failure, got %+v", wechat.proactive)
	}
}

func TestProactiveRulesManageListDetailsAndRunsAction(t *testing.T) {
	now := time.Date(2026, 12, 29, 8, 0, 0, 0, time.UTC)
	store := newFakeProactiveStore(domain.AgentNotificationPreference{UserID: 1})
	svc := NewAgentProactiveService(AgentProactiveServiceOptions{
		Store: store,
		Now:   func() time.Time { return now },
	})
	auth := CurrentAuth{Authenticated: true, User: domain.User{ID: 1}}
	rule, err := svc.CreateRule(context.Background(), auth, CreateAgentProactiveRuleInput{
		Name:         "Morning Brief",
		RuleType:     "daily_digest",
		TriggerKind:  "schedule",
		SkillName:    "daily-digest",
		ScheduleCron: "30 9 * * *",
		Timezone:     "Asia/Shanghai",
	})
	if err != nil {
		t.Fatalf("CreateRule: %v", err)
	}
	started := now.Add(-5 * time.Second)
	completed := now
	_, _ = store.CreateAgentProactiveRun(context.Background(), domain.AgentProactiveRun{
		UserID:      1,
		RuleID:      rule.ID,
		TriggerKind: "schedule",
		Status:      "no_push",
		Summary:     "no noteworthy updates",
		CreatedAt:   started,
		CompletedAt: &completed,
	})
	text, _, err := svc.HandleToolCall(context.Background(), 1, `{"action":"list"}`)
	if err != nil {
		t.Fatalf("list HandleToolCall: %v", err)
	}
	if !strings.Contains(text, "耗时=5000ms") || !strings.Contains(text, "no noteworthy updates") {
		t.Fatalf("expected duration & summary in list text, got %q", text)
	}
	runsText, structured, err := svc.HandleToolCall(context.Background(), 1, `{"action":"runs","limit":5}`)
	if err != nil || !strings.Contains(runsText, "no_push") || !strings.Contains(runsText, "耗时=5000ms") {
		t.Fatalf("unexpected runs result: err=%v text=%q structured=%+v", err, runsText, structured)
	}
}
