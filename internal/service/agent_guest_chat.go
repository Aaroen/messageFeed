package service

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"time"

	"messagefeed/internal/domain"
	"messagefeed/internal/llm"
)

type AgentGuestMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type AgentGuestChatInput struct {
	ConfigID        int64               `json:"config_id"`
	Model           string              `json:"model"`
	Messages        []AgentGuestMessage `json:"messages"`
	ConversationID  int64               `json:"conversation_id"`
	ReasoningEffort string              `json:"reasoning_effort"`
}

type AgentGuestChatResult struct {
	llm.ChatResponse
	ConversationID int64
	TurnID         int64
	UsageSummary   *domain.AgentTurnUsageSummary
	UsageSteps     []domain.AgentTurnUsageStep
}

type AgentGuestHistory struct {
	Turns              []domain.AgentGuestTurn `json:"turns"`
	RetentionDays      int                     `json:"retention_days"`
	ClientDailyLimit   int                     `json:"client_daily_limit"`
	TotalDailyLimit    int                     `json:"total_daily_limit"`
	DailyResetTimeZone string                  `json:"daily_reset_time_zone"`
}

func (s *AgentLLMConfigService) guestClientHash(clientAddress string) (string, error) {
	address, err := netip.ParseAddr(clientAddress)
	if err != nil {
		return "", fmt.Errorf("%w: 游客来源 IP 无效", domain.ErrInvalidInput)
	}
	hash := hmac.New(sha256.New, s.codec.key[:])
	if _, err := hash.Write([]byte(address.Unmap().String())); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func (s *AgentLLMConfigService) GuestHistory(ctx context.Context, clientAddress string) (AgentGuestHistory, error) {
	clientHash, err := s.guestClientHash(clientAddress)
	if err != nil {
		return AgentGuestHistory{}, err
	}
	store, ok := s.store.(agentLLMModelStore)
	if !ok {
		return AgentGuestHistory{}, fmt.Errorf("游客历史存储不可用")
	}
	turns, err := store.ListGuestAgentHistory(ctx, clientHash)
	if err != nil {
		return AgentGuestHistory{}, err
	}
	return AgentGuestHistory{Turns: turns, RetentionDays: domain.AgentGuestRetentionDays, ClientDailyLimit: domain.AgentGuestClientDailyLimit, TotalDailyLimit: domain.AgentGuestTotalDailyLimit, DailyResetTimeZone: time.UTC.String()}, nil
}

func (s *AgentLLMConfigService) GuestChat(ctx context.Context, clientAddress string, input AgentGuestChatInput, emit func(llm.StreamEvent) error) (result AgentGuestChatResult, resultErr error) {
	if input.ConfigID < 1 || input.ConversationID < 0 || strings.TrimSpace(input.Model) == "" || len(input.Messages) < 1 || input.Messages[len(input.Messages)-1].Role != "user" {
		return AgentGuestChatResult{}, fmt.Errorf("%w: 游客对话参数无效", domain.ErrInvalidInput)
	}
	guestTools := s.guestChatTools()
	messages := []llm.ChatMessage{{
		Role:    "system",
		Content: s.buildGuestSystemPrompt(s.recommendations != nil, s.guestWebExec != nil, s.now()),
	}}
	for index, message := range input.Messages {
		expected := "user"
		if index%2 == 1 {
			expected = "assistant"
		}
		if message.Role != expected || strings.TrimSpace(message.Content) == "" {
			return AgentGuestChatResult{}, fmt.Errorf("%w: 对话消息顺序或内容无效", domain.ErrInvalidInput)
		}
	}
	store, ok := s.store.(agentLLMModelStore)
	if !ok {
		return AgentGuestChatResult{}, fmt.Errorf("模型目录存储不可用")
	}
	configuration, err := store.GetGuestAgentModelConfig(ctx, input.ConfigID, input.Model)
	if err != nil {
		return AgentGuestChatResult{}, err
	}
	if err := s.validateReasoningEffort(ctx, configuration, input.ReasoningEffort); err != nil {
		return AgentGuestChatResult{}, err
	}
	client, err := s.clientForConfig(configuration)
	if err != nil {
		return AgentGuestChatResult{}, err
	}
	clientHash, err := s.guestClientHash(clientAddress)
	if err != nil {
		return AgentGuestChatResult{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	turn, err := store.ReserveGuestAgentRequest(ctx, clientHash, domain.AgentGuestTurn{ConfigID: input.ConfigID, Model: input.Model, InputText: input.Messages[len(input.Messages)-1].Content, ConversationID: input.ConversationID})
	if err != nil {
		return AgentGuestChatResult{}, err
	}
	result.ConversationID, result.TurnID = turn.ConversationID, turn.ID
	defer func() {
		turn.Status = "succeeded"
		turn.OutputText, turn.ReasoningContent = result.Content, result.ReasoningContent
		if resultErr != nil {
			turn.Status = "failed"
		}
		finishCtx, finishCancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer finishCancel()
		resultErr = errors.Join(resultErr, store.CompleteGuestAgentRequest(finishCtx, clientHash, turn))
	}()
	if input.ConversationID > 0 {
		history, err := store.ListGuestAgentHistory(ctx, clientHash)
		if err != nil {
			return result, err
		}
		for _, turn := range history {
			if turn.ConversationID == input.ConversationID && turn.Status == "succeeded" {
				messages = append(messages, llm.ChatMessage{Role: "user", Content: turn.InputText}, llm.ChatMessage{Role: "assistant", Content: turn.OutputText})
			}
		}
	}
	lastUserContent := input.Messages[len(input.Messages)-1].Content
	messages = append(messages, llm.ChatMessage{Role: "user", Content: lastUserContent})
	budget := newGuestToolBudget()
	emittedAnyOutput := false
	needsTextReplace := false
	contextWindow := 128000
	var guestSteps []domain.AgentTurnUsageStep

	var response llm.ChatResponse
	for round := 0; round <= guestMaxToolRounds; round++ {
		stepStartedAt := time.Now()
		var firstTokenAt, firstTextAt, thinkingStartAt time.Time
		var thinkingMs, toolMs int
		roundTools := guestTools
		if round >= guestMaxToolRounds {
			roundTools = nil
		}
		roundEmittedText := false
		wrappedEmit := func(event llm.StreamEvent) error {
			if event.Kind == "tool" {
				return nil
			}
			if (event.Kind == "text" || event.Kind == "reasoning") && event.Delta != "" {
				nowEvt := time.Now()
				if firstTokenAt.IsZero() {
					firstTokenAt = nowEvt
				}
				emittedAnyOutput = true
				if event.Kind == "reasoning" && thinkingStartAt.IsZero() {
					thinkingStartAt = nowEvt
				}
				if event.Kind == "text" {
					if firstTextAt.IsZero() {
						firstTextAt = nowEvt
						if !thinkingStartAt.IsZero() {
							thinkingMs += int(nowEvt.Sub(thinkingStartAt).Milliseconds())
							thinkingStartAt = time.Time{}
						}
					}
					roundEmittedText = true
					if needsTextReplace {
						event.Replace = true
						needsTextReplace = false
					}
				}
			}
			if emit != nil {
				return emit(event)
			}
			return nil
		}
		var streamEmit func(llm.StreamEvent) error
		if emit != nil {
			streamEmit = wrappedEmit
		}
		response, err = client.Chat(ctx, llm.ChatRequest{
			Messages:        messages,
			Tools:           roundTools,
			ReasoningEffort: input.ReasoningEffort,
			UserAgent:       llm.GuestUserAgent,
			OnEvent:         streamEmit,
		})
		if err != nil && round == 0 && len(roundTools) > 0 && !emittedAnyOutput {
			response, err = client.Chat(ctx, llm.ChatRequest{
				Messages:        messages,
				ReasoningEffort: input.ReasoningEffort,
				UserAgent:       llm.GuestUserAgent,
				OnEvent:         streamEmit,
			})
			break
		}
		if err != nil {
			break
		}
		{
			endStep := time.Now()
			if !thinkingStartAt.IsZero() {
				thinkingMs += int(endStep.Sub(thinkingStartAt).Milliseconds())
			}
			totalMs := int(endStep.Sub(stepStartedAt).Milliseconds())
			if totalMs < 1 {
				totalMs = 1
			}
			ttftMs := totalMs
			if !firstTokenAt.IsZero() {
				ttftMs = int(firstTokenAt.Sub(stepStartedAt).Milliseconds())
			}
			ttctMs := ttftMs
			if !firstTextAt.IsZero() {
				ttctMs = int(firstTextAt.Sub(stepStartedAt).Milliseconds())
			}
			inTok, outTok, cacheReadTok, cacheWriteTok, reasonTok, totTok := 0, 0, 0, 0, 0, 0
			if response.Usage != nil {
				inTok = response.Usage.InputTokens
				outTok = response.Usage.OutputTokens
				cacheReadTok = response.Usage.CacheReadTokens
				cacheWriteTok = response.Usage.CacheWriteTokens
				reasonTok = response.Usage.ReasoningTokens
				totTok = response.Usage.TotalTokens
			}
			promptTotal := inTok + cacheReadTok + cacheWriteTok
			if promptTotal == 0 {
				promptTotal = inTok
			}
			genStart := stepStartedAt
			if !firstTokenAt.IsZero() {
				genStart = firstTokenAt
			}
			genSec := endStep.Sub(genStart).Seconds()
			tps := 0.0
			if outTok > 0 && genSec > 0.01 {
				tps = float64(int((float64(outTok)/genSec)*10)) / 10
			}
			cacheRatio := 0.0
			if promptTotal > 0 {
				cacheRatio = float64(cacheReadTok) / float64(promptTotal)
			}
			ctxPct := 0.0
			if contextWindow > 0 {
				ctxPct = float64(int((float64(promptTotal)/float64(contextWindow))*10000)) / 100
			}
			breakdown := buildGuestContextBreakdown(messages, roundTools, promptTotal)
			guestSteps = append(guestSteps, domain.AgentTurnUsageStep{
				StepIndex:        round + 1,
				Label:            fmt.Sprintf("Step %d · 游客对话", round+1),
				ModelProvider:    configuration.Provider,
				Model:            input.Model,
				InputTokens:      inTok,
				OutputTokens:     outTok,
				CacheReadTokens:  cacheReadTok,
				CacheWriteTokens: cacheWriteTok,
				ReasoningTokens:  reasonTok,
				TotalTokens:      totTok,
				ContextTokens:    promptTotal,
				ContextWindow:    contextWindow,
				ContextPercent:   ctxPct,
				CacheHitRatio:    cacheRatio,
				TTFTMs:           ttftMs,
				TTCTMs:           ttctMs,
				ThinkingMs:       thinkingMs,
				ToolMs:           toolMs,
				TotalMs:          totalMs,
				TokensPerSec:     tps,
				ContextBreakdown: breakdown,
			})
		}
		if len(response.ToolCalls) > 0 && round < guestMaxToolRounds {
			messages = append(messages, llm.ChatMessage{
				Role:             "assistant",
				Content:          response.Content,
				ToolCalls:        response.ToolCalls,
				ResponseItems:    response.ResponseItems,
				ReasoningContent: response.ReasoningContent,
			})
			for _, call := range response.ToolCalls {
				if emit != nil {
					_ = emit(llm.StreamEvent{Kind: "status", Delta: guestToolStatusLabel(call.Name)})
				}
				toolStart := time.Now()
				output := s.executeGuestToolCall(ctx, lastUserContent, budget, call)
				toolMs += int(time.Since(toolStart).Milliseconds())
				messages = append(messages, llm.ChatMessage{
					Role:       "tool",
					ToolCallID: call.ID,
					Name:       call.Name,
					Content:    output,
				})
			}
			if roundEmittedText {
				needsTextReplace = true
			}
			continue
		}
		break
	}
	if err == nil && strings.TrimSpace(response.Content) == "" {
		err = fmt.Errorf("供应商未返回回答正文")
	}
	result.ChatResponse = response
	if len(guestSteps) > 0 {
		result.UsageSteps = guestSteps
		sum := summarizeGuestUsageSteps(guestSteps, contextWindow)
		result.UsageSummary = &sum
	}
	return result, err
}

func estimateGuestTokens(text string) int {
	if text == "" {
		return 0
	}
	n := len([]rune(text))
	est := int(float64(n) * 0.55)
	if est < 1 {
		return 1
	}
	return est
}

func truncateGuestSnippet(text string, limit int) string {
	cleaned := strings.Join(strings.Fields(text), " ")
	runes := []rune(cleaned)
	if len(runes) <= limit {
		return cleaned
	}
	return string(runes[:limit]) + "…"
}

func buildGuestContextBreakdown(messages []llm.ChatMessage, tools []llm.ToolDefinition, targetPromptTokens int) []domain.AgentContextBreakdownItem {
	var items []domain.AgentContextBreakdownItem
	turnNo := 0
	for i, msg := range messages {
		tok := estimateGuestTokens(msg.Content)
		if tok == 0 {
			continue
		}
		switch msg.Role {
		case "system":
			items = append(items, domain.AgentContextBreakdownItem{
				ID:       "guest-system",
				Name:     "游客助手提示词",
				Category: "system",
				Tokens:   tok,
				Count:    1,
				Snippet:  truncateGuestSnippet(msg.Content, 200),
			})
		case "tool":
			name := strings.TrimSpace(msg.Name)
			if name == "" {
				name = "tool"
			}
			items = append(items, domain.AgentContextBreakdownItem{
				ID:       fmt.Sprintf("guest-tool-result-%d", i),
				Name:     name,
				Category: "results",
				Tokens:   tok,
				Count:    1,
				Tag:      "result",
				Snippet:  truncateGuestSnippet(msg.Content, 200),
			})
		case "user":
			turnNo++
			items = append(items, domain.AgentContextBreakdownItem{
				ID:       fmt.Sprintf("guest-history-%d", turnNo),
				Name:     fmt.Sprintf("第 %d 轮", turnNo),
				Category: "history",
				Tokens:   tok,
				Count:    1,
				Snippet:  truncateGuestSnippet("用户："+msg.Content, 200),
			})
		case "assistant":
			if len(items) > 0 && items[len(items)-1].Category == "history" {
				items[len(items)-1].Tokens += tok
			}
		}
	}
	if len(tools) > 0 {
		toolTok := 0
		names := make([]string, 0, len(tools))
		for _, t := range tools {
			toolTok += estimateGuestTokens(t.Name + " " + t.Description) + 45
			names = append(names, t.Name)
		}
		items = append(items, domain.AgentContextBreakdownItem{
			ID:       "guest-tools",
			Name:     fmt.Sprintf("只读工具 (%d 个)", len(tools)),
			Category: "tools",
			Tokens:   toolTok,
			Count:    len(tools),
			Tag:      "schema",
			Snippet:  truncateGuestSnippet(strings.Join(names, ", "), 200),
		})
	}
	rawSum := 0
	for _, it := range items {
		rawSum += it.Tokens
	}
	if targetPromptTokens > 0 && rawSum > 0 {
		scale := float64(targetPromptTokens) / float64(rawSum)
		for i := range items {
			scaled := int(float64(items[i].Tokens) * scale)
			if scaled < 1 {
				scaled = 1
			}
			items[i].Tokens = scaled
		}
	}
	return items
}

func summarizeGuestUsageSteps(steps []domain.AgentTurnUsageStep, contextWindow int) domain.AgentTurnUsageSummary {
	var sum domain.AgentTurnUsageSummary
	sum.StepCount = len(steps)
	sum.ContextWindow = contextWindow
	for _, s := range steps {
		sum.TotalInputTokens += s.InputTokens
		sum.TotalOutputTokens += s.OutputTokens
		sum.TotalCacheReadTokens += s.CacheReadTokens
		sum.TotalCacheWriteTokens += s.CacheWriteTokens
		sum.TotalReasoningTokens += s.ReasoningTokens
		sum.TotalTokens += s.TotalTokens
		sum.ThinkingMs += s.ThinkingMs
		sum.ToolMs += s.ToolMs
		sum.TotalMs += s.TotalMs
		if s.ContextTokens > sum.PeakContextTokens {
			sum.PeakContextTokens = s.ContextTokens
		}
	}
	sum.TTFTMs = steps[0].TTFTMs
	sum.TTCTMs = steps[len(steps)-1].TTCTMs
	sum.TokensPerSec = steps[len(steps)-1].TokensPerSec
	if contextWindow > 0 {
		sum.ContextPercent = float64(int((float64(sum.PeakContextTokens)/float64(contextWindow))*10000)) / 100
	}
	denom := sum.TotalInputTokens + sum.TotalCacheReadTokens + sum.TotalCacheWriteTokens
	if denom > 0 {
		sum.CacheHitRatio = float64(sum.TotalCacheReadTokens) / float64(denom)
	}
	return sum
}
