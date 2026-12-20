package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	wechatchannel "messagefeed/internal/channel/wechat"
	"messagefeed/internal/domain"
	"messagefeed/internal/llm"
	"messagefeed/internal/notifier"
)

type fakeWeChatILinkSender struct {
	mu           sync.Mutex
	textCalls    []fakeWeChatSendCall
	proactive    []fakeWeChatProactiveCall
	typingCalls  []fakeWeChatTypingCall
	downloadData []byte
	downloadMime string
	downloadErr  error
	sendErr      error
	proactiveErr error
}

type fakeWeChatSendCall struct {
	ToUserID string
	Key      string
	Text     string
}

type fakeWeChatProactiveCall struct {
	UserID   int64
	ToUserID string
	Key      string
	Text     string
}

type fakeWeChatTypingCall struct {
	ToUserID string
	Start    bool
}

func (f *fakeWeChatILinkSender) SendText(_ context.Context, userID int64, toUserID, key, text string) (notifier.ChannelSendResult, int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.textCalls = append(f.textCalls, fakeWeChatSendCall{ToUserID: toUserID, Key: key, Text: text})
	if f.sendErr != nil {
		return notifier.ChannelSendResult{}, 0, f.sendErr
	}
	return notifier.ChannelSendResult{MessageID: "wx-msg-1"}, 1, nil
}

func (f *fakeWeChatILinkSender) SendProactive(_ context.Context, userID int64, toUserID, key, text string) (notifier.ChannelSendResult, int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.proactive = append(f.proactive, fakeWeChatProactiveCall{UserID: userID, ToUserID: toUserID, Key: key, Text: text})
	if f.proactiveErr != nil {
		return notifier.ChannelSendResult{}, 0, f.proactiveErr
	}
	return notifier.ChannelSendResult{MessageID: "wx-proactive-1"}, 1, nil
}

func (f *fakeWeChatILinkSender) SendTyping(_ context.Context, _ int64, toUserID string, start bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.typingCalls = append(f.typingCalls, fakeWeChatTypingCall{ToUserID: toUserID, Start: start})
}

func (f *fakeWeChatILinkSender) DownloadInboundMedia(_ context.Context, _ int64, _ wechatchannel.RawMessageItem) ([]byte, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.downloadErr != nil {
		return nil, "", f.downloadErr
	}
	return f.downloadData, f.downloadMime, nil
}

func (f *fakeWeChatILinkSender) snapshot() ([]fakeWeChatSendCall, []fakeWeChatProactiveCall, []fakeWeChatTypingCall) {
	f.mu.Lock()
	defer f.mu.Unlock()
	tc := append([]fakeWeChatSendCall(nil), f.textCalls...)
	pc := append([]fakeWeChatProactiveCall(nil), f.proactive...)
	ty := append([]fakeWeChatTypingCall(nil), f.typingCalls...)
	return tc, pc, ty
}

