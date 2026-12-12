package service

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"messagefeed/internal/domain"
	"messagefeed/internal/llm"
)

type ProactivePrimaryTurnInput struct {
	UserID      int64
	RuleID      int64
	RuleName    string
	TriggerKind string
	SkillName   string
	Prompt      string
}

type ProactivePrimaryTurnResult struct {
	SessionID     int64
	TurnID        int64
	Reply         string
	SkippedNoPush bool
	SkipReason    string
	ModelKey      string
}

func IsProactiveNoPushReply(reply string) (bool, string) {
	trimmed := strings.TrimSpace(reply)
	upper := strings.ToUpper(trimmed)
	if !strings.HasPrefix(upper, "NO_PUSH") {
		return false, ""
	}
	reason := strings.TrimSpace(strings.TrimPrefix(trimmed[len("NO_PUSH"):], ":"))
	reason = strings.TrimSpace(strings.TrimPrefix(reason, "："))
	if reason == "" {
		reason = "no noteworthy updates"
	}
	return true, reason
}

func (s *AgentConversationService) RunProactivePrimaryTurn(ctx context.Context, input ProactivePrimaryTurnInput) (ProactivePrimaryTurnResult, error) {
	if s == nil || s.repository == nil {
		return ProactivePrimaryTurnResult{}, domain.NewAppError(domain.ErrorKindUnavailable, "agent_service_unavailable", "agent conversation service is unavailable", "service.agent_conversation.proactive", true, nil)
	}
	if input.UserID < 1 {
		return ProactivePrimaryTurnResult{}, fmt.Errorf("%w: user_id is required", domain.ErrInvalidInput)
	}
	now := s.now().UTC()
	externalUserID := fmt.Sprintf("web:%d", input.UserID)
	account, err := s.repository.EnsureExternalAccount(ctx, domain.ExternalAccount{
		UserID:         input.UserID,
		Provider:       domain.AgentProviderWeb,
		CorpID:         domain.AgentProviderWeb,
		AgentID:        "assistant",
		ExternalUserID: externalUserID,
		BindingStatus:  domain.ExternalAccountBindingStatusActive,
		VerifiedAt:     &now,
		LastSeenAt:     &now,
	})
	if err != nil {
		return ProactivePrimaryTurnResult{}, err
	}

	session, err := s.resolveWebConversationSession(ctx, account, 0, "assistant", now)
	if err != nil {
		return ProactivePrimaryTurnResult{}, err
	}

	userContextText := ""
	if s.userCtx != nil {
		if uc, ucErr := s.userCtx.BuildAgentUserContext(ctx, input.UserID); ucErr == nil {
			userContextText = strings.TrimSpace(uc.Prompt.PlainText)
		}
	}

	var (
		reply    string
		modelKey string
	)

	if s.piClient != nil && strings.EqualFold(strings.TrimSpace(s.agentEngine), "pi") {
		if llmRuntime := s.resolvePiLLMRuntime(); llmRuntime != nil {
			directLLM, cfgErr := llmRuntime.ResolveDirectConfig(ctx, input.UserID)
			if cfgErr == nil {
				if strings.TrimSpace(directLLM.BaseURL) == "" && strings.EqualFold(directLLM.Provider, "openai") {
					directLLM.BaseURL = "https://api.openai.com/v1"
				}
				piRes, piErr := s.piClient.StreamTurn(ctx, AgentPiTurnRequest{
					SessionKey:  session.ChannelSessionKey,
					SessionID:   session.ID,
					TurnID:      0,
					UserID:      input.UserID,
					Channel:     "proactive",
					Message:     input.Prompt,
					UserContext: userContextText,
					EnabledTools: []string{
						PiToolFeedRecent,
						PiToolSourceLatest,
						PiToolSourceRefresh,
						PiToolHistoryQuery,
						PiToolMemoryRecall,
						PiToolWebSearch,
						PiToolWebExtract,
						PiToolProactiveRules,
						PiToolItemFavorite,
						PiToolNoteExport,
						PiToolNotificationSend,
					},
					ActiveSkill: strings.TrimSpace(input.SkillName),
					Proactive: &AgentPiProactiveContext{
						TriggerKind: input.TriggerKind,
						RuleName:    input.RuleName,
						RuleID:      input.RuleID,
					},
					LLM: AgentPiLLMConfig{
						Provider:        directLLM.Provider,
						BaseURL:         directLLM.BaseURL,
						APIKey:          directLLM.APIKey,
						Model:           directLLM.Model,
						ModelKey:        directLLM.ModelKey,
						ReasoningEffort: directLLM.ReasoningEffort,
						ContextWindow:   directLLM.ContextWindow,
					},
				}, nil)
				if piErr == nil {
					reply = strings.TrimSpace(piRes.Reply)
					modelKey = piRes.ModelKey
				} else if !errors.Is(piErr, errPiEngineFallback) {
					return ProactivePrimaryTurnResult{}, piErr
				}
			}
		}
	}

	if reply == "" {
		if s.llmClient == nil {
			return ProactivePrimaryTurnResult{}, domain.NewAppError(domain.ErrorKindUnavailable, "llm_unavailable", "no llm engine available for proactive turn", "service.agent_conversation.proactive", true, nil)
		}
		chatCtx := withAgentLLMUserID(ctx, input.UserID)
		resp, chatErr := s.llmClient.Chat(chatCtx, llm.ChatRequest{
			Messages: []llm.ChatMessage{
				{Role: "system", Content: strings.TrimSpace("你是 messageFeed 主动引擎。如果近期没有值得推送的重要变化，请只回复 NO_PUSH: <简短原因>。\n" + userContextText)},
				{Role: "user", Content: input.Prompt},
			},
			MaxTokens:   1200,
			Temperature: 0.2,
		})
		if chatErr != nil {
			return ProactivePrimaryTurnResult{}, chatErr
		}
		reply = strings.TrimSpace(resp.Content)
		modelKey = resp.Provider + "/" + resp.Model
	}

	if noPush, reason := IsProactiveNoPushReply(reply); noPush {
		return ProactivePrimaryTurnResult{
			SessionID:     session.ID,
			Reply:         reply,
			SkippedNoPush: true,
			SkipReason:    reason,
			ModelKey:      modelKey,
		}, nil
	}
	if reply == "" {
		return ProactivePrimaryTurnResult{
			SessionID:     session.ID,
			SkippedNoPush: true,
			SkipReason:    "empty reply",
		}, nil
	}

	// Persist a primary-session assistant entry so Web UI and Slack share the pushed briefing.
	completedAt := s.now().UTC()
	promptSummary := fmt.Sprintf("[主动引擎 · %s]", strings.TrimSpace(input.RuleName))
	inbound, _, inErr := s.repository.CreateInboundMessage(ctx, domain.AgentInboundMessage{
		UserID:            account.UserID,
		ExternalAccountID: account.ID,
		Provider:          domain.AgentProviderWeb,
		ProviderMessageID: fmt.Sprintf("proactive:%d:%d:%d", input.UserID, input.RuleID, completedAt.UnixNano()),
		CorpID:            domain.AgentProviderWeb,
		AgentID:           "proactive",
		ExternalUserID:    externalUserID,
		ChatID:            session.ChannelSessionKey,
		ChatType:          "proactive",
		MsgType:           "proactive",
		TextContent:       promptSummary,
		Payload: domain.AgentJSON{
			"proactive":    true,
			"rule_id":      input.RuleID,
			"rule_name":    input.RuleName,
			"trigger_kind": input.TriggerKind,
			"skill_name":   input.SkillName,
		},
		Status: domain.AgentInboundMessageStatusSucceeded,
	})
	if inErr != nil {
		return ProactivePrimaryTurnResult{
			SessionID: session.ID,
			Reply:     reply,
			ModelKey:  modelKey,
		}, nil
	}

	turn, turnErr := s.repository.CreateTurn(ctx, domain.AgentTurn{
		SessionID:        session.ID,
		InboundMessageID: inbound.ID,
		UserID:           input.UserID,
		Status:           domain.AgentTurnStatusSucceeded,
		InputText:        promptSummary,
		OutputText:       reply,
		ModelProvider:    "pi",
		Model:            modelKey,
		DeliveryStatus:   "succeeded",
		StartedAt:        now,
		FinishedAt:       &completedAt,
		CreatedAt:        now,
		UpdatedAt:        completedAt,
	})
	if turnErr != nil {
		return ProactivePrimaryTurnResult{
			SessionID: session.ID,
			Reply:     reply,
			ModelKey:  modelKey,
		}, nil
	}
	_, _ = s.repository.AppendTranscriptEntry(ctx, domain.AgentTranscriptEntry{
		SessionID: session.ID,
		TurnID:    turn.ID,
		Role:      domain.AgentTranscriptRoleAssistant,
		Content:   reply,
		Metadata: domain.AgentJSON{
			"proactive":    true,
			"rule_id":      input.RuleID,
			"rule_name":    input.RuleName,
			"trigger_kind": input.TriggerKind,
			"skill_name":   input.SkillName,
		},
		CreatedAt: completedAt,
	})

	return ProactivePrimaryTurnResult{
		SessionID: session.ID,
		TurnID:    turn.ID,
		Reply:     reply,
		ModelKey:  modelKey,
	}, nil
}
