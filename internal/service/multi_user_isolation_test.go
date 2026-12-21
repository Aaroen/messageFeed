package service

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"messagefeed/internal/domain"
	"messagefeed/internal/notifier"
)

func ownerCheckerFor(ownerUserIDs ...int64) func(ctx context.Context, userID int64) (bool, error) {
	owners := make(map[int64]struct{}, len(ownerUserIDs))
	for _, id := range ownerUserIDs {
		owners[id] = struct{}{}
	}
	return func(_ context.Context, userID int64) (bool, error) {
		_, ok := owners[userID]
		return ok, nil
	}
}

type fakeChannelAccountDirectory struct {
	accounts map[int64][]domain.ExternalAccount
}

func (d fakeChannelAccountDirectory) ListExternalAccounts(_ context.Context, userID int64) ([]domain.ExternalAccount, error) {
	return d.accounts[userID], nil
}

func activeChannelAccount(userID int64, provider, externalID string) domain.ExternalAccount {
	return domain.ExternalAccount{
		UserID:         userID,
		Provider:       provider,
		ExternalUserID: externalID,
		BindingStatus:  domain.ExternalAccountBindingStatusActive,
	}
}

func TestBuildAgentPiCapabilitiesOwnerVsMember(t *testing.T) {
	ownerPayload, err := json.Marshal(buildAgentPiCapabilities(true))
	if err != nil {
		t.Fatalf("marshal owner capabilities: %v", err)
	}
	if string(ownerPayload) != `{"skills":{"allow_write":true},"mcp":{"allowed_servers":["*"]}}` {
		t.Fatalf("owner capabilities = %s", ownerPayload)
	}
	memberPayload, err := json.Marshal(buildAgentPiCapabilities(false))
	if err != nil {
		t.Fatalf("marshal member capabilities: %v", err)
	}
	if string(memberPayload) != `{"skills":{"allow_write":false},"mcp":{"allowed_servers":[]}}` {
		t.Fatalf("member capabilities = %s", memberPayload)
	}
	if strings.Contains(string(memberPayload), "null") {
		t.Fatalf("member allowed_servers must serialize as [], got %s", memberPayload)
	}
}

func TestNotificationSendRejectsMemberGlobalSlackAndAllowsOwner(t *testing.T) {
	t.Run("member without slack binding is rejected despite global default channel", func(t *testing.T) {
		slack := &fakeSlackSender{}
		svc := NewAgentConversationService(
			newFakeAgentConversationRepository(),
			WithAgentConversationSlackSender(slack),
			WithAgentConversationSlackDefaultChannel("C_OWNER_DEFAULT"),
		)
		res, err := svc.ExecuteInternalTool(context.Background(), ExecuteInternalToolInput{
			UserID:    2,
			Tool:      PiToolNotificationSend,
			Arguments: json.RawMessage(`{"channel":"slack","message":"member push"}`),
		})
		if err != nil {
			t.Fatalf("ExecuteInternalTool error: %v", err)
		}
		if res.OK {
			t.Fatalf("expected member slack push to be rejected, got %+v", res)
		}
		if len(slack.snapshot()) != 0 {
			t.Fatalf("member must not post to owner slack, sent=%+v", slack.snapshot())
		}
	})

	t.Run("member with own slack binding uses bound channel", func(t *testing.T) {
		repo := newFakeAgentConversationRepository()
		repo.externalAccounts = append(repo.externalAccounts, activeChannelAccount(2, domain.AgentProviderSlack, "U2"))
		slack := &fakeSlackSender{}
		svc := NewAgentConversationService(
			repo,
			WithAgentConversationSlackSender(slack),
			WithAgentConversationSlackDefaultChannel("C_OWNER_DEFAULT"),
			WithAgentConversationSlackChannelResolver(func(_ context.Context, userID int64) (string, error) {
				if userID == 2 {
					return "D_USER_2", nil
				}
				return "", nil
			}),
		)
		res, err := svc.ExecuteInternalTool(context.Background(), ExecuteInternalToolInput{
			UserID:    2,
			Tool:      PiToolNotificationSend,
			Arguments: json.RawMessage(`{"channel":"slack","message":"member push"}`),
		})
		if err != nil || !res.OK {
			t.Fatalf("expected bound member slack push to succeed: res=%+v err=%v", res, err)
		}
		sent := slack.snapshot()
		if len(sent) != 1 || sent[0].Channel != "D_USER_2" {
			t.Fatalf("unexpected member slack sends: %+v", sent)
		}
	})

	t.Run("owner keeps global default channel behavior", func(t *testing.T) {
		slack := &fakeSlackSender{}
		svc := NewAgentConversationService(
			newFakeAgentConversationRepository(),
			WithAgentConversationOwnerChecker(ownerCheckerFor(1)),
			WithAgentConversationSlackSender(slack),
			WithAgentConversationSlackDefaultChannel("C_OWNER_DEFAULT"),
		)
		res, err := svc.ExecuteInternalTool(context.Background(), ExecuteInternalToolInput{
			UserID:    1,
			Tool:      PiToolNotificationSend,
			Arguments: json.RawMessage(`{"channel":"slack","message":"owner push"}`),
		})
		if err != nil || !res.OK {
			t.Fatalf("owner slack push failed: res=%+v err=%v", res, err)
		}
		sent := slack.snapshot()
		if len(sent) != 1 || sent[0].Channel != "C_OWNER_DEFAULT" {
			t.Fatalf("unexpected owner slack sends: %+v", sent)
		}
	})
}