func makeTinyPNGBytes(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{R: 12, G: 120, B: 220, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buf.Bytes()
}

func TestReceiveWeChatEventCoalescingImageQuoteAndReply(t *testing.T) {
	prevIdle, prevMax := wechatCoalesceIdleWindow, wechatCoalesceMaxWindow
	wechatCoalesceIdleWindow = 60 * time.Millisecond
	wechatCoalesceMaxWindow = 250 * time.Millisecond
	defer func() {
		wechatCoalesceIdleWindow = prevIdle
		wechatCoalesceMaxWindow = prevMax
	}()

	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	repo := &fakeSlackAgentRepo{fakeAgentConversationRepository: newFakeAgentConversationRepository()}
	sender := &fakeWeChatILinkSender{
		downloadData: makeTinyPNGBytes(t),
		downloadMime: "image/png",
	}
	uploadDir := t.TempDir()
	svc := NewAgentConversationService(
		repo,
		WithAgentConversationWeChatILinkSender(sender),
		WithAgentConversationUploadDir(uploadDir),
		WithAgentConversationNow(func() time.Time { return now }),
		WithAgentConversationInlineProcessing(true),
		WithAgentConversationDirectReAct(true),
		WithAgentConversationLLM(&directReActSpyLLM{}),
	)

	err := svc.ReceiveWeChatEvent(context.Background(), WeChatInboundDispatch{
		UserID: 1,
		Event: wechatchannel.InboundEvent{
			ExternalUserID: "wx_owner@im.wechat",
			MessageID:      "wx-m1",
			Text:           "第一句问题",
			Media: []wechatchannel.InboundMediaItem{
				{ItemType: wechatchannel.ItemTypeImage, Raw: wechatchannel.RawMessageItem{Type: wechatchannel.ItemTypeImage}},
			},
		},
		QuotedText:  "历史新闻摘要",
		HasQuoteRef: true,
	})
	if err != nil {
		t.Fatalf("first ReceiveWeChatEvent: %v", err)
	}

	err = svc.ReceiveWeChatEvent(context.Background(), WeChatInboundDispatch{
		UserID: 1,
		Event: wechatchannel.InboundEvent{
			ExternalUserID: "wx_owner@im.wechat",
			MessageID:      "wx-m2",
			Text:           "第二句补充",
		},
	})
	if err != nil {
		t.Fatalf("second ReceiveWeChatEvent: %v", err)
	}

	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		tc, _, ty := sender.snapshot()
		hasStop := false
		for _, item := range ty {
			if !item.Start {
				hasStop = true
			}
		}
		if len(tc) >= 1 && hasStop {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}

	tc, _, ty := sender.snapshot()
	if len(tc) != 1 {
		t.Fatalf("expected 1 coalesced reply via SendText, got %d (%+v)", len(tc), tc)
	}
	if tc[0].ToUserID != "wx_owner@im.wechat" || tc[0].Text == "" {
		t.Fatalf("unexpected reply call: %+v", tc[0])
	}
	var hasStart, hasStop bool
	for _, item := range ty {
		if item.Start {
			hasStart = true
		} else {
			hasStop = true
		}
	}
	if !hasStart || !hasStop {
		t.Fatalf("expected both typing start and typing stop, got %+v", ty)
	}
	if repo.session.ChannelSessionKey != primaryAgentSessionKey(1) {
		t.Fatalf("expected unified primary session %q, got %q", primaryAgentSessionKey(1), repo.session.ChannelSessionKey)
	}
	if len(repo.turns) != 1 {
		t.Fatalf("expected 2 burst messages coalesced into 1 turn, got %d", len(repo.turns))
	}
	if !strings.Contains(repo.inbound.TextContent, "[引用消息]\n历史新闻摘要") ||
		!strings.Contains(repo.inbound.TextContent, "第一句问题") ||
		!strings.Contains(repo.inbound.TextContent, "第二句补充") {
		t.Fatalf("unexpected merged inbound text: %q", repo.inbound.TextContent)
	}
	imgs, _ := repo.inbound.Payload["images"].([]domain.AgentImageRef)
	if len(imgs) != 1 || !strings.HasPrefix(imgs[0].URL, "/api/v1/agent/uploads/") {
		t.Fatalf("expected persisted inbound image ref in payload, got %#v", repo.inbound.Payload["images"])
	}
}

func TestWeChatILinkPushAndSlackFallbackAcrossAllDeliveryPaths(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 30, 0, 0, time.UTC)

	t.Run("notification_send tool direct and fallback", func(t *testing.T) {
		repo := newFakeAgentConversationRepository()
		wechat := &fakeWeChatILinkSender{}
		slack := &fakeSlackSender{}
		svc := NewAgentConversationService(
			repo,
			WithAgentConversationOwnerChecker(ownerCheckerFor(1)),
			WithAgentConversationWeChatILinkSender(wechat),
			WithAgentConversationSlackSender(slack),
			WithAgentConversationSlackDefaultChannel("C_FALLBACK"),
			WithAgentConversationNow(func() time.Time { return now }),
		)

		res, err := svc.executeNotificationSend(context.Background(), ExecuteInternalToolInput{
			UserID:   1,
			TurnID:   90,
			Provider: domain.AgentProviderWeb,
		}, `{"channel":"wechat_ilink","title":"早报","message":"今日要点"}`)
		if err != nil || !res.OK {
			t.Fatalf("direct executeNotificationSend failed: res=%+v err=%v", res, err)
		}
		_, pc, _ := wechat.snapshot()
		if len(pc) != 1 || len(slack.snapshot()) != 0 {
			t.Fatalf("expected direct wechat send without slack fallback: wechat=%d slack=%d", len(pc), len(slack.snapshot()))
		}

		wechat.proactiveErr = ErrWeChatUnavailable
		res2, err := svc.executeNotificationSend(context.Background(), ExecuteInternalToolInput{
			UserID:   1,
			TurnID:   91,
			Provider: domain.AgentProviderWeb,
		}, `{"channel":"wechat_ilink","title":"晚报","message":"回退内容"}`)
		if err != nil || !res2.OK {
			t.Fatalf("fallback executeNotificationSend failed: res=%+v err=%v", res2, err)
		}
		if len(slack.snapshot()) != 1 || res2.StructuredContent["fallback_channel"] != "slack" {
			t.Fatalf("expected slack fallback, got slack=%+v structured=%+v", slack.snapshot(), res2.StructuredContent)
		}

		// Ambiguous / invalid-arg error must NOT duplicate-send to Slack when WeChat channel itself is active
		wechat.proactiveErr = errors.New("wechat send rejected code=0 ret=-3 msg=invalid arguments")
		res3, err := svc.executeNotificationSend(context.Background(), ExecuteInternalToolInput{
			UserID:   1,
			TurnID:   92,
			Provider: domain.AgentProviderWeb,
		}, `{"channel":"wechat_ilink","title":"晚报","message":"不应回落"}`)
		if err != nil || res3.OK {
			t.Fatalf("expected OK=false without silent slack duplicate on ret=-3, got res=%+v err=%v", res3, err)
		}
		if len(slack.snapshot()) != 1 {
			t.Fatalf("expected NO additional slack fallback on non-unavailable error, got %d", len(slack.snapshot()))
		}

		// Same-channel guard: interactive WeChat turns must NOT send a duplicate notification_send(wechat_ilink)
		wechat.proactiveErr = nil
		_, pcBefore, _ := wechat.snapshot()
		res4, err := svc.executeNotificationSend(context.Background(), ExecuteInternalToolInput{
			UserID:         1,
			TurnID:         93,
			Provider:       domain.AgentProviderWeChatILink,
			ExternalUserID: "wx_owner@im.wechat",
		}, `{"channel":"wechat_ilink","message":"重复测试"}`)
		if err != nil || !res4.OK || res4.StructuredContent["skipped_same_channel"] != true {
			t.Fatalf("expected same-channel notification_send to skip cleanly, got res=%+v err=%v", res4, err)
		}
		_, pcAfter, _ := wechat.snapshot()
		if len(pcAfter) != len(pcBefore) {
			t.Fatalf("expected 0 extra SendProactive calls during wechat_ilink interactive turn, before=%d after=%d", len(pcBefore), len(pcAfter))
		}
	})

	t.Run("proactive executeRule direct and fallback", func(t *testing.T) {
		shanghai, _ := time.LoadLocation("Asia/Shanghai")
		runNow := time.Date(2026, 12, 18, 12, 0, 0, 0, shanghai).UTC()
		store := newFakeProactiveStore(domain.AgentNotificationPreference{UserID: 1, QuietHoursEnabled: false})
		dueAt := runNow.Add(-time.Minute)
		rule, _ := store.CreateAgentProactiveRule(context.Background(), domain.AgentProactiveRule{
			UserID:        1,
			Name:          "微信简报",
			RuleType:      domain.AgentProactiveRuleTypeDailyDigest,
			TriggerKind:   domain.AgentProactiveTriggerSchedule,
			ScheduleCron:  "every:1h",
			Timezone:      "Asia/Shanghai",
			TargetChannel: domain.AgentProviderWeChatILink,
			Enabled:       true,
			NextRunAt:     &dueAt,
		})
		runner := &fakeProactiveTurnRunner{
			result: ProactivePrimaryTurnResult{TurnID: 77, Reply: "今日重要动态汇总"},
		}
		wechat := &fakeWeChatILinkSender{}
		slack := &fakeSlackSender{}
		svc := NewAgentProactiveService(AgentProactiveServiceOptions{
			OwnerChecker:        ownerCheckerFor(1),
			Store:               store,
			Conversation:        runner,
			WeChatSender:        wechat,
			SlackSender:         slack,
			SlackDefaultChannel: "C_PROACTIVE_FB",
			Now:                 func() time.Time { return runNow },
		})

		run := svc.executeRule(context.Background(), rule, "schedule", nil, false)
		if run.Status != domain.AgentProactiveRunStatusPushed || run.SlackChannel != domain.AgentProviderWeChatILink {
			t.Fatalf("expected pushed via wechat_ilink, got run=%+v", run)
		}
		_, pc, _ := wechat.snapshot()
		if len(pc) != 1 || len(slack.snapshot()) != 0 {
			t.Fatalf("unexpected proactive calls: wechat=%d slack=%d", len(pc), len(slack.snapshot()))
		}

		wechat.proactiveErr = ErrWeChatUnavailable
		run2 := svc.executeRule(context.Background(), rule, "manual", nil, false)
		if run2.Status != domain.AgentProactiveRunStatusPushed || run2.SlackChannel != "C_PROACTIVE_FB" || len(slack.snapshot()) != 1 {
			t.Fatalf("expected slack fallback on proactive rule, got run=%+v slack=%+v", run2, slack.snapshot())
		}
	})

	t.Run("notification worker direct and fallback", func(t *testing.T) {
		store := &fakeNotificationWorkerStore{
			jobs: []domain.NotificationJob{
				{
					ID:          1,
					UserID:      1,
					Status:      domain.NotificationJobStatusQueued,
					Channel:     domain.NotificationChannelWeChatILink,
					DedupeKey:   "d-1",
					Payload:     domain.NotificationPayload{"content": "微信工作流告警"},
					ScheduledAt: now.Add(-time.Minute),
					MaxAttempts: 2,
					LockedBy:    "worker-1",
				},
				{
					ID:          2,
					UserID:      1,
					Status:      domain.NotificationJobStatusQueued,
					Channel:     domain.NotificationChannelWeChatILink,
					DedupeKey:   "d-2",
					Payload:     domain.NotificationPayload{"content": "微信不可用测试"},
					ScheduledAt: now.Add(-time.Minute),
					MaxAttempts: 2,
					LockedBy:    "worker-1",
				},
			},
		}
		wechat := &fakeWeChatILinkSender{}
		slack := &fakeSlackSender{}
		worker := NewNotificationWorkerService(
			store,
			nil,
			WithNotificationWorkerOwnerChecker(ownerCheckerFor(1)),
			WithNotificationWorkerWeChatILinkSender(wechat),
			WithNotificationWorkerSlackSender(slack),
			WithNotificationWorkerSlackDefaultChannel("C_WORKER_FB"),
			WithNotificationWorkerNow(func() time.Time { return now }),
		)

		res, err := worker.RunOnce(context.Background(), RunNotificationWorkerOnceInput{WorkerID: "worker-1", Limit: 1})
		if err != nil || res.SucceededCount != 1 {
			t.Fatalf("first RunOnce failed: res=%+v err=%v", res, err)
		}
		if len(store.deliveries) != 1 || store.deliveries[0].Channel != domain.NotificationChannelWeChatILink {
			t.Fatalf("expected wechat_ilink delivery recorded, got %+v", store.deliveries)
		}

		wechat.proactiveErr = ErrWeChatUnavailable
		res2, err := worker.RunOnce(context.Background(), RunNotificationWorkerOnceInput{WorkerID: "worker-1", Limit: 1})
		if err != nil || res2.SucceededCount != 1 {
			t.Fatalf("fallback RunOnce failed: res=%+v err=%v", res2, err)
		}
		if len(store.deliveries) != 2 || store.deliveries[1].Channel != domain.NotificationChannelSlack || len(slack.snapshot()) != 1 {
			t.Fatalf("expected slack fallback delivery recorded, got deliveries=%+v slack=%+v", store.deliveries, slack.snapshot())
		}
	})
}

