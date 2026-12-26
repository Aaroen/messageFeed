package service

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	slackchannel "messagefeed/internal/channel/slack"
	"messagefeed/internal/domain"
	"messagefeed/internal/notifier"
)

type fakeSlackSender struct {
	mu           sync.Mutex
	messages     []notifier.SlackMessage
	err          error
	downloadData []byte
	downloadMime string
	downloadErr  error
	downloads    []string
}

func (f *fakeSlackSender) PostMessage(_ context.Context, _ int64, message notifier.SlackMessage) (notifier.SlackSendResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.messages = append(f.messages, message)
	if f.err != nil {
		return notifier.SlackSendResult{OK: false, Error: f.err.Error()}, f.err
	}
	return notifier.SlackSendResult{OK: true, Channel: message.Channel, TS: "1700000999.000100"}, nil
}

func (f *fakeSlackSender) DownloadFile(_ context.Context, _ int64, rawURL string, maxBytes int64) ([]byte, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.downloads = append(f.downloads, rawURL)
	if f.downloadErr != nil {
		return nil, "", f.downloadErr
	}
	if int64(len(f.downloadData)) > maxBytes {
		return nil, "", errors.New("slack file too large")
	}
	return append([]byte(nil), f.downloadData...), f.downloadMime, nil
}

func (f *fakeSlackSender) snapshot() []notifier.SlackMessage {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]notifier.SlackMessage, len(f.messages))
	copy(out, f.messages)
	return out
}

func (f *fakeSlackSender) snapshotDownloads() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, len(f.downloads))
	copy(out, f.downloads)
	return out
}