func TestNotificationSendRejectsMemberUnboundWeChatTarget(t *testing.T) {
	repo := newFakeAgentConversationRepository()
	var sent []string
	fakeWeChat := fakeWeChatTextSender(func(_ context.Context, msg notifier.ChannelTextMessage) (notifier.ChannelSendResult, error) {
		sent = append(sent, msg.ToUser)
		return notifier.ChannelSendResult{MessageID: "wx-1"}, nil
	})
	svc := NewAgentConversationService(repo, WithAgentConversationSender(fakeWeChat))
	res, err := svc.ExecuteInternalTool(context.Background(), ExecuteInternalToolInput{
		UserID:    2,
		Tool:      PiToolNotificationSend,
		Arguments: json.RawMessage(`{"channel":"wechat_work","target":"other-user","message":"member push"}`),
	})
	if err != nil {
		t.Fatalf("ExecuteInternalTool error: %v", err)
	}
	if res.OK {
		t.Fatalf("expected unbound wechat target to be rejected, got %+v", res)
	}
	if len(sent) != 0 {
		t.Fatalf("expected zero wechat sends, got %v", sent)
	}

	repo.externalAccounts = append(repo.externalAccounts, activeChannelAccount(2, domain.AgentProviderWeChatWorkApp, "zhangsan"))
	res2, err := svc.ExecuteInternalTool(context.Background(), ExecuteInternalToolInput{
		UserID:    2,
		Tool:      PiToolNotificationSend,
		Arguments: json.RawMessage(`{"channel":"wechat_work","target":"zhangsan","message":"member push"}`),
	})
	if err != nil || !res2.OK {
		t.Fatalf("expected bound wechat target to succeed: res=%+v err=%v", res2, err)
	}
	if len(sent) != 1 || sent[0] != "zhangsan" {
		t.Fatalf("unexpected wechat sends: %v", sent)
	}
}