func TestWeChatTypingKeepaliveRenewsAndStops(t *testing.T) {
	prevInterval := wechatTypingRenewInterval
	wechatTypingRenewInterval = 30 * time.Millisecond
	defer func() { wechatTypingRenewInterval = prevInterval }()

	sender := &fakeWeChatILinkSender{}
	svc := &AgentConversationService{wechatILinkSender: sender}

	stop := svc.startWeChatTypingKeepalive(context.Background(), 1, "owner@im.wechat")
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		_, _, ty := sender.snapshot()
		if len(ty) >= 3 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	stop()

	_, _, beforeCount := sender.snapshot()
	if len(beforeCount) < 3 {
		t.Fatalf("expected keepalive to fire multiple Start:true typing calls, got %d", len(beforeCount))
	}
	for _, call := range beforeCount {
		if !call.Start || call.ToUserID != "owner@im.wechat" {
			t.Fatalf("unexpected typing call: %+v", call)
		}
	}

	time.Sleep(80 * time.Millisecond)
	_, _, afterStop := sender.snapshot()
	if len(afterStop) != len(beforeCount) {
		t.Fatalf("expected no typing calls after stop, before=%d after=%d", len(beforeCount), len(afterStop))
	}
}

type blockingThenSynthesizingLLM struct {
	mu          sync.Mutex
	calls       int
	startedCh   chan struct{}
	canceledCh  chan struct{}
	lastPrompts []string
}

