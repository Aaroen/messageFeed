package service

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"messagefeed/internal/domain"
	"messagefeed/internal/notifier"
)

type fakeSlackSender struct {
	mu       sync.Mutex
	messages []notifier.SlackMessage
	err      error
}

func (f *fakeSlackSender) PostMessage(_ context.Context, message notifier.SlackMessage) (notifier.SlackSendResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.messages = append(f.messages, message)
	if f.err != nil {
		return notifier.SlackSendResult{OK: false, Error: f.err.Error()}, f.err
	}
	return notifier.SlackSendResult{OK: true, Channel: message.Channel, TS: "1700000999.000100"}, nil
}

func (f *fakeSlackSender) snapshot() []notifier.SlackMessage {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]notifier.SlackMessage, len(f.messages))
	copy(out, f.messages)
	return out
}

func TestSlackSkipsTaskAcceptanceAndPlanProgress(t *testing.T) {
	ctx := context.Background()
	service := &AgentConversationService{
		slackSender:            &notifier.SlackClient{},
		progressNotifyInterval: time.Minute,
	}
	input := ReceiveWeChatWorkAppMessageInput{Provider: domain.AgentProviderSlack, ChatID: "D123"}
	account := domain.ExternalAccount{UserID: 1}
	session := domain.AgentSession{ID: 2}
	turn := domain.AgentTurn{ID: 3}
	plan := domain.AgentPlan{ID: 4}
	if !service.shouldSendWeChatWorkNotification(ctx, account.UserID, input, "final") {
		t.Fatal("Slack 最终回复应保持启用")
	}
	if reply, _, count := service.sendWeChatWorkTaskAcceptedFeedback(ctx, account, session, turn, input); reply != "" || count != 0 {
		t.Fatalf("Slack 不应发送受理回执：%q，发送次数：%d", reply, count)
	}
	service.sendPlanStartedFeedback(ctx, account, session, turn, input, plan)
	for _, stage := range []string{"approval_waiting", "periodic_progress", "step_failed", "subagent_stage_completed"} {
		service.sendPlanProgressNotification(ctx, account, session, turn, input, plan, stage, stage)
	}
}

func TestReceiveSlackMessageRequiresBindingWithoutAllowlist(t *testing.T) {
	repo := newFakeAgentConversationRepository()
	svc := NewAgentConversationService(
		repo,
		WithAgentConversationExternalAccountResolver(&fakeAgentExternalAccountResolver{err: domain.ErrNotFound}),
	)
	result, err := svc.ReceiveSlackMessage(context.Background(), ReceiveWeChatWorkAppMessageInput{
		ProviderMessageID: "slack:T123:C123:1700000100.000100", CorpID: "T123", AgentID: "U123",
		ExternalUserID: "U456", ChatID: "C123", ThreadTS: "1700000100.000100", TextContent: "今日摘要",
	})
	if err != nil || !result.BindingRequired || repo.account.ID != 0 || len(repo.turns) != 0 {
		t.Fatalf("Unbound Slack user was admitted: result=%+v, err=%v", result, err)
	}
}

func TestReceiveSlackMessageRejectsUnauthorizedUser(t *testing.T) {
	repo := newFakeAgentConversationRepository()
	slackSender := &fakeSlackSender{}
	svc := NewAgentConversationService(
		repo,
		WithAgentConversationSlackSender(slackSender),
		WithAgentConversationSlackAllowedUsers([]string{"U_OWNER"}),
		WithAgentConversationInlineProcessing(true),
	)

	res, err := svc.ReceiveSlackMessage(context.Background(), ReceiveWeChatWorkAppMessageInput{
		Provider:          domain.AgentProviderSlack,
		ProviderMessageID: "slack:C_HUB:1700000200.000100",
		CorpID:            "T_TEAM",
		AgentID:           "U_BOT",
		ExternalUserID:    "U_STRANGER",
		ChatID:            "C_HUB",
		ChatType:          "group",
		ThreadTS:          "1700000200.000100",
		MsgType:           "text",
		TextContent:       "hello",
	})
	if err != nil {
		t.Fatalf("ReceiveSlackMessage: %v", err)
	}
	if !res.BindingRequired {
		t.Fatalf("expected BindingRequired=true for unauthorized user")
	}
	if res.Reply == "" || repo.inbound.ID != 0 {
		t.Fatalf("expected rejection before queueing, got %+v", res)
	}
}

func TestNotificationWorkerProcessesSlackProactiveJob(t *testing.T) {
	now := time.Date(2026, 11, 30, 8, 30, 0, 0, time.UTC)
	store := &fakeNotificationWorkerStore{
		jobs: []domain.NotificationJob{
			{
				ID:          101,
				UserID:      1,
				Status:      domain.NotificationJobStatusQueued,
				Channel:     domain.NotificationChannelSlack,
				Payload:     domain.NotificationPayload{"content": "新文章告警：Go 1.26 发布", "channel": "C_FEED", "thread_ts": "1700000300.000100"},
				MaxAttempts: 3,
				LockedBy:    "worker-1",
			},
		},
	}
	slackSender := &fakeSlackSender{}
	worker := NewNotificationWorkerService(
		store,
		nil,
		WithNotificationWorkerSlackSender(slackSender),
		WithNotificationWorkerSlackDefaultChannel("C_DEFAULT"),
		WithNotificationWorkerNow(func() time.Time { return now }),
	)

	res, err := worker.RunOnce(context.Background(), RunNotificationWorkerOnceInput{WorkerID: "worker-1", Limit: 10})
	if err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	if res.SucceededCount != 1 || res.FailedCount != 0 {
		t.Fatalf("unexpected worker result: %+v", res)
	}
	sent := slackSender.snapshot()
	if len(sent) != 1 || sent[0].Channel != "C_FEED" || !strings.Contains(sent[0].Text, "Go 1.26") {
		t.Fatalf("unexpected slack notification: %+v", sent)
	}
}