func TestSlackSkipsTaskAcceptanceAndPlanProgress(t *testing.T) {
	ctx := context.Background()
	service := &AgentConversationService{
		slackSender:            &fakeSlackSender{},
		progressNotifyInterval: time.Minute,
	}
	input := ReceiveChannelMessageInput{Provider: domain.AgentProviderSlack, ChatID: "D123"}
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
	result, err := svc.ReceiveSlackMessage(context.Background(), ReceiveChannelMessageInput{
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

	res, err := svc.ReceiveSlackMessage(context.Background(), ReceiveChannelMessageInput{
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
		WithNotificationWorkerOwnerChecker(ownerCheckerFor(1)),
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

type fakeSlackAgentRepo struct {
	*fakeAgentConversationRepository
}

func (r *fakeSlackAgentRepo) EnqueueSlackInbound(
	ctx context.Context,
	inbound domain.AgentInboundMessage,
	session domain.AgentSession,
	turn domain.AgentTurn,
	entry domain.AgentTranscriptEntry,
) (domain.AgentInboundMessage, domain.AgentSession, domain.AgentTurn, error) {
	createdInbound, _, err := r.CreateInboundMessage(ctx, inbound)
	if err != nil {
		return domain.AgentInboundMessage{}, domain.AgentSession{}, domain.AgentTurn{}, err
	}
	createdSession, err := r.GetOrCreateSession(ctx, session)
	if err != nil {
		return domain.AgentInboundMessage{}, domain.AgentSession{}, domain.AgentTurn{}, err
	}
	turn.SessionID = createdSession.ID
	turn.InboundMessageID = createdInbound.ID
	createdTurn, err := r.CreateTurn(ctx, turn)
	if err != nil {
		return domain.AgentInboundMessage{}, domain.AgentSession{}, domain.AgentTurn{}, err
	}
	entry.SessionID = createdSession.ID
	entry.TurnID = createdTurn.ID
	_, _ = r.AppendTranscriptEntry(ctx, entry)
	return createdInbound, createdSession, createdTurn, nil
}

func TestSlackAndDefaultWebSharePrimarySession(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	repo := &fakeSlackAgentRepo{fakeAgentConversationRepository: newFakeAgentConversationRepository()}
	svc := NewAgentConversationService(
		repo,
		WithAgentConversationExternalAccountResolver(&fakeAgentExternalAccountResolver{
			account: domain.ExternalAccount{
				ID:            11,
				UserID:        1,
				Provider:      domain.AgentProviderSlack,
				BindingStatus: domain.ExternalAccountBindingStatusActive,
			},
		}),
		WithAgentConversationSlackAllowedUsers([]string{"U_OWNER"}),
		WithAgentConversationNow(func() time.Time { return now }),
		WithAgentConversationInlineProcessing(true),
		WithAgentConversationDirectReAct(true),
		WithAgentConversationLLM(&directReActSpyLLM{}),
	)

	slackRes, err := svc.ReceiveSlackMessage(context.Background(), ReceiveChannelMessageInput{
		ProviderMessageID: "slack:T1:C1:1700000100.000100",
		CorpID:            "T1",
		AgentID:           "B1",
		ExternalUserID:    "U_OWNER",
		ChatID:            "C1",
		ChatType:          "group",
		ThreadTS:          "1700000100.000100",
		TextContent:       "Slack hello",
	})
	if err != nil {
		t.Fatalf("ReceiveSlackMessage() error = %v", err)
	}
	if slackRes.Session.ChannelSessionKey != primaryAgentSessionKey(1) || slackRes.Session.Title != "主会话" {
		t.Fatalf("unexpected slack primary session: %+v", slackRes.Session)
	}

	webAccount := domain.ExternalAccount{ID: 12, UserID: 1, Provider: domain.AgentProviderWeb}
	webSession, err := svc.resolveWebConversationSession(context.Background(), webAccount, 0, "assistant", now)
	if err != nil {
		t.Fatalf("resolveWebConversationSession() error = %v", err)
	}
	if webSession.ChannelSessionKey != slackRes.Session.ChannelSessionKey {
		t.Fatalf("web primary key = %q, slack primary key = %q, want equal", webSession.ChannelSessionKey, slackRes.Session.ChannelSessionKey)
	}
}

func newSlackImageTestService(repo *fakeSlackAgentRepo, sender *fakeSlackSender, opts ...AgentConversationServiceOption) *AgentConversationService {
	options := []AgentConversationServiceOption{
		WithAgentConversationExternalAccountResolver(&fakeAgentExternalAccountResolver{
			account: domain.ExternalAccount{
				ID:            11,
				UserID:        1,
				Provider:      domain.AgentProviderSlack,
				BindingStatus: domain.ExternalAccountBindingStatusActive,
			},
		}),
		WithAgentConversationSlackSender(sender),
		WithAgentConversationSlackAllowedUsers([]string{"U_OWNER"}),
	}
	options = append(options, opts...)
	return NewAgentConversationService(repo, options...)
}

func slackImageTestInput(text string) ReceiveChannelMessageInput {
	return ReceiveChannelMessageInput{
		Provider:          domain.AgentProviderSlack,
		ProviderMessageID: "slack:T1:D1:1700000100.000100",
		CorpID:            "T1",
		AgentID:           "B1",
		ExternalUserID:    "U_OWNER",
		ChatID:            "D1",
		ChatType:          "im",
		ThreadTS:          "1700000100.000100",
		MsgType:           "text",
		TextContent:       text,
		SlackFiles: []slackchannel.InboundFile{
			{
				ID:                 "F01",
				Name:               "screen.png",
				MimeType:           "image/png",
				URLPrivateDownload: "https://files.slack.com/files-pri/T1-F01/download/screen.png",
				URLPrivate:         "https://files.slack.com/files-pri/T1-F01/screen.png",
				Size:               1024,
			},
		},
	}
}

func TestReceiveSlackMessageStoresImagesInPrimarySession(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	repo := &fakeSlackAgentRepo{fakeAgentConversationRepository: newFakeAgentConversationRepository()}
	sender := &fakeSlackSender{downloadData: mustBase64(t, tinyPNG), downloadMime: "image/png"}
	svc := newSlackImageTestService(
		repo,
		sender,
		WithAgentConversationNow(func() time.Time { return now }),
		WithAgentConversationUploadDir(t.TempDir()),
	)

	res, err := svc.ReceiveSlackMessage(context.Background(), slackImageTestInput(""))
	if err != nil {
		t.Fatalf("ReceiveSlackMessage: %v", err)
	}
	if res.Session.ChannelSessionKey != primaryAgentSessionKey(1) || res.Session.Title != "主会话" {
		t.Fatalf("unexpected primary session: %+v", res.Session)
	}
	if res.InboundMessage.MsgType != "image" || res.InboundMessage.TextContent != "请查看图片" || res.Turn.InputText != "请查看图片" {
		t.Fatalf("unexpected pure image message: inbound=%+v turn=%+v", res.InboundMessage, res.Turn)
	}
	refs, ok := res.InboundMessage.Payload["images"].([]domain.AgentImageRef)
	if !ok || len(refs) != 1 || refs[0].MimeType != "image/png" || refs[0].URL == "" {
		t.Fatalf("unexpected inbound payload images: %#v", res.InboundMessage.Payload["images"])
	}
	if len(repo.transcripts) != 1 {
		t.Fatalf("transcript entries = %d, want 1", len(repo.transcripts))
	}
	transcriptImages, ok := repo.transcripts[0].Metadata["images"].([]domain.AgentImageRef)
	if !ok || len(transcriptImages) != 1 || transcriptImages[0].URL != refs[0].URL {
		t.Fatalf("unexpected transcript metadata images: %#v", repo.transcripts[0].Metadata["images"])
	}
	downloads := sender.snapshotDownloads()
	if len(downloads) != 1 || downloads[0] != "https://files.slack.com/files-pri/T1-F01/download/screen.png" {
		t.Fatalf("unexpected download URLs: %v", downloads)
	}
}

func TestReceiveSlackMessageKeepsTextWhenImageDownloadFails(t *testing.T) {
	repo := &fakeSlackAgentRepo{fakeAgentConversationRepository: newFakeAgentConversationRepository()}
	sender := &fakeSlackSender{downloadErr: errors.New("slack file download returned http 403")}
	svc := newSlackImageTestService(repo, sender, WithAgentConversationUploadDir(t.TempDir()))

	res, err := svc.ReceiveSlackMessage(context.Background(), slackImageTestInput("帮我看看这张图"))
	if err != nil {
		t.Fatalf("ReceiveSlackMessage: %v", err)
	}
	if res.InboundMessage.ID == 0 || res.InboundMessage.MsgType != "text" || res.InboundMessage.TextContent != "帮我看看这张图" {
		t.Fatalf("unexpected fallback message: %+v", res.InboundMessage)
	}
	if _, exists := res.InboundMessage.Payload["images"]; exists {
		t.Fatalf("failed image should not be stored: %#v", res.InboundMessage.Payload)
	}
	if len(sender.snapshotDownloads()) != 1 {
		t.Fatalf("expected one download attempt, got %v", sender.snapshotDownloads())
	}
}

func TestReceiveSlackMessagePureImageDownloadFailureReturnsPermissionHint(t *testing.T) {
	repo := &fakeSlackAgentRepo{fakeAgentConversationRepository: newFakeAgentConversationRepository()}
	sender := &fakeSlackSender{downloadErr: errors.New("slack file download returned http 403")}
	svc := newSlackImageTestService(repo, sender)

	res, err := svc.ReceiveSlackMessage(context.Background(), slackImageTestInput(""))
	if err != nil {
		t.Fatalf("ReceiveSlackMessage: %v", err)
	}
	if !strings.Contains(res.Reply, "files:read") || repo.inbound.ID != 0 || len(repo.turns) != 0 {
		t.Fatalf("unexpected pure image failure result: %+v, inbound=%+v", res, repo.inbound)
	}
	if len(sender.snapshotDownloads()) != 1 {
		t.Fatalf("expected one download attempt, got %v", sender.snapshotDownloads())
	}
}

func TestReceiveSlackMessageDoesNotDownloadImagesBeforeAuthorization(t *testing.T) {
	repo := &fakeSlackAgentRepo{fakeAgentConversationRepository: newFakeAgentConversationRepository()}
	sender := &fakeSlackSender{}
	svc := NewAgentConversationService(
		repo,
		WithAgentConversationSlackSender(sender),
		WithAgentConversationSlackAllowedUsers([]string{"U_OWNER"}),
		WithAgentConversationExternalAccountResolver(&fakeAgentExternalAccountResolver{err: domain.ErrNotFound}),
	)

	res, err := svc.ReceiveSlackMessage(context.Background(), slackImageTestInput(""))
	if err != nil || !res.BindingRequired {
		t.Fatalf("expected binding required result, got %+v err=%v", res, err)
	}
	if len(sender.snapshotDownloads()) != 0 {
		t.Fatalf("unauthorized message triggered slack downloads: %v", sender.snapshotDownloads())
	}
}

func TestReceiveSlackMessageEnforcesOwnerBindingAndRejectsStrangers(t *testing.T) {
	t.Run("rejects cross-user active binding on another user's slack app", func(t *testing.T) {
		repo := &fakeSlackAgentRepo{fakeAgentConversationRepository: newFakeAgentConversationRepository()}
		svc := NewAgentConversationService(
			repo,
			WithAgentConversationExternalAccountResolver(&fakeAgentExternalAccountResolver{
				account: domain.ExternalAccount{
					ID:             22,
					UserID:         2,
					Provider:       domain.AgentProviderSlack,
					ExternalUserID: "U_OTHER",
					BindingStatus:  domain.ExternalAccountBindingStatusActive,
				},
			}),
		)
		res, err := svc.ReceiveSlackMessage(context.Background(), ReceiveChannelMessageInput{
			ProviderMessageID: "slack:T1:D1:1700000100.000100",
			CorpID:            "T1",
			AgentID:           "B1",
			ExternalUserID:    "U_OTHER",
			ChatID:            "D1",
			ChatType:          "im",
			ThreadTS:          "1700000100.000100",
			TextContent:       "hello",
			SlackOwnerUserID:  1,
		})
		if err != nil || !res.BindingRequired || len(repo.turns) != 0 {
			t.Fatalf("cross-user binding must be rejected: res=%+v err=%v turns=%d", res, err, len(repo.turns))
		}
	})

	t.Run("rejects disabled binding even with SlackOwnerUserID", func(t *testing.T) {
		repo := &fakeSlackAgentRepo{fakeAgentConversationRepository: newFakeAgentConversationRepository()}
		svc := NewAgentConversationService(
			repo,
			WithAgentConversationExternalAccountResolver(&fakeAgentExternalAccountResolver{
				account: domain.ExternalAccount{
					ID:             11,
					UserID:         1,
					Provider:       domain.AgentProviderSlack,
					ExternalUserID: "U_DISABLED",
					BindingStatus:  domain.ExternalAccountBindingStatusDisabled,
				},
			}),
		)
		res, err := svc.ReceiveSlackMessage(context.Background(), ReceiveChannelMessageInput{
			ProviderMessageID: "slack:T1:D1:1700000100.000101",
			CorpID:            "T1",
			AgentID:           "B1",
			ExternalUserID:    "U_DISABLED",
			ChatID:            "D1",
			ChatType:          "im",
			ThreadTS:          "1700000100.000101",
			TextContent:       "hello",
			SlackOwnerUserID:  1,
		})
		if err != nil || !res.BindingRequired || len(repo.turns) != 0 {
			t.Fatalf("disabled binding must be rejected: res=%+v err=%v turns=%d", res, err, len(repo.turns))
		}
	})

	t.Run("rejects workspace stranger when app owner already has a slack binding", func(t *testing.T) {
		repo := &fakeSlackAgentRepo{fakeAgentConversationRepository: newFakeAgentConversationRepository()}
		repo.externalAccounts = append(repo.externalAccounts, domain.ExternalAccount{
			ID:             11,
			UserID:         1,
			Provider:       domain.AgentProviderSlack,
			CorpID:         "T1",
			AgentID:        "B1",
			ExternalUserID: "U_OWNER",
			BindingStatus:  domain.ExternalAccountBindingStatusActive,
		})
		svc := NewAgentConversationService(
			repo,
			WithAgentConversationExternalAccountResolver(&fakeAgentExternalAccountResolver{err: domain.ErrNotFound}),
		)
		res, err := svc.ReceiveSlackMessage(context.Background(), ReceiveChannelMessageInput{
			ProviderMessageID: "slack:T1:D2:1700000100.000102",
			CorpID:            "T1",
			AgentID:           "B1",
			ExternalUserID:    "U_STRANGER",
			ChatID:            "D2",
			ChatType:          "im",
			ThreadTS:          "1700000100.000102",
			TextContent:       "hijack",
			SlackOwnerUserID:  1,
		})
		if err != nil || !res.BindingRequired || len(repo.turns) != 0 {
			t.Fatalf("stranger must not auto-bind when owner already bound: res=%+v err=%v turns=%d", res, err, len(repo.turns))
		}
	})

	t.Run("rejects group channel auto-bind and allows first IM bootstrap once", func(t *testing.T) {
		repo := &fakeSlackAgentRepo{fakeAgentConversationRepository: newFakeAgentConversationRepository()}
		svc := NewAgentConversationService(
			repo,
			WithAgentConversationExternalAccountResolver(&fakeAgentExternalAccountResolver{err: domain.ErrNotFound}),
		)
		groupRes, err := svc.ReceiveSlackMessage(context.Background(), ReceiveChannelMessageInput{
			ProviderMessageID: "slack:T2:C2:1700000100.000103",
			CorpID:            "T2",
			AgentID:           "B2",
			ExternalUserID:    "U_GROUP_USER",
			ChatID:            "C2",
			ChatType:          "group",
			ThreadTS:          "1700000100.000103",
			TextContent:       "hello group",
			SlackOwnerUserID:  2,
		})
		if err != nil || !groupRes.BindingRequired || len(repo.turns) != 0 {
			t.Fatalf("group message must not auto-bind: res=%+v err=%v", groupRes, err)
		}

		dmRes, err := svc.ReceiveSlackMessage(context.Background(), ReceiveChannelMessageInput{
			ProviderMessageID: "slack:T2:D2:1700000100.000104",
			CorpID:            "T2",
			AgentID:           "B2",
			ExternalUserID:    "U_USER_TWO",
			ChatID:            "D2",
			ChatType:          "im",
			ThreadTS:          "1700000100.000104",
			TextContent:       "hello dm",
			SlackOwnerUserID:  2,
		})
		if err != nil || dmRes.BindingRequired || dmRes.ExternalAccount.UserID != 2 || len(repo.turns) != 1 {
			t.Fatalf("first IM bootstrap for unbound personal app should succeed: res=%+v err=%v turns=%d", dmRes, err, len(repo.turns))
		}
	})
}
