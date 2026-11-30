package service

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	slackchannel "messagefeed/internal/channel/slack"
	"messagefeed/internal/domain"
	"messagefeed/internal/llm"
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

func TestReceiveSlackEventRepliesInThreadAndDeduplicates(t *testing.T) {
	now := time.Date(2026, 11, 30, 8, 0, 0, 0, time.UTC)
	repo := newFakeAgentConversationRepository()
	slackSender := &fakeSlackSender{}
	llmClient := &fakeAgentConversationLLM{
		response: llm.ChatResponse{
			Provider: "openai",
			Model:    "gpt-test",
			Content:  "今日摘要已生成。",
		},
	}

	svc := NewAgentConversationService(
		repo,
		WithAgentConversationLLM(llmClient),
		WithAgentConversationSlackSender(slackSender),
		WithAgentConversationSlackAllowedUsers([]string{"U_OWNER"}),
		WithAgentConversationInlineProcessing(true),
		WithAgentConversationNow(func() time.Time { return now }),
	)

	event := slackchannel.InboundEvent{
		EventID:        "Ev001",
		TeamID:         "T_TEAM",
		BotUserID:      "U_BOT",
		ExternalUserID: "U_OWNER",
		ChannelID:      "C_HUB",
		ChatType:       "group",
		ThreadTS:       "1700000100.000100",
		MessageTS:      "1700000100.000100",
		Text:           "给我今天的新闻摘要",
		EventType:      "app_mention",
	}

	if err := svc.ReceiveSlackEvent(context.Background(), event); err != nil {
		t.Fatalf("ReceiveSlackEvent: %v", err)
	}
	// 相同 channel + ts 重复事件应被幂等忽略
	if err := svc.ReceiveSlackEvent(context.Background(), event); err != nil {
		t.Fatalf("duplicate ReceiveSlackEvent: %v", err)
	}

	sent := slackSender.snapshot()
	if len(sent) == 0 {
		t.Fatalf("expected at least one slack reply")
	}
	last := sent[len(sent)-1]
	if last.Channel != "C_HUB" || last.ThreadTS != "1700000100.000100" {
		t.Fatalf("expected reply in thread C_HUB/1700000100.000100, got %+v", last)
	}
	if !strings.Contains(last.Text, "今日摘要已生成") {
		t.Fatalf("unexpected reply text: %q", last.Text)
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
	sent := slackSender.snapshot()
	if len(sent) != 1 || sent[0].ThreadTS != "1700000200.000100" {
		t.Fatalf("expected 1 rejection message in thread, got %+v", sent)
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
	if len(sent) != 1 || sent[0].Channel != "C_FEED" || sent[0].ThreadTS != "1700000300.000100" || !strings.Contains(sent[0].Text, "Go 1.26") {
		t.Fatalf("unexpected slack notification: %+v", sent)
	}
}