func (l *blockingThenSynthesizingLLM) Chat(ctx context.Context, req llm.ChatRequest) (llm.ChatResponse, error) {
	l.mu.Lock()
	l.calls++
	callNum := l.calls
	var userMsgs []string
	for _, m := range req.Messages {
		if m.Role == "user" {
			userMsgs = append(userMsgs, m.Content)
		}
	}
	l.lastPrompts = append(l.lastPrompts, strings.Join(userMsgs, "\n"))
	l.mu.Unlock()

	if callNum == 1 {
		select {
		case l.startedCh <- struct{}{}:
		default:
		}
		<-ctx.Done()
		select {
		case l.canceledCh <- struct{}{}:
		default:
		}
		return llm.ChatResponse{}, ctx.Err()
	}
	return llm.ChatResponse{Content: "综合回复：NVDA、AAPL、MSFT PE 数据如下"}, nil
}

func TestWeChatInFlightSteerCancelsOldTurnAndSendsSingleSynthesizedReply(t *testing.T) {
	prevIdle, prevMax, prevTyping := wechatCoalesceIdleWindow, wechatCoalesceMaxWindow, wechatTypingRenewInterval
	wechatCoalesceIdleWindow = 50 * time.Millisecond
	wechatCoalesceMaxWindow = 200 * time.Millisecond
	wechatTypingRenewInterval = 50 * time.Millisecond
	defer func() {
		wechatCoalesceIdleWindow = prevIdle
		wechatCoalesceMaxWindow = prevMax
		wechatTypingRenewInterval = prevTyping
	}()

	repo := &fakeSlackAgentRepo{fakeAgentConversationRepository: newFakeAgentConversationRepository()}
	sender := &fakeWeChatILinkSender{}
	fakeLLM := &blockingThenSynthesizingLLM{
		startedCh:  make(chan struct{}, 1),
		canceledCh: make(chan struct{}, 1),
	}
	svc := NewAgentConversationService(
		repo,
		WithAgentConversationWeChatILinkSender(sender),
		WithAgentConversationInlineProcessing(true),
		WithAgentConversationDirectReAct(true),
		WithAgentConversationLLM(fakeLLM),
	)

	if err := svc.ReceiveWeChatEvent(context.Background(), WeChatInboundDispatch{
		UserID: 1,
		Event: wechatchannel.InboundEvent{
			ExternalUserID: "wx_owner@im.wechat",
			MessageID:      "steer-m1",
			Text:           "查英伟达股价",
		},
	}); err != nil {
		t.Fatalf("first ReceiveWeChatEvent: %v", err)
	}

	select {
	case <-fakeLLM.startedCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for Turn 1 to enter LLM")
	}

	// User sends follow-up steer message BEFORE Turn 1 replies!
	if err := svc.ReceiveWeChatEvent(context.Background(), WeChatInboundDispatch{
		UserID: 1,
		Event: wechatchannel.InboundEvent{
			ExternalUserID: "wx_owner@im.wechat",
			MessageID:      "steer-m2",
			Text:           "顺便加上苹果和微软，只看PE",
		},
	}); err != nil {
		t.Fatalf("second ReceiveWeChatEvent: %v", err)
	}

	select {
	case <-fakeLLM.canceledCh:
	case <-time.After(2 * time.Second):
		t.Fatal("expected Turn 1 context to be canceled by in-flight steer")
	}

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		tc, _, ty := sender.snapshot()
		hasStop := false
		for _, item := range ty {
			if !item.Start {
				hasStop = true
			}
		}
		if len(tc) >= 1 && hasStop {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	// Allow any stray background goroutine a brief moment so duplicate sends would show up
	time.Sleep(80 * time.Millisecond)

	tc, _, ty := sender.snapshot()
	if len(tc) != 1 {
		t.Fatalf("expected EXACTLY 1 synthesized reply, got %d (%+v)", len(tc), tc)
	}
	if !strings.Contains(tc[0].Text, "综合回复：NVDA、AAPL、MSFT PE 数据如下") {
		t.Fatalf("unexpected reply text: %q", tc[0].Text)
	}

	fakeLLM.mu.Lock()
	prompts := append([]string(nil), fakeLLM.lastPrompts...)
	fakeLLM.mu.Unlock()
	if len(prompts) != 2 {
		t.Fatalf("expected 2 LLM calls (1 canceled, 1 synthesized), got %d", len(prompts))
	}
	if !strings.Contains(prompts[1], "查英伟达股价") || !strings.Contains(prompts[1], "顺便加上苹果和微软，只看PE") {
		t.Fatalf("Turn 2 prompt missing combined steer messages: %q", prompts[1])
	}

	stopCount := 0
	for _, item := range ty {
		if !item.Start {
			stopCount++
		}
	}
	if stopCount != 1 {
		t.Fatalf("expected typing stop exactly once at final reply, got %d", stopCount)
	}
}

func TestWeChatPreDeliverySteerSuppressesStaleReply(t *testing.T) {
	sender := &fakeWeChatILinkSender{}
	svc := &AgentConversationService{
		wechatILinkSender: sender,
		wechatPending: map[string]*wechatPendingConversation{
			wechatPendingKey(1, "wx_owner@im.wechat"): {
				UserID:       1,
				ExtID:        "wx_owner@im.wechat",
				Generation:   2,
				ActiveTurnID: 0,
				Flushed:      false,
			},
		},
		wechatSuperseded: map[int64]bool{1: true},
	}

	_, count, err := svc.sendWeChatILinkReply(context.Background(), 1, "wx_owner@im.wechat", 1, "过时的旧回复")
	if err != nil || count != 0 {
		t.Fatalf("expected suppressed stale reply, got count=%d err=%v", count, err)
	}
	tc, _, ty := sender.snapshot()
	if len(tc) != 0 || len(ty) != 0 {
		t.Fatalf("expected 0 sends and 0 typing stops for stale turn, got tc=%+v ty=%+v", tc, ty)
	}
	_ = fmt.Sprintf("verified")
}

func TestWeChatAtomicClaimPreventsRemergingDuringSendText(t *testing.T) {
	sender := &fakeWeChatILinkSender{}
	svc := &AgentConversationService{
		wechatILinkSender: sender,
		wechatPending: map[string]*wechatPendingConversation{
			wechatPendingKey(1, "wx_owner@im.wechat"): {
				UserID:       1,
				ExtID:        "wx_owner@im.wechat",
				Generation:   1,
				FirstMsgID:   "m1",
				LastMsgID:    "m1",
				Parts:        []string{"上一条已经发出的请求"},
				ActiveTurnID: 101,
				Flushed:      true,
			},
		},
		wechatSuperseded: map[int64]bool{},
	}

	if !svc.claimWeChatTurnDelivery(1, "wx_owner@im.wechat", 101) {
		t.Fatal("expected turn 101 to claim delivery atomically")
	}
	if svc.hasActiveWeChatPending(1, "wx_owner@im.wechat") {
		t.Fatal("expected wechatPending to be cleared before SendText network call")
	}

	prevIdle, prevMax := wechatCoalesceIdleWindow, wechatCoalesceMaxWindow
	wechatCoalesceIdleWindow = 500 * time.Millisecond
	wechatCoalesceMaxWindow = time.Second
	defer func() {
		wechatCoalesceIdleWindow = prevIdle
		wechatCoalesceMaxWindow = prevMax
	}()

	svc.enqueueCoalescedWeChatBurst(1, "wx_owner@im.wechat", "m2", "新的第二轮请求", nil)
	svc.wechatBurstMu.Lock()
	cur := svc.wechatPending[wechatPendingKey(1, "wx_owner@im.wechat")]
	var gotParts []string
	if cur != nil {
		gotParts = append([]string(nil), cur.Parts...)
		if cur.Timer != nil {
			cur.Timer.Stop()
		}
	}
	svc.wechatBurstMu.Unlock()

	if len(gotParts) != 1 || gotParts[0] != "新的第二轮请求" {
		t.Fatalf("expected clean new cycle without previous turn parts, got %+v", gotParts)
	}
}

func TestWeChatLivePiSteeringWithoutCancelingTurn(t *testing.T) {
	prevSteer := wechatSteerDebounceWindow
	wechatSteerDebounceWindow = 25 * time.Millisecond
	defer func() { wechatSteerDebounceWindow = prevSteer }()

	var (
		mu          sync.Mutex
		steerCalls  []AgentPiSteerRequest
		steerStatus = "steered"
	)
	steerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/sessions/steer" {
			http.NotFound(w, r)
			return
		}
		var req AgentPiSteerRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		mu.Lock()
		steerCalls = append(steerCalls, req)
		st := steerStatus
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(AgentPiSteerResult{Status: st, TurnID: 201})
	}))
	defer steerSrv.Close()

	repo := &fakeSlackAgentRepo{fakeAgentConversationRepository: newFakeAgentConversationRepository()}
	sender := &fakeWeChatILinkSender{}
	svc := NewAgentConversationService(
		repo,
		WithAgentConversationPiEngine("pi", NewAgentPiClient(AgentPiClientOptions{BaseURL: steerSrv.URL, InternalToken: "tok", Timeout: 5 * time.Second}), nil),
		WithAgentConversationWeChatILinkSender(sender),
	)
	svc.wechatPending = map[string]*wechatPendingConversation{
		wechatPendingKey(1, "wx_owner@im.wechat"): {
			UserID:       1,
			ExtID:        "wx_owner@im.wechat",
			Generation:   1,
			FirstMsgID:   "m1",
			LastMsgID:    "m1",
			Parts:        []string{"查一下市场"},
			ActiveTurnID: 201,
			Flushed:      true,
		},
	}
	svc.wechatSuperseded = map[int64]bool{}

	// 连发两条追问应合并成一次 live steer，且不取消 turn 201
	svc.enqueueCoalescedWeChatBurst(1, "wx_owner@im.wechat", "m2", "加上恒生科技", nil)
	svc.enqueueCoalescedWeChatBurst(1, "wx_owner@im.wechat", "m3", "市场和新闻分开发", nil)
	time.Sleep(150 * time.Millisecond)

	if svc.isWeChatTurnSuperseded(201) {
		t.Fatal("live pi steer must NOT supersede/cancel active turn 201")
	}
	mu.Lock()
	gotCalls := append([]AgentPiSteerRequest(nil), steerCalls...)
	mu.Unlock()
	if len(gotCalls) != 1 {
		t.Fatalf("expected 1 coalesced steer call, got %d", len(gotCalls))
	}
	if !strings.Contains(gotCalls[0].Message, "加上恒生科技") || !strings.Contains(gotCalls[0].Message, "市场和新闻分开发") {
		t.Fatalf("unexpected steer message: %q", gotCalls[0].Message)
	}
	// Verify steer transcript entry recorded
	repo.mu.Lock()
	transcripts := append([]domain.AgentTranscriptEntry(nil), repo.transcripts...)
	repo.mu.Unlock()
	foundSteerTranscript := false
	for _, tr := range transcripts {
		if tr.TurnID == 201 && tr.Role == domain.AgentTranscriptRoleUser && strings.Contains(tr.Content, "加上恒生科技") {
			foundSteerTranscript = true
			break
		}
	}
	if !foundSteerTranscript {
		t.Fatalf("expected steer transcript entry appended for turn 201, got %+v", transcripts)
	}

	// Fallback when sidecar reports not_active: must enqueue new turn without dropping message
	mu.Lock()
	steerStatus = "not_active"
	mu.Unlock()
	svc.enqueueCoalescedWeChatBurst(1, "wx_owner@im.wechat", "m4", "补充一条新请求", nil)
	time.Sleep(150 * time.Millisecond)

	repo.mu.Lock()
	turns := append([]domain.AgentTurn(nil), repo.turns...)
	repo.mu.Unlock()
	if len(turns) == 0 {
		t.Fatal("expected fallback new turn enqueued when steer returned not_active")
	}
	lastTurn := turns[len(turns)-1]
	if !strings.Contains(lastTurn.InputText, "补充一条新请求") {
		t.Fatalf("expected fallback turn text to contain new request, got %q", lastTurn.InputText)
	}
}