func TestProactiveMemberDoesNotFallbackWeChatToOwnerSlack(t *testing.T) {
	now := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
	store := newFakeProactiveStore(domain.AgentNotificationPreference{UserID: 2, QuietHoursEnabled: false})
	dueAt := now.Add(-time.Minute)
	rule, _ := store.CreateAgentProactiveRule(context.Background(), domain.AgentProactiveRule{
		UserID:        2,
		Name:          "成员微信规则",
		RuleType:      domain.AgentProactiveRuleTypeDailyDigest,
		TriggerKind:   domain.AgentProactiveTriggerSchedule,
		ScheduleCron:  "every:1h",
		Timezone:      "Asia/Shanghai",
		TargetChannel: domain.AgentProviderWeChatILink,
		Enabled:       true,
		NextRunAt:     &dueAt,
	})
	runner := &fakeProactiveTurnRunner{result: ProactivePrimaryTurnResult{TurnID: 7, Reply: "成员私信内容"}}
	wechat := &fakeWeChatILinkSender{proactiveErr: ErrWeChatUnavailable}
	slack := &fakeSlackSender{}
	svc := NewAgentProactiveService(AgentProactiveServiceOptions{
		Store:               store,
		Conversation:        runner,
		WeChatSender:        wechat,
		SlackSender:         slack,
		SlackDefaultChannel: "C_OWNER_DEFAULT",
		AccountDirectory: fakeChannelAccountDirectory{accounts: map[int64][]domain.ExternalAccount{
			2: {activeChannelAccount(2, domain.AgentProviderWeChatILink, "member@im.wechat")},
		}},
		Now: func() time.Time { return now },
	})
	run := svc.executeRule(context.Background(), rule, "schedule", nil, false)
	if run.Status != domain.AgentProactiveRunStatusFailed {
		t.Fatalf("expected member run failed without slack fallback, got %+v", run)
	}
	if len(slack.snapshot()) != 0 {
		t.Fatalf("member must not fallback to owner slack, sent=%+v", slack.snapshot())
	}

	ownerStore := newFakeProactiveStore(domain.AgentNotificationPreference{UserID: 1, QuietHoursEnabled: false})
	ownerRule, _ := ownerStore.CreateAgentProactiveRule(context.Background(), domain.AgentProactiveRule{
		UserID:        1,
		Name:          "owner 微信规则",
		RuleType:      domain.AgentProactiveRuleTypeDailyDigest,
		TriggerKind:   domain.AgentProactiveTriggerSchedule,
		ScheduleCron:  "every:1h",
		Timezone:      "Asia/Shanghai",
		TargetChannel: domain.AgentProviderWeChatILink,
		Enabled:       true,
		NextRunAt:     &dueAt,
	})
	ownerSlack := &fakeSlackSender{}
	ownerSvc := NewAgentProactiveService(AgentProactiveServiceOptions{
		Store:               ownerStore,
		Conversation:        runner,
		WeChatSender:        wechat,
		SlackSender:         ownerSlack,
		SlackDefaultChannel: "C_OWNER_DEFAULT",
		OwnerChecker:        ownerCheckerFor(1),
		Now:                 func() time.Time { return now },
	})
	ownerRun := ownerSvc.executeRule(context.Background(), ownerRule, "schedule", nil, false)
	if ownerRun.Status != domain.AgentProactiveRunStatusPushed || len(ownerSlack.snapshot()) != 1 {
		t.Fatalf("expected owner wechat failure to fallback to slack, run=%+v slack=%+v", ownerRun, ownerSlack.snapshot())
	}
}

func TestNotificationWorkerIsolatesMemberChannels(t *testing.T) {
	now := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
	store := &fakeNotificationWorkerStore{jobs: []domain.NotificationJob{
		{
			ID: 1, UserID: 2, Status: domain.NotificationJobStatusQueued, Channel: domain.NotificationChannelSlack,
			Payload: domain.NotificationPayload{"content": "member slack", "channel": "C_OWNER"}, DedupeKey: "m-slack", MaxAttempts: 1,
		},
		{
			ID: 2, UserID: 2, Status: domain.NotificationJobStatusQueued, Channel: domain.NotificationChannelWeChatWork,
			Payload: domain.NotificationPayload{"content": "member wechat", "to_user": "unbound-user"}, DedupeKey: "m-wx", MaxAttempts: 1,
		},
	}}
	slack := &fakeSlackSender{}
	wechatSent := 0
	sender := fakeWeChatTextSender(func(_ context.Context, _ notifier.ChannelTextMessage) (notifier.ChannelSendResult, error) {
		wechatSent++
		return notifier.ChannelSendResult{MessageID: "wx"}, nil
	})
	worker := NewNotificationWorkerService(store, sender,
		WithNotificationWorkerSlackSender(slack),
		WithNotificationWorkerSlackDefaultChannel("C_OWNER_DEFAULT"),
		WithNotificationWorkerNow(func() time.Time { return now }),
	)
	result, err := worker.RunOnce(context.Background(), RunNotificationWorkerOnceInput{WorkerID: "w", Limit: 10})
	if err != nil {
		t.Fatalf("RunOnce error: %v", err)
	}
	if result.FailedCount != 2 || len(slack.snapshot()) != 0 || wechatSent != 0 {
		t.Fatalf("expected member jobs rejected: result=%+v slack=%+v wechat=%d", result, slack.snapshot(), wechatSent)
	}
}

