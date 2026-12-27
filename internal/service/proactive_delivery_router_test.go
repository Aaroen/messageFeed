package service

import (
	"context"
	"errors"
	"strings"
	"testing"

	"messagefeed/internal/domain"
	"messagefeed/internal/notifier"
)

type stubProactivePrefReader struct {
	prefs map[int64]domain.AgentNotificationPreference
}

func (s *stubProactivePrefReader) GetAgentNotificationPreference(_ context.Context, userID int64) (domain.AgentNotificationPreference, error) {
	if p, ok := s.prefs[userID]; ok {
		return p, nil
	}
	return domain.AgentNotificationPreference{}, domain.ErrNotFound
}

type stubRouterSlackSender struct {
	msgs         []notifier.SlackMessage
	err          error
	userDefaults map[int64]string
}

func (s *stubRouterSlackSender) PostMessage(_ context.Context, _ int64, msg notifier.SlackMessage) (notifier.SlackSendResult, error) {
	s.msgs = append(s.msgs, msg)
	if s.err != nil {
		return notifier.SlackSendResult{}, s.err
	}
	return notifier.SlackSendResult{TS: "1798335052.123456"}, nil
}

func (s *stubRouterSlackSender) DefaultChannelForUser(_ context.Context, userID int64) (string, error) {
	if s.userDefaults == nil {
		return "", nil
	}
	return s.userDefaults[userID], nil
}

func TestProactiveDeliveryRouter_RespectsUserDefaultSlackAndNoFallback(t *testing.T) {
	slack := &stubRouterSlackSender{userDefaults: map[int64]string{1: "D0CN12BE4QZ"}}
	wechat := &fakeWeChatProactiveSender{}
	router := NewProactiveDeliveryRouter(ProactiveDeliveryRouterOptions{
		PreferenceReader: &stubProactivePrefReader{
			prefs: map[int64]domain.AgentNotificationPreference{
				1: {
					UserID:              1,
					DefaultPushChannel:  domain.AgentPushChannelSlack,
					FallbackPushChannel: domain.AgentPushFallbackNone,
				},
			},
		},
		SlackSender:  slack,
		WeChatSender: wechat,
		OwnerChecker: ownerCheckerFor(1),
	})

	blocks := BuildEventWatchSlackBlocks("OpenAI 发布新模型", "✅ 官方确认", "初筛 90 分", "**核心变化**：上下文扩展至 1M", []string{"https://openai.com/blog"})
	res, err := router.Deliver(context.Background(), ProactiveDeliveryRequest{
		UserID:         1,
		IdempotencyKey: "event-watch:1:v1",
		Text:           "OpenAI 发布新模型",
		SlackBlocks:    blocks,
	})
	if err != nil {
		t.Fatalf("expected slack delivery to succeed, got %v", err)
	}
	if res.Channel != domain.AgentPushChannelSlack || res.Target != "D0CN12BE4QZ" {
		t.Fatalf("unexpected delivery result: %+v", res)
	}
	if len(slack.msgs) != 1 || len(slack.msgs[0].Blocks) == 0 {
		t.Fatalf("expected 1 slack block kit message, got %+v", slack.msgs)
	}
	if len(wechat.messages) != 0 {
		t.Fatalf("expected zero wechat sends, got %d", len(wechat.messages))
	}
}

func TestProactiveDeliveryRouter_WeChatPrepareFailedFallbackControlled(t *testing.T) {
	slack := &stubRouterSlackSender{userDefaults: map[int64]string{1: "D0CN12BE4QZ"}}
	wechat := &fakeWeChatProactiveSender{
		err: errors.New("wechat send rejected code=0 ret=-2 msg=prepare failed"),
	}

	// 1. fallback=slack 时，prepare failed 自动回落到 Slack
	routerWithFallback := NewProactiveDeliveryRouter(ProactiveDeliveryRouterOptions{
		PreferenceReader: &stubProactivePrefReader{
			prefs: map[int64]domain.AgentNotificationPreference{
				1: {
					UserID:              1,
					DefaultPushChannel:  domain.AgentPushChannelWeChatILink,
					FallbackPushChannel: domain.AgentPushChannelSlack,
				},
			},
		},
		SlackSender:  slack,
		WeChatSender: wechat,
		OwnerChecker: ownerCheckerFor(1),
	})
	res, err := routerWithFallback.Deliver(context.Background(), ProactiveDeliveryRequest{
		UserID: 1,
		Text:   "测试快报",
	})
	if err != nil {
		t.Fatalf("expected fallback to slack to succeed, got %v", err)
	}
	if !res.UsedFallback || res.Channel != domain.AgentPushChannelSlack {
		t.Fatalf("expected fallback result on slack, got %+v", res)
	}
	if !strings.Contains(res.PrimaryError, "prepare failed") {
		t.Fatalf("expected primary error recorded, got %q", res.PrimaryError)
	}

	// 2. fallback=none 时，严禁回退 Slack
	slack.msgs = nil
	routerNoFallback := NewProactiveDeliveryRouter(ProactiveDeliveryRouterOptions{
		PreferenceReader: &stubProactivePrefReader{
			prefs: map[int64]domain.AgentNotificationPreference{
				1: {
					UserID:              1,
					DefaultPushChannel:  domain.AgentPushChannelWeChatILink,
					FallbackPushChannel: domain.AgentPushFallbackNone,
				},
			},
		},
		SlackSender:  slack,
		WeChatSender: wechat,
		OwnerChecker: ownerCheckerFor(1),
	})
	_, err = routerNoFallback.Deliver(context.Background(), ProactiveDeliveryRequest{
		UserID: 1,
		Text:   "测试快报",
	})
	if err == nil {
		t.Fatalf("expected error when fallback=none")
	}
	if len(slack.msgs) != 0 {
		t.Fatalf("expected no slack sends when fallback=none, got %d", len(slack.msgs))
	}
}

func TestShouldFallbackWeChatToSlack_CoversPrepareFailed(t *testing.T) {
	cases := []error{
		ErrWeChatUnavailable,
		ErrWeChatNotBound,
		ErrWeChatSendRejected,
		errors.New("wechat send rejected code=0 ret=-2 msg=prepare failed"),
	}
	for _, tc := range cases {
		if !shouldFallbackWeChatToSlack(tc) {
			t.Fatalf("expected fallback true for %v", tc)
		}
	}
}