func TestResolveDirectConfigForModelRestrictsSharedOwnerModels(t *testing.T) {
	srv := newOwnerFallbackModelServer(t)
	store, secret := seedOwnerAndMemberConfigs(t, srv)
	modelsService := NewAgentLLMConfigService(store, WithAgentLLMConfigSecret(secret), WithAgentLLMConfigAllowPrivateBaseURL(true))
	runtime := NewAgentLLMRuntime(store,
		WithAgentLLMRuntimeSecret(secret),
		WithAgentLLMRuntimeAllowPrivateBaseURL(true),
		WithAgentLLMRuntimeModelCatalog(modelsService),
	)
	ctx := context.Background()

	if _, err := runtime.ResolveDirectConfigForModel(ctx, 2, "other-model", "low"); err == nil {
		t.Fatalf("expected member selecting non-default owner model to be rejected")
	}
	if _, err := runtime.ResolveDirectConfigForModel(ctx, 1, "other-model", "low"); err != nil {
		t.Fatalf("expected owner selecting own model to succeed: %v", err)
	}
	if cfg, err := runtime.ResolveDirectConfigForModel(ctx, 2, "group/deepseek-flash", "low"); err != nil || cfg.Model != "group/deepseek-flash" {
		t.Fatalf("expected member default owner model to succeed: cfg=%+v err=%v", cfg, err)
	}
	if cfg, err := runtime.ResolveDirectConfigForModel(ctx, 1, "unlisted-model", "low"); err != nil || cfg.Model != "unlisted-model" {
		t.Fatalf("expected owner model override to succeed: cfg=%+v err=%v", cfg, err)
	}
	// 无自有 Provider 的成员在尾部覆盖分支同样只能使用 owner 默认模型。
	delete(store.configs, 20)
	delete(store.modelsByConfig, 20)
	if _, err := runtime.ResolveDirectConfigForModel(ctx, 2, "unlisted-model", "low"); err == nil {
		t.Fatalf("expected member shared-owner fallback override to be rejected")
	}
	if cfg, err := runtime.ResolveDirectConfigForModel(ctx, 2, "group/deepseek-flash", "low"); err != nil || cfg.Model != "group/deepseek-flash" {
		t.Fatalf("expected member shared owner default model to succeed: cfg=%+v err=%v", cfg, err)
	}

	// 配置共享白名单后，成员可以额外选择白名单内的 owner 模型，未列入的模型仍被拒绝。
	runtimeWithAllowlist := NewAgentLLMRuntime(store,
		WithAgentLLMRuntimeSecret(secret),
		WithAgentLLMRuntimeAllowPrivateBaseURL(true),
		WithAgentLLMRuntimeModelCatalog(modelsService),
		WithAgentLLMRuntimeSharedAllowedModels([]string{"other-model"}),
	)
	if cfg, err := runtimeWithAllowlist.ResolveDirectConfigForModel(ctx, 2, "other-model", "low"); err != nil || cfg.Model != "other-model" {
		t.Fatalf("expected member shared owner allowlist model to succeed: cfg=%+v err=%v", cfg, err)
	}
	if _, err := runtimeWithAllowlist.ResolveDirectConfigForModel(ctx, 2, "unlisted-model", "low"); err == nil {
		t.Fatalf("expected member model outside shared allowlist to be rejected")
	}
}

func TestSharedOwnerEventWatchLimits(t *testing.T) {
	daily, soft, hard := applySharedOwnerEventWatchLimits(200, 40, 80, true)
	if daily != eventWatchSharedDailyResearchLimit || hard != eventWatchSharedHardToolCalls || soft > hard {
		t.Fatalf("shared limits = daily:%d soft:%d hard:%d", daily, soft, hard)
	}
	daily, soft, hard = applySharedOwnerEventWatchLimits(200, 40, 80, false)
	if daily != 200 || soft != 40 || hard != 80 {
		t.Fatalf("own key limits must be preserved: daily:%d soft:%d hard:%d", daily, soft, hard)
	}

	srv := newOwnerFallbackModelServer(t)
	store, secret := seedOwnerAndMemberConfigs(t, srv)
	modelsService := NewAgentLLMConfigService(store, WithAgentLLMConfigSecret(secret), WithAgentLLMConfigAllowPrivateBaseURL(true))
	runtime := NewAgentLLMRuntime(store,
		WithAgentLLMRuntimeSecret(secret),
		WithAgentLLMRuntimeAllowPrivateBaseURL(true),
		WithAgentLLMRuntimeModelCatalog(modelsService),
	)
	svc := NewAgentEventWatchService(AgentEventWatchServiceOptions{
		LLMRuntime:   runtime,
		OwnerChecker: ownerCheckerFor(1),
	})
	if svc.usesSharedOwnerLLM(context.Background(), 1) {
		t.Fatalf("owner must not be treated as shared owner key")
	}
	delete(store.configs, 20)
	delete(store.modelsByConfig, 20)
	if !svc.usesSharedOwnerLLM(context.Background(), 2) {
		t.Fatalf("member without own provider must be treated as shared owner key")
	}
}
