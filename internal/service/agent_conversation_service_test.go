package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"messagefeed/internal/agent"
	"messagefeed/internal/domain"
	"messagefeed/internal/llm"
	"messagefeed/internal/notifier"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestActivePlanContextBlockPreservesFinalAnswerConstraints(t *testing.T) {
	constraints := []string{"只输出三个英文字母", strings.Repeat("保持完整约束", 100)}
	for _, value := range []any{constraints, []any{constraints[0], constraints[1]}} {
		plan := domain.AgentPlan{
			ID:   7,
			Goal: "预测比赛结果",
			Metadata: domain.AgentJSON{
				"main_agent_plan": domain.AgentJSON{"final_answer_constraints": value},
			},
		}
		block := activePlanContextBlock(plan)
		if block == nil || strings.Join(block.FinalAnswerConstraints, "\n") != strings.Join(constraints, "\n") {
			t.Fatalf("活动计划约束：%#v", block)
		}
		if block.Source != "active_plan" || block.TrustLevel != "planner" {
			t.Fatalf("活动计划来源：%#v", block)
		}
	}
}

func TestAgentConversationContextProjectionPreservesConversationAndConstraints(test *testing.T) {
	now := time.Date(2026, 11, 10, 8, 45, 0, 0, time.UTC)
	recent := []agent.ContextMessage{
		{Role: domain.AgentTranscriptRoleUser, Content: "查询决赛对阵与胜率", TranscriptEntryID: 210, TurnID: 111, CreatedAt: now.Add(-time.Minute)},
		{Role: domain.AgentTranscriptRoleAssistant, Content: strings.Repeat("完整比赛结果与来源依据", 400), TranscriptEntryID: 211, TurnID: 111, CreatedAt: now.Add(-30 * time.Second)},
	}
	current := agent.ContextMessage{Role: domain.AgentTranscriptRoleUser, Content: "决赛谁会赢，只用告诉我三个字母"}
	constraints := []agent.ContextBlock{{Name: "用户约束", Source: "user_profile", Content: strings.Repeat("保留有效回答约束", 100)}}
	memory := []agent.ContextBlock{{Name: "稳定记忆", Source: "stable_memory", Content: strings.Repeat("保留完整长期事实", 100), CanonicalRef: "memory_block:7"}}
	activePlan := &agent.ContextBlock{Name: "当前活动计划", Source: "active_plan", Content: "基于已完成检索回答追问"}
	units := agent.BuildConversationSemanticUnits(recent)
	for index := range units {
		units[index].Selected = true
	}
	units = append(units, agent.NewCurrentMessageSemanticUnit(current.Content))
	snapshot := agent.ContextSnapshot{
		BudgetProfile: agent.ContextBudgetProfileMainPlanning,
		SemanticUnits: units,
		BudgetReport:  agent.ContextBudgetReport{SelectedMessageCount: len(recent)},
		Bundle: agent.ContextBundle{
			RecentMessages:  recent,
			CurrentMessage:  &current,
			ActiveGoal:      "回答当前比赛追问",
			ActivePlan:      activePlan,
			UserConstraints: constraints,
			MemoryBlocks:    memory,
		},
	}

	projection := agentConversationContextProjection(snapshot)
	projectedMessages, ok := projection["recent_messages"].([]domain.AgentJSON)
	if !ok || len(projectedMessages) != len(recent) {
		test.Fatalf("近期对话数量：%#v", projection["recent_messages"])
	}
	for index, message := range recent {
		projected := projectedMessages[index]
		if projected["content"] != message.Content || projected["role"] != string(message.Role) || projected["transcript_entry_id"] != message.TranscriptEntryID || projected["turn_id"] != message.TurnID {
			test.Fatalf("近期对话索引 %d 的正文或引用不完整", index)
		}
	}
	projectedCurrent, ok := projection["current_message"].(domain.AgentJSON)
	if !ok || projectedCurrent["content"] != current.Content || projectedCurrent["role"] != string(current.Role) {
		test.Fatalf("当前消息：%#v", projection["current_message"])
	}
	projectedConstraints, ok := projection["user_constraints"].([]agent.ContextBlock)
	if !ok || len(projectedConstraints) != 1 || projectedConstraints[0].Content != constraints[0].Content || projectedConstraints[0].Source != constraints[0].Source {
		test.Fatalf("用户约束投影不完整")
	}
	projectedMemory, ok := projection["memory_blocks"].([]agent.ContextBlock)
	if !ok || len(projectedMemory) != 1 || projectedMemory[0].Content != memory[0].Content || projectedMemory[0].CanonicalRef != memory[0].CanonicalRef {
		test.Fatalf("长期记忆投影不完整")
	}
	if projection["active_goal"] != snapshot.Bundle.ActiveGoal || projection["active_plan"] != activePlan {
		test.Fatalf("当前目标或计划投影不完整")
	}
	projectedUnits, ok := projection["semantic_units"].([]domain.AgentJSON)
	if !ok || len(projectedUnits) != len(units) {
		test.Fatalf("语义单元数量：%#v", projection["semantic_units"])
	}
	for index, unit := range projectedUnits {
		if _, exists := unit["content"]; exists {
			test.Fatalf("语义单元 %d 重复携带正文", index)
		}
		if _, exists := unit["messages"]; exists {
			test.Fatalf("语义单元 %d 重复携带消息", index)
		}
		if unit["id"] != units[index].ID {
			test.Fatalf("语义单元 %d 缺少原始标识", index)
		}
	}
	references, ok := projectedUnits[0]["message_refs"].([]domain.AgentJSON)
	if !ok || len(references) != len(recent) {
		test.Fatalf("语义单元消息引用：%#v", projectedUnits[0]["message_refs"])
	}
	for index, message := range recent {
		if references[index]["transcript_entry_id"] != message.TranscriptEntryID || references[index]["turn_id"] != message.TurnID {
			test.Fatalf("语义单元消息引用 %d 不完整", index)
		}
	}
	encoded, err := json.Marshal(projection)
	if err != nil {
		test.Fatalf("编码上下文投影：%v", err)
	}
	for _, content := range []string{recent[0].Content, recent[1].Content, current.Content} {
		if count := strings.Count(string(encoded), content); count != 1 {
			test.Fatalf("对话正文在序列化投影中出现 %d 次", count)
		}
	}
}

func TestAgentPlanArtifactFactsNormalizesReferencesAndPreservesScope(test *testing.T) {
	plan := domain.AgentPlan{
		UserID:    99,
		SessionID: 47,
		TurnID:    111,
		Steps: []domain.AgentPlanStep{
			{ArtifactRefs: []string{"agent_artifact:320", "agent_artifacts/320", "artifact:321", "agent_observation:321", "plan_step:149", "https://example.com/article", "artifact:0", "artifact:-1", "artifact:invalid", ""}},
			{ArtifactRefs: []string{" artifact:320 ", "agent_artifacts/321", "agent_artifact:322", "run:367"}},
		},
	}

	facts := agentPlanArtifactFacts(7, plan)
	expectedIDs := []int64{320, 321, 322}
	if len(facts) != len(expectedIDs) {
		test.Fatalf("产物引用数量：%#v", facts)
	}
	for index, fact := range facts {
		expectedRef := fmt.Sprintf("artifact:%d", expectedIDs[index])
		if fact.FactType != domain.AgentFactTypeArtifact || fact.FactID != expectedIDs[index] || fact.CanonicalRef != expectedRef {
			test.Fatalf("产物引用 %d 未正确规范化：%#v", index, fact)
		}
		if fact.UserID != 7 || fact.SessionID != plan.SessionID || fact.TurnID != plan.TurnID {
			test.Fatalf("产物引用 %d 的用户、会话或调用范围不完整：%#v", index, fact)
		}
	}
	if facts := agentPlanArtifactFacts(7, domain.AgentPlan{}); len(facts) != 0 {
		test.Fatalf("无步骤的计划产生了产物引用：%#v", facts)
	}
}

func TestAgentConversationServiceReceivesBoundAccountAndSendsAIReply(t *testing.T) {
	now := time.Date(2026, 6, 24, 17, 0, 0, 0, time.UTC)
	repository := newFakeAgentConversationRepository()
	resolver := &fakeAgentExternalAccountResolver{account: testAgentExternalAccount(now)}
	userContext := &fakeAgentUserContextProvider{}
	recentItems := &fakeAgentRecentItemsProvider{
		itemsBySource: map[int64][]domain.Item{
			0: {
				{ID: 1, SourceName: "Go 官方博客", Title: "Go 1.26 发布", Summary: "Go 1.26 带来工具链更新。"},
			},
		},
	}
	llmClient := &fakeAgentConversationLLM{
		planKeys: []string{"feed.query_recent_items"},
		responses: []llm.ChatResponse{
			{
				Provider: "openai_compatible",
				Model:    "custom-model",
				ToolCalls: []llm.ToolCall{
					{ID: "call-1", Name: "feed__query_recent_items", Arguments: `{"limit":5}`},
				},
			},
			{Provider: "openai_compatible", Model: "custom-model", Content: "这是 AI 回复"},
		},
	}
	sender := &fakeAgentConversationSender{result: notifier.ChannelSendResult{MessageID: "wx-msg-1"}}
	service := NewAgentConversationService(
		repository,
		WithAgentConversationLLM(llmClient),
		WithAgentConversationSender(sender),
		WithAgentConversationExternalAccountResolver(resolver),
		WithAgentConversationUserContextProvider(userContext),
		WithAgentConversationRecentItemsProvider(recentItems),
		WithAgentConversationNow(func() time.Time { return now }),
		WithAgentConversationInlineProcessing(true),
	)

	result, err := service.ReceiveWeChatWorkAppMessage(context.Background(), ReceiveChannelMessageInput{
		ProviderMessageID: "msg-1",
		CorpID:            "corp-a",
		AgentID:           "1000002",
		ExternalUserID:    "zhangsan",
		MsgType:           "text",
		TextContent:       "最近有什么更新",
		RequestID:         "request-1",
		TraceID:           "trace-1",
	})
	if err != nil {
		t.Fatalf("ReceiveWeChatWorkAppMessage() error = %v", err)
	}

	if result.ExternalAccount.ID != resolver.account.ID {
		t.Fatalf("external account ID = %d, want %d", result.ExternalAccount.ID, resolver.account.ID)
	}
	if result.ExternalAccount.UserID != resolver.account.UserID {
		t.Fatalf("external account UserID = %d, want %d", result.ExternalAccount.UserID, resolver.account.UserID)
	}
	if result.InboundMessage.ProviderMessageID != "msg-1" {
		t.Fatalf("ProviderMessageID = %q", result.InboundMessage.ProviderMessageID)
	}
	if result.Session.ChannelSessionKey != "corp-a:1000002:zhangsan" {
		t.Fatalf("ChannelSessionKey = %q", result.Session.ChannelSessionKey)
	}
	if result.Turn.Status != domain.AgentTurnStatusSucceeded {
		t.Fatalf("Turn status = %q", result.Turn.Status)
	}
	if result.Turn.ModelProvider != "openai_compatible" || result.Turn.Model != "custom-model" {
		t.Fatalf("model info = %q/%q", result.Turn.ModelProvider, result.Turn.Model)
	}
	if result.Reply != "这是 AI 回复" {
		t.Fatalf("Reply = %q", result.Reply)
	}
	if sender.sent.ToUser != "zhangsan" {
		t.Fatalf("sent ToUser = %q", sender.sent.ToUser)
	}
	if sender.sent.Content != "这是 AI 回复" {
		t.Fatalf("sent Content = %q", sender.sent.Content)
	}
	if sender.templateCalls != 1 || sender.sentTemplate.ToUser != "zhangsan" || sender.sentTemplate.URL == "" {
		t.Fatalf("final report template = %#v calls=%d", sender.sentTemplate, sender.templateCalls)
	}
	if len(repository.transcripts) != 2 {
		t.Fatalf("transcript count = %d, want 2", len(repository.transcripts))
	}
	if !fakeAuditContains(repository.audits, "agent.plan_governance_recorded") || !fakeAuditContains(repository.audits, "wechat_work.reply_sent") {
		t.Fatalf("audits = %#v", repository.audits)
	}
	replyAudit := fakeAuditByType(repository.audits, "wechat_work.reply_sent")
	if replyAudit.Metadata["message_type"] != "template_card_with_text" ||
		replyAudit.Metadata["template_status"] != "succeeded" ||
		replyAudit.Metadata["text_status"] != "succeeded" ||
		replyAudit.Metadata["progress_url"] == "" ||
		replyAudit.Metadata["reply_bytes"] == 0 ||
		replyAudit.Metadata["text_chunks"] != 1 {
		t.Fatalf("reply audit metadata = %#v", replyAudit.Metadata)
	}
	traceEvent := fakeTraceEventByName(repository.traceEvents, "final_report_delivery", domain.AgentTraceEventSucceeded)
	if traceEvent.ID == 0 ||
		traceEvent.Metadata["reply_bytes"] == 0 ||
		traceEvent.Metadata["text_chunks"] != 1 ||
		traceEvent.Metadata["text_chunk_bytes"] == nil {
		t.Fatalf("final report trace metadata = %#v", traceEvent.Metadata)
	}
	if len(llmClient.lastRequest.Messages) != 4 {
		t.Fatalf("llm messages = %#v", llmClient.lastRequest.Messages)
	}
	systemPrompt := llmClient.lastRequest.Messages[0].Content
	if !strings.Contains(systemPrompt, "普通微信聊天文本") || !strings.Contains(systemPrompt, "不使用 Markdown") {
		t.Fatalf("system prompt does not require plain WeChat text: %q", systemPrompt)
	}
	if !strings.Contains(systemPrompt, "当前用户：aroen") || !strings.Contains(systemPrompt, "只能读取和操作 user_id=1") {
		t.Fatalf("system prompt does not contain user context: %q", systemPrompt)
	}
	if llmClient.lastRequest.MaxTokens != agentReplyMaxTokens {
		t.Fatalf("MaxTokens = %d, want %d", llmClient.lastRequest.MaxTokens, agentReplyMaxTokens)
	}
	toolMessage := llmClient.lastRequest.Messages[len(llmClient.lastRequest.Messages)-1]
	if toolMessage.Role != "tool" || !strings.Contains(toolMessage.Content, "Go 1.26 发布") {
		t.Fatalf("tool message = %#v", toolMessage)
	}
	if len(repository.runs) < 2 {
		t.Fatalf("agent run count = %d, want controller and executor runs", len(repository.runs))
	}
	controllerRun := repository.runs[0]
	if controllerRun.Role != domain.AgentRunRoleController || controllerRun.Status != domain.AgentRunStatusSucceeded {
		t.Fatalf("controller run = %#v", controllerRun)
	}
	executorFound := false
	for _, run := range repository.runs[1:] {
		if run.Role == domain.AgentRunRoleExecutor && run.ParentRunID == controllerRun.ID && len(run.CapabilityScope) == 1 {
			executorFound = true
			break
		}
	}
	if !executorFound {
		t.Fatalf("executor run with parent %d was not recorded: %#v", controllerRun.ID, repository.runs)
	}
	if len(repository.contextTraces) < 3 {
		t.Fatalf("context trace count = %d, want controller and executor traces", len(repository.contextTraces))
	}
	if len(repository.observations) == 0 {
		t.Fatal("executor observations were not recorded")
	}
	if len(repository.plans) != 1 {
		t.Fatalf("plan count = %d, want 1", len(repository.plans))
	}
	plan := repository.plans[0]
	if plan.Status != domain.AgentPlanStatusCompleted {
		t.Fatalf("plan status = %q, want completed", plan.Status)
	}
	if len(plan.Steps) == 0 {
		t.Fatalf("plan steps were not recorded: %#v", plan)
	}
	if plan.Steps[0].ExecutorRunID == 0 || plan.Steps[0].ObservationRef == "" {
		t.Fatalf("plan step was not bound to executor observation: %#v", plan.Steps[0])
	}
}

func TestAgentFactRetrieverSemanticRecallReturnsVectorDiagnostics(t *testing.T) {
	now := time.Date(2026, 7, 1, 8, 0, 0, 0, time.UTC)
	repository := newFakeAgentConversationRepository()
	repository.factIndexes = []domain.AgentFactArchiveIndex{
		{
			ID:              1,
			CanonicalRef:    "transcript:1",
			FactType:        domain.AgentFactTypeTranscript,
			FactID:          1,
			UserID:          7,
			MemoryKind:      domain.AgentMemoryKindPreference,
			SummaryForIndex: "RAG-E2E semantic preference",
			ContextualText:  "RAG-E2E semantic preference says answer with conclusion first",
			IndexStatus:     domain.AgentFactIndexStatusReady,
			RiskLevel:       domain.AgentMemoryRiskLow,
			Importance:      80,
			Confidence:      0.9,
			UpdatedAt:       now,
		},
	}
	embedding := &fakeEmbeddingClient{
		response: llm.EmbeddingResponse{
			Model:      "test-embedding",
			Embeddings: [][]float32{{0.1, 0.2, 0.3}},
		},
	}
	retriever := newAgentFactRetriever(repository, embedding, "test-embedding", func() time.Time { return now })

	result, err := retriever.Recall(context.Background(), domain.AgentFactRecallPlan{
		Mode:         domain.AgentFactRecallModeSemantic,
		Query:        "RAG-E2E semantic preference",
		UserID:       7,
		Limit:        3,
		MaxRiskLevel: domain.AgentMemoryRiskMedium,
	})
	if err != nil {
		t.Fatalf("Recall() error = %v", err)
	}
	if result.Diagnostics.QueryEmbeddingStatus != "ready" || result.Diagnostics.QueryEmbeddingDimension != 3 || result.Diagnostics.VectorCandidateCount != 1 {
		t.Fatalf("diagnostics = %#v", result.Diagnostics)
	}
	if len(result.Hits) != 1 || !agentConversationStringSliceContains(result.Hits[0].HitSources, "vector") {
		t.Fatalf("hits = %#v", result.Hits)
	}
}

func TestAgentFactRetrieverSemanticRecallReturnsEmbeddingError(t *testing.T) {
	repository := newFakeAgentConversationRepository()
	retriever := newAgentFactRetriever(repository, &fakeEmbeddingClient{err: errors.New("embedding unavailable")}, "test-embedding", time.Now)

	_, err := retriever.Recall(context.Background(), domain.AgentFactRecallPlan{
		Mode:         domain.AgentFactRecallModeSemantic,
		Query:        "RAG-E2E semantic preference",
		UserID:       7,
		Limit:        3,
		MaxRiskLevel: domain.AgentMemoryRiskMedium,
	})
	if err == nil {
		t.Fatal("Recall() error = nil, want embedding error")
	}
}

func TestAgentConversationServiceCapturesLowRiskMemoryCandidate(t *testing.T) {
	now := time.Date(2026, 6, 30, 10, 0, 0, 0, time.UTC)
	repository := newFakeAgentConversationRepository()
	llmClient := &fakeAgentConversationLLM{memoryResponses: []llm.ChatResponse{fakeAgentMemoryClassificationResponse(domain.AgentJSON{
		"should_capture":        true,
		"memory_kind":           "preference",
		"confidence":            0.91,
		"importance":            82,
		"risk_level":            "low",
		"summary":               "用户偏好默认使用中文并保持客观分析风格。",
		"keywords":              []string{"中文", "客观分析"},
		"topic_decision":        "new_topic",
		"topic_title":           "回复风格偏好",
		"topic_summary":         "用户要求后续回复默认使用中文并保持客观分析风格。",
		"topic_intent":          "preference",
		"consolidation_reason":  "high_value",
		"should_create_chunk":   true,
		"chunk_title":           "回复风格偏好",
		"chunk_summary":         "用户偏好中文、客观分析风格。",
		"chunk_content":         "用户要求以后默认使用中文并保持客观分析风格。",
		"requires_confirmation": false,
		"reason":                "模型判断为可复用的长期偏好。",
	})}}
	service := NewAgentConversationService(repository, WithAgentConversationLLM(llmClient), WithAgentConversationNow(func() time.Time { return now }))

	service.captureMemoryCandidateFromTranscript(context.Background(), domain.AgentTranscriptEntry{
		ID:        10,
		SessionID: 20,
		TurnID:    30,
		UserID:    40,
		Role:      domain.AgentTranscriptRoleUser,
		Content:   "以后默认使用中文并保持客观分析风格",
		CreatedAt: now,
	})

	if len(repository.memoryCandidates) != 1 {
		t.Fatalf("memory candidates = %d, want 1", len(repository.memoryCandidates))
	}
	if repository.memoryCandidates[0].Status != domain.AgentMemoryCandidateApplied {
		t.Fatalf("candidate status = %q, want applied", repository.memoryCandidates[0].Status)
	}
	if len(repository.memoryBlocks) != 1 || repository.memoryBlocks[0].MemoryKind != domain.AgentMemoryKindPreference {
		t.Fatalf("memory blocks = %#v, want preference block", repository.memoryBlocks)
	}
	if len(repository.memoryChunks) != 1 || repository.memoryChunks[0].EmbeddingStatus != domain.AgentFactEmbeddingStatusPending {
		t.Fatalf("memory chunks = %#v, want one pending chunk", repository.memoryChunks)
	}
	if !fakeTraceEventExists(repository.traceEvents, "memory_classification", domain.AgentTraceEventSucceeded) {
		t.Fatalf("trace events = %#v, want succeeded memory classification", repository.traceEvents)
	}
}

func TestAgentConversationServiceRetriesEmptyMemoryClassificationResponse(t *testing.T) {
	now := time.Date(2026, 6, 30, 10, 5, 0, 0, time.UTC)
	repository := newFakeAgentConversationRepository()
	llmClient := &fakeAgentConversationLLM{memoryResponses: []llm.ChatResponse{
		{Provider: "openai_compatible", Model: "memory-classifier-model", Content: ""},
		fakeAgentMemoryClassificationResponse(domain.AgentJSON{
			"should_capture":        true,
			"memory_kind":           "preference",
			"confidence":            0.9,
			"importance":            84,
			"risk_level":            "low",
			"summary":               "用户偏好回答先给结论，再列风险和验证步骤。",
			"keywords":              []string{"结论", "风险", "验证"},
			"topic_decision":        "new_topic",
			"topic_title":           "回复结构偏好",
			"topic_summary":         "用户要求后续回答先给结论并列出风险和验证步骤。",
			"topic_intent":          "preference",
			"consolidation_reason":  "high_value",
			"should_create_chunk":   true,
			"chunk_title":           "回复结构偏好",
			"chunk_summary":         "用户偏好先结论、再风险和验证步骤。",
			"chunk_content":         "用户要求以后所有回答默认先给结论，然后列风险和验证步骤。",
			"requires_confirmation": false,
			"reason":                "重试后模型判断为可复用偏好。",
		}),
	}}
	service := NewAgentConversationService(repository, WithAgentConversationLLM(llmClient), WithAgentConversationNow(func() time.Time { return now }))

	service.captureMemoryCandidateFromTranscript(context.Background(), domain.AgentTranscriptEntry{
		ID:        12,
		SessionID: 22,
		TurnID:    32,
		UserID:    42,
		Role:      domain.AgentTranscriptRoleUser,
		Content:   "长期偏好：以后所有回答默认先给结论，然后列风险和验证步骤。",
		CreatedAt: now,
	})

	if llmClient.memoryIdx != 2 {
		t.Fatalf("memory classification calls = %d, want 2", llmClient.memoryIdx)
	}
	if len(repository.memoryCandidates) != 1 || len(repository.memoryChunks) != 1 {
		t.Fatalf("memory capture did not succeed after retry: candidates=%#v chunks=%#v", repository.memoryCandidates, repository.memoryChunks)
	}
	if !fakeTraceEventExists(repository.traceEvents, "memory_classification", domain.AgentTraceEventSucceeded) {
		t.Fatalf("trace events = %#v, want succeeded memory classification", repository.traceEvents)
	}
}

func TestAgentConversationServiceKeepsHighRiskMemoryCandidatePending(t *testing.T) {
	now := time.Date(2026, 6, 30, 10, 0, 0, 0, time.UTC)
	repository := newFakeAgentConversationRepository()
	llmClient := &fakeAgentConversationLLM{memoryResponses: []llm.ChatResponse{fakeAgentMemoryClassificationResponse(domain.AgentJSON{
		"should_capture":        true,
		"memory_kind":           "fact",
		"confidence":            0.88,
		"importance":            70,
		"risk_level":            "high",
		"summary":               "用户提供了敏感凭据类信息。",
		"keywords":              []string{"敏感信息"},
		"topic_decision":        "new_topic",
		"topic_title":           "敏感信息处理",
		"topic_summary":         "用户消息中包含敏感凭据，需要确认后再沉淀。",
		"topic_intent":          "security",
		"consolidation_reason":  "high_value",
		"should_create_chunk":   false,
		"requires_confirmation": true,
		"reason":                "模型判断为高风险记忆。",
	})}}
	service := NewAgentConversationService(repository, WithAgentConversationLLM(llmClient), WithAgentConversationNow(func() time.Time { return now }))

	service.captureMemoryCandidateFromTranscript(context.Background(), domain.AgentTranscriptEntry{
		ID:        11,
		SessionID: 21,
		TurnID:    31,
		UserID:    41,
		Role:      domain.AgentTranscriptRoleUser,
		Content:   "我的密码是 secret-token-123，以后记住",
		CreatedAt: now,
	})

	if len(repository.memoryCandidates) != 1 {
		t.Fatalf("memory candidates = %d, want 1", len(repository.memoryCandidates))
	}
	if repository.memoryCandidates[0].Status != domain.AgentMemoryCandidateRequiresConfirmation {
		t.Fatalf("candidate status = %q, want requires_confirmation", repository.memoryCandidates[0].Status)
	}
	if len(repository.memoryBlocks) != 0 {
		t.Fatalf("memory blocks = %#v, want none", repository.memoryBlocks)
	}
}

func TestMainAgentPlanSpecRequestIncludesPlanningContextProjection(t *testing.T) {
	now := time.Date(2026, 6, 29, 10, 0, 0, 0, time.UTC)
	repository := newFakeAgentConversationRepository()
	service := NewAgentConversationService(
		repository,
		WithAgentConversationNow(func() time.Time { return now }),
	)
	account := domain.ExternalAccount{UserID: 1}
	session := domain.AgentSession{ID: 2}
	turn := domain.AgentTurn{ID: 3}
	_, _ = repository.AppendTranscriptEntry(context.Background(), domain.AgentTranscriptEntry{
		SessionID: session.ID,
		TurnID:    1,
		UserID:    account.UserID,
		Role:      domain.AgentTranscriptRoleUser,
		Content:   "上一轮用户问题",
		CreatedAt: now.Add(-2 * time.Minute),
	})
	_, _ = repository.AppendTranscriptEntry(context.Background(), domain.AgentTranscriptEntry{
		SessionID: session.ID,
		TurnID:    1,
		UserID:    account.UserID,
		Role:      domain.AgentTranscriptRoleAssistant,
		Content:   "上一轮完整回答，不应在规划投影中被摘要截断。",
		CreatedAt: now.Add(-1 * time.Minute),
	})
	input := ReceiveChannelMessageInput{
		Provider:    "wechat_work",
		MsgType:     "text",
		TextContent: "继续刚才任务",
	}

	projection, err := service.mainAgentPlanningContextProjection(context.Background(), account, session, turn, input)
	if err != nil {
		t.Fatalf("mainAgentPlanningContextProjection() error = %v", err)
	}
	if projection["budget_profile"] != string(agent.ContextBudgetProfileMainPlanning) {
		t.Fatalf("budget profile = %#v", projection["budget_profile"])
	}
	recentMessages, ok := projection["recent_messages"].([]domain.AgentJSON)
	if !ok || len(recentMessages) != 2 {
		t.Fatalf("recent messages = %#v", projection["recent_messages"])
	}
	if recentMessages[1]["content"] != "上一轮完整回答，不应在规划投影中被摘要截断。" {
		t.Fatalf("recent message content = %#v", recentMessages[1])
	}
	report, ok := projection["context_budget_report"].(domain.AgentJSON)
	if !ok || report["recent_messages_tokens"] != 32000 {
		t.Fatalf("context budget report = %#v", projection["context_budget_report"])
	}

	request := service.mainAgentPlanSpecRequest(account, session, turn, input, projection, 1, nil, "")
	var payload map[string]any
	if err := json.Unmarshal([]byte(request.Messages[1].Content), &payload); err != nil {
		t.Fatalf("plan request payload unmarshal error = %v", err)
	}
	contextProjection, ok := payload["context_projection"].(map[string]any)
	if !ok {
		t.Fatalf("context projection missing from payload: %#v", payload)
	}
	if contextProjection["budget_profile"] != string(agent.ContextBudgetProfileMainPlanning) {
		t.Fatalf("payload context projection = %#v", contextProjection)
	}
}

func TestParseMainAgentPlanSpecJSONIncludesContextNeeds(t *testing.T) {
	raw := `{
		"goal": "回忆我之前说过的偏好",
		"intent": "查询历史偏好并回答",
		"task_type": "history_recall",
		"complexity": "standard",
		"requires_sub_agent": true,
		"direct_answer_allowed": false,
		"required_capabilities": ["conversation.query_history"],
		"subtasks": [],
		"evidence_requirements": [],
		"needs_recent_context": true,
		"needs_history_recall": true,
		"history_query_plan": {
			"mode": "search",
			"query": "偏好",
			"time_hint": "更早聊天",
			"reason": "用户明确要求回忆偏好",
			"limit": 6
		},
		"required_memory_types": ["preference"],
		"expected_evidence_scope": ["history_recall", "recent_context"],
		"max_iterations": 1,
		"final_answer_constraints": ["引用原文证据"],
		"metadata": {}
	}`
	spec, err := parseMainAgentPlanSpecJSON(raw)
	if err != nil {
		t.Fatalf("parseMainAgentPlanSpecJSON() error = %v", err)
	}
	if !spec.NeedsRecentContext || !spec.NeedsHistoryRecall {
		t.Fatalf("context needs = %#v", spec)
	}
	if spec.HistoryQueryPlan.Query != "偏好" || spec.HistoryQueryPlan.Limit != 6 {
		t.Fatalf("history query plan = %#v", spec.HistoryQueryPlan)
	}
	if len(spec.RequiredMemoryTypes) != 1 || spec.RequiredMemoryTypes[0] != "preference" {
		t.Fatalf("required memory types = %#v", spec.RequiredMemoryTypes)
	}
	if len(spec.ExpectedEvidenceScope) != 2 {
		t.Fatalf("expected evidence scope = %#v", spec.ExpectedEvidenceScope)
	}
}

func TestAgentTaskRouterBuildsQuickAnswerLightPlan(t *testing.T) {
	now := time.Date(2026, 7, 1, 15, 0, 0, 0, time.UTC)
	repository := newFakeAgentConversationRepository()
	llmClient := &fakeAgentConversationLLM{routeResponses: []llm.ChatResponse{fakeAgentTaskRouteResponse(domain.AgentJSON{
		"task_type":               "quick_answer",
		"confidence":              0.92,
		"needs_history_recall":    false,
		"needs_tools":             false,
		"requires_sub_agent":      false,
		"estimated_latency_class": "fast",
		"history_query":           "",
		"reason":                  "这是普通问答，可以快速回复。",
	})}}
	service := NewAgentConversationService(repository, WithAgentConversationLLM(llmClient), WithAgentConversationNow(func() time.Time { return now }))

	plan, _, err := service.createPlanForTurn(context.Background(), testAgentExternalAccount(now), domain.AgentSession{ID: 2, UserID: 1}, domain.AgentTurn{ID: 3, UserID: 1, SessionID: 2}, domain.AgentRun{ID: 4, SessionID: 2, TurnID: 3, ModelKey: "test-model"}, ReceiveChannelMessageInput{
		Provider:          domain.AgentProviderWeb,
		ProviderMessageID: "msg-route-quick",
		MsgType:           "text",
		TextContent:       "解释一下什么是市盈率",
		RequestID:         "req-route-quick",
	})
	if err != nil {
		t.Fatalf("createPlanForTurn() error = %v", err)
	}
	route := metadataMap(plan.Metadata, "task_route")
	if route["task_type"] != agentTaskRouteQuickAnswer || route["light_plan"] != true {
		t.Fatalf("task route metadata = %#v", route)
	}
	mainPlan := metadataMap(plan.Metadata, "main_agent_plan")
	if mainPlan["direct_answer_allowed"] != true || mainPlan["requires_sub_agent"] != false {
		t.Fatalf("main agent plan = %#v", mainPlan)
	}
	if len(plan.AllowedScopes) != 0 {
		t.Fatalf("allowed scopes = %#v, want empty quick answer scope", plan.AllowedScopes)
	}
	if fakeContextTraceContains(repository.contextTraces, "main_agent_plan_spec_valid") {
		t.Fatalf("quick route should not call full planner traces: %#v", repository.contextTraces)
	}
	if !fakeTraceEventExists(repository.traceEvents, "main_agent_task_route", domain.AgentTraceEventSucceeded) {
		t.Fatalf("trace events = %#v, want task route trace", repository.traceEvents)
	}
}

func TestAgentTaskRouterUsesPlanFromCombinedRequest(test *testing.T) {
	now := time.Date(2026, 7, 1, 15, 0, 0, 0, time.UTC)
	repository := newFakeAgentConversationRepository()
	route := domain.AgentJSON{
		"task_type": "deep_task", "confidence": 0.98, "needs_tools": true,
		"plan_spec": domain.AgentJSON{
			"goal": "继续查找公开网页", "intent": "搜索公开网页", "task_type": "research", "complexity": "standard",
			"required_capabilities": []string{"web.search"},
		},
	}
	llmClient := &fakeAgentConversationLLM{routeResponses: []llm.ChatResponse{fakeAgentTaskRouteResponse(route)}}
	service := NewAgentConversationService(repository, WithAgentConversationLLM(llmClient), WithAgentConversationNow(func() time.Time { return now }))
	plan, _, err := service.createPlanForTurn(context.Background(), testAgentExternalAccount(now), domain.AgentSession{ID: 2, UserID: 1}, domain.AgentTurn{ID: 3, UserID: 1, SessionID: 2}, domain.AgentRun{ID: 4, SessionID: 2, TurnID: 3}, ReceiveChannelMessageInput{Provider: domain.AgentProviderWeb, MsgType: "text", TextContent: "继续查找公开网页"})
	if err != nil || !strings.Contains(strings.Join(plan.AllowedScopes, ","), "web.search") || llmClient.calls != 1 {
		test.Fatalf("没有直接使用合并返回的计划：%v，%v，调用次数 %d", plan.AllowedScopes, err, llmClient.calls)
	}
}

func TestAgentFollowupRejectsIncompleteAndUnexpectedFields(test *testing.T) {
	for _, content := range []string{
		`{"intent":"derive_task","confidence":0.9,"reason":"继续检索","route":{"plan_spec":{"subtasks":[]}}`,
		`{"intent":"stop","confidence":0.9,"reason":"停止","route":{}}`,
		`{"intent":"retry","confidence":2,"reason":"重试"}`,
	} {
		if _, err := parseAgentFollowupDecision(content); !llm.CanRetryStructuredOutput(err) {
			test.Fatalf("应拒绝无效结构：%v", err)
		}
	}
	decision, err := parseAgentFollowupDecision("```json\n{\"intent\":\"retry\",\"confidence\":0.9,\"reason\":\"继续任务\"}\n```")
	if err != nil || decision.Intent != agentFollowupIntentRetry {
		test.Fatalf("解析有效决策失败：%+v，%v", decision, err)
	}
}

func TestAgentTaskRouterBuildsRAGAnswerLightPlan(t *testing.T) {
	now := time.Date(2026, 7, 1, 15, 0, 0, 0, time.UTC)
	repository := newFakeAgentConversationRepository()
	llmClient := &fakeAgentConversationLLM{routeResponses: []llm.ChatResponse{fakeAgentTaskRouteResponse(domain.AgentJSON{
		"task_type":               "rag_answer",
		"confidence":              0.88,
		"needs_history_recall":    true,
		"needs_tools":             false,
		"requires_sub_agent":      true,
		"estimated_latency_class": "normal",
		"history_query":           "用户之前的回复偏好",
		"reason":                  "用户要求结合历史上下文回答。",
	})}}
	service := NewAgentConversationService(repository, WithAgentConversationLLM(llmClient), WithAgentConversationNow(func() time.Time { return now }))

	plan, _, err := service.createPlanForTurn(context.Background(), testAgentExternalAccount(now), domain.AgentSession{ID: 2, UserID: 1}, domain.AgentTurn{ID: 3, UserID: 1, SessionID: 2}, domain.AgentRun{ID: 4, SessionID: 2, TurnID: 3, ModelKey: "test-model"}, ReceiveChannelMessageInput{
		Provider:          domain.AgentProviderWeb,
		ProviderMessageID: "msg-route-rag",
		MsgType:           "text",
		TextContent:       "我之前说过什么回复偏好吗",
		RequestID:         "req-route-rag",
	})
	if err != nil {
		t.Fatalf("createPlanForTurn() error = %v", err)
	}
	route := metadataMap(plan.Metadata, "task_route")
	if route["task_type"] != agentTaskRouteRAGAnswer || route["light_plan"] != true {
		t.Fatalf("task route metadata = %#v", route)
	}
	if !containsAgentString(plan.AllowedScopes, "conversation.query_history") {
		t.Fatalf("allowed scopes = %#v, want conversation.query_history", plan.AllowedScopes)
	}
	if !containsAgentString(plan.AllowedScopes, "memory.fact_recall") {
		t.Fatalf("allowed scopes = %#v, want memory.fact_recall", plan.AllowedScopes)
	}
	historyPlan := historyQueryPlanForTurn(plan)
	if historyPlan.Mode != string(domain.AgentFactRecallModeHybrid) || historyPlan.Query != "用户之前的回复偏好" {
		t.Fatalf("history query plan = %#v", historyPlan)
	}
	if fakeContextTraceContains(repository.contextTraces, "main_agent_plan_spec_valid") {
		t.Fatalf("rag route should not call full planner traces: %#v", repository.contextTraces)
	}
}

func TestAgentTaskRouterFallbacksWhenFullPlannerReturnsEmpty(t *testing.T) {
	now := time.Date(2026, 7, 1, 15, 30, 0, 0, time.UTC)
	repository := newFakeAgentConversationRepository()
	llmClient := &fakeAgentConversationLLM{
		planErr: errors.New("llm response is empty"),
		routeResponses: []llm.ChatResponse{fakeAgentTaskRouteResponse(domain.AgentJSON{
			"task_type":               "deep_task",
			"confidence":              0.84,
			"needs_history_recall":    false,
			"needs_tools":             true,
			"requires_sub_agent":      true,
			"estimated_latency_class": "slow",
			"history_query":           "",
			"candidate_capabilities":  []string{"web.search", "missing.capability"},
			"reason":                  "需要联网搜索和分析。",
		})},
	}
	service := NewAgentConversationService(repository, WithAgentConversationLLM(llmClient), WithAgentConversationNow(func() time.Time { return now }))

	plan, _, err := service.createPlanForTurn(context.Background(), testAgentExternalAccount(now), domain.AgentSession{ID: 2, UserID: 1}, domain.AgentTurn{ID: 3, UserID: 1, SessionID: 2}, domain.AgentRun{ID: 4, SessionID: 2, TurnID: 3, ModelKey: "test-model"}, ReceiveChannelMessageInput{
		Provider:          domain.AgentProviderWeb,
		ProviderMessageID: "msg-route-fallback",
		MsgType:           "text",
		TextContent:       "搜索最新港股消息并分析",
		RequestID:         "req-route-fallback",
	})
	if err != nil {
		t.Fatalf("createPlanForTurn() error = %v", err)
	}
	if !containsAgentString(plan.AllowedScopes, "web.search") || containsAgentString(plan.AllowedScopes, "missing.capability") {
		t.Fatalf("allowed scopes = %#v, want filtered web.search fallback", plan.AllowedScopes)
	}
	mainPlan := metadataMap(plan.Metadata, "main_agent_plan")
	if mainPlan["requires_sub_agent"] != false || mainPlan["direct_answer_allowed"] != false {
		t.Fatalf("main agent plan = %#v", mainPlan)
	}
	if !fakeTraceEventExists(repository.traceEvents, "main_agent_plan_spec", domain.AgentTraceEventFailed) {
		t.Fatalf("trace events = %#v, want failed full planner trace", repository.traceEvents)
	}
}

func TestAgentTaskRouterFallbacksWithDefaultCapabilityWhenRouteHasNoCandidates(t *testing.T) {
	now := time.Date(2026, 7, 4, 19, 20, 0, 0, time.UTC)
	repository := newFakeAgentConversationRepository()
	llmClient := &fakeAgentConversationLLM{
		planErr: errors.New("llm response is empty"),
		routeResponses: []llm.ChatResponse{fakeAgentTaskRouteResponse(domain.AgentJSON{
			"task_type":               "deep_task",
			"confidence":              0.82,
			"needs_history_recall":    false,
			"needs_tools":             true,
			"requires_sub_agent":      true,
			"estimated_latency_class": "slow",
			"candidate_capabilities":  []string{},
			"reason":                  "需要外部证据支持。",
		})},
	}
	service := NewAgentConversationService(repository, WithAgentConversationLLM(llmClient), WithAgentConversationNow(func() time.Time { return now }))

	plan, _, err := service.createPlanForTurn(context.Background(), testAgentExternalAccount(now), domain.AgentSession{ID: 2, UserID: 1}, domain.AgentTurn{ID: 3, UserID: 1, SessionID: 2}, domain.AgentRun{ID: 4, SessionID: 2, TurnID: 3, ModelKey: "test-model"}, ReceiveChannelMessageInput{
		Provider:          domain.AgentProviderWeb,
		ProviderMessageID: "msg-route-default-fallback",
		MsgType:           "text",
		TextContent:       "重新搜索最新比赛怎么样，下几场是什么",
		RequestID:         "req-route-default-fallback",
	})
	if err != nil {
		t.Fatalf("createPlanForTurn() error = %v", err)
	}
	if !containsAgentString(plan.AllowedScopes, "web.search") {
		t.Fatalf("allowed scopes = %#v, want web.search fallback", plan.AllowedScopes)
	}
	mainPlan := metadataMap(plan.Metadata, "main_agent_plan")
	mainPlanMetadata := metadataMap(domain.AgentJSON{"metadata": mainPlan["metadata"]}, "metadata")
	if !metadataStringSliceContains(mainPlanMetadata["fallback_capabilities"], "web.search") {
		t.Fatalf("main agent plan = %#v, want fallback capabilities metadata", mainPlan)
	}
	planningCall := metadataMap(plan.Metadata, "main_agent_planning_call")
	if planningCall["attempts"] != 0 {
		t.Fatalf("planning call metadata = %#v, want fallback attempts 0", planningCall)
	}
}

func TestConversationMemoryProviderExecutesPlannedHistoryQuery(t *testing.T) {
	now := time.Date(2026, 6, 29, 10, 0, 0, 0, time.UTC)
	repository := newFakeAgentConversationRepository()
	_, _ = repository.AppendTranscriptEntry(context.Background(), domain.AgentTranscriptEntry{
		SessionID: 2,
		TurnID:    1,
		UserID:    1,
		Role:      domain.AgentTranscriptRoleUser,
		Content:   "我的偏好是回答要先给结论。",
		CreatedAt: now.Add(-10 * time.Minute),
	})
	_, _ = repository.AppendTranscriptEntry(context.Background(), domain.AgentTranscriptEntry{
		SessionID: 2,
		TurnID:    1,
		UserID:    1,
		Role:      domain.AgentTranscriptRoleAssistant,
		Content:   "已记录该表达偏好。",
		CreatedAt: now.Add(-9 * time.Minute),
	})
	provider := agentConversationMemoryProvider{
		repository: repository,
		now:        func() time.Time { return now },
	}

	memory, err := provider.BuildConversationMemory(context.Background(), agent.ContextBuildInput{
		UserID:      1,
		SessionID:   2,
		TurnID:      3,
		MessageText: "我之前说过什么偏好吗",
		HistoryQueryPlan: agent.PlanHistoryQueryPlan{
			Mode:   "search",
			Query:  "偏好",
			Reason: "用户询问历史偏好",
			Limit:  5,
		},
	})
	if err != nil {
		t.Fatalf("BuildConversationMemory() error = %v", err)
	}
	if !memory.HistoryQueried {
		t.Fatal("planned history query was not executed")
	}
	if len(memory.HistoryResults) == 0 {
		t.Fatalf("history results = %#v", memory.HistoryResults)
	}
	if !strings.Contains(memory.HistoryResultContent, "召回原因：用户询问历史偏好") ||
		!strings.Contains(memory.HistoryResultContent, "我的偏好是回答要先给结论") {
		t.Fatalf("history result content = %q", memory.HistoryResultContent)
	}
}

func TestAgentWebSearchNormalizesQueryAndParsesRSSResults(t *testing.T) {
	if got := normalizeWebSearchQuery("搜索最新港股消息并分析"); got != "搜索最新港股消息并分析" {
		t.Fatalf("normalized query = %q", got)
	}
	bingHTML := `<html><body><ol><li class="b_algo"><h2><a href="https://example.com/hk-web">港股收评：恒指下跌，科技股走弱</a></h2><div class="b_caption"><p>港股主要指数回落，市场关注南向资金。</p></div></li><li class="b_algo"><h2><a href="https://example.com/us">美股新闻</a></h2><div class="b_caption"><p>美股科技股上涨。</p></div></li></ol></body></html>`
	bingResults := parseBingResults([]byte(bingHTML), 5)
	if len(bingResults) != 2 || bingResults[0].Title != "港股收评：恒指下跌，科技股走弱" {
		t.Fatalf("bing results = %#v", bingResults)
	}
	mixedResults := []agentWebSearchResult{
		{
			Title:   "港美股交易怎么操作？新手完整交易流程讲解",
			Source:  "湾区阿瑟",
			URL:     "https://bayase.com/hk-us-stock-guide",
			Snippet: "大陆居民如何开户，讲解港股和美股交易规则、账户开通和零基础教程。",
		},
		{
			Title:       "港股收评：恒生指数下跌，科技股走弱",
			Source:      "财联社",
			URL:         "https://example.com/hk-news",
			Snippet:     "南向资金净卖出，腾讯、美团等科技股承压。",
			PublishedAt: "Fri, 26 Jun 2026 13:00:00 GMT",
		},
	}
	if len(mixedResults) != 2 {
		t.Fatalf("mixed results = %#v", mixedResults)
	}
	body := `<?xml version="1.0" encoding="UTF-8"?><rss><channel><item><title>港股风向标：恒指反弹受阻</title><link>https://example.com/hk-news</link><description><![CDATA[<p>恒指反弹受阻，科技股成交额放大。</p>]]></description><pubDate>Fri, 26 Jun 2026 12:00:00 GMT</pubDate><source>财联社</source></item></channel></rss>`
	results := parseRSSSearchResults([]byte(body), 5)
	if len(results) != 1 {
		t.Fatalf("results = %#v", results)
	}
	if results[0].Title != "港股风向标：恒指反弹受阻" || results[0].Source != "财联社" || results[0].URL != "https://example.com/hk-news" {
		t.Fatalf("result = %#v", results[0])
	}
	if !strings.Contains(results[0].Snippet, "恒指反弹受阻") {
		t.Fatalf("snippet = %q", results[0].Snippet)
	}
}

func TestAgentConversationServiceFailsWeChatSearchWhenLLMReturnsEmpty(t *testing.T) {
	now := time.Date(2026, 6, 26, 21, 15, 0, 0, time.UTC)
	publishedAt := now.Add(-30 * time.Minute)
	repository := newFakeAgentConversationRepository()
	resolver := &fakeAgentExternalAccountResolver{account: testAgentExternalAccount(now)}
	llmClient := &fakeAgentConversationLLM{
		planKeys: []string{"feed.query_recent_items", "web.search"},
		err:      domain.NewAppError(domain.ErrorKindUnavailable, "llm_empty_response", "llm response is empty", "test", true, nil),
	}
	sender := &fakeAgentConversationSender{result: notifier.ChannelSendResult{MessageID: "wx-msg-search"}}
	webFetchCalls := 0
	service := NewAgentConversationService(
		repository,
		WithAgentConversationLLM(llmClient),
		WithAgentConversationSender(sender),
		WithAgentConversationExternalAccountResolver(resolver),
		WithAgentConversationUserContextProvider(&fakeAgentUserContextProvider{}),
		WithAgentConversationRecentItemsProvider(&fakeAgentRecentItemsProvider{itemsBySource: map[int64][]domain.Item{
			0: {
				{
					ID:          101,
					SourceName:  "财经源",
					Title:       "美伊谈判：中国用何利器削弱美国制裁",
					URL:         "https://example.com/feed/hk-tech",
					Summary:     "这是一条与港股走势无关的订阅源新闻。",
					PublishedAt: &publishedAt,
					FetchedAt:   now,
				},
			},
		}}),
		WithAgentConversationWebFetcher(func(_ context.Context, rawURL string) ([]byte, string, int, string, error) {
			webFetchCalls++
			if strings.Contains(rawURL, "duckduckgo.com") {
				body := `<html><body><div class="anomaly-modal">challenge</div></body></html>`
				return []byte(body), rawURL, 202, "text/html; charset=utf-8", nil
			}
			if strings.Contains(rawURL, "news.google.com/rss/search") {
				pubDate := now.UTC().Format(time.RFC1123Z)
				body := fmt.Sprintf(`<rss version="2.0"><channel><item><title>港股收盘：恒指下跌，科技股走弱</title><link>https://example.com/hk-market-close-1</link><description>恒生指数下跌，市场关注美元与资金流向。</description><pubDate>%s</pubDate></item><item><title>最新港股追踪：南向资金回流观察</title><link>https://example.com/hk-market-close-2</link><description>港股科技股成交放大。</description><pubDate>%s</pubDate></item></channel></rss>`, pubDate, pubDate)
				return []byte(body), rawURL, 200, "application/rss+xml; charset=utf-8", nil
			}
			return nil, rawURL, 404, "text/plain", errors.New("unexpected test url")
		}),
		WithAgentConversationNow(func() time.Time { return now }),
		WithAgentConversationInlineProcessing(true),
	)

	result, err := service.ReceiveWeChatWorkAppMessage(context.Background(), ReceiveChannelMessageInput{
		ProviderMessageID: "msg-hk-search",
		CorpID:            "corp-a",
		AgentID:           "1000002",
		ExternalUserID:    "zhangsan",
		MsgType:           "text",
		TextContent:       "搜索最新港股消息并分析",
		RequestID:         "request-hk-search",
		TraceID:           "trace-hk-search",
	})
	if err != nil {
		t.Fatalf("ReceiveWeChatWorkAppMessage() error = %v", err)
	}
	if result.Turn.Status != domain.AgentTurnStatusFailed || result.Plan.Status != domain.AgentPlanStatusFailed {
		t.Fatalf("turn=%q plan=%q error=%q", result.Turn.Status, result.Plan.Status, result.Plan.ErrorMessage)
	}
	if !strings.Contains(result.Reply, "这次任务没有完成") {
		t.Fatalf("reply = %q", result.Reply)
	}
	if webFetchCalls != 0 {
		t.Fatalf("web fetch calls = %d, want 0", webFetchCalls)
	}
	if !containsAgentString(result.Plan.AllowedScopes, "web.search") {
		t.Fatalf("allowed scopes = %#v", result.Plan.AllowedScopes)
	}
	controllerRun := repository.runs[0]
	if !containsAgentString(controllerRun.CapabilityScope, "web.search") || containsAgentString(controllerRun.CapabilityScope, "source.query_latest_items") {
		t.Fatalf("controller scope = %#v", controllerRun.CapabilityScope)
	}
	if !fakeContextTraceContains(repository.contextTraces, "controller_scope_aligned") {
		t.Fatalf("traces = %#v observations = %#v", repository.contextTraces, repository.observations)
	}
}

func TestAgentConversationServiceFallsBackToTextWhenFinalReportTemplateFails(t *testing.T) {
	now := time.Date(2026, 6, 24, 17, 0, 0, 0, time.UTC)
	repository := newFakeAgentConversationRepository()
	resolver := &fakeAgentExternalAccountResolver{account: testAgentExternalAccount(now)}
	llmClient := &fakeAgentConversationLLM{
		response: llm.ChatResponse{
			Provider: "openai_compatible",
			Model:    "custom-model",
			Content:  "最终结果",
		},
	}
	sender := &fakeAgentConversationSender{
		result:      notifier.ChannelSendResult{MessageID: "wx-text-1"},
		templateErr: domain.NewAppError(domain.ErrorKindUnavailable, "template_failed", "template failed", "test", true, nil),
	}
	service := NewAgentConversationService(
		repository,
		WithAgentConversationLLM(llmClient),
		WithAgentConversationSender(sender),
		WithAgentConversationExternalAccountResolver(resolver),
		WithAgentConversationNow(func() time.Time { return now }),
		WithAgentConversationInlineProcessing(true),
		WithAgentConversationPublicBaseURL("https://messagefeed.example"),
	)

	result, err := service.ReceiveWeChatWorkAppMessage(context.Background(), ReceiveChannelMessageInput{
		ProviderMessageID: "msg-final-fallback",
		CorpID:            "corp-a",
		AgentID:           "1000002",
		ExternalUserID:    "zhangsan",
		MsgType:           "text",
		TextContent:       "执行任务",
	})
	if err != nil {
		t.Fatalf("ReceiveWeChatWorkAppMessage() error = %v", err)
	}
	if result.Reply != "最终结果" || sender.templateCalls != 1 || sender.calls != 1 {
		t.Fatalf("reply=%q templateCalls=%d textCalls=%d", result.Reply, sender.templateCalls, sender.calls)
	}
	if sender.sent.Content != "最终结果" {
		t.Fatalf("fallback text = %#v", sender.sent)
	}
	replyAudit := fakeAuditByType(repository.audits, "wechat_work.reply_sent")
	if replyAudit.Metadata["message_type"] != "text_fallback" ||
		replyAudit.Metadata["template_status"] != "failed" ||
		replyAudit.Metadata["text_status"] != "succeeded" ||
		replyAudit.Metadata["progress_url"] == "" {
		t.Fatalf("reply audit metadata = %#v", replyAudit.Metadata)
	}
}

func TestAgentConversationServiceHandlesWeChatButtonCallback(t *testing.T) {
	now := time.Date(2026, 6, 24, 17, 30, 0, 0, time.UTC)
	repository := newFakeAgentConversationRepository()
	repository.session = domain.AgentSession{
		ID:                2,
		UserID:            1,
		ExternalAccountID: 10,
		Provider:          domain.AgentProviderWeChatWorkApp,
		Status:            domain.AgentSessionStatusActive,
		StartedAt:         now.Add(-time.Hour),
		LastActiveAt:      now.Add(-time.Minute),
	}
	repository.plans = []domain.AgentPlan{
		{ID: 9, UserID: 1, SessionID: 2, Status: domain.AgentPlanStatusExecuting, Summary: "执行任务", CreatedAt: now.Add(-time.Minute), UpdatedAt: now.Add(-time.Minute)},
	}
	account := testAgentExternalAccount(now)
	account.ActiveAgentSessionID = 2
	resolver := &fakeAgentExternalAccountResolver{account: account}
	sender := &fakeAgentConversationSender{result: notifier.ChannelSendResult{MessageID: "wx-button-1"}}
	llmClient := &fakeAgentConversationLLM{}
	service := NewAgentConversationService(
		repository,
		WithAgentConversationLLM(llmClient),
		WithAgentConversationSender(sender),
		WithAgentConversationExternalAccountResolver(resolver),
		WithAgentConversationNow(func() time.Time { return now }),
		WithAgentConversationPublicBaseURL("https://messagefeed.example"),
		WithAgentConversationInlineProcessing(true),
	)

	result, err := service.ReceiveWeChatWorkAppMessage(context.Background(), ReceiveChannelMessageInput{
		ProviderMessageID: "button-msg-1",
		CorpID:            "corp-a",
		AgentID:           "1000002",
		ExternalUserID:    "zhangsan",
		MsgType:           "event",
		EventType:         "template_card_event",
		EventKey:          "view_progress",
		RequestID:         "request-button-1",
		TraceID:           "trace-button-1",
	})
	if err != nil {
		t.Fatalf("ReceiveWeChatWorkAppMessage() error = %v", err)
	}
	if result.Plan.ID != 9 ||
		!strings.Contains(result.Reply, "按钮操作已处理") ||
		!strings.Contains(result.Reply, "https://messagefeed.example/agent/plans/9") {
		t.Fatalf("result = %#v", result)
	}
	if llmClient.feedbackIdx != 0 {
		t.Fatalf("系统回执的模型调用次数应为零，实际为 %d", llmClient.feedbackIdx)
	}
	if !fakeAuditContains(repository.audits, "agent.button_direct_control") {
		t.Fatalf("audits = %#v", repository.audits)
	}
	if repository.inbound.Status != domain.AgentInboundMessageStatusSucceeded {
		t.Fatalf("inbound status = %q", repository.inbound.Status)
	}
	if sender.calls == 0 || !strings.Contains(sender.sent.Content, "按钮操作已处理") {
		t.Fatalf("sent = %#v calls=%d", sender.sent, sender.calls)
	}
}

func TestAgentConversationServiceButtonCallbackRetriesFailedPlan(t *testing.T) {
	now := time.Date(2026, 6, 24, 17, 40, 0, 0, time.UTC)
	repository := newFakeAgentConversationRepository()
	repository.session = domain.AgentSession{ID: 2, UserID: 1, ExternalAccountID: 10, Provider: domain.AgentProviderWeChatWorkApp, Status: domain.AgentSessionStatusActive, StartedAt: now.Add(-time.Hour), LastActiveAt: now.Add(-time.Minute)}
	repository.plans = []domain.AgentPlan{
		{
			ID:        9,
			UserID:    1,
			SessionID: 2,
			Status:    domain.AgentPlanStatusFailed,
			Summary:   "执行失败任务",
			CreatedAt: now.Add(-time.Minute),
			UpdatedAt: now.Add(-time.Minute),
			Steps: []domain.AgentPlanStep{
				{ID: 11, PlanID: 9, Status: domain.AgentPlanStepStatusFailed, MaxRetries: 2, RetryCount: 0, FailureStrategy: "retry", ErrorMessage: "timeout", UpdatedAt: now.Add(-time.Minute)},
			},
		},
	}
	account := testAgentExternalAccount(now)
	account.ActiveAgentSessionID = 2
	service := NewAgentConversationService(
		repository,
		WithAgentConversationLLM(&fakeAgentConversationLLM{}),
		WithAgentConversationSender(&fakeAgentConversationSender{}),
		WithAgentConversationExternalAccountResolver(&fakeAgentExternalAccountResolver{account: account}),
		WithAgentConversationNow(func() time.Time { return now }),
		WithAgentConversationPublicBaseURL("https://messagefeed.example"),
		WithAgentConversationInlineProcessing(true),
	)

	result, err := service.ReceiveWeChatWorkAppMessage(context.Background(), ReceiveChannelMessageInput{
		ProviderMessageID: "button-retry-1",
		CorpID:            "corp-a",
		AgentID:           "1000002",
		ExternalUserID:    "zhangsan",
		MsgType:           "event",
		EventType:         "template_card_event",
		EventKey:          "retry_plan",
	})
	if err != nil {
		t.Fatalf("ReceiveWeChatWorkAppMessage() error = %v", err)
	}
	if result.Plan.Status != domain.AgentPlanStatusExecuting || !strings.Contains(result.Reply, "按钮操作已处理") {
		t.Fatalf("result = %#v", result)
	}
	if repository.plans[0].Steps[0].Status != domain.AgentPlanStepStatusApproved || repository.plans[0].Steps[0].RetryCount != 1 {
		t.Fatalf("step = %#v", repository.plans[0].Steps[0])
	}
	if !fakeAuditContains(repository.audits, "agent.button_direct_control") {
		t.Fatalf("audits = %#v", repository.audits)
	}
}

func TestAgentConversationServiceButtonCallbackCancelsScheduledTask(t *testing.T) {
	now := time.Date(2026, 6, 24, 17, 50, 0, 0, time.UTC)
	lockedAt := now.Add(-time.Second)
	leaseUntil := now.Add(time.Minute)
	repository := newFakeAgentConversationRepository()
	repository.session = domain.AgentSession{ID: 2, UserID: 1, ExternalAccountID: 10, Provider: domain.AgentProviderWeChatWorkApp, Status: domain.AgentSessionStatusActive, StartedAt: now.Add(-time.Hour), LastActiveAt: now.Add(-time.Minute)}
	repository.plans = []domain.AgentPlan{{ID: 9, UserID: 1, SessionID: 2, Status: domain.AgentPlanStatusExecuting, Summary: "执行定时任务", CreatedAt: now.Add(-time.Minute), UpdatedAt: now.Add(-time.Minute)}}
	repository.scheduledTasks = []domain.AgentScheduledTask{
		{ID: 30, UserID: 1, SessionID: 2, PlanID: 9, Status: domain.AgentScheduledTaskStatusQueued, Goal: "日报", ScheduledAt: now.Add(time.Hour), LockedBy: "worker-1", LockedAt: &lockedAt, LeaseUntil: &leaseUntil, UpdatedAt: now.Add(-time.Minute)},
	}
	account := testAgentExternalAccount(now)
	account.ActiveAgentSessionID = 2
	service := NewAgentConversationService(
		repository,
		WithAgentConversationLLM(&fakeAgentConversationLLM{}),
		WithAgentConversationSender(&fakeAgentConversationSender{}),
		WithAgentConversationExternalAccountResolver(&fakeAgentExternalAccountResolver{account: account}),
		WithAgentConversationNow(func() time.Time { return now }),
		WithAgentConversationPublicBaseURL("https://messagefeed.example"),
		WithAgentConversationInlineProcessing(true),
	)

	result, err := service.ReceiveWeChatWorkAppMessage(context.Background(), ReceiveChannelMessageInput{
		ProviderMessageID: "button-cancel-1",
		CorpID:            "corp-a",
		AgentID:           "1000002",
		ExternalUserID:    "zhangsan",
		MsgType:           "event",
		EventType:         "template_card_event",
		EventKey:          "cancel_scheduled_task",
	})
	if err != nil {
		t.Fatalf("ReceiveWeChatWorkAppMessage() error = %v", err)
	}
	if !strings.Contains(result.Reply, "按钮操作已处理") ||
		repository.scheduledTasks[0].Status != domain.AgentScheduledTaskStatusCanceled ||
		repository.scheduledTasks[0].LockedBy != "" ||
		repository.scheduledTasks[0].LockedAt != nil ||
		repository.scheduledTasks[0].LeaseUntil != nil {
		t.Fatalf("result = %#v task = %#v", result, repository.scheduledTasks[0])
	}
	if !fakeAuditContains(repository.audits, "agent.button_direct_control") {
		t.Fatalf("audits = %#v", repository.audits)
	}
}

func TestAgentConversationServiceReceivesWebAgentTask(t *testing.T) {
	now := time.Date(2026, 6, 25, 10, 0, 0, 0, time.UTC)
	repository := newFakeAgentConversationRepository()
	repository.externalAccounts = []domain.ExternalAccount{
		{
			ID:             42,
			UserID:         7,
			Provider:       domain.AgentProviderWeChatWorkApp,
			CorpID:         "corp-a",
			AgentID:        "1000002",
			ExternalUserID: "zhangsan",
			DisplayName:    "张三",
			BindingStatus:  domain.ExternalAccountBindingStatusActive,
			VerifiedAt:     &now,
			LastSeenAt:     &now,
		},
	}
	llmClient := &fakeAgentConversationLLM{
		response: llm.ChatResponse{
			Provider: "openai_compatible",
			Model:    "custom-model",
			Content:  "Web 任务已处理",
		},
	}
	sender := &fakeAgentConversationSender{result: notifier.ChannelSendResult{MessageID: "wx-msg-1"}}
	service := NewAgentConversationService(
		repository,
		WithAgentConversationLLM(llmClient),
		WithAgentConversationSender(sender),
		WithAgentConversationNow(func() time.Time { return now }),
		WithAgentConversationPublicBaseURL("https://messagefeed.example"),
	)

	result, err := service.ReceiveWebAgentTask(context.Background(), CurrentAuth{
		Authenticated: true,
		User: domain.User{
			ID:          7,
			Username:    "web-user",
			DisplayName: "Web User",
		},
	}, ReceiveWebAgentTaskInput{
		Message:   "请总结最近订阅内容",
		Channel:   "web",
		RequestID: "request-1",
		TraceID:   "trace-1",
	})
	if err != nil {
		t.Fatalf("ReceiveWebAgentTask() error = %v", err)
	}
	if repository.account.Provider != domain.AgentProviderWeb || repository.account.UserID != 7 {
		t.Fatalf("web account = %#v", repository.account)
	}
	if repository.inbound.Provider != domain.AgentProviderWeb || repository.inbound.ProviderMessageID != "web:7:request-1" {
		t.Fatalf("inbound = %#v", repository.inbound)
	}
	if result.Session.Provider != domain.AgentProviderWeb || result.Session.ID == 0 {
		t.Fatalf("session = %#v", result.Session)
	}
	if result.Turn.Status != string(domain.AgentTurnStatusSucceeded) {
		t.Fatalf("turn = %#v", result.Turn)
	}
	wantProgressURL := "https://messagefeed.example/agent/plans/" + strconv.FormatInt(result.Plan.ID, 10)
	if result.Plan.ID == 0 || result.ProgressURL != wantProgressURL {
		t.Fatalf("plan/progress = %#v / %q, want %q", result.Plan, result.ProgressURL, wantProgressURL)
	}
	if sender.templateCalls != 1 || sender.sentTemplate.ToUser != "zhangsan" || sender.sentTemplate.URL != wantProgressURL {
		t.Fatalf("web task final report template = %#v calls=%d, want url %q", sender.sentTemplate, sender.templateCalls, wantProgressURL)
	}
	if sender.calls != 1 || sender.sent.ToUser != "zhangsan" || !strings.Contains(sender.sent.Content, wantProgressURL) {
		t.Fatalf("web task final report text = %#v calls=%d, want progress url %q", sender.sent, sender.calls, wantProgressURL)
	}
	replyAudit := fakeAuditByType(repository.audits, "wechat_work.reply_sent")
	if replyAudit.Metadata["source_provider"] != domain.AgentProviderWeb ||
		replyAudit.Metadata["target_external_user_id"] != "zhangsan" ||
		replyAudit.Metadata["progress_url"] != wantProgressURL {
		t.Fatalf("web final report audit metadata = %#v", replyAudit.Metadata)
	}
}

func TestAgentConversationServiceThrottlesWebAgentTaskByUserPolicy(t *testing.T) {
	now := time.Date(2026, 6, 25, 10, 30, 0, 0, time.UTC)
	repository := newFakeAgentConversationRepository()
	repository.preference = defaultAgentNotificationPreference(7, now)
	repository.preference.MaxConcurrentTasks = 1
	repository.plans = append(repository.plans, domain.AgentPlan{
		ID:        99,
		UserID:    7,
		Status:    domain.AgentPlanStatusExecuting,
		Goal:      "已有任务",
		CreatedAt: now.Add(-time.Minute),
		UpdatedAt: now.Add(-time.Minute),
	})
	service := NewAgentConversationService(
		repository,
		WithAgentConversationNow(func() time.Time { return now }),
	)

	_, err := service.ReceiveWebAgentTask(context.Background(), CurrentAuth{
		Authenticated: true,
		User:          domain.User{ID: 7, Username: "web-user"},
	}, ReceiveWebAgentTaskInput{Message: "再开一个任务", Channel: "web", RequestID: "request-throttle"})
	if err == nil {
		t.Fatal("ReceiveWebAgentTask() error = nil, want throttled")
	}
	if len(repository.audits) != 1 || repository.audits[0].EventType != "agent.task_admission_throttled" {
		t.Fatalf("audits = %#v", repository.audits)
	}
	if repository.inbound.ID != 0 {
		t.Fatalf("inbound should not be created: %#v", repository.inbound)
	}
}

func TestAgentConversationServiceRejectsWebAgentTaskWhenDailyQuotaExceeded(t *testing.T) {
	now := time.Date(2026, 6, 25, 10, 45, 0, 0, time.UTC)
	repository := newFakeAgentConversationRepository()
	repository.preference = defaultAgentNotificationPreference(7, now)
	repository.preference.DailyTaskQuota = 1
	repository.plans = append(repository.plans, domain.AgentPlan{
		ID:        99,
		UserID:    7,
		Status:    domain.AgentPlanStatusCompleted,
		Goal:      "今日任务",
		CreatedAt: now.Add(-time.Hour),
		UpdatedAt: now.Add(-time.Minute),
	})
	llmClient := &fakeAgentConversationLLM{
		followupIntent: agentFollowupIntentQuestion,
	}
	service := NewAgentConversationService(
		repository,
		WithAgentConversationLLM(llmClient),
		WithAgentConversationNow(func() time.Time { return now }),
	)

	_, err := service.ReceiveWebAgentTask(context.Background(), CurrentAuth{
		Authenticated: true,
		User:          domain.User{ID: 7, Username: "web-user"},
	}, ReceiveWebAgentTaskInput{Message: "今日第二个任务", Channel: "web", RequestID: "request-quota"})
	if err == nil {
		t.Fatal("ReceiveWebAgentTask() error = nil, want quota exceeded")
	}
	if len(repository.audits) != 1 || repository.audits[0].Status != "quota_exceeded" {
		t.Fatalf("audits = %#v", repository.audits)
	}
	if repository.audits[0].Metadata["daily_task_quota"] != 1 {
		t.Fatalf("audit metadata = %#v", repository.audits[0].Metadata)
	}
}

func TestAgentConversationServiceSupersedesActiveWebPlanForNewTask(t *testing.T) {
	now := time.Date(2026, 6, 25, 11, 0, 0, 0, time.UTC)
	repository := newFakeAgentConversationRepository()
	repository.session = domain.AgentSession{
		ID:                10,
		UserID:            7,
		ExternalAccountID: 1,
		Provider:          domain.AgentProviderWeb,
		Status:            domain.AgentSessionStatusActive,
		StartedAt:         now.Add(-time.Minute),
		LastActiveAt:      now.Add(-time.Minute),
	}
	repository.plans = []domain.AgentPlan{{
		ID:        20,
		UserID:    7,
		SessionID: 10,
		Status:    domain.AgentPlanStatusExecuting,
		Goal:      "汇总订阅源",
		Metadata:  domain.AgentJSON{},
		Steps: []domain.AgentPlanStep{{
			ID:            2001,
			PlanID:        20,
			StepOrder:     1,
			Status:        domain.AgentPlanStepStatusExecuting,
			Title:         "旧任务执行中",
			CapabilityKey: "feed.query_recent_items",
		}},
		CreatedAt: now.Add(-time.Minute),
		UpdatedAt: now.Add(-time.Minute),
	}}
	llmClient := &fakeAgentConversationLLM{
		followupIntent: agentFollowupIntentAppendConstraints,
		response: llm.ChatResponse{
			Provider: "openai_compatible",
			Model:    "custom-model",
			Content:  "这是新任务回复",
		},
	}
	service := NewAgentConversationService(
		repository,
		WithAgentConversationLLM(llmClient),
		WithAgentConversationNow(func() time.Time { return now }),
		WithAgentConversationPublicBaseURL("https://messagefeed.example"),
	)

	result, err := service.ReceiveWebAgentTask(context.Background(), CurrentAuth{
		Authenticated: true,
		User:          domain.User{ID: 7, Username: "web-user"},
	}, ReceiveWebAgentTaskInput{
		SessionID: 10,
		Message:   "补充：只看未读内容",
		Channel:   "web",
		RequestID: "request-append",
	})
	if err != nil {
		t.Fatalf("ReceiveWebAgentTask() error = %v", err)
	}
	if result.Plan.ID == 20 || len(repository.plans) != 2 {
		t.Fatalf("plan result = %#v, plans = %#v", result.Plan, repository.plans)
	}
	if repository.plans[0].Status != domain.AgentPlanStatusFailed || repository.plans[0].Steps[0].Status != domain.AgentPlanStepStatusFailed {
		t.Fatalf("old plan was not stopped: %#v", repository.plans[0])
	}
	if _, ok := repository.plans[0].Metadata["superseded_by"]; !ok {
		t.Fatalf("old plan metadata missing superseded_by: %#v", repository.plans[0].Metadata)
	}
	if result.Turn.InputText != "补充：只看未读内容" {
		t.Fatalf("新任务未保留当前输入：%#v", result.Turn)
	}
	if fakeAuditContains(repository.audits, "agent.plan_input_appended") {
		t.Fatalf("audits = %#v", repository.audits)
	}
	if !fakeAuditContains(repository.audits, "agent.plan_superseded") {
		t.Fatalf("audits missing superseded event = %#v", repository.audits)
	}
}

func TestAgentConversationServiceStopsActiveWebPlan(t *testing.T) {
	now := time.Date(2026, 6, 25, 11, 30, 0, 0, time.UTC)
	repository := newFakeAgentConversationRepository()
	repository.session = domain.AgentSession{ID: 11, UserID: 7, ExternalAccountID: 1, Provider: domain.AgentProviderWeb, Status: domain.AgentSessionStatusActive}
	repository.plans = []domain.AgentPlan{{
		ID:        21,
		UserID:    7,
		SessionID: 11,
		Status:    domain.AgentPlanStatusExecuting,
		Goal:      "分析订阅源",
		Metadata:  domain.AgentJSON{},
		CreatedAt: now.Add(-time.Minute),
		UpdatedAt: now.Add(-time.Minute),
	}}
	llmClient := &fakeAgentConversationLLM{followupIntent: agentFollowupIntentStop}
	service := NewAgentConversationService(
		repository,
		WithAgentConversationLLM(llmClient),
		WithAgentConversationNow(func() time.Time { return now }),
	)

	result, err := service.ReceiveWebAgentTask(context.Background(), CurrentAuth{
		Authenticated: true,
		User:          domain.User{ID: 7, Username: "web-user"},
	}, ReceiveWebAgentTaskInput{SessionID: 11, Message: "停止这个任务", Channel: "web"})
	if err != nil {
		t.Fatalf("ReceiveWebAgentTask() error = %v", err)
	}
	if result.Plan.Status != string(domain.AgentPlanStatusFailed) {
		t.Fatalf("plan = %#v stored = %#v", result.Plan, repository.plans[0])
	}
	if _, ok := repository.plans[0].Metadata["stop"]; !ok {
		t.Fatalf("stop metadata missing: %#v", repository.plans[0].Metadata)
	}
	if !fakeAuditContains(repository.audits, "agent.plan_stopped") {
		t.Fatalf("audits = %#v", repository.audits)
	}
}

func TestAgentConversationServiceStopAgentPlanConvergesRuntimeState(t *testing.T) {
	now := time.Date(2026, 6, 27, 15, 0, 0, 0, time.UTC)
	repository := newFakeAgentConversationRepository()
	repository.plans = []domain.AgentPlan{{
		ID:        31,
		UserID:    7,
		SessionID: 11,
		TurnID:    62,
		Status:    domain.AgentPlanStatusExecuting,
		Goal:      "分析市场消息",
		Metadata:  domain.AgentJSON{},
		Steps: []domain.AgentPlanStep{
			{ID: 101, PlanID: 31, StepOrder: 1, Status: domain.AgentPlanStepStatusPending, Title: "待执行"},
			{ID: 102, PlanID: 31, StepOrder: 2, Status: domain.AgentPlanStepStatusExecuting, Title: "执行中"},
			{ID: 103, PlanID: 31, StepOrder: 3, Status: domain.AgentPlanStepStatusCompleted, Title: "已完成"},
		},
		CreatedAt: now.Add(-time.Minute),
		UpdatedAt: now.Add(-time.Minute),
	}}
	repository.runs = []domain.AgentRun{{
		ID:        17,
		SessionID: 11,
		TurnID:    62,
		Role:      domain.AgentRunRoleController,
		Status:    domain.AgentRunStatusRunning,
		StartedAt: now.Add(-time.Minute),
		CreatedAt: now.Add(-time.Minute),
		UpdatedAt: now.Add(-time.Minute),
	}}
	repository.turns = []domain.AgentTurn{{
		ID:        62,
		UserID:    7,
		SessionID: 11,
		Status:    domain.AgentTurnStatusRunning,
		StartedAt: now.Add(-time.Minute),
		CreatedAt: now.Add(-time.Minute),
		UpdatedAt: now.Add(-time.Minute),
	}}
	llmClient := &fakeAgentConversationLLM{
		followupIntent: agentFollowupIntentQuestion,
	}
	service := NewAgentConversationService(
		repository,
		WithAgentConversationLLM(llmClient),
		WithAgentConversationNow(func() time.Time { return now }),
	)

	result, err := service.StopAgentPlan(context.Background(), CurrentAuth{
		Authenticated: true,
		User:          domain.User{ID: 7, Username: "web-user"},
	}, 31, StopAgentPlanInput{Reason: "用户停止执行"})
	if err != nil {
		t.Fatalf("StopAgentPlan() error = %v", err)
	}
	if result.Plan.Status != string(domain.AgentPlanStatusExecuting) || result.Runtime.StopConfirmed || !result.Runtime.CancelSignaled {
		t.Fatalf("result = %#v", result)
	}
	stored := repository.plans[0]
	if stored.Status != domain.AgentPlanStatusExecuting || repository.runs[0].Status != domain.AgentRunStatusRunning || !repository.turns[0].CancelRequested {
		t.Fatalf("跨节点取消应由持有租约的 Worker 关闭：%#v", stored)
	}
}

func TestAgentConversationServiceReusesCompletedPlanForFollowup(t *testing.T) {
	now := time.Date(2026, 6, 25, 12, 0, 0, 0, time.UTC)
	repository := newFakeAgentConversationRepository()
	repository.session = domain.AgentSession{ID: 12, UserID: 7, ExternalAccountID: 1, Provider: domain.AgentProviderWeb, Status: domain.AgentSessionStatusActive}
	repository.plans = []domain.AgentPlan{{
		ID:            22,
		UserID:        7,
		SessionID:     12,
		Status:        domain.AgentPlanStatusCompleted,
		Goal:          "汇总 AI 新闻",
		Summary:       "已汇总三条 AI 新闻",
		ImpactSummary: "主要影响为模型发布节奏加快",
		Metadata:      domain.AgentJSON{},
		AllowedScopes: []string{"web.search", "content.summarize_text"},
		Steps: []domain.AgentPlanStep{{
			ID:             2201,
			PlanID:         22,
			CapabilityKey:  "web.search",
			ObservationRef: "agent_observation:31",
			ArtifactRefs:   []string{"agent_artifact:41"},
		}},
		CreatedAt: now.Add(-time.Hour),
		UpdatedAt: now.Add(-time.Hour),
	}}
	llmClient := &fakeAgentConversationLLM{
		followupIntent: agentFollowupIntentQuestion,
		followupAnswer: "**依据**：已记录的网页观察和产物，结论是模型发布节奏加快。",
	}
	service := NewAgentConversationService(
		repository,
		WithAgentConversationLLM(llmClient),
		WithAgentConversationNow(func() time.Time { return now }),
	)

	result, err := service.ReceiveWebAgentTask(context.Background(), CurrentAuth{
		Authenticated: true,
		User:          domain.User{ID: 7, Username: "web-user"},
	}, ReceiveWebAgentTaskInput{SessionID: 12, Message: "刚才结果的依据是什么", Channel: "web"})
	if err != nil {
		t.Fatalf("ReceiveWebAgentTask() error = %v", err)
	}
	if result.Plan.ID != 22 || result.Turn.Status != string(domain.AgentTurnStatusSucceeded) || result.Turn.OutputText != llmClient.followupAnswer || result.Reply != llmClient.followupAnswer {
		t.Fatalf("result = %#v reply = %q", result.Plan, result.Reply)
	}
	if strings.Contains(result.Reply, "已关联到计划") || strings.Contains(result.Reply, "agent_artifact:41") {
		t.Fatalf("reply leaked plan details: %q", result.Reply)
	}
	if !fakeIsAgentFollowupAnswerRequest(llmClient.lastRequest) || !strings.Contains(llmClient.lastRequest.Messages[1].Content, "agent_artifact:41") {
		t.Fatalf("followup answer request missing evidence payload: %#v", llmClient.lastRequest)
	}
	multiTurn, _ := repository.plans[0].Metadata["multi_turn"].(map[string]any)
	reuse, _ := multiTurn["result_reuse"].(map[string]any)
	if reuse["source_plan_id"] != int64(22) && reuse["source_plan_id"] != 22 {
		t.Fatalf("result_reuse = %#v", reuse)
	}
	if !fakeAuditContains(repository.audits, "agent.plan_result_reused") {
		t.Fatalf("audits = %#v", repository.audits)
	}
}

func TestAgentConversationServiceDoesNotReuseStaleCompletedPlanAsCurrentFact(t *testing.T) {
	now := time.Date(2026, 6, 25, 12, 30, 0, 0, time.UTC)
	repository := newFakeAgentConversationRepository()
	repository.session = domain.AgentSession{ID: 13, UserID: 7, ExternalAccountID: 1, Provider: domain.AgentProviderWeb, Status: domain.AgentSessionStatusActive}
	oldCompletedAt := now.Add(-8 * time.Hour)
	repository.plans = []domain.AgentPlan{{
		ID:            23,
		UserID:        7,
		SessionID:     13,
		Status:        domain.AgentPlanStatusCompleted,
		Goal:          "联网检索模型新闻",
		Summary:       "旧新闻摘要",
		AllowedScopes: []string{"web.search"},
		CompletedAt:   &oldCompletedAt,
		Metadata:      domain.AgentJSON{},
		CreatedAt:     oldCompletedAt,
		UpdatedAt:     oldCompletedAt,
	}}
	llmClient := &fakeAgentConversationLLM{
		followupIntent: agentFollowupIntentQuestion,
		followupAnswer: "这个结果已经过期，不能作为当前事实依据，需要重新检索模型新闻。",
	}
	service := NewAgentConversationService(
		repository,
		WithAgentConversationLLM(llmClient),
		WithAgentConversationNow(func() time.Time { return now }),
	)

	result, err := service.ReceiveWebAgentTask(context.Background(), CurrentAuth{
		Authenticated: true,
		User:          domain.User{ID: 7, Username: "web-user"},
	}, ReceiveWebAgentTaskInput{SessionID: 13, Message: "刚才结果是什么", Channel: "web"})
	if err != nil {
		t.Fatalf("ReceiveWebAgentTask() error = %v", err)
	}
	if result.Plan.ID != 23 || result.Reply != "这个结果已经过期，不能作为当前事实依据，需要重新检索模型新闻。" {
		t.Fatalf("result = %#v reply = %q", result.Plan, result.Reply)
	}
	if strings.Contains(result.Reply, "旧新闻摘要") {
		t.Fatalf("stale reply reused old fact: %q", result.Reply)
	}
	if strings.Contains(result.Reply, "历史计划") || strings.Contains(result.Reply, "进度") {
		t.Fatalf("stale reply leaked plan details: %q", result.Reply)
	}
	if !fakeAuditContains(repository.audits, "agent.plan_result_stale") {
		t.Fatalf("audits = %#v", repository.audits)
	}
}

func TestAgentConversationServiceRecordsParentPlanForDerivedWebTask(t *testing.T) {
	now := time.Date(2026, 6, 25, 13, 0, 0, 0, time.UTC)
	repository := newFakeAgentConversationRepository()
	repository.session = domain.AgentSession{ID: 14, UserID: 7, ExternalAccountID: 1, Provider: domain.AgentProviderWeb, Status: domain.AgentSessionStatusActive}
	repository.plans = []domain.AgentPlan{{
		ID:        24,
		UserID:    7,
		SessionID: 14,
		Status:    domain.AgentPlanStatusCompleted,
		Goal:      "汇总数据库新闻",
		Metadata:  domain.AgentJSON{},
		Steps: []domain.AgentPlanStep{{
			ID:             2401,
			PlanID:         24,
			CapabilityKey:  "feed.query_recent_items",
			ObservationRef: "agent_observation:51",
			ArtifactRefs:   []string{"agent_artifact:61"},
		}},
		CreatedAt: now.Add(-time.Hour),
		UpdatedAt: now.Add(-time.Hour),
	}}
	llmClient := &fakeAgentConversationLLM{
		followupIntent: agentFollowupIntentDeriveTask,
		response:       llm.ChatResponse{Provider: "openai_compatible", Model: "custom-model", Content: "派生任务已处理"},
	}
	service := NewAgentConversationService(
		repository,
		WithAgentConversationLLM(llmClient),
		WithAgentConversationNow(func() time.Time { return now }),
	)

	result, err := service.ReceiveWebAgentTask(context.Background(), CurrentAuth{
		Authenticated: true,
		User:          domain.User{ID: 7, Username: "web-user"},
	}, ReceiveWebAgentTaskInput{SessionID: 14, Message: "基于刚才结果创建一个刷新汇总任务", Channel: "web"})
	if err != nil {
		t.Fatalf("ReceiveWebAgentTask() error = %v", err)
	}
	if result.Plan.ID == 0 || result.Plan.ID == 24 {
		t.Fatalf("derived plan = %#v", result.Plan)
	}
	created := repository.plans[len(repository.plans)-1]
	parent, _ := created.Metadata["parent_plan"].(domain.AgentJSON)
	if parent == nil {
		if typed, ok := created.Metadata["parent_plan"].(map[string]any); ok {
			parent = domain.AgentJSON(typed)
		}
	}
	if parent["id"] != int64(24) && parent["id"] != 24 {
		t.Fatalf("parent_plan = %#v metadata = %#v", parent, created.Metadata)
	}
	if !fakeAuditContains(repository.audits, "agent.plan_derived") {
		t.Fatalf("audits = %#v", repository.audits)
	}
}

func TestAgentConversationServiceRetryIntentStartsNewPlanForFailedTask(t *testing.T) {
	now := time.Date(2026, 6, 28, 15, 20, 0, 0, time.UTC)
	repository := newFakeAgentConversationRepository()
	repository.session = domain.AgentSession{
		ID:                47,
		UserID:            1,
		ExternalAccountID: 10,
		Provider:          domain.AgentProviderWeChatWorkApp,
		ChannelSessionKey: "corp-a:1000002:zhangsan",
		Status:            domain.AgentSessionStatusActive,
		StartedAt:         now.Add(-time.Hour),
		LastActiveAt:      now.Add(-time.Minute),
	}
	repository.plans = []domain.AgentPlan{{
		ID:           31,
		UserID:       1,
		SessionID:    47,
		TurnID:       65,
		Status:       domain.AgentPlanStatusFailed,
		Goal:         "分析周五收盘以来到现在的港美股和 A 股消息",
		ErrorMessage: "upstream saturated",
		Metadata:     domain.AgentJSON{},
		CreatedAt:    now.Add(-30 * time.Minute),
		UpdatedAt:    now.Add(-20 * time.Minute),
	}}
	resolver := &fakeAgentExternalAccountResolver{account: testAgentExternalAccount(now)}
	llmClient := &fakeAgentConversationLLM{
		followupIntent: agentFollowupIntentRetry,
		response:       llm.ChatResponse{Provider: "openai_compatible", Model: "custom-model", Content: "重新执行结果"},
	}
	service := NewAgentConversationService(
		repository,
		WithAgentConversationLLM(llmClient),
		WithAgentConversationExternalAccountResolver(resolver),
		WithAgentConversationNow(func() time.Time { return now }),
		WithAgentConversationInlineProcessing(true),
	)

	result, err := service.ReceiveWeChatWorkAppMessage(context.Background(), ReceiveChannelMessageInput{
		ProviderMessageID: "msg-retry-new-plan",
		CorpID:            "corp-a",
		AgentID:           "1000002",
		ExternalUserID:    "zhangsan",
		MsgType:           "text",
		TextContent:       "分析周五收盘以来到现在的港美股和 A 股消息",
	})
	if err != nil {
		t.Fatalf("ReceiveWeChatWorkAppMessage() error = %v", err)
	}
	if result.Plan.ID == 0 || result.Plan.ID == 31 {
		t.Fatalf("new plan was not created: %#v", result.Plan)
	}
	if result.Turn.Status != domain.AgentTurnStatusSucceeded {
		t.Fatalf("turn status = %q", result.Turn.Status)
	}
	if strings.TrimSpace(result.Reply) == "" || result.Reply != "重新执行结果" {
		t.Fatalf("reply = %q", result.Reply)
	}
	if len(repository.plans) != 2 {
		t.Fatalf("plans = %#v", repository.plans)
	}
	if !fakeAuditContains(repository.audits, "agent.plan_retry_requested") {
		t.Fatalf("retry audit missing: %#v", repository.audits)
	}
	if !fakeAuditContains(repository.audits, "agent.plan_governance_recorded") {
		t.Fatalf("new plan governance audit missing: %#v", repository.audits)
	}
}

func TestAgentConversationServiceRetryIntentPrefersRecentCompletedPlan(t *testing.T) {
	now := time.Date(2026, 6, 28, 16, 0, 0, 0, time.UTC)
	completedAt := now.Add(-5 * time.Minute)
	failedAt := now.Add(-40 * time.Minute)
	repository := newFakeAgentConversationRepository()
	repository.session = domain.AgentSession{
		ID:                48,
		UserID:            1,
		ExternalAccountID: 10,
		Provider:          domain.AgentProviderWeChatWorkApp,
		ChannelSessionKey: "corp-a:1000002:zhangsan",
		Status:            domain.AgentSessionStatusActive,
		StartedAt:         now.Add(-time.Hour),
		LastActiveAt:      now.Add(-time.Minute),
	}
	repository.plans = []domain.AgentPlan{
		{
			ID:           41,
			UserID:       1,
			SessionID:    48,
			TurnID:       70,
			Status:       domain.AgentPlanStatusFailed,
			Goal:         "旧失败任务",
			ErrorMessage: "old failure",
			Metadata:     domain.AgentJSON{},
			CreatedAt:    now.Add(-45 * time.Minute),
			UpdatedAt:    failedAt,
			FailedAt:     &failedAt,
		},
		{
			ID:          42,
			UserID:      1,
			SessionID:   48,
			TurnID:      71,
			Status:      domain.AgentPlanStatusCompleted,
			Goal:        "最近完成但被质疑的市场分析",
			Summary:     "近期市场分析结果",
			Metadata:    domain.AgentJSON{},
			CreatedAt:   now.Add(-10 * time.Minute),
			UpdatedAt:   completedAt,
			CompletedAt: &completedAt,
		},
	}
	resolver := &fakeAgentExternalAccountResolver{account: testAgentExternalAccount(now)}
	llmClient := &fakeAgentConversationLLM{
		followupIntent: agentFollowupIntentRetry,
		response:       llm.ChatResponse{Provider: "openai_compatible", Model: "custom-model", Content: "重新生成后的结果"},
	}
	service := NewAgentConversationService(
		repository,
		WithAgentConversationLLM(llmClient),
		WithAgentConversationExternalAccountResolver(resolver),
		WithAgentConversationNow(func() time.Time { return now }),
		WithAgentConversationInlineProcessing(true),
	)

	result, err := service.ReceiveWeChatWorkAppMessage(context.Background(), ReceiveChannelMessageInput{
		ProviderMessageID: "msg-retry-completed-plan",
		CorpID:            "corp-a",
		AgentID:           "1000002",
		ExternalUserID:    "zhangsan",
		MsgType:           "text",
		TextContent:       "你这全是假消息过时消息，重新搞",
	})
	if err != nil {
		t.Fatalf("ReceiveWeChatWorkAppMessage() error = %v", err)
	}
	if result.Plan.ID == 0 || result.Plan.ID == 41 || result.Plan.ID == 42 {
		t.Fatalf("new retry plan was not created from completed target: %#v", result.Plan)
	}
	multiTurn, _ := repository.plans[1].Metadata["multi_turn"].(map[string]any)
	if multiTurn["latest_intent"] != string(agentFollowupIntentRetry) {
		t.Fatalf("completed plan retry metadata = %#v", repository.plans[1].Metadata)
	}
	if retryAudit := fakeAuditByType(repository.audits, "agent.plan_retry_requested"); retryAudit.Metadata["plan_id"] != int64(42) && retryAudit.Metadata["plan_id"] != 42 {
		t.Fatalf("retry audit target = %#v", retryAudit.Metadata)
	}
}

func TestAgentConversationServiceSplitsLongWeChatWorkReply(t *testing.T) {
	repository := newFakeAgentConversationRepository()
	resolver := &fakeAgentExternalAccountResolver{account: testAgentExternalAccount(time.Now().UTC())}
	reply := strings.Repeat("你", notifier.ChannelTextByteLimit)
	llmClient := &fakeAgentConversationLLM{
		response: llm.ChatResponse{Provider: "hyb", Model: "custom-model", Content: reply},
	}
	sender := &fakeAgentConversationSender{}
	service := NewAgentConversationService(
		repository,
		WithAgentConversationLLM(llmClient),
		WithAgentConversationSender(sender),
		WithAgentConversationExternalAccountResolver(resolver),
		WithAgentConversationInlineProcessing(true),
	)

	result, err := service.ReceiveWeChatWorkAppMessage(context.Background(), ReceiveChannelMessageInput{
		ProviderMessageID: "msg-1",
		CorpID:            "corp-a",
		AgentID:           "1000002",
		ExternalUserID:    "zhangsan",
		MsgType:           "text",
		TextContent:       "详细介绍",
	})
	if err != nil {
		t.Fatalf("ReceiveWeChatWorkAppMessage() error = %v", err)
	}
	if result.Reply != reply {
		t.Fatalf("Reply was changed")
	}
	if sender.calls < 2 {
		t.Fatalf("sender calls = %d, want at least 2", sender.calls)
	}
	var sent strings.Builder
	for _, message := range sender.sentMessages {
		if len(message.Content) > notifier.ChannelTextByteLimit {
			t.Fatalf("chunk byte length = %d, limit %d", len(message.Content), notifier.ChannelTextByteLimit)
		}
		sent.WriteString(message.Content)
	}
	if sent.String() != reply {
		t.Fatalf("sent content does not match reply")
	}
}

func TestAgentConversationServiceAsyncWeChatDoesNotWaitForMemoryCapture(t *testing.T) {
	now := time.Date(2026, 7, 1, 13, 0, 0, 0, time.UTC)
	repository := newFakeAgentConversationRepository()
	resolver := &fakeAgentExternalAccountResolver{account: testAgentExternalAccount(now)}
	llmClient := &fakeAgentConversationLLM{
		memoryDelay: 250 * time.Millisecond,
		memoryResponses: []llm.ChatResponse{fakeAgentMemoryClassificationResponse(domain.AgentJSON{
			"should_capture":        true,
			"memory_kind":           "preference",
			"confidence":            0.9,
			"importance":            80,
			"risk_level":            "low",
			"summary":               "用户要求默认使用中文。",
			"keywords":              []string{"中文"},
			"topic_decision":        "new_topic",
			"topic_title":           "回复语言偏好",
			"topic_summary":         "用户要求默认使用中文。",
			"topic_intent":          "preference",
			"consolidation_reason":  "high_value",
			"should_create_chunk":   true,
			"chunk_title":           "回复语言偏好",
			"chunk_summary":         "用户要求默认使用中文。",
			"chunk_content":         "用户要求以后默认使用中文。",
			"requires_confirmation": false,
			"reason":                "模型判断为长期偏好。",
		})},
	}
	service := NewAgentConversationService(
		repository,
		WithAgentConversationLLM(llmClient),
		WithAgentConversationExternalAccountResolver(resolver),
		WithAgentConversationNow(func() time.Time { return now }),
	)

	startedAt := time.Now()
	result, err := service.ReceiveWeChatWorkAppMessage(context.Background(), ReceiveChannelMessageInput{
		ProviderMessageID: "msg-async-memory",
		CorpID:            "corp-a",
		AgentID:           "1000002",
		ExternalUserID:    "zhangsan",
		MsgType:           "text",
		TextContent:       "以后默认使用中文",
	})
	if err != nil {
		t.Fatalf("ReceiveWeChatWorkAppMessage() error = %v", err)
	}
	if !result.ProcessingAsync {
		t.Fatalf("ProcessingAsync = false, want true")
	}
	if elapsed := time.Since(startedAt); elapsed >= 150*time.Millisecond {
		t.Fatalf("ReceiveWeChatWorkAppMessage() elapsed = %s, want below memory delay", elapsed)
	}

	deadline := time.After(2 * time.Second)
	for {
		repository.mu.Lock()
		candidateCount := len(repository.memoryCandidates)
		repository.mu.Unlock()
		if candidateCount == 1 {
			return
		}
		select {
		case <-deadline:
			repository.mu.Lock()
			candidateCount = len(repository.memoryCandidates)
			repository.mu.Unlock()
			t.Fatalf("memory candidates = %d, want async candidate", candidateCount)
		default:
			time.Sleep(10 * time.Millisecond)
		}
	}
}

func TestAgentConversationServiceAsyncWeChatDoesNotWaitForFollowupIntent(t *testing.T) {
	now := time.Date(2026, 7, 4, 19, 10, 0, 0, time.UTC)
	completedAt := now.Add(-10 * time.Minute)
	repository := newFakeAgentConversationRepository()
	repository.nextID = 100
	repository.session = domain.AgentSession{
		ID:                88,
		UserID:            1,
		ExternalAccountID: 10,
		Provider:          domain.AgentProviderWeChatWorkApp,
		ChannelSessionKey: "corp-a:1000002:zhangsan",
		Status:            domain.AgentSessionStatusActive,
		StartedAt:         now.Add(-time.Hour),
		LastActiveAt:      now.Add(-time.Minute),
	}
	repository.plans = []domain.AgentPlan{
		{
			ID:          66,
			UserID:      1,
			SessionID:   88,
			TurnID:      77,
			Status:      domain.AgentPlanStatusCompleted,
			Goal:        "搜索最新比赛和后续赛程",
			Summary:     "已完成赛事搜索",
			Metadata:    domain.AgentJSON{},
			CreatedAt:   now.Add(-15 * time.Minute),
			UpdatedAt:   completedAt,
			CompletedAt: &completedAt,
		},
	}
	repository.transcripts = []domain.AgentTranscriptEntry{
		{
			ID:        78,
			SessionID: 88,
			TurnID:    77,
			UserID:    1,
			Role:      domain.AgentTranscriptRoleUser,
			Content:   "搜索最新比赛和后续赛程",
			CreatedAt: now.Add(-15 * time.Minute),
		},
		{
			ID:        79,
			SessionID: 88,
			TurnID:    77,
			UserID:    1,
			Role:      domain.AgentTranscriptRoleAssistant,
			Content:   "已完成赛事搜索，后续比赛包括下一场和随后的赛程安排。",
			CreatedAt: completedAt,
		},
	}
	resolver := &fakeAgentExternalAccountResolver{account: testAgentExternalAccount(now)}
	llmClient := &fakeAgentConversationLLM{
		followupIntent: agentFollowupIntentQuestion,
		followupDelay:  250 * time.Millisecond,
		followupAnswer: "后续比赛包括下一场和随后的赛程安排。",
	}
	service := NewAgentConversationService(
		repository,
		WithAgentConversationLLM(llmClient),
		WithAgentConversationExternalAccountResolver(resolver),
		WithAgentConversationNow(func() time.Time { return now }),
		WithAgentConversationProcessTimeout(time.Second),
	)

	startedAt := time.Now()
	result, err := service.ReceiveWeChatWorkAppMessage(context.Background(), ReceiveChannelMessageInput{
		ProviderMessageID: "msg-async-followup",
		CorpID:            "corp-a",
		AgentID:           "1000002",
		ExternalUserID:    "zhangsan",
		MsgType:           "text",
		TextContent:       "下几场是什么",
	})
	if err != nil {
		t.Fatalf("ReceiveWeChatWorkAppMessage() error = %v", err)
	}
	if !result.ProcessingAsync {
		t.Fatalf("ProcessingAsync = false, want true")
	}
	if elapsed := time.Since(startedAt); elapsed >= 150*time.Millisecond {
		t.Fatalf("ReceiveWeChatWorkAppMessage() elapsed = %s, want below followup delay", elapsed)
	}

	deadline := time.After(2 * time.Second)
	for {
		repository.mu.Lock()
		turns := append([]domain.AgentTurn(nil), repository.turns...)
		repository.mu.Unlock()
		if len(turns) > 0 && turns[0].Status == domain.AgentTurnStatusSucceeded {
			if !strings.Contains(turns[0].OutputText, "后续比赛") {
				t.Fatalf("turn output = %q", turns[0].OutputText)
			}
			return
		}
		select {
		case <-deadline:
			t.Fatalf("turns = %#v", turns)
		default:
			time.Sleep(10 * time.Millisecond)
		}
	}
}

func TestAgentConversationServiceAsyncWeChatDoesNotWaitForAcceptedFeedbackModel(t *testing.T) {
	now := time.Date(2026, 7, 4, 20, 40, 0, 0, time.UTC)
	repository := newFakeAgentConversationRepository()
	resolver := &fakeAgentExternalAccountResolver{account: testAgentExternalAccount(now)}
	sentEvents := make(chan notifier.ChannelTextMessage, 4)
	sender := &fakeAgentConversationSender{
		result:     notifier.ChannelSendResult{MessageID: "wx-accepted-async"},
		sentEvents: sentEvents,
	}
	llmClient := &fakeAgentConversationLLM{
		feedbackDelay: 250 * time.Millisecond,
		response:      llm.ChatResponse{Provider: "openai_compatible", Model: "custom-model", Content: "后台处理完成。"},
	}
	service := NewAgentConversationService(
		repository,
		WithAgentConversationLLM(llmClient),
		WithAgentConversationSender(sender),
		WithAgentConversationExternalAccountResolver(resolver),
		WithAgentConversationNow(func() time.Time { return now }),
		WithAgentConversationProcessTimeout(time.Second),
	)

	startedAt := time.Now()
	result, err := service.ReceiveWeChatWorkAppMessage(context.Background(), ReceiveChannelMessageInput{
		ProviderMessageID: "msg-async-accepted",
		CorpID:            "corp-a",
		AgentID:           "1000002",
		ExternalUserID:    "zhangsan",
		MsgType:           "text",
		TextContent:       "重新搜索最新比赛",
	})
	if err != nil {
		t.Fatalf("ReceiveWeChatWorkAppMessage() error = %v", err)
	}
	if !result.ProcessingAsync {
		t.Fatalf("ProcessingAsync = false, want true")
	}
	if elapsed := time.Since(startedAt); elapsed >= 150*time.Millisecond {
		t.Fatalf("ReceiveWeChatWorkAppMessage() elapsed = %s, want below accepted feedback delay", elapsed)
	}
	message := waitForWeChatTextMessage(t, sentEvents, func(message notifier.ChannelTextMessage) bool {
		return strings.Contains(message.Content, "收到，正在处理")
	})
	if message.ToUser != "zhangsan" {
		t.Fatalf("accepted message = %#v", message)
	}
}

func TestAgentConversationServiceDoesNotSendDuplicateInboundMessage(t *testing.T) {
	repository := newFakeAgentConversationRepository()
	repository.forceDuplicate = true
	resolver := &fakeAgentExternalAccountResolver{account: testAgentExternalAccount(time.Now().UTC())}
	llmClient := &fakeAgentConversationLLM{}
	sender := &fakeAgentConversationSender{}
	service := NewAgentConversationService(
		repository,
		WithAgentConversationLLM(llmClient),
		WithAgentConversationSender(sender),
		WithAgentConversationExternalAccountResolver(resolver),
		WithAgentConversationInlineProcessing(true),
	)

	result, err := service.ReceiveWeChatWorkAppMessage(context.Background(), ReceiveChannelMessageInput{
		ProviderMessageID: "msg-1",
		CorpID:            "corp-a",
		AgentID:           "1000002",
		ExternalUserID:    "zhangsan",
		MsgType:           "text",
		TextContent:       "最近有什么更新",
	})
	if err != nil {
		t.Fatalf("ReceiveWeChatWorkAppMessage() error = %v", err)
	}
	if !result.Duplicate {
		t.Fatal("Duplicate = false, want true")
	}
	if llmClient.calls != 0 {
		t.Fatalf("llm calls = %d, want 0", llmClient.calls)
	}
	if sender.calls != 0 {
		t.Fatalf("sender calls = %d, want 0", sender.calls)
	}
}

func TestAgentConversationServiceFailsWithoutPlanningLLM(t *testing.T) {
	repository := newFakeAgentConversationRepository()
	resolver := &fakeAgentExternalAccountResolver{account: testAgentExternalAccount(time.Now().UTC())}
	sender := &fakeAgentConversationSender{}
	service := NewAgentConversationService(
		repository,
		WithAgentConversationSender(sender),
		WithAgentConversationExternalAccountResolver(resolver),
		WithAgentConversationInlineProcessing(true),
	)

	result, err := service.ReceiveWeChatWorkAppMessage(context.Background(), ReceiveChannelMessageInput{
		ProviderMessageID: "msg-2",
		CorpID:            "corp-a",
		AgentID:           "1000002",
		ExternalUserID:    "zhangsan",
		MsgType:           "text",
		TextContent:       "你好",
	})
	if err != nil {
		t.Fatalf("ReceiveWeChatWorkAppMessage() error = %v", err)
	}
	if strings.TrimSpace(result.Reply) == "" {
		t.Fatalf("Reply = %q", result.Reply)
	}
	if strings.TrimSpace(sender.sent.Content) == "" {
		t.Fatalf("sent Content = %q", sender.sent.Content)
	}
	if result.Turn.Status != domain.AgentTurnStatusFailed {
		t.Fatalf("turn status = %q, want failed", result.Turn.Status)
	}
}

func TestAgentConversationServiceRequiresWeChatWorkBinding(t *testing.T) {
	repository := newFakeAgentConversationRepository()
	resolver := &fakeAgentExternalAccountResolver{err: domain.ErrNotFound}
	sender := &fakeAgentConversationSender{}
	llmClient := &fakeAgentConversationLLM{}
	service := NewAgentConversationService(
		repository,
		WithAgentConversationLLM(llmClient),
		WithAgentConversationSender(sender),
		WithAgentConversationExternalAccountResolver(resolver),
		WithAgentConversationInlineProcessing(true),
	)

	result, err := service.ReceiveWeChatWorkAppMessage(context.Background(), ReceiveChannelMessageInput{
		ProviderMessageID: "msg-unbound",
		CorpID:            "corp-a",
		AgentID:           "1000002",
		ExternalUserID:    "unbound",
		MsgType:           "text",
		TextContent:       "你好",
	})
	if err != nil {
		t.Fatalf("ReceiveWeChatWorkAppMessage() error = %v", err)
	}
	if !result.BindingRequired {
		t.Fatal("BindingRequired = false, want true")
	}
	if !strings.Contains(result.Reply, "完成企业微信绑定") {
		t.Fatalf("Reply = %q", result.Reply)
	}
	if llmClient.calls != 0 {
		t.Fatalf("llm calls = %d, want 0", llmClient.calls)
	}
	if len(repository.turns) != 0 {
		t.Fatalf("turn count = %d, want 0", len(repository.turns))
	}
}

func TestAgentConversationServiceQueuesTurnAndProcessesAsync(t *testing.T) {
	repository := newFakeAgentConversationRepository()
	resolver := &fakeAgentExternalAccountResolver{account: testAgentExternalAccount(time.Now().UTC())}
	llmStarted := make(chan struct{})
	llmRelease := make(chan struct{})
	sentEvents := make(chan notifier.ChannelTextMessage, 4)
	llmClient := &fakeAgentConversationLLM{
		started: llmStarted,
		release: llmRelease,
		response: llm.ChatResponse{
			Provider: "openai_compatible",
			Model:    "custom-model",
			Content:  "异步回复",
		},
	}
	sender := &fakeAgentConversationSender{sentEvents: sentEvents}
	service := NewAgentConversationService(
		repository,
		WithAgentConversationLLM(llmClient),
		WithAgentConversationSender(sender),
		WithAgentConversationExternalAccountResolver(resolver),
		WithAgentConversationProcessTimeout(time.Second),
		WithAgentConversationPublicBaseURL("https://messagefeed.example"),
	)

	result, err := service.ReceiveWeChatWorkAppMessage(context.Background(), ReceiveChannelMessageInput{
		ProviderMessageID: "msg-async",
		CorpID:            "corp-a",
		AgentID:           "1000002",
		ExternalUserID:    "zhangsan",
		MsgType:           "text",
		TextContent:       "最近有什么更新",
	})
	if err != nil {
		t.Fatalf("ReceiveWeChatWorkAppMessage() error = %v", err)
	}
	if !result.ProcessingAsync {
		t.Fatal("ProcessingAsync = false, want true")
	}
	if result.Turn.Status != domain.AgentTurnStatusRunning {
		t.Fatalf("initial turn status = %q, want running", result.Turn.Status)
	}
	if strings.TrimSpace(result.Reply) != "" {
		t.Fatalf("initial reply = %q, want empty because acceptance feedback is sent asynchronously", result.Reply)
	}

	var acceptedMessage notifier.ChannelTextMessage
	select {
	case acceptedMessage = <-sentEvents:
	case <-time.After(time.Second):
		t.Fatal("task acceptance feedback was not sent")
	}
	if acceptedMessage.ToUser != "zhangsan" || !strings.Contains(acceptedMessage.Content, "收到，正在处理") {
		t.Fatalf("acceptance feedback = %#v", acceptedMessage)
	}
	for _, forbidden := range []string{"状态锚点", "企微动作组件", "调度方式", "权限：", "预算：", "详情："} {
		if strings.Contains(acceptedMessage.Content, forbidden) {
			t.Fatalf("acceptance feedback leaked %q: %q", forbidden, acceptedMessage.Content)
		}
	}

	var startedMessage notifier.ChannelTextMessage
	select {
	case startedMessage = <-sentEvents:
	case <-time.After(time.Second):
		t.Fatal("agent start feedback was not sent")
	}
	if strings.TrimSpace(startedMessage.Content) == "" ||
		!strings.Contains(startedMessage.Content, "https://messagefeed.example/agent/plans/") {
		t.Fatalf("start feedback = %q", startedMessage.Content)
	}
	for _, forbidden := range []string{"状态锚点", "企微动作组件", "调度方式", "权限：", "预算："} {
		if strings.Contains(startedMessage.Content, forbidden) {
			t.Fatalf("start feedback leaked %q: %q", forbidden, startedMessage.Content)
		}
	}

	select {
	case <-llmStarted:
	case <-time.After(time.Second):
		t.Fatal("llm was not started asynchronously")
	}
	close(llmRelease)
	completionMessage := waitForWeChatTextMessage(t, sentEvents, func(message notifier.ChannelTextMessage) bool {
		return strings.Contains(message.Content, "异步回复")
	})
	if !strings.Contains(completionMessage.Content, "异步回复") {
		t.Fatalf("completion feedback = %q", completionMessage.Content)
	}
	for _, forbidden := range []string{"状态锚点", "状态：", "下一步：", "企微动作组件", "权限：", "预算：", "质量：", "成本：", "运行观测"} {
		if strings.Contains(completionMessage.Content, forbidden) {
			t.Fatalf("completion feedback leaked %q: %q", forbidden, completionMessage.Content)
		}
	}
	repository.mu.Lock()
	audits := append([]domain.AgentAuditLog(nil), repository.audits...)
	inboundStatus := repository.inbound.Status
	repository.mu.Unlock()
	if !fakeAuditContains(audits, "wechat_work.task_accepted_feedback") ||
		!fakeAuditContains(audits, "agent.plan_started_feedback") {
		t.Fatalf("audits = %#v", audits)
	}
	acceptedAudit := fakeAuditByType(audits, "wechat_work.task_accepted_feedback")
	if acceptedAudit.Status != "succeeded" ||
		acceptedAudit.Metadata["target_channel"] != domain.AgentProviderWeChatWorkApp ||
		acceptedAudit.Metadata["send_count"] != 1 {
		t.Fatalf("acceptance audit = %#v", acceptedAudit)
	}
	deadline := time.After(time.Second)
	for inboundStatus != domain.AgentInboundMessageStatusSucceeded {
		select {
		case <-deadline:
			t.Fatalf("inbound status = %q", inboundStatus)
		default:
			time.Sleep(10 * time.Millisecond)
		}
		repository.mu.Lock()
		inboundStatus = repository.inbound.Status
		repository.mu.Unlock()
	}
	repository.mu.Lock()
	turns := append([]domain.AgentTurn(nil), repository.turns...)
	repository.mu.Unlock()
	if turns[0].Status != domain.AgentTurnStatusSucceeded {
		t.Fatalf("final turn status = %q", turns[0].Status)
	}
}

func TestAgentWorkerProcessesQueuedTurnAndReleasesLease(t *testing.T) {
	now := time.Date(2026, 8, 6, 9, 0, 0, 0, time.UTC)
	repository := newFakeAgentConversationRepository()
	repository.account = testAgentExternalAccount(now)
	repository.session = domain.AgentSession{
		ID:                12,
		UserID:            1,
		ExternalAccountID: repository.account.ID,
		Provider:          domain.AgentProviderWeChatWorkApp,
		ChannelSessionKey: "corp-a:1000002:zhangsan",
		Status:            domain.AgentSessionStatusActive,
		StartedAt:         now,
		LastActiveAt:      now,
	}
	repository.inbound = domain.AgentInboundMessage{
		ID:                11,
		UserID:            1,
		ExternalAccountID: repository.account.ID,
		Provider:          domain.AgentProviderWeChatWorkApp,
		ProviderMessageID: "worker-msg-1",
		CorpID:            "corp-a",
		AgentID:           "1000002",
		ExternalUserID:    "zhangsan",
		MsgType:           "text",
		TextContent:       "后台任务",
		Status:            domain.AgentInboundMessageStatusReceived,
		CreatedAt:         now,
	}
	repository.turns = []domain.AgentTurn{{
		ID:               13,
		SessionID:        repository.session.ID,
		InboundMessageID: repository.inbound.ID,
		UserID:           1,
		Status:           domain.AgentTurnStatusQueued,
		InputText:        repository.inbound.TextContent,
		MaxAttempts:      3,
		CreatedAt:        now,
		UpdatedAt:        now,
	}}
	repository.transcripts = []domain.AgentTranscriptEntry{{
		SessionID: repository.session.ID,
		TurnID:    repository.turns[0].ID,
		UserID:    1,
		Role:      domain.AgentTranscriptRoleUser,
		Content:   repository.inbound.TextContent,
	}}
	service := NewAgentConversationService(
		repository,
		WithAgentConversationLLM(&fakeAgentConversationLLM{response: llm.ChatResponse{
			Provider: "openai_compatible",
			Model:    "worker-model",
			Content:  "Worker 已完成任务",
		}}),
		WithAgentConversationSender(&fakeAgentConversationSender{result: notifier.ChannelSendResult{MessageID: "worker-reply-1"}}),
		WithAgentConversationNow(func() time.Time { return now }),
		WithAgentConversationPublicBaseURL("https://messagefeed.example"),
	)

	result, err := service.RunAgentWorkerOnce(context.Background(), RunAgentWorkerOnceInput{
		WorkerID:      "worker-a",
		Limit:         1,
		LeaseDuration: time.Minute,
	})
	if err != nil {
		t.Fatalf("RunAgentWorkerOnce() error = %v", err)
	}
	if result.ClaimedCount != 1 || result.Succeeded != 1 || result.Failed != 0 {
		t.Fatalf("worker result = %#v", result)
	}
	turn := repository.turns[0]
	if turn.Status != domain.AgentTurnStatusSucceeded || turn.AttemptCount != 1 {
		t.Fatalf("turn = %#v", turn)
	}
	if turn.LockedBy != "" || turn.LockedAt != nil || turn.LeaseUntil != nil {
		t.Fatalf("worker lease was not released: %#v", turn)
	}
	if repository.inbound.Status != domain.AgentInboundMessageStatusSucceeded {
		t.Fatalf("inbound status = %q", repository.inbound.Status)
	}
}

func TestAgentConversationServiceSendsWeChatProgressNotificationWithAudit(t *testing.T) {
	repository := newFakeAgentConversationRepository()
	sender := &fakeAgentConversationSender{result: notifier.ChannelSendResult{MessageID: "wx-progress-1"}}
	service := NewAgentConversationService(
		repository,
		WithAgentConversationSender(sender),
		WithAgentConversationPublicBaseURL("https://messagefeed.example"),
	)
	plan := domain.AgentPlan{
		ID:      9,
		UserID:  1,
		Status:  domain.AgentPlanStatusFailed,
		Summary: "汇总订阅",
		Metadata: domain.AgentJSON{
			"permission_governance": domain.AgentJSON{"has_external_access": true, "requires_confirmation": false},
			"budget_governance":     domain.AgentJSON{"status": "within_budget", "tool_calls": 1, "tool_call_budget": 8, "external_calls": 1, "external_call_budget": 4},
		},
		Steps: []domain.AgentPlanStep{
			{ID: 10, Status: domain.AgentPlanStepStatusFailed, Title: "联网查询", CapabilityKey: "web.search", ErrorMessage: "network timeout"},
		},
		UpdatedAt: time.Date(2026, 6, 25, 12, 0, 0, 0, time.UTC),
	}

	service.sendPlanProgressNotification(
		context.Background(),
		domain.ExternalAccount{UserID: 1},
		domain.AgentSession{ID: 2},
		domain.AgentTurn{ID: 3},
		ReceiveChannelMessageInput{
			Provider:          domain.AgentProviderWeChatWorkApp,
			ProviderMessageID: "msg-progress",
			ExternalUserID:    "zhangsan",
		},
		plan,
		"step_failed",
		"计划步骤失败",
	)

	if sender.templateCalls != 1 || sender.sentTemplate.ToUser != "zhangsan" {
		t.Fatalf("template sent = %#v calls=%d", sender.sentTemplate, sender.templateCalls)
	}
	if sender.calls != 0 {
		t.Fatalf("text fallback calls = %d, want 0", sender.calls)
	}
	if sender.sentTemplate.URL != "https://messagefeed.example/agent/plans/9" ||
		!strings.Contains(sender.sentTemplate.Description, "https://messagefeed.example/agent/plans/9") ||
		!strings.Contains(sender.sentTemplate.FallbackText, "https://messagefeed.example/agent/plans/9") {
		t.Fatalf("template = %#v", sender.sentTemplate)
	}
	if strings.Contains(sender.sentTemplate.FallbackText, "企微动作组件") || strings.Contains(sender.sentTemplate.FallbackText, "状态锚点") {
		t.Fatalf("template fallback leaked execution details = %#v", sender.sentTemplate)
	}
	if len(repository.audits) != 1 || repository.audits[0].EventType != "agent.plan_progress_notification" || repository.audits[0].Status != "succeeded" {
		t.Fatalf("audits = %#v", repository.audits)
	}
	if repository.audits[0].Metadata["target_channel"] != domain.AgentProviderWeChatWorkApp ||
		repository.audits[0].Metadata["message_type"] != "template_card" ||
		repository.audits[0].Metadata["template_status"] != "succeeded" ||
		repository.audits[0].Metadata["progress_url"] != "https://messagefeed.example/agent/plans/9" {
		t.Fatalf("audit metadata = %#v", repository.audits[0].Metadata)
	}
}

func TestAgentConversationServiceFallsBackToTextWhenProgressTemplateFails(t *testing.T) {
	repository := newFakeAgentConversationRepository()
	sender := &fakeAgentConversationSender{
		result:      notifier.ChannelSendResult{MessageID: "wx-progress-fallback"},
		templateErr: domain.NewAppError(domain.ErrorKindUnavailable, "template_failed", "template failed", "test", true, nil),
	}
	service := NewAgentConversationService(
		repository,
		WithAgentConversationSender(sender),
		WithAgentConversationPublicBaseURL("https://messagefeed.example"),
	)
	plan := domain.AgentPlan{
		ID:        10,
		UserID:    1,
		Status:    domain.AgentPlanStatusExecuting,
		Summary:   "汇总订阅",
		UpdatedAt: time.Date(2026, 6, 25, 12, 0, 0, 0, time.UTC),
	}

	service.sendPlanProgressNotification(
		context.Background(),
		domain.ExternalAccount{UserID: 1},
		domain.AgentSession{ID: 2},
		domain.AgentTurn{ID: 3},
		ReceiveChannelMessageInput{
			Provider:          domain.AgentProviderWeChatWorkApp,
			ProviderMessageID: "msg-progress-fallback",
			ExternalUserID:    "zhangsan",
		},
		plan,
		"started",
		"started",
	)

	if sender.templateCalls != 1 || sender.calls != 1 {
		t.Fatalf("calls template=%d text=%d", sender.templateCalls, sender.calls)
	}
	if sender.sent.ToUser != "zhangsan" ||
		!strings.Contains(sender.sent.Content, "https://messagefeed.example/agent/plans/10") {
		t.Fatalf("fallback text = %#v", sender.sent)
	}
	if len(repository.audits) != 1 || repository.audits[0].Status != "succeeded" {
		t.Fatalf("audits = %#v", repository.audits)
	}
	if repository.audits[0].Metadata["message_type"] != "text_fallback" ||
		repository.audits[0].Metadata["template_status"] != "failed" ||
		repository.audits[0].Metadata["fallback_status"] != "succeeded" ||
		repository.audits[0].Metadata["progress_url"] != "https://messagefeed.example/agent/plans/10" {
		t.Fatalf("audit metadata = %#v", repository.audits[0].Metadata)
	}
}

func TestAgentConversationServiceSendsPeriodicProgressNotification(t *testing.T) {
	repository := newFakeAgentConversationRepository()
	sender := &fakeAgentConversationSender{
		result:     notifier.ChannelSendResult{MessageID: "wx-periodic-progress"},
		sentEvents: make(chan notifier.ChannelTextMessage, 4),
	}
	service := NewAgentConversationService(
		repository,
		WithAgentConversationSender(sender),
		WithAgentConversationPublicBaseURL("https://messagefeed.example"),
		WithAgentConversationProgressNotifyInterval(20*time.Millisecond),
	)
	now := time.Date(2026, 6, 25, 12, 0, 0, 0, time.UTC)
	plan := domain.AgentPlan{
		ID:        12,
		UserID:    1,
		SessionID: 2,
		TurnID:    3,
		Status:    domain.AgentPlanStatusExecuting,
		Goal:      "整理问题",
		Summary:   "正在整理",
		Steps: []domain.AgentPlanStep{
			{ID: 21, PlanID: 12, Status: domain.AgentPlanStepStatusExecuting, Title: "检索历史", CapabilityKey: "conversation.query_history"},
		},
		CreatedAt: now,
		UpdatedAt: now,
	}
	repository.plans = append(repository.plans, plan)

	stop := service.startPlanPeriodicProgressNotifications(
		context.Background(),
		domain.ExternalAccount{UserID: 1},
		domain.AgentSession{ID: 2},
		domain.AgentTurn{ID: 3},
		ReceiveChannelMessageInput{
			Provider:          domain.AgentProviderWeChatWorkApp,
			ProviderMessageID: "msg-periodic",
			ExternalUserID:    "zhangsan",
		},
		plan,
	)
	defer stop()

	message := waitForWeChatTextMessage(t, sender.sentEvents, func(message notifier.ChannelTextMessage) bool {
		return strings.Contains(message.Content, "https://messagefeed.example/agent/plans/12")
	})
	if !strings.Contains(message.Content, "检索历史") || strings.Contains(message.Content, "{") || strings.Contains(message.Content, "trace") || strings.Contains(message.Content, "权限：") {
		t.Fatalf("periodic progress message = %q", message.Content)
	}
	waitForFakeAudit(t, repository, "agent.plan_periodic_progress_notification")
	traceEvent := waitForFakeTraceEvent(t, repository, "periodic_progress_delivery", domain.AgentTraceEventSucceeded)
	if traceEvent.ID == 0 ||
		traceEvent.EventKind != domain.AgentTraceEventNotification ||
		traceEvent.Metadata["stage"] != "periodic_progress" ||
		traceEvent.Metadata["progress_url"] != "https://messagefeed.example/agent/plans/12" {
		t.Fatalf("periodic progress trace = %#v", traceEvent)
	}

	stop()
	sentAfterStop := sender.templateCalls + sender.calls
	time.Sleep(60 * time.Millisecond)
	if sender.templateCalls+sender.calls != sentAfterStop {
		t.Fatalf("periodic progress continued after stop: before=%d after=%d", sentAfterStop, sender.templateCalls+sender.calls)
	}
}

func TestAgentConversationServiceBindPlanStepsComputesExecutionMetadata(t *testing.T) {
	now := time.Date(2026, 6, 25, 12, 0, 0, 0, time.UTC)
	repository := newFakeAgentConversationRepository()
	plan := domain.AgentPlan{
		ID:        10,
		UserID:    1,
		SessionID: 2,
		TurnID:    3,
		Status:    domain.AgentPlanStatusExecuting,
		Goal:      "汇总订阅",
		Summary:   "执行订阅汇总",
		RiskLevel: "low",
		Metadata:  domain.AgentJSON{},
		Steps: []domain.AgentPlanStep{
			{ID: 11, PlanID: 10, Status: domain.AgentPlanStepStatusExecuting, CapabilityKey: "web.search", Title: "联网查询"},
		},
		CreatedAt: now.Add(-time.Minute),
		UpdatedAt: now.Add(-time.Minute),
	}
	repository.plans = append(repository.plans, plan)
	service := NewAgentConversationService(repository, WithAgentConversationNow(func() time.Time { return now }))

	updated, err := service.bindPlanStepsToObservations(context.Background(), 1, plan, []agent.CapabilityObservation{
		{
			Capability:     "web.search",
			Status:         "succeeded",
			Summary:        "完成查询",
			RunID:          20,
			ObservationRef: "observation:20:web.search",
			ArtifactRefs:   []string{"artifact:web:1"},
		},
	})
	if err != nil {
		t.Fatalf("bindPlanStepsToObservations() error = %v", err)
	}
	if updated.Status != domain.AgentPlanStatusCompleted {
		t.Fatalf("updated status = %q", updated.Status)
	}
	if metadataMap(updated.Metadata, "execution_completeness") == nil || metadataMap(updated.Metadata, "cost_summary") == nil || metadataMap(updated.Metadata, "result_quality") != nil || metadataMap(updated.Metadata, "deployment_acceptance") != nil {
		t.Fatalf("metadata = %#v", updated.Metadata)
	}
	if metadataNumber(metadataMap(updated.Metadata, "cost_summary"), "tool_calls") != 1 || metadataNumber(metadataMap(updated.Metadata, "cost_summary"), "external_calls") != 1 {
		t.Fatalf("cost summary = %#v", updated.Metadata["cost_summary"])
	}
	if repository.plans[0].Status != domain.AgentPlanStatusExecuting {
		t.Fatalf("候选步骤计算提前提交了计划终态：%#v", repository.plans[0])
	}
}

func TestAgentConversationServiceBindPlanStepsSkipsUnobservedCompletedSteps(t *testing.T) {
	now := time.Date(2026, 6, 25, 12, 20, 0, 0, time.UTC)
	repository := newFakeAgentConversationRepository()
	plan := domain.AgentPlan{
		ID:        10,
		UserID:    1,
		SessionID: 2,
		TurnID:    3,
		Status:    domain.AgentPlanStatusExecuting,
		Goal:      "分析网页",
		Summary:   "执行网页分析",
		RiskLevel: "low",
		Metadata:  domain.AgentJSON{},
		Steps: []domain.AgentPlanStep{
			{ID: 11, PlanID: 10, Status: domain.AgentPlanStepStatusExecuting, CapabilityKey: "web.search", Title: "联网查询"},
			{ID: 12, PlanID: 10, Status: domain.AgentPlanStepStatusPending, CapabilityKey: "web.extract_page", Title: "读取网页"},
			{ID: 13, PlanID: 10, Status: domain.AgentPlanStepStatusApproved, CapabilityKey: "content.summarize_text", Title: "汇总结果"},
		},
		CreatedAt: now.Add(-time.Minute),
		UpdatedAt: now.Add(-time.Minute),
	}
	repository.plans = append(repository.plans, plan)
	service := NewAgentConversationService(repository, WithAgentConversationNow(func() time.Time { return now }))

	updated, err := service.bindPlanStepsToObservations(context.Background(), 1, plan, []agent.CapabilityObservation{
		{
			Capability:     "web.search",
			Status:         "succeeded",
			Summary:        "完成查询",
			RunID:          20,
			ObservationRef: "observation:20:web.search",
		},
	})
	if err != nil {
		t.Fatalf("bindPlanStepsToObservations() error = %v", err)
	}
	if updated.Status != domain.AgentPlanStatusCompleted {
		t.Fatalf("updated status = %q", updated.Status)
	}
	if updated.Steps[0].Status != domain.AgentPlanStepStatusCompleted {
		t.Fatalf("observed step status = %q", updated.Steps[0].Status)
	}
	for _, step := range updated.Steps[1:] {
		if step.Status != domain.AgentPlanStepStatusSkipped || step.CompletedAt == nil {
			t.Fatalf("unobserved step was not skipped: %#v", step)
		}
	}
}

func TestAgentConversationServiceBindPlanStepsPrefersSuccessfulRetryObservation(t *testing.T) {
	now := time.Date(2026, 6, 25, 12, 25, 0, 0, time.UTC)
	repository := newFakeAgentConversationRepository()
	plan := domain.AgentPlan{
		ID:        10,
		UserID:    1,
		SessionID: 2,
		TurnID:    3,
		Status:    domain.AgentPlanStatusExecuting,
		Goal:      "搜索网页",
		Metadata:  domain.AgentJSON{},
		Steps: []domain.AgentPlanStep{
			{ID: 11, PlanID: 10, Status: domain.AgentPlanStepStatusExecuting, CapabilityKey: "web.search", Title: "联网查询"},
		},
		CreatedAt: now.Add(-time.Minute),
		UpdatedAt: now.Add(-time.Minute),
	}
	repository.plans = append(repository.plans, plan)
	service := NewAgentConversationService(repository, WithAgentConversationNow(func() time.Time { return now }))

	updated, err := service.bindPlanStepsToObservations(context.Background(), 1, plan, []agent.CapabilityObservation{
		{Capability: "web.search", Status: "failed", Summary: "未来日期被拒绝"},
		{Capability: "web.search", Status: "succeeded", Summary: "已用正确日期完成查询", RunID: 22, ObservationRef: "observation:22:web.search"},
	})
	if err != nil {
		t.Fatalf("bindPlanStepsToObservations() error = %v", err)
	}
	if updated.Status != domain.AgentPlanStatusCompleted || updated.Steps[0].Status != domain.AgentPlanStepStatusCompleted {
		t.Fatalf("updated = %#v", updated)
	}
	if updated.Steps[0].ObservationRef != "observation:22:web.search" || updated.Steps[0].OutputSummary != "已用正确日期完成查询" {
		t.Fatalf("step did not bind successful retry observation: %#v", updated.Steps[0])
	}
}

func TestAgentConversationServiceMarksInterruptedPlanSteps(t *testing.T) {
	now := time.Date(2026, 6, 25, 12, 10, 0, 0, time.UTC)
	repository := newFakeAgentConversationRepository()
	plan := domain.AgentPlan{
		ID:        10,
		UserID:    1,
		SessionID: 2,
		TurnID:    3,
		Status:    domain.AgentPlanStatusExecuting,
		Goal:      "汇总市场消息",
		Summary:   "执行市场消息汇总",
		RiskLevel: "low",
		Metadata:  domain.AgentJSON{},
		Steps: []domain.AgentPlanStep{
			{ID: 11, PlanID: 10, Status: domain.AgentPlanStepStatusExecuting, CapabilityKey: "web.search", Title: "联网查询"},
			{ID: 12, PlanID: 10, Status: domain.AgentPlanStepStatusPending, CapabilityKey: "web.extract_page", Title: "读取网页"},
			{ID: 13, PlanID: 10, Status: domain.AgentPlanStepStatusExecuting, CapabilityKey: "content.summarize_text", Title: "汇总分析"},
		},
		CreatedAt: now.Add(-time.Minute),
		UpdatedAt: now.Add(-time.Minute),
	}
	repository.plans = append(repository.plans, plan)
	service := NewAgentConversationService(repository, WithAgentConversationNow(func() time.Time { return now }))

	updated, err := service.markInterruptedPlanSteps(context.Background(), 1, plan, []agent.CapabilityObservation{
		{
			Capability:     "web.search",
			Status:         "succeeded",
			Summary:        "完成查询",
			RunID:          20,
			ObservationRef: "agent_observations/20",
			ArtifactRefs:   []string{"agent_artifacts/20"},
		},
	}, errors.New("llm response is incomplete: max_output_tokens"))
	if err != nil {
		t.Fatalf("markInterruptedPlanSteps() error = %v", err)
	}
	if updated.Steps[0].Status != domain.AgentPlanStepStatusCompleted || updated.Steps[0].ExecutorRunID != 20 || updated.Steps[0].ObservationRef == "" {
		t.Fatalf("observed step = %#v", updated.Steps[0])
	}
	if updated.Steps[1].Status != domain.AgentPlanStepStatusSkipped {
		t.Fatalf("pending step status = %q, want skipped", updated.Steps[1].Status)
	}
	if updated.Steps[2].Status != domain.AgentPlanStepStatusFailed {
		t.Fatalf("executing step status = %q, want failed", updated.Steps[2].Status)
	}
	if updated.Steps[1].CompletedAt == nil || updated.Steps[2].CompletedAt == nil {
		t.Fatalf("interrupted steps should have completed timestamps: %#v", updated.Steps)
	}
}

func TestAgentConversationServiceBindPlanStepsDefersUpdatesUntilCommit(t *testing.T) {
	now := time.Date(2026, 6, 25, 12, 30, 0, 0, time.UTC)
	repository := newFakeAgentConversationRepository()
	repository.updatePlanStepErr = errors.New("update step failed")
	plan := domain.AgentPlan{
		ID:        10,
		UserID:    1,
		SessionID: 2,
		TurnID:    3,
		Status:    domain.AgentPlanStatusExecuting,
		Goal:      "汇总订阅",
		Summary:   "执行订阅汇总",
		RiskLevel: "low",
		Metadata:  domain.AgentJSON{},
		Steps: []domain.AgentPlanStep{
			{ID: 11, PlanID: 10, Status: domain.AgentPlanStepStatusExecuting, CapabilityKey: "web.search", Title: "联网查询"},
		},
		CreatedAt: now.Add(-time.Minute),
		UpdatedAt: now.Add(-time.Minute),
	}
	repository.plans = append(repository.plans, plan)
	service := NewAgentConversationService(repository, WithAgentConversationNow(func() time.Time { return now }))

	_, err := service.bindPlanStepsToObservations(context.Background(), 1, plan, []agent.CapabilityObservation{
		{
			Capability:     "web.search",
			Status:         "succeeded",
			Summary:        "完成查询",
			RunID:          20,
			ObservationRef: "observation:20:web.search",
			ArtifactRefs:   []string{"artifact:web:1"},
		},
	})
	if err != nil {
		t.Fatalf("候选步骤计算不应执行仓储写入：%v", err)
	}
	if repository.plans[0].Status != domain.AgentPlanStatusExecuting {
		t.Fatalf("plan status = %q, want unchanged executing", repository.plans[0].Status)
	}
}

func TestAgentConversationServiceAppliesCapabilityPolicyToPlan(t *testing.T) {
	now := time.Date(2026, 6, 25, 12, 30, 0, 0, time.UTC)
	repository := newFakeAgentConversationRepository()
	repository.preference = defaultAgentNotificationPreference(1, now)
	repository.preference.CapabilityPolicy = domain.AgentJSON{"web.search": "reject"}
	plan := domain.AgentPlan{
		ID:        10,
		UserID:    1,
		SessionID: 2,
		TurnID:    3,
		Status:    domain.AgentPlanStatusApproved,
		Summary:   "联网查询",
		Metadata:  domain.AgentJSON{},
		Steps: []domain.AgentPlanStep{
			{ID: 11, PlanID: 10, Status: domain.AgentPlanStepStatusApproved, CapabilityKey: "web.search", Title: "搜索网页"},
		},
		CreatedAt: now,
		UpdatedAt: now,
	}
	repository.plans = append(repository.plans, plan)
	service := NewAgentConversationService(repository, WithAgentConversationNow(func() time.Time { return now }))

	updated, err := service.applyCapabilityPolicyToPlan(context.Background(), 1, 2, 3, plan, ReceiveChannelMessageInput{RequestID: "req-1"})
	if err != nil {
		t.Fatalf("applyCapabilityPolicyToPlan() error = %v", err)
	}
	if updated.Status != domain.AgentPlanStatusRejected {
		t.Fatalf("status = %q", updated.Status)
	}
	policy := metadataMap(updated.Metadata, "capability_policy")
	if metadataString(policy, "status") != "reject" {
		t.Fatalf("policy = %#v", policy)
	}
	if len(repository.audits) != 1 || repository.audits[0].EventType != "agent.capability_policy_applied" || repository.audits[0].Status != "reject" {
		t.Fatalf("audits = %#v", repository.audits)
	}
}

func TestAgentConversationServiceSkipsWebProgressNotification(t *testing.T) {
	repository := newFakeAgentConversationRepository()
	sender := &fakeAgentConversationSender{}
	service := NewAgentConversationService(repository, WithAgentConversationSender(sender))

	service.sendPlanProgressNotification(
		context.Background(),
		domain.ExternalAccount{UserID: 1},
		domain.AgentSession{ID: 2},
		domain.AgentTurn{ID: 3},
		ReceiveChannelMessageInput{Provider: domain.AgentProviderWeb, ExternalUserID: "user:1"},
		domain.AgentPlan{ID: 9, UserID: 1, Status: domain.AgentPlanStatusExecuting},
		"started",
		"工作已开始",
	)

	if sender.calls != 0 {
		t.Fatalf("sender calls = %d, want 0", sender.calls)
	}
	if len(repository.audits) != 0 {
		t.Fatalf("audits = %#v", repository.audits)
	}
}

func TestAgentConversationServiceInjectsReadOnlyCapabilityContextWithoutPublishingAIFeedReport(t *testing.T) {
	now := time.Date(2026, 6, 24, 18, 0, 0, 0, time.UTC)
	repository := newFakeAgentConversationRepository()
	resolver := &fakeAgentExternalAccountResolver{account: testAgentExternalAccount(now)}
	recentItems := &fakeAgentRecentItemsProvider{
		itemsBySource: map[int64][]domain.Item{
			0: {
				{ID: 1, SourceName: "Go 官方博客", Title: "Go 1.26 发布", Summary: "Go 1.26 带来工具链更新。"},
			},
			42: {
				{ID: 2, SourceName: "Go 官方博客", Title: "Go 工具链说明"},
			},
		},
	}
	sourceProvider := &fakeAgentSourceProvider{
		sources: []domain.Source{{ID: 42, UserID: 1, Name: "Go 官方博客", Status: domain.SourceStatusActive}},
	}
	llmClient := &fakeAgentConversationLLM{
		responses: []llm.ChatResponse{
			{
				Provider: "openai_compatible",
				Model:    "custom-model",
				ToolCalls: []llm.ToolCall{
					{ID: "call-feed", Name: "feed__query_recent_items", Arguments: `{"limit":5}`},
					{ID: "call-source", Name: "source__query_latest_items", Arguments: `{"source_name":"Go 官方博客","limit":3}`},
				},
			},
			{Provider: "openai_compatible", Model: "custom-model", Content: "基于工具结果，Go 官方博客有工具链更新。"},
		},
	}
	service := NewAgentConversationService(
		repository,
		WithAgentConversationLLM(llmClient),
		WithAgentConversationSender(&fakeAgentConversationSender{}),
		WithAgentConversationExternalAccountResolver(resolver),
		WithAgentConversationRecentItemsProvider(recentItems),
		WithAgentConversationSourceProvider(sourceProvider),
		WithAgentConversationNow(func() time.Time { return now }),
		WithAgentConversationInlineProcessing(true),
	)

	_, err := service.ReceiveWeChatWorkAppMessage(context.Background(), ReceiveChannelMessageInput{
		ProviderMessageID: "msg-capability",
		CorpID:            "corp-a",
		AgentID:           "1000002",
		ExternalUserID:    "zhangsan",
		MsgType:           "text",
		TextContent:       "Go 官方博客最近有什么",
	})
	if err != nil {
		t.Fatalf("ReceiveWeChatWorkAppMessage() error = %v", err)
	}
	systemPrompt := llmClient.lastRequest.Messages[0].Content
	if strings.Contains(systemPrompt, "Go 工具链说明") || strings.Contains(systemPrompt, "Evidence ref：item:2") {
		t.Fatalf("system prompt should not pre-inject tool evidence: %q", systemPrompt)
	}
	if len(repository.observations) < 2 {
		t.Fatalf("observations = %#v, want feed and source tool observations", repository.observations)
	}
	finalMessages := llmClient.lastRequest.Messages
	joined := ""
	for _, message := range finalMessages {
		if message.Role == "tool" {
			joined += message.Content + "\n"
		}
	}
	for _, required := range []string{"Go 官方博客", "Go 工具链说明", "Evidence ref：item:2"} {
		if !strings.Contains(joined, required) {
			t.Fatalf("tool messages missing %q: %q", required, joined)
		}
	}
}

func TestAgentConversationServiceUsesSelectedActiveSession(t *testing.T) {
	now := time.Date(2026, 6, 24, 12, 30, 0, 0, time.UTC)
	repository := newFakeAgentConversationRepository()
	repository.session = domain.AgentSession{
		ID:                300,
		UserID:            1,
		ExternalAccountID: 10,
		Provider:          domain.AgentProviderWeChatWorkApp,
		ChannelSessionKey: "manual-session",
		Status:            domain.AgentSessionStatusActive,
	}
	account := testAgentExternalAccount(now)
	account.ActiveAgentSessionID = 300
	resolver := &fakeAgentExternalAccountResolver{account: account}
	llmClient := &fakeAgentConversationLLM{
		response: llm.ChatResponse{Provider: "openai_compatible", Model: "custom-model", Content: "进入选中的 session。"},
	}
	service := NewAgentConversationService(
		repository,
		WithAgentConversationLLM(llmClient),
		WithAgentConversationSender(&fakeAgentConversationSender{}),
		WithAgentConversationExternalAccountResolver(resolver),
		WithAgentConversationNow(func() time.Time { return now }),
		WithAgentConversationInlineProcessing(true),
	)

	result, err := service.ReceiveWeChatWorkAppMessage(context.Background(), ReceiveChannelMessageInput{
		ProviderMessageID: "msg-selected-session",
		CorpID:            "corp-a",
		AgentID:           "1000002",
		ExternalUserID:    "zhangsan",
		MsgType:           "text",
		TextContent:       "你好",
	})
	if err != nil {
		t.Fatalf("ReceiveWeChatWorkAppMessage() error = %v", err)
	}
	if result.Session.ID != 300 {
		t.Fatalf("session ID = %d, want selected active session 300", result.Session.ID)
	}
	if len(repository.transcripts) == 0 || repository.transcripts[0].SessionID != 300 {
		t.Fatalf("transcripts = %#v", repository.transcripts)
	}
}

func TestAgentConversationServiceInjectsRecentConversationWindowWithoutCurrentTurn(t *testing.T) {
	now := time.Date(2026, 6, 24, 19, 0, 0, 0, time.UTC)
	repository := newFakeAgentConversationRepository()
	repository.session = domain.AgentSession{ID: 100, UserID: 1, Provider: domain.AgentProviderWeChatWorkApp, ChannelSessionKey: "corp-a:1000002:zhangsan"}
	repository.transcripts = []domain.AgentTranscriptEntry{
		{ID: 11, SessionID: 100, TurnID: 1, UserID: 1, Role: domain.AgentTranscriptRoleUser, Content: "我想关注 Go 官方博客", CreatedAt: now.Add(-2 * time.Minute)},
		{ID: 12, SessionID: 100, TurnID: 1, UserID: 1, Role: domain.AgentTranscriptRoleAssistant, Content: "已理解。", CreatedAt: now.Add(-time.Minute)},
	}
	repository.nextID = 101
	resolver := &fakeAgentExternalAccountResolver{account: testAgentExternalAccount(now)}
	llmClient := &fakeAgentConversationLLM{
		response: llm.ChatResponse{Provider: "openai_compatible", Model: "custom-model", Content: "Go 官方博客最近有工具链更新。"},
	}
	service := NewAgentConversationService(
		repository,
		WithAgentConversationLLM(llmClient),
		WithAgentConversationSender(&fakeAgentConversationSender{}),
		WithAgentConversationExternalAccountResolver(resolver),
		WithAgentConversationNow(func() time.Time { return now }),
		WithAgentConversationInlineProcessing(true),
	)

	_, err := service.ReceiveWeChatWorkAppMessage(context.Background(), ReceiveChannelMessageInput{
		ProviderMessageID: "msg-recent-window",
		CorpID:            "corp-a",
		AgentID:           "1000002",
		ExternalUserID:    "zhangsan",
		MsgType:           "text",
		TextContent:       "刚才 Go 官方博客 最近有什么",
	})
	if err != nil {
		t.Fatalf("ReceiveWeChatWorkAppMessage() error = %v", err)
	}
	messages := llmClient.lastRequest.Messages
	if len(messages) != 4 {
		t.Fatalf("llm message count = %d, want 4: %#v", len(messages), messages)
	}
	if messages[1].Role != "user" || messages[1].Content != "我想关注 Go 官方博客" {
		t.Fatalf("recent user message = %#v", messages[1])
	}
	if messages[2].Role != "assistant" || messages[2].Content != "已理解。" {
		t.Fatalf("recent assistant message = %#v", messages[2])
	}
	if messages[3].Role != "user" || messages[3].Content != "刚才 Go 官方博客 最近有什么" {
		t.Fatalf("current message = %#v", messages[3])
	}
	if len(repository.recalls) != 0 {
		t.Fatalf("recall count = %d, want 0", len(repository.recalls))
	}
}

func TestAgentConversationServiceExecutesConversationHistoryToolCall(t *testing.T) {
	now := time.Date(2026, 6, 24, 20, 0, 0, 0, time.UTC)
	repository := newFakeAgentConversationRepository()
	repository.session = domain.AgentSession{ID: 200, UserID: 1, Provider: domain.AgentProviderWeChatWorkApp, ChannelSessionKey: "corp-a:1000002:zhangsan"}
	repository.transcripts = []domain.AgentTranscriptEntry{
		{ID: 21, SessionID: 200, TurnID: 1, UserID: 1, Role: domain.AgentTranscriptRoleUser, Content: "我的偏好是关注 Go 和 AI 基础设施。", CreatedAt: now.Add(-24 * time.Hour)},
	}
	repository.nextID = 201
	resolver := &fakeAgentExternalAccountResolver{account: testAgentExternalAccount(now)}
	llmClient := &fakeAgentConversationLLM{
		responses: []llm.ChatResponse{
			{
				Provider: "openai_compatible",
				Model:    "custom-model",
				ToolCalls: []llm.ToolCall{
					{ID: "call-1", Name: "conversation__query_history", Arguments: `{"keyword":"偏好","limit":3}`},
				},
			},
			{Provider: "openai_compatible", Model: "custom-model", Content: "你之前说过偏好关注 Go 和 AI 基础设施。"},
		},
	}
	service := NewAgentConversationService(
		repository,
		WithAgentConversationLLM(llmClient),
		WithAgentConversationSender(&fakeAgentConversationSender{}),
		WithAgentConversationExternalAccountResolver(resolver),
		WithAgentConversationNow(func() time.Time { return now }),
		WithAgentConversationInlineProcessing(true),
	)

	result, err := service.ReceiveWeChatWorkAppMessage(context.Background(), ReceiveChannelMessageInput{
		ProviderMessageID: "msg-tool-history",
		CorpID:            "corp-a",
		AgentID:           "1000002",
		ExternalUserID:    "zhangsan",
		MsgType:           "text",
		TextContent:       "查一下我的偏好",
	})
	if err != nil {
		t.Fatalf("ReceiveWeChatWorkAppMessage() error = %v", err)
	}
	if result.Reply != "你之前说过偏好关注 Go 和 AI 基础设施。" {
		t.Fatalf("Reply = %q", result.Reply)
	}
	if llmClient.calls != 4 {
		t.Fatalf("llm calls = %d, want 4", llmClient.calls)
	}
	if len(llmClient.lastRequest.Messages) < 3 {
		t.Fatalf("final llm messages = %#v", llmClient.lastRequest.Messages)
	}
	toolMessage := llmClient.lastRequest.Messages[len(llmClient.lastRequest.Messages)-1]
	if toolMessage.Role != "tool" || !strings.Contains(toolMessage.Content, "我的偏好是关注 Go 和 AI 基础设施") {
		t.Fatalf("tool message = %#v", toolMessage)
	}
	if len(repository.recalls) != 1 {
		t.Fatalf("recall count = %d, want 1", len(repository.recalls))
	}
	if repository.recalls[0].Reason != "model_tool_call" {
		t.Fatalf("recall reason = %q", repository.recalls[0].Reason)
	}
}

func TestAgentConversationServiceHistoryToolReturnsEarliestBoundary(t *testing.T) {
	now := time.Date(2026, 6, 24, 12, 30, 0, 0, time.UTC)
	repository := newFakeAgentConversationRepository()
	repository.session = domain.AgentSession{ID: 210, UserID: 1, Provider: domain.AgentProviderWeChatWorkApp, ChannelSessionKey: "corp-a:1000002:zhangsan"}
	repository.transcripts = []domain.AgentTranscriptEntry{
		{ID: 31, SessionID: 210, TurnID: 1, UserID: 1, Role: domain.AgentTranscriptRoleUser, Content: "介绍你的能力", CreatedAt: now.Add(-48 * time.Hour)},
		{ID: 32, SessionID: 210, TurnID: 2, UserID: 1, Role: domain.AgentTranscriptRoleAssistant, Content: "我可以帮助你查询订阅和历史对话。", CreatedAt: now.Add(-47 * time.Hour)},
	}
	repository.nextID = 211
	resolver := &fakeAgentExternalAccountResolver{account: testAgentExternalAccount(now)}
	llmClient := &fakeAgentConversationLLM{
		responses: []llm.ChatResponse{
			{
				Provider: "openai_compatible",
				Model:    "custom-model",
				ToolCalls: []llm.ToolCall{
					{ID: "call-1", Name: "conversation__query_history", Arguments: `{"mode":"earliest","limit":1}`},
				},
			},
			{Provider: "openai_compatible", Model: "custom-model", Content: "当前 session 的第一条消息是：介绍你的能力。"},
		},
	}
	service := NewAgentConversationService(
		repository,
		WithAgentConversationLLM(llmClient),
		WithAgentConversationSender(&fakeAgentConversationSender{}),
		WithAgentConversationExternalAccountResolver(resolver),
		WithAgentConversationNow(func() time.Time { return now }),
		WithAgentConversationInlineProcessing(true),
	)

	result, err := service.ReceiveWeChatWorkAppMessage(context.Background(), ReceiveChannelMessageInput{
		ProviderMessageID: "msg-earliest-history",
		CorpID:            "corp-a",
		AgentID:           "1000002",
		ExternalUserID:    "zhangsan",
		MsgType:           "text",
		TextContent:       "我发的第一条消息是什么",
	})
	if err != nil {
		t.Fatalf("ReceiveWeChatWorkAppMessage() error = %v", err)
	}
	if result.Reply != "当前 session 的第一条消息是：介绍你的能力。" {
		t.Fatalf("Reply = %q", result.Reply)
	}
	toolMessage := llmClient.lastRequest.Messages[len(llmClient.lastRequest.Messages)-1]
	for _, required := range []string{"查询模式：earliest", "是否存在更早记录：否", "介绍你的能力"} {
		if !strings.Contains(toolMessage.Content, required) {
			t.Fatalf("tool message missing %q: %q", required, toolMessage.Content)
		}
	}
	if len(repository.recalls) == 0 {
		t.Fatal("recall event is missing")
	}
	if got := repository.recalls[len(repository.recalls)-1].QueryParams["mode"]; got != conversationHistoryModeEarliest {
		t.Fatalf("recall mode = %#v", got)
	}
}

func TestAgentConversationServiceHistoryToolUsesTimeRange(t *testing.T) {
	now := time.Date(2026, 6, 24, 12, 30, 0, 0, time.UTC)
	repository := newFakeAgentConversationRepository()
	repository.session = domain.AgentSession{ID: 220, UserID: 1, Provider: domain.AgentProviderWeChatWorkApp, ChannelSessionKey: "corp-a:1000002:zhangsan"}
	repository.transcripts = []domain.AgentTranscriptEntry{
		{ID: 41, SessionID: 220, TurnID: 1, UserID: 1, Role: domain.AgentTranscriptRoleUser, Content: "昨天的记录", CreatedAt: time.Date(2026, 6, 23, 2, 30, 0, 0, time.UTC)},
		{ID: 42, SessionID: 220, TurnID: 2, UserID: 1, Role: domain.AgentTranscriptRoleUser, Content: "今天的记录", CreatedAt: time.Date(2026, 6, 24, 2, 30, 0, 0, time.UTC)},
	}
	repository.nextID = 221
	resolver := &fakeAgentExternalAccountResolver{account: testAgentExternalAccount(now)}
	llmClient := &fakeAgentConversationLLM{
		responses: []llm.ChatResponse{
			{
				Provider: "openai_compatible",
				Model:    "custom-model",
				ToolCalls: []llm.ToolCall{
					{ID: "call-1", Name: "conversation__query_history", Arguments: `{"mode":"time_range","time_hint":"昨天","limit":5}`},
				},
			},
			{Provider: "openai_compatible", Model: "custom-model", Content: "昨天你说过：昨天的记录。"},
		},
	}
	service := NewAgentConversationService(
		repository,
		WithAgentConversationLLM(llmClient),
		WithAgentConversationSender(&fakeAgentConversationSender{}),
		WithAgentConversationExternalAccountResolver(resolver),
		WithAgentConversationNow(func() time.Time { return now }),
		WithAgentConversationInlineProcessing(true),
	)

	if _, err := service.ReceiveWeChatWorkAppMessage(context.Background(), ReceiveChannelMessageInput{
		ProviderMessageID: "msg-time-range-history",
		CorpID:            "corp-a",
		AgentID:           "1000002",
		ExternalUserID:    "zhangsan",
		MsgType:           "text",
		TextContent:       "查一下昨天的聊天",
	}); err != nil {
		t.Fatalf("ReceiveWeChatWorkAppMessage() error = %v", err)
	}
	toolMessage := llmClient.lastRequest.Messages[len(llmClient.lastRequest.Messages)-1]
	if !strings.Contains(toolMessage.Content, "查询模式：time_range") || !strings.Contains(toolMessage.Content, "昨天的记录") || strings.Contains(toolMessage.Content, "今天的记录") {
		t.Fatalf("tool message = %q", toolMessage.Content)
	}
}

func TestAgentConversationServiceScheduleMessageRequiresConfirmation(t *testing.T) {
	now := time.Date(2026, 6, 24, 12, 30, 0, 0, time.UTC)
	repository := newFakeAgentConversationRepository()
	notificationStore := &fakeAgentNotificationJobStore{}
	resolver := &fakeAgentExternalAccountResolver{account: testAgentExternalAccount(now)}
	llmClient := &fakeAgentConversationLLM{
		responses: []llm.ChatResponse{
			{
				Provider: "openai_compatible",
				Model:    "custom-model",
				ToolCalls: []llm.ToolCall{
					{ID: "call-1", Name: "agent__schedule_message", Arguments: `{"task_type":"reminder","content":"检查部署状态","time_hint":"明天上午9点","confirmed":false}`},
				},
			},
			{Provider: "openai_compatible", Model: "custom-model", Content: "需要你确认后我才能创建该提醒。"},
		},
	}
	service := NewAgentConversationService(
		repository,
		WithAgentConversationLLM(llmClient),
		WithAgentConversationSender(&fakeAgentConversationSender{}),
		WithAgentConversationExternalAccountResolver(resolver),
		WithAgentConversationNotificationJobStore(notificationStore),
		WithAgentConversationNow(func() time.Time { return now }),
		WithAgentConversationInlineProcessing(true),
	)

	if _, err := service.ReceiveWeChatWorkAppMessage(context.Background(), ReceiveChannelMessageInput{
		ProviderMessageID: "msg-schedule-confirm",
		CorpID:            "corp-a",
		AgentID:           "1000002",
		ExternalUserID:    "zhangsan",
		MsgType:           "text",
		TextContent:       "明天上午9点提醒我检查部署状态",
	}); err != nil {
		t.Fatalf("ReceiveWeChatWorkAppMessage() error = %v", err)
	}
	if len(notificationStore.jobs) != 0 {
		t.Fatalf("notification jobs = %#v, want none", notificationStore.jobs)
	}
}

func TestAgentConversationServicePlanStartedFeedbackUsesTemplateSource(t *testing.T) {
	now := time.Date(2026, 6, 25, 12, 0, 0, 0, time.UTC)
	service := NewAgentConversationService(newFakeAgentConversationRepository(), WithAgentConversationNow(func() time.Time { return now }))
	plan := domain.AgentPlan{
		ID:            7,
		Status:        domain.AgentPlanStatusExecuting,
		Summary:       "执行网页检索",
		AllowedScopes: []string{"web.search"},
		UpdatedAt:     now,
	}
	reply := service.generateAgentFeedbackText(context.Background(), agentFeedbackRequest{
		Stage:       "started",
		Plan:        plan,
		ProgressURL: service.agentPlanURL(plan.ID),
	})
	if strings.TrimSpace(reply) == "" || !strings.Contains(reply, "/agent/plans/7") {
		t.Fatalf("reply = %q", reply)
	}
	for _, forbidden := range []string{"状态锚点", "企微动作组件", "授权范围", "预算：", "权限：", "实施步骤"} {
		if strings.Contains(reply, forbidden) {
			t.Fatalf("reply leaked %q: %q", forbidden, reply)
		}
	}
}

func TestAgentConversationServiceTaskAcceptedFeedbackUsesTemplateText(t *testing.T) {
	now := time.Date(2026, 7, 4, 20, 30, 0, 0, time.UTC)
	repository := newFakeAgentConversationRepository()
	sender := &fakeAgentConversationSender{result: notifier.ChannelSendResult{MessageID: "wx-accepted-generated"}}
	llmClient := &fakeAgentConversationLLM{
		feedbackResponses: []llm.ChatResponse{
			{Provider: "openai_compatible", Model: "feedback-model", Content: "我先接住这个任务，开始处理。"},
		},
	}
	service := NewAgentConversationService(
		repository,
		WithAgentConversationLLM(llmClient),
		WithAgentConversationSender(sender),
		WithAgentConversationNow(func() time.Time { return now }),
	)

	reply, sendResult, sendCount := service.sendWeChatWorkTaskAcceptedFeedback(
		context.Background(),
		domain.ExternalAccount{UserID: 1},
		domain.AgentSession{ID: 2},
		domain.AgentTurn{ID: 3},
		ReceiveChannelMessageInput{
			Provider:          domain.AgentProviderWeChatWorkApp,
			ProviderMessageID: "msg-accepted-generated",
			ExternalUserID:    "zhangsan",
			TextContent:       "重新搜索最新比赛",
		},
	)
	if reply != "收到，正在处理。" ||
		sender.sent.Content != reply ||
		sendResult.MessageID != "wx-accepted-generated" ||
		sendCount != 1 {
		t.Fatalf("accepted reply=%q sent=%#v result=%#v count=%d", reply, sender.sent, sendResult, sendCount)
	}
	if llmClient.feedbackIdx != 0 {
		t.Fatalf("feedback calls = %d, want 0", llmClient.feedbackIdx)
	}
}

func TestAgentConversationServiceEmptyCompletionUsesTemplateFeedback(t *testing.T) {
	now := time.Date(2026, 7, 4, 20, 35, 0, 0, time.UTC)
	llmClient := &fakeAgentConversationLLM{
		feedbackResponses: []llm.ChatResponse{
			{Provider: "openai_compatible", Model: "feedback-model", Content: "处理完成，结果已经整理好。"},
		},
	}
	service := NewAgentConversationService(
		newFakeAgentConversationRepository(),
		WithAgentConversationLLM(llmClient),
		WithAgentConversationPublicBaseURL("https://messagefeed.example"),
		WithAgentConversationNow(func() time.Time { return now }),
	)

	reply := service.agentTurnCompletionReply(context.Background(), domain.AgentPlan{
		ID:        12,
		Status:    domain.AgentPlanStatusCompleted,
		Summary:   "整理赛事信息",
		UpdatedAt: now,
	}, "")
	if reply != "处理完成。\nhttps://messagefeed.example/agent/plans/12" {
		t.Fatalf("reply = %q", reply)
	}
	if llmClient.feedbackIdx != 0 {
		t.Fatalf("feedback calls = %d, want 0", llmClient.feedbackIdx)
	}
}

func TestAgentConversationServiceFeedbackMarksThinkingTimeout(t *testing.T) {
	now := time.Date(2026, 6, 28, 18, 0, 0, 0, time.UTC)
	service := NewAgentConversationService(newFakeAgentConversationRepository(), WithAgentConversationNow(func() time.Time { return now }))
	cause := domain.NewAppError(domain.ErrorKindUnavailable, "llm_thinking_timeout", "model thinking timed out", "test", true, context.DeadlineExceeded)
	reply := service.generateAgentFeedbackText(context.Background(), agentFeedbackRequest{
		Stage: "failed",
		Plan: domain.AgentPlan{
			ID:        8,
			Status:    domain.AgentPlanStatusFailed,
			Goal:      "分析市场消息",
			UpdatedAt: now,
		},
		Step: domain.AgentPlanStep{
			ID:     12,
			Status: domain.AgentPlanStepStatusFailed,
			Title:  "生成最终分析",
		},
		Cause:       cause,
		ProgressURL: service.agentPlanURL(8),
	})
	if !strings.Contains(reply, "模型思考阶段超时") {
		t.Fatalf("reply = %q, want thinking timeout reason", reply)
	}
	if !strings.Contains(reply, "/agent/plans/8") {
		t.Fatalf("reply = %q, want progress url", reply)
	}
}

func TestAgentConversationServiceTemplateFeedbackUsesPlainText(t *testing.T) {
	now := time.Date(2026, 6, 29, 10, 30, 0, 0, time.UTC)
	llmClient := &fakeAgentConversationLLM{
		feedbackResponses: []llm.ChatResponse{
			{Provider: "openai_compatible", Model: "feedback-model", Content: "## 已开始\n- 后台正在处理"},
			{Provider: "openai_compatible", Model: "feedback-model", Content: "已开始在后台处理。"},
		},
	}
	service := NewAgentConversationService(
		newFakeAgentConversationRepository(),
		WithAgentConversationNow(func() time.Time { return now }),
		WithAgentConversationLLM(llmClient),
	)
	reply := service.generateAgentFeedbackText(context.Background(), agentFeedbackRequest{
		Stage: "started",
		Plan: domain.AgentPlan{
			ID:        9,
			Status:    domain.AgentPlanStatusExecuting,
			Goal:      "分析市场消息",
			UpdatedAt: now,
		},
	})
	if reply != "开始处理了，有进展会继续同步。" {
		t.Fatalf("reply = %q", reply)
	}
	if violation := agent.PlainTextReplyViolation(reply); violation != "" {
		t.Fatalf("plain text violation = %q reply = %q", violation, reply)
	}
	if llmClient.feedbackIdx != 0 {
		t.Fatalf("feedback calls = %d, want 0", llmClient.feedbackIdx)
	}
}

func TestAgentFeedbackHidesProtocolFields(test *testing.T) {
	for _, failure := range []string{
		`模型流式调用失败：{"response":{"id":"resp_internal","error":{"message":"This model is currently experiencing high demand."}}}`,
		"context deadline exceeded",
		"database internal request failed",
	} {
		data := (agentFeedbackRequest{Stage: "failed", ErrorText: failure}).templateData()
		if data.Error == "" || strings.Contains(data.Error, failure) || strings.ContainsAny(data.Error, "{}") || strings.Contains(data.Error, "resp_") {
			test.Fatal("失败提示包含内部协议内容")
		}
	}
}

func TestAgentConversationServiceApprovalRequiredReplyUsesGeneratedFeedback(t *testing.T) {
	now := time.Date(2026, 6, 25, 12, 0, 0, 0, time.UTC)
	service := NewAgentConversationService(
		newFakeAgentConversationRepository(),
		WithAgentConversationPublicBaseURL("https://messagefeed.example"),
		WithAgentConversationNow(func() time.Time { return now }),
	)
	reply := service.approvalRequiredReply(context.Background(), ReceiveChannelMessageInput{TextContent: "approve"}, domain.AgentPlan{
		ID:            11,
		Status:        domain.AgentPlanStatusAwaitingApproval,
		Summary:       "发送外部通知",
		ImpactSummary: "将向绑定用户发送通知",
		AllowedScopes: []string{"agent.schedule_message"},
		UpdatedAt:     now,
	}, "approval-token")
	if !strings.Contains(reply, "https://messagefeed.example/agent/approvals/approval-token") {
		t.Fatalf("reply = %q", reply)
	}
	for _, forbidden := range []string{"状态锚点", "企微动作组件", "权限：", "预算："} {
		if strings.Contains(reply, forbidden) {
			t.Fatalf("reply leaked %q: %q", forbidden, reply)
		}
	}
}

func TestAgentConversationServiceScheduleMessageCreatesNotificationJobWhenConfirmed(t *testing.T) {
	now := time.Date(2026, 6, 24, 12, 30, 0, 0, time.UTC)
	repository := newFakeAgentConversationRepository()
	notificationStore := &fakeAgentNotificationJobStore{}
	resolver := &fakeAgentExternalAccountResolver{account: testAgentExternalAccount(now)}
	llmClient := &fakeAgentConversationLLM{
		responses: []llm.ChatResponse{
			{
				Provider: "openai_compatible",
				Model:    "custom-model",
				ToolCalls: []llm.ToolCall{
					{ID: "call-1", Name: "agent__schedule_message", Arguments: `{"task_type":"reminder","content":"检查部署状态","scheduled_at":"2026-06-25T09:00:00+08:00","time_hint":"明天上午9点","confirmed":true}`},
				},
			},
			{Provider: "openai_compatible", Model: "custom-model", Content: "已创建提醒。"},
		},
	}
	service := NewAgentConversationService(
		repository,
		WithAgentConversationLLM(llmClient),
		WithAgentConversationSender(&fakeAgentConversationSender{}),
		WithAgentConversationExternalAccountResolver(resolver),
		WithAgentConversationNotificationJobStore(notificationStore),
		WithAgentConversationNow(func() time.Time { return now }),
		WithAgentConversationInlineProcessing(true),
	)

	if _, err := service.ReceiveWeChatWorkAppMessage(context.Background(), ReceiveChannelMessageInput{
		ProviderMessageID: "msg-schedule-create",
		CorpID:            "corp-a",
		AgentID:           "1000002",
		ExternalUserID:    "zhangsan",
		MsgType:           "text",
		TextContent:       "确认创建上一条任务",
	}); err != nil {
		t.Fatalf("ReceiveWeChatWorkAppMessage() error = %v", err)
	}
	if len(notificationStore.jobs) != 1 {
		t.Fatalf("notification job count = %d, want 1", len(notificationStore.jobs))
	}
	job := notificationStore.jobs[0]
	if job.Status != domain.NotificationJobStatusQueued || job.Channel != domain.NotificationChannelWeChatWork {
		t.Fatalf("job = %#v", job)
	}
	if job.Payload["content"] != "检查部署状态" || job.Payload["to_user"] != "zhangsan" {
		t.Fatalf("job payload = %#v", job.Payload)
	}
	wantScheduledAt := time.Date(2026, 6, 25, 1, 0, 0, 0, time.UTC)
	if !job.ScheduledAt.Equal(wantScheduledAt) {
		t.Fatalf("scheduled_at = %s, want %s", job.ScheduledAt, wantScheduledAt)
	}
}

func TestAgentConversationServiceScheduleMessageCreatesFromNormalizedConfirmation(t *testing.T) {
	now := time.Date(2026, 6, 24, 13, 54, 0, 0, time.UTC)
	repository := newFakeAgentConversationRepository()
	notificationStore := &fakeAgentNotificationJobStore{}
	resolver := &fakeAgentExternalAccountResolver{account: testAgentExternalAccount(now)}
	llmClient := &fakeAgentConversationLLM{
		responses: []llm.ChatResponse{
			{
				Provider: "openai_compatible",
				Model:    "custom-model",
				ToolCalls: []llm.ToolCall{
					{ID: "call-1", Name: "agent__schedule_message", Arguments: `{"task_type":"reminder","content":"到点了","scheduled_at":"2026-06-24T21:55:00+08:00","time_hint":"今天晚上9点55","confirmed":true}`},
				},
			},
			{Provider: "openai_compatible", Model: "custom-model", Content: "已创建提醒。"},
		},
	}
	service := NewAgentConversationService(
		repository,
		WithAgentConversationLLM(llmClient),
		WithAgentConversationSender(&fakeAgentConversationSender{}),
		WithAgentConversationExternalAccountResolver(resolver),
		WithAgentConversationNotificationJobStore(notificationStore),
		WithAgentConversationNow(func() time.Time { return now }),
		WithAgentConversationInlineProcessing(true),
	)

	if _, err := service.ReceiveWeChatWorkAppMessage(context.Background(), ReceiveChannelMessageInput{
		ProviderMessageID: "msg-schedule-normalized-confirm",
		CorpID:            "corp-a",
		AgentID:           "1000002",
		ExternalUserID:    "zhangsan",
		MsgType:           "text",
		TextContent:       "是的",
	}); err != nil {
		t.Fatalf("ReceiveWeChatWorkAppMessage() error = %v", err)
	}
	if len(notificationStore.jobs) != 1 {
		t.Fatalf("notification job count = %d, want 1", len(notificationStore.jobs))
	}
	job := notificationStore.jobs[0]
	wantScheduledAt := time.Date(2026, 6, 24, 13, 55, 0, 0, time.UTC)
	if !job.ScheduledAt.Equal(wantScheduledAt) {
		t.Fatalf("scheduled_at = %s, want %s", job.ScheduledAt, wantScheduledAt)
	}
	if job.Payload["content"] != "到点了" || job.Payload["scheduled_at"] != "2026-06-24T13:55:00Z" {
		t.Fatalf("job payload = %#v", job.Payload)
	}
}

func TestAgentConversationServiceSendsFallbackWhenScheduleCreationFails(t *testing.T) {
	now := time.Date(2026, 6, 24, 14, 7, 0, 0, time.UTC)
	repository := newFakeAgentConversationRepository()
	notificationStore := &fakeAgentNotificationJobStore{err: errors.New("repository write failed")}
	resolver := &fakeAgentExternalAccountResolver{account: testAgentExternalAccount(now)}
	sender := &fakeAgentConversationSender{}
	llmClient := &fakeAgentConversationLLM{
		responses: []llm.ChatResponse{
			{
				Provider: "openai_compatible",
				Model:    "custom-model",
				ToolCalls: []llm.ToolCall{
					{ID: "call-1", Name: "agent__schedule_message", Arguments: `{"task_type":"reminder","content":"到点了","scheduled_at":"2026-06-24T22:10:00+08:00","time_hint":"今天晚上10点10分","confirmed":true}`},
				},
			},
		},
	}
	service := NewAgentConversationService(
		repository,
		WithAgentConversationLLM(llmClient),
		WithAgentConversationSender(sender),
		WithAgentConversationExternalAccountResolver(resolver),
		WithAgentConversationNotificationJobStore(notificationStore),
		WithAgentConversationNow(func() time.Time { return now }),
		WithAgentConversationInlineProcessing(true),
	)

	result, err := service.ReceiveWeChatWorkAppMessage(context.Background(), ReceiveChannelMessageInput{
		ProviderMessageID: "msg-schedule-write-failed",
		CorpID:            "corp-a",
		AgentID:           "1000002",
		ExternalUserID:    "zhangsan",
		MsgType:           "text",
		TextContent:       "确认创建上一条任务",
	})
	if err != nil {
		t.Fatalf("ReceiveWeChatWorkAppMessage() error = %v", err)
	}
	if strings.TrimSpace(result.Reply) == "" {
		t.Fatalf("fallback reply = %q", result.Reply)
	}
	if sender.calls == 0 || strings.TrimSpace(sender.sent.Content) == "" {
		t.Fatalf("sent fallback = %#v", sender.sent)
	}
	if result.Turn.Status != domain.AgentTurnStatusFailed || len(repository.transcripts) != 1 || repository.transcripts[0].Role != domain.AgentTranscriptRoleUser {
		t.Fatalf("失败反馈进入了正常对话历史：%#v", repository.transcripts)
	}
}

func TestAgentConversationServiceFailsTurnWhenPlanCreationFails(t *testing.T) {
	now := time.Date(2026, 6, 26, 12, 32, 0, 0, time.UTC)
	repository := newFakeAgentConversationRepository()
	repository.createPlanErr = errors.New("repository: invalid input syntax for type json")
	resolver := &fakeAgentExternalAccountResolver{account: testAgentExternalAccount(now)}
	sender := &fakeAgentConversationSender{}
	service := NewAgentConversationService(
		repository,
		WithAgentConversationLLM(&fakeAgentConversationLLM{}),
		WithAgentConversationSender(sender),
		WithAgentConversationExternalAccountResolver(resolver),
		WithAgentConversationNow(func() time.Time { return now }),
		WithAgentConversationInlineProcessing(true),
	)

	result, err := service.ReceiveWeChatWorkAppMessage(context.Background(), ReceiveChannelMessageInput{
		ProviderMessageID: "msg-plan-json-failed",
		CorpID:            "corp-a",
		AgentID:           "1000002",
		ExternalUserID:    "zhangsan",
		MsgType:           "text",
		TextContent:       "搜索最新港股消息并分析",
	})
	if err != nil {
		t.Fatalf("ReceiveWeChatWorkAppMessage() error = %v", err)
	}
	if result.Turn.Status != domain.AgentTurnStatusFailed {
		t.Fatalf("turn status = %q, want failed", result.Turn.Status)
	}
	if repository.inbound.Status != domain.AgentInboundMessageStatusFailed {
		t.Fatalf("inbound status = %q, want failed", repository.inbound.Status)
	}
	if sender.calls == 0 || strings.TrimSpace(sender.sent.Content) == "" {
		t.Fatalf("failure feedback was not sent: calls=%d sent=%#v", sender.calls, sender.sent)
	}
	if !fakeAuditContains(repository.audits, "agent.turn_failed") || !fakeAuditContains(repository.audits, "agent.turn_failure_feedback") {
		t.Fatalf("audits = %#v", repository.audits)
	}
}

func TestAgentConversationServiceCreatesPlanWhenMainPlanningFails(t *testing.T) {
	now := time.Date(2026, 6, 28, 15, 52, 0, 0, time.UTC)
	repository := newFakeAgentConversationRepository()
	resolver := &fakeAgentExternalAccountResolver{account: testAgentExternalAccount(now)}
	sender := &fakeAgentConversationSender{}
	service := NewAgentConversationService(
		repository,
		WithAgentConversationLLM(&fakeAgentConversationLLM{planErr: errors.New("Invalid API key provided")}),
		WithAgentConversationSender(sender),
		WithAgentConversationExternalAccountResolver(resolver),
		WithAgentConversationNow(func() time.Time { return now }),
		WithAgentConversationInlineProcessing(true),
		WithAgentConversationPublicBaseURL("https://messagefeed.example"),
	)

	result, err := service.ReceiveWeChatWorkAppMessage(context.Background(), ReceiveChannelMessageInput{
		ProviderMessageID: "msg-main-plan-failed",
		CorpID:            "corp-a",
		AgentID:           "1000002",
		ExternalUserID:    "zhangsan",
		MsgType:           "text",
		TextContent:       "分析周五收盘以来到现在的所有港美股以及大a的基本面以及消息面消息。",
	})
	if err != nil {
		t.Fatalf("ReceiveWeChatWorkAppMessage() error = %v", err)
	}
	if result.Turn.Status != domain.AgentTurnStatusFailed {
		t.Fatalf("turn status = %q, want failed", result.Turn.Status)
	}
	if result.Plan.ID == 0 || result.Plan.Status != domain.AgentPlanStatusFailed {
		t.Fatalf("plan = %#v, want failed planning plan", result.Plan)
	}
	if len(result.Plan.Steps) != 1 || result.Plan.Steps[0].Status != domain.AgentPlanStepStatusFailed {
		t.Fatalf("plan steps = %#v", result.Plan.Steps)
	}
	if !strings.Contains(result.Reply, "https://messagefeed.example/agent/plans/") {
		t.Fatalf("reply = %q, want progress url", result.Reply)
	}
	if sender.calls == 0 || strings.TrimSpace(sender.sent.Content) == "" {
		t.Fatalf("failure feedback was not sent: calls=%d sent=%#v", sender.calls, sender.sent)
	}
	if !fakeAuditContains(repository.audits, "agent.plan_planning_failed") ||
		!fakeAuditContains(repository.audits, "agent.turn_failed") ||
		!fakeAuditContains(repository.audits, "agent.turn_failure_feedback") {
		t.Fatalf("audits = %#v", repository.audits)
	}
}

type fakeAgentConversationRepository struct {
	mu                sync.Mutex
	nextID            int64
	forceDuplicate    bool
	createPlanErr     error
	updatePlanStepErr error
	account           domain.ExternalAccount
	inbound           domain.AgentInboundMessage
	session           domain.AgentSession
	turns             []domain.AgentTurn
	transcripts       []domain.AgentTranscriptEntry
	recalls           []domain.AgentRecallEvent
	recallTraces      []domain.AgentRecallTrace
	embeddingTraces   []domain.AgentEmbeddingTrace
	factIndexes       []domain.AgentFactArchiveIndex
	factEmbeddings    []domain.AgentFactEmbedding
	factIndexJobs     []domain.AgentFactIndexJob
	memoryCandidates  []domain.AgentMemoryCandidate
	memoryBlocks      []domain.AgentMemoryBlock
	memoryEvents      []domain.AgentMemoryEvent
	memoryTopics      []domain.AgentMemoryTopic
	memoryChunks      []domain.AgentMemoryChunk
	traceEvents       []domain.AgentTraceEvent
	audits            []domain.AgentAuditLog
	runs              []domain.AgentRun
	contextTraces     []domain.AgentRunContextTrace
	observations      []domain.AgentObservation
	artifacts         []domain.AgentArtifact
	plans             []domain.AgentPlan
	scheduledTasks    []domain.AgentScheduledTask
	approvals         []domain.AgentApproval
	preference        domain.AgentNotificationPreference
	capabilityLogs    []domain.AgentCapabilityAuditLog
	externalAccounts  []domain.ExternalAccount
}

type fakeEmbeddingClient struct {
	response llm.EmbeddingResponse
	err      error
	calls    int
}

func (c *fakeEmbeddingClient) Embed(_ context.Context, _ llm.EmbeddingRequest) (llm.EmbeddingResponse, error) {
	c.calls++
	if c.err != nil {
		return llm.EmbeddingResponse{}, c.err
	}
	return c.response, nil
}

func newFakeAgentConversationRepository() *fakeAgentConversationRepository {
	return &fakeAgentConversationRepository{nextID: 1}
}

func (r *fakeAgentConversationRepository) id() int64 {
	id := r.nextID
	r.nextID++
	return id
}

func (r *fakeAgentConversationRepository) EnsureExternalAccount(_ context.Context, account domain.ExternalAccount) (domain.ExternalAccount, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.account.ID == 0 {
		account.ID = r.id()
		r.account = account
	}
	return r.account, nil
}

func (r *fakeAgentConversationRepository) ListExternalAccounts(_ context.Context, userID int64) ([]domain.ExternalAccount, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	accounts := make([]domain.ExternalAccount, 0, len(r.externalAccounts))
	for _, account := range r.externalAccounts {
		if account.UserID == userID {
			accounts = append(accounts, account)
		}
	}
	return accounts, nil
}

func (r *fakeAgentConversationRepository) CreateInboundMessage(_ context.Context, message domain.AgentInboundMessage) (domain.AgentInboundMessage, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.inbound.ID == 0 {
		message.ID = r.id()
		r.inbound = message
	}
	if r.forceDuplicate {
		return r.inbound, false, nil
	}
	return r.inbound, true, nil
}

func (r *fakeAgentConversationRepository) UpdateInboundMessageStatus(_ context.Context, userID int64, id int64, status domain.AgentInboundMessageStatus, now time.Time) (domain.AgentInboundMessage, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.inbound.ID == id && r.inbound.UserID == userID {
		r.inbound.Status = status
		r.inbound.UpdatedAt = now
		return r.inbound, nil
	}
	return domain.AgentInboundMessage{}, domain.ErrNotFound
}

func (r *fakeAgentConversationRepository) GetOrCreateSession(_ context.Context, session domain.AgentSession) (domain.AgentSession, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.session.ID == 0 {
		session.ID = r.id()
		r.session = session
	}
	return r.session, nil
}

func (r *fakeAgentConversationRepository) GetAgentSession(_ context.Context, userID int64, sessionID int64) (domain.AgentSession, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.session.ID == sessionID && r.session.UserID == userID {
		return r.session, nil
	}
	return domain.AgentSession{}, domain.ErrNotFound
}

func (r *fakeAgentConversationRepository) TouchAgentSession(_ context.Context, userID int64, sessionID int64, now time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.session.ID == sessionID && r.session.UserID == userID {
		r.session.LastActiveAt = now
		return nil
	}
	return domain.ErrNotFound
}

func (r *fakeAgentConversationRepository) CreateTurn(_ context.Context, turn domain.AgentTurn) (domain.AgentTurn, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	turn.ID = r.id()
	r.turns = append(r.turns, turn)
	return turn, nil
}

func (r *fakeAgentConversationRepository) UpdateTurn(_ context.Context, turn domain.AgentTurn) (domain.AgentTurn, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.turns {
		if r.turns[i].ID == turn.ID {
			r.turns[i] = turn
			return turn, nil
		}
	}
	r.turns = append(r.turns, turn)
	return turn, nil
}

func (r *fakeAgentConversationRepository) CommitAgentTurnResult(ctx context.Context, completion domain.AgentTurnCompletion) (domain.AgentTurnCompletionResult, error) {
	turn := completion.Turn
	turn.FinishedAt = &completion.CompletedAt
	var err error
	if completion.WorkerID != "" {
		turn, err = r.UpdateTurnIfOwned(ctx, turn, completion.WorkerID)
	} else {
		turn, err = r.UpdateTurn(ctx, turn)
	}
	if err != nil {
		return domain.AgentTurnCompletionResult{}, err
	}
	turn.LockedBy, turn.LockedAt, turn.LeaseUntil = "", nil, nil
	turn, err = r.UpdateTurn(ctx, turn)
	if err != nil {
		return domain.AgentTurnCompletionResult{}, err
	}
	plan := completion.Plan
	if plan.ID > 0 {
		for _, step := range plan.Steps {
			if _, err := r.UpdateAgentPlanStepStatus(ctx, turn.UserID, step); err != nil {
				return domain.AgentTurnCompletionResult{}, err
			}
		}
		if _, err := r.UpdateAgentPlanMetadata(ctx, turn.UserID, plan.ID, plan.Metadata, completion.CompletedAt); err != nil {
			return domain.AgentTurnCompletionResult{}, err
		}
		plan, err = r.UpdateAgentPlanStatus(ctx, turn.UserID, plan.ID, plan.Status, completion.CompletedAt, plan.ErrorMessage)
		if err != nil {
			return domain.AgentTurnCompletionResult{}, err
		}
	}
	if completion.ControllerRunID > 0 {
		for _, run := range r.runs {
			if run.ID == completion.ControllerRunID {
				run.Status = domain.AgentRunStatusSucceeded
				if turn.Status == domain.AgentTurnStatusFailed {
					run.Status = domain.AgentRunStatusFailed
				}
				run.CompletedAt = &completion.CompletedAt
				if _, err := r.UpdateAgentRun(ctx, run); err != nil {
					return domain.AgentTurnCompletionResult{}, err
				}
				break
			}
		}
	}
	if turn.Status == domain.AgentTurnStatusSucceeded && strings.TrimSpace(turn.OutputText) != "" {
		if _, err := r.AppendTranscriptEntry(ctx, domain.AgentTranscriptEntry{SessionID: turn.SessionID, TurnID: turn.ID, UserID: turn.UserID, Role: domain.AgentTranscriptRoleAssistant, Content: turn.OutputText, Metadata: completion.TranscriptMetadata, CreatedAt: completion.CompletedAt}); err != nil {
			return domain.AgentTurnCompletionResult{}, err
		}
	}
	inboundStatus := domain.AgentInboundMessageStatusSucceeded
	if turn.Status == domain.AgentTurnStatusFailed {
		inboundStatus = domain.AgentInboundMessageStatusFailed
	}
	inbound, err := r.UpdateInboundMessageStatus(ctx, turn.UserID, turn.InboundMessageID, inboundStatus, completion.CompletedAt)
	return domain.AgentTurnCompletionResult{Turn: turn, Plan: plan, InboundMessage: inbound}, err
}

func (r *fakeAgentConversationRepository) UpdateAgentTurnDelivery(ctx context.Context, userID int64, turnID int64, status string, errorMessage string, now time.Time) (domain.AgentTurn, error) {
	turn, err := r.GetAgentTurn(ctx, userID, turnID)
	if err != nil {
		return domain.AgentTurn{}, err
	}
	turn.DeliveryStatus = status
	turn.DeliveryError = errorMessage
	turn.UpdatedAt = now
	return r.UpdateTurn(ctx, turn)
}

func (r *fakeAgentConversationRepository) GetInboundMessage(_ context.Context, userID int64, id int64) (domain.AgentInboundMessage, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.inbound.ID == id && r.inbound.UserID == userID {
		return r.inbound, nil
	}
	return domain.AgentInboundMessage{}, domain.ErrNotFound
}

func (r *fakeAgentConversationRepository) GetAgentTurn(_ context.Context, userID int64, turnID int64) (domain.AgentTurn, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, turn := range r.turns {
		if turn.ID == turnID && turn.UserID == userID {
			return turn, nil
		}
	}
	return domain.AgentTurn{}, domain.ErrNotFound
}

func (r *fakeAgentConversationRepository) ClaimQueuedAgentTurns(_ context.Context, input domain.AgentTurnClaimInput) ([]domain.AgentTurn, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if input.WorkerID == "" {
		input.WorkerID = "agent-worker"
	}
	if input.Now.IsZero() {
		input.Now = time.Now().UTC()
	}
	if input.Limit <= 0 {
		input.Limit = 10
	}
	claimed := make([]domain.AgentTurn, 0, input.Limit)
	for index := range r.turns {
		turn := &r.turns[index]
		if len(claimed) >= input.Limit || turn.Status != domain.AgentTurnStatusQueued || turn.CancelRequested {
			continue
		}
		if turn.MaxAttempts < 1 {
			turn.MaxAttempts = 3
		}
		if turn.AttemptCount >= turn.MaxAttempts {
			turn.Status = domain.AgentTurnStatusFailed
			turn.FinishedAt = &input.Now
			continue
		}
		turn.Status = domain.AgentTurnStatusRunning
		turn.AttemptCount++
		turn.LockedBy = input.WorkerID
		turn.LockedAt = &input.Now
		turn.LeaseUntil = timePtr(input.Now.Add(input.LeaseDuration))
		turn.StartedAt = input.Now
		claimed = append(claimed, *turn)
	}
	return claimed, nil
}

func (r *fakeAgentConversationRepository) UpdateTurnIfOwned(_ context.Context, turn domain.AgentTurn, workerID string) (domain.AgentTurn, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for index := range r.turns {
		if r.turns[index].ID != turn.ID || r.turns[index].UserID != turn.UserID || r.turns[index].LockedBy != workerID {
			continue
		}
		r.turns[index] = turn
		return turn, nil
	}
	return domain.AgentTurn{}, domain.ErrNotFound
}

func (r *fakeAgentConversationRepository) RenewAgentTurnLease(_ context.Context, userID int64, turnID int64, workerID string, attempt int, leaseUntil time.Time, now time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for index := range r.turns {
		if r.turns[index].ID == turnID && r.turns[index].UserID == userID && r.turns[index].LockedBy == workerID && r.turns[index].AttemptCount == attempt && r.turns[index].Status == domain.AgentTurnStatusRunning {
			r.turns[index].LeaseUntil = &leaseUntil
			r.turns[index].UpdatedAt = now
			return nil
		}
	}
	return domain.ErrNotFound
}

func (r *fakeAgentConversationRepository) RequestAgentTurnCancel(_ context.Context, userID int64, turnID int64, reason string, now time.Time) (domain.AgentTurn, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for index := range r.turns {
		turn := &r.turns[index]
		if turn.ID != turnID || turn.UserID != userID {
			continue
		}
		if turn.Status == domain.AgentTurnStatusQueued || turn.Status == domain.AgentTurnStatusRunning {
			turn.CancelRequested = true
			turn.CancelReason = reason
			turn.UpdatedAt = now
		}
		return *turn, nil
	}
	return domain.AgentTurn{}, domain.ErrNotFound
}

func (r *fakeAgentConversationRepository) AppendTranscriptEntry(_ context.Context, entry domain.AgentTranscriptEntry) (domain.AgentTranscriptEntry, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	entry.ID = r.id()
	r.transcripts = append(r.transcripts, entry)
	return entry, nil
}

func (r *fakeAgentConversationRepository) ListRecentTranscriptEntries(_ context.Context, options domain.AgentTranscriptListOptions) ([]domain.AgentTranscriptEntry, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	entries := make([]domain.AgentTranscriptEntry, 0, len(r.transcripts))
	for _, entry := range r.transcripts {
		if entry.SessionID != options.SessionID || entry.UserID != options.UserID {
			continue
		}
		if options.BeforeTurnID > 0 && entry.TurnID >= options.BeforeTurnID {
			continue
		}
		if len(options.Roles) > 0 && !fakeTranscriptRoleAllowed(entry.Role, options.Roles) {
			continue
		}
		entries = append(entries, entry)
	}
	if options.Limit > 0 && len(entries) > options.Limit {
		entries = entries[len(entries)-options.Limit:]
	}
	return entries, nil
}

func (r *fakeAgentConversationRepository) QueryTranscriptEntries(_ context.Context, options domain.AgentTranscriptQueryOptions) ([]domain.AgentTranscriptEntry, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	entries := make([]domain.AgentTranscriptEntry, 0, len(r.transcripts))
	keyword := strings.ToLower(strings.TrimSpace(options.Keyword))
	for _, entry := range r.transcripts {
		if entry.SessionID != options.SessionID || entry.UserID != options.UserID {
			continue
		}
		if options.BeforeTurnID > 0 && entry.TurnID >= options.BeforeTurnID {
			continue
		}
		if options.After != nil && entry.CreatedAt.Before(options.After.UTC()) {
			continue
		}
		if options.Before != nil && entry.CreatedAt.After(options.Before.UTC()) {
			continue
		}
		if options.BeforeEntryID > 0 && entry.ID >= options.BeforeEntryID {
			continue
		}
		if options.AfterEntryID > 0 && entry.ID <= options.AfterEntryID {
			continue
		}
		if len(options.Roles) > 0 && !fakeTranscriptRoleAllowed(entry.Role, options.Roles) {
			continue
		}
		if keyword != "" && !fakeTranscriptKeywordMatches(entry.Content, keyword) {
			continue
		}
		entries = append(entries, entry)
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].CreatedAt.Equal(entries[j].CreatedAt) {
			if strings.ToLower(strings.TrimSpace(options.Order)) == "asc" {
				return entries[i].ID < entries[j].ID
			}
			return entries[i].ID > entries[j].ID
		}
		if strings.ToLower(strings.TrimSpace(options.Order)) == "asc" {
			return entries[i].CreatedAt.Before(entries[j].CreatedAt)
		}
		return entries[i].CreatedAt.After(entries[j].CreatedAt)
	})
	if options.Offset > 0 {
		if options.Offset >= len(entries) {
			return nil, nil
		}
		entries = entries[options.Offset:]
	}
	if options.Limit > 0 && len(entries) > options.Limit {
		entries = entries[:options.Limit]
	}
	if strings.ToLower(strings.TrimSpace(options.Order)) != "asc" {
		for i, j := 0, len(entries)-1; i < j; i, j = i+1, j-1 {
			entries[i], entries[j] = entries[j], entries[i]
		}
	}
	return entries, nil
}

func fakeTranscriptKeywordMatches(content string, keyword string) bool {
	content = strings.ToLower(strings.TrimSpace(content))
	keyword = strings.ToLower(strings.TrimSpace(keyword))
	if keyword == "" {
		return true
	}
	if strings.Contains(content, keyword) {
		return true
	}
	for _, token := range strings.Fields(keyword) {
		token = strings.TrimSpace(token)
		if token == "" {
			continue
		}
		if !strings.Contains(content, token) {
			return false
		}
	}
	return true
}

type fakeAgentNotificationJobStore struct {
	jobs []domain.NotificationJob
	err  error
}

func (s *fakeAgentNotificationJobStore) CreateJob(_ context.Context, job domain.NotificationJob) (domain.NotificationJob, error) {
	if s.err != nil {
		return domain.NotificationJob{}, s.err
	}
	job.ID = int64(len(s.jobs) + 1)
	s.jobs = append(s.jobs, job)
	return job, nil
}

func (r *fakeAgentConversationRepository) CreateRecallEvent(_ context.Context, event domain.AgentRecallEvent) (domain.AgentRecallEvent, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	event.ID = r.id()
	r.recalls = append(r.recalls, event)
	return event, nil
}

func (r *fakeAgentConversationRepository) CreateAgentRecallTrace(_ context.Context, trace domain.AgentRecallTrace) (domain.AgentRecallTrace, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	trace.ID = r.id()
	r.recallTraces = append(r.recallTraces, trace)
	return trace, nil
}

func (r *fakeAgentConversationRepository) CreateAgentEmbeddingTrace(_ context.Context, trace domain.AgentEmbeddingTrace) (domain.AgentEmbeddingTrace, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	trace.ID = r.id()
	r.embeddingTraces = append(r.embeddingTraces, trace)
	return trace, nil
}

func (r *fakeAgentConversationRepository) UpsertAgentFactArchiveIndex(_ context.Context, fact domain.AgentFactArchiveIndex) (domain.AgentFactArchiveIndex, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for index := range r.factIndexes {
		if r.factIndexes[index].CanonicalRef == fact.CanonicalRef {
			fact.ID = r.factIndexes[index].ID
			r.factIndexes[index] = fact
			return fact, nil
		}
	}
	fact.ID = r.id()
	r.factIndexes = append(r.factIndexes, fact)
	return fact, nil
}

func (r *fakeAgentConversationRepository) UpsertAgentFactEmbedding(_ context.Context, embedding domain.AgentFactEmbedding) (domain.AgentFactEmbedding, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for index := range r.factEmbeddings {
		if r.factEmbeddings[index].UserID == embedding.UserID && r.factEmbeddings[index].CanonicalRef == embedding.CanonicalRef {
			embedding.ID = r.factEmbeddings[index].ID
			r.factEmbeddings[index] = embedding
			return embedding, nil
		}
	}
	embedding.ID = r.id()
	r.factEmbeddings = append(r.factEmbeddings, embedding)
	return embedding, nil
}

func (r *fakeAgentConversationRepository) CreateAgentFactIndexJob(_ context.Context, job domain.AgentFactIndexJob) (domain.AgentFactIndexJob, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	job.ID = r.id()
	if job.CreatedAt.IsZero() {
		job.CreatedAt = time.Now().UTC()
	}
	if job.UpdatedAt.IsZero() {
		job.UpdatedAt = job.CreatedAt
	}
	if !job.Status.Valid() {
		job.Status = domain.AgentFactIndexJobPending
	}
	r.factIndexJobs = append(r.factIndexJobs, job)
	return job, nil
}

func (r *fakeAgentConversationRepository) ClaimPendingAgentFactIndexJobs(_ context.Context, input domain.AgentFactIndexJobClaimInput) ([]domain.AgentFactIndexJob, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	limit := input.Limit
	if limit <= 0 {
		limit = 10
	}
	now := input.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}
	jobs := make([]domain.AgentFactIndexJob, 0, limit)
	for index := range r.factIndexJobs {
		if len(jobs) >= limit {
			break
		}
		job := r.factIndexJobs[index]
		if job.Status != domain.AgentFactIndexJobPending {
			continue
		}
		if input.JobType.Valid() && job.JobType != input.JobType {
			continue
		}
		job.Status = domain.AgentFactIndexJobRunning
		job.StartedAt = &now
		job.UpdatedAt = now
		if job.Cursor == nil {
			job.Cursor = domain.AgentJSON{}
		}
		job.Cursor["worker_id"] = input.WorkerID
		r.factIndexJobs[index] = job
		jobs = append(jobs, job)
	}
	return jobs, nil
}

func (r *fakeAgentConversationRepository) UpdateAgentFactIndexJob(_ context.Context, job domain.AgentFactIndexJob) (domain.AgentFactIndexJob, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for index := range r.factIndexJobs {
		if r.factIndexJobs[index].ID == job.ID {
			r.factIndexJobs[index] = job
			return job, nil
		}
	}
	return domain.AgentFactIndexJob{}, domain.ErrNotFound
}

func (r *fakeAgentConversationRepository) QueryAgentFactArchiveIndex(_ context.Context, options domain.AgentFactArchiveQueryOptions) ([]domain.AgentFactArchiveIndex, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	query := strings.ToLower(strings.TrimSpace(options.Query))
	canonicalRefs := map[string]struct{}{}
	for _, ref := range options.CanonicalRefs {
		ref = strings.TrimSpace(ref)
		if ref != "" {
			canonicalRefs[ref] = struct{}{}
		}
	}
	facts := make([]domain.AgentFactArchiveIndex, 0, len(r.factIndexes))
	for _, fact := range r.factIndexes {
		if fact.UserID != options.UserID {
			continue
		}
		if options.SessionID > 0 && fact.SessionID != 0 && fact.SessionID != options.SessionID {
			continue
		}
		if len(canonicalRefs) > 0 {
			if _, ok := canonicalRefs[fact.CanonicalRef]; !ok {
				continue
			}
		}
		if query != "" {
			haystack := strings.ToLower(fact.SummaryForIndex + " " + fact.ContextualText + " " + strings.Join(fact.Keywords, " "))
			if !strings.Contains(haystack, query) {
				continue
			}
		}
		facts = append(facts, fact)
	}
	sort.Slice(facts, func(i, j int) bool {
		if facts[i].Importance == facts[j].Importance {
			return facts[i].ID > facts[j].ID
		}
		return facts[i].Importance > facts[j].Importance
	})
	if options.Limit > 0 && len(facts) > options.Limit {
		facts = facts[:options.Limit]
	}
	return facts, nil
}

func (r *fakeAgentConversationRepository) SearchAgentFactEmbeddings(_ context.Context, options domain.AgentFactRecallPlan, _ []float32) ([]domain.AgentFactRecallHit, error) {
	queryOptions := domain.AgentFactArchiveQueryOptions{
		UserID:       options.UserID,
		SessionID:    options.SessionID,
		TurnID:       options.TurnID,
		FactTypes:    options.FactTypes,
		MemoryKinds:  options.MemoryKinds,
		After:        options.After,
		Before:       options.Before,
		Limit:        options.Limit,
		MaxRiskLevel: options.MaxRiskLevel,
	}
	facts, err := r.QueryAgentFactArchiveIndex(context.Background(), domain.AgentFactArchiveQueryOptions{
		UserID:       queryOptions.UserID,
		SessionID:    queryOptions.SessionID,
		TurnID:       queryOptions.TurnID,
		FactTypes:    queryOptions.FactTypes,
		MemoryKinds:  queryOptions.MemoryKinds,
		After:        queryOptions.After,
		Before:       queryOptions.Before,
		Limit:        queryOptions.Limit,
		MaxRiskLevel: queryOptions.MaxRiskLevel,
	})
	if err != nil {
		return nil, err
	}
	hits := make([]domain.AgentFactRecallHit, 0, len(facts))
	for index, fact := range facts {
		hits = append(hits, domain.AgentFactRecallHit{
			Fact:         fact,
			CanonicalRef: fact.CanonicalRef,
			VectorScore:  1 - float64(index)/float64(len(facts)+1),
			HitSources:   []string{"vector"},
		})
	}
	return hits, nil
}

func (r *fakeAgentConversationRepository) ResolveAgentFactSources(_ context.Context, userID int64, facts []domain.AgentFactArchiveIndex) ([]domain.AgentFactSource, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	sources := make([]domain.AgentFactSource, 0, len(facts))
	for _, fact := range facts {
		if fact.UserID != userID {
			continue
		}
		source := domain.AgentFactSource{
			CanonicalRef: fact.CanonicalRef,
			FactType:     fact.FactType,
			FactID:       fact.FactID,
			UserID:       fact.UserID,
			SessionID:    fact.SessionID,
			TurnID:       fact.TurnID,
			Summary:      fact.SummaryForIndex,
			Content:      fact.ContextualText,
			SourceRefs:   append([]string(nil), fact.SourceRefs...),
			Metadata:     domain.AgentJSON{"resolved_from": "fake_fact_index"},
			CreatedAt:    fact.CreatedAt,
		}
		sources = append(sources, source)
	}
	return sources, nil
}

func (r *fakeAgentConversationRepository) CreateAgentMemoryCandidate(_ context.Context, candidate domain.AgentMemoryCandidate) (domain.AgentMemoryCandidate, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	candidate.ID = r.id()
	r.memoryCandidates = append(r.memoryCandidates, candidate)
	return candidate, nil
}

func (r *fakeAgentConversationRepository) ListAgentMemoryCandidates(_ context.Context, userID int64, status domain.AgentMemoryCandidateStatus, limit int) ([]domain.AgentMemoryCandidate, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	candidates := make([]domain.AgentMemoryCandidate, 0, len(r.memoryCandidates))
	for _, candidate := range r.memoryCandidates {
		if candidate.UserID != userID {
			continue
		}
		if status.Valid() && candidate.Status != status {
			continue
		}
		candidates = append(candidates, candidate)
	}
	if limit > 0 && len(candidates) > limit {
		candidates = candidates[:limit]
	}
	return candidates, nil
}

func (r *fakeAgentConversationRepository) UpdateAgentMemoryCandidateStatus(_ context.Context, userID int64, candidateID int64, status domain.AgentMemoryCandidateStatus, reason string, now time.Time) (domain.AgentMemoryCandidate, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for index := range r.memoryCandidates {
		if r.memoryCandidates[index].ID == candidateID && r.memoryCandidates[index].UserID == userID {
			r.memoryCandidates[index].Status = status
			r.memoryCandidates[index].ReviewedAt = &now
			r.memoryEvents = append(r.memoryEvents, domain.AgentMemoryEvent{
				ID:          r.id(),
				UserID:      userID,
				CandidateID: candidateID,
				EventType:   domain.AgentMemoryEventCandidateRejected,
				ActorType:   domain.AgentMemoryActorUser,
				Reason:      reason,
				CreatedAt:   now,
			})
			return r.memoryCandidates[index], nil
		}
	}
	return domain.AgentMemoryCandidate{}, domain.ErrNotFound
}

func (r *fakeAgentConversationRepository) ApplyAgentMemoryCandidate(_ context.Context, userID int64, candidateID int64, now time.Time) (domain.AgentMemoryBlock, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for index := range r.memoryCandidates {
		candidate := r.memoryCandidates[index]
		if candidate.ID != candidateID || candidate.UserID != userID {
			continue
		}
		block := domain.AgentMemoryBlock{
			ID:                r.id(),
			UserID:            userID,
			MemoryKind:        candidate.MemoryKind,
			Title:             candidate.Summary,
			Content:           candidate.CandidateText,
			Summary:           candidate.Summary,
			EvidenceRefs:      append([]string(nil), candidate.EvidenceRefs...),
			SourceCandidateID: candidate.ID,
			Confidence:        candidate.Confidence,
			Importance:        candidate.Importance,
			Status:            domain.AgentMemoryBlockActive,
			Version:           1,
			CreatedAt:         now,
			UpdatedAt:         now,
		}
		r.memoryBlocks = append(r.memoryBlocks, block)
		r.memoryCandidates[index].Status = domain.AgentMemoryCandidateApplied
		r.memoryCandidates[index].MemoryBlockID = block.ID
		r.memoryEvents = append(r.memoryEvents, domain.AgentMemoryEvent{
			ID:            r.id(),
			UserID:        userID,
			CandidateID:   candidateID,
			MemoryBlockID: block.ID,
			EventType:     domain.AgentMemoryEventMemoryCreated,
			ActorType:     domain.AgentMemoryActorSystem,
			CreatedAt:     now,
		})
		return block, nil
	}
	return domain.AgentMemoryBlock{}, domain.ErrNotFound
}

func (r *fakeAgentConversationRepository) ListAgentMemoryBlocks(_ context.Context, options domain.AgentMemoryBlockQueryOptions) ([]domain.AgentMemoryBlock, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	blocks := make([]domain.AgentMemoryBlock, 0, len(r.memoryBlocks))
	query := strings.ToLower(strings.TrimSpace(options.Query))
	for _, block := range r.memoryBlocks {
		if block.UserID != options.UserID {
			continue
		}
		if query != "" && !strings.Contains(strings.ToLower(block.Title+" "+block.Content+" "+block.Summary), query) {
			continue
		}
		blocks = append(blocks, block)
	}
	sort.Slice(blocks, func(i, j int) bool {
		if blocks[i].Importance == blocks[j].Importance {
			return blocks[i].ID > blocks[j].ID
		}
		return blocks[i].Importance > blocks[j].Importance
	})
	if options.Limit > 0 && len(blocks) > options.Limit {
		blocks = blocks[:options.Limit]
	}
	return blocks, nil
}

func (r *fakeAgentConversationRepository) CreateAgentMemoryEvent(_ context.Context, event domain.AgentMemoryEvent) (domain.AgentMemoryEvent, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	event.ID = r.id()
	r.memoryEvents = append(r.memoryEvents, event)
	return event, nil
}

func (r *fakeAgentConversationRepository) ListAgentMemoryTopics(_ context.Context, options domain.AgentMemoryTopicListOptions) ([]domain.AgentMemoryTopic, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	topics := make([]domain.AgentMemoryTopic, 0, len(r.memoryTopics))
	for _, topic := range r.memoryTopics {
		if options.UserID > 0 && topic.UserID != options.UserID {
			continue
		}
		if options.SessionID > 0 && topic.SessionID != options.SessionID {
			continue
		}
		if len(options.Statuses) > 0 && !fakeMemoryTopicStatusAllowed(topic.Status, options.Statuses) {
			continue
		}
		topics = append(topics, topic)
	}
	sort.Slice(topics, func(i, j int) bool {
		if topics[i].UpdatedAt.Equal(topics[j].UpdatedAt) {
			return topics[i].ID > topics[j].ID
		}
		return topics[i].UpdatedAt.After(topics[j].UpdatedAt)
	})
	if options.Limit > 0 && len(topics) > options.Limit {
		topics = topics[:options.Limit]
	}
	return topics, nil
}

func fakeMemoryTopicStatusAllowed(status domain.AgentMemoryTopicStatus, allowed []domain.AgentMemoryTopicStatus) bool {
	for _, candidate := range allowed {
		if status == candidate {
			return true
		}
	}
	return false
}

func (r *fakeAgentConversationRepository) CreateAgentMemoryTopic(_ context.Context, topic domain.AgentMemoryTopic) (domain.AgentMemoryTopic, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	topic.ID = r.id()
	if topic.CreatedAt.IsZero() {
		topic.CreatedAt = time.Now().UTC()
	}
	if topic.UpdatedAt.IsZero() {
		topic.UpdatedAt = topic.CreatedAt
	}
	r.memoryTopics = append(r.memoryTopics, topic)
	return topic, nil
}

func (r *fakeAgentConversationRepository) UpdateAgentMemoryTopic(_ context.Context, topic domain.AgentMemoryTopic) (domain.AgentMemoryTopic, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for index := range r.memoryTopics {
		if r.memoryTopics[index].ID == topic.ID && r.memoryTopics[index].UserID == topic.UserID {
			r.memoryTopics[index] = topic
			return topic, nil
		}
	}
	return domain.AgentMemoryTopic{}, domain.ErrNotFound
}

func (r *fakeAgentConversationRepository) CreateAgentMemoryChunk(_ context.Context, chunk domain.AgentMemoryChunk) (domain.AgentMemoryChunk, error) {
	chunk.ID = r.id()
	if chunk.CreatedAt.IsZero() {
		chunk.CreatedAt = time.Now().UTC()
	}
	if chunk.UpdatedAt.IsZero() {
		chunk.UpdatedAt = chunk.CreatedAt
	}
	r.memoryChunks = append(r.memoryChunks, chunk)
	ref := fmt.Sprintf("memory_chunk:%d", chunk.ID)
	_, _ = r.UpsertAgentFactArchiveIndex(context.Background(), domain.AgentFactArchiveIndex{
		CanonicalRef:    ref,
		FactType:        domain.AgentFactTypeMemoryChunk,
		FactID:          chunk.ID,
		UserID:          chunk.UserID,
		SessionID:       chunk.SessionID,
		TurnID:          chunk.EndTurnID,
		MemoryKind:      chunk.MemoryKind,
		Topics:          []string{fmt.Sprintf("topic:%d", chunk.TopicID), chunk.Title},
		SummaryForIndex: chunk.Summary,
		ContextualText:  chunk.Content,
		Embedding: domain.AgentJSON{
			"status": string(chunk.EmbeddingStatus),
		},
		Importance:   chunk.Importance,
		Confidence:   0.8,
		SourceRefs:   append([]string(nil), chunk.SourceRefs...),
		RelationRefs: append([]string(nil), chunk.RelationRefs...),
		IndexStatus:  domain.AgentFactIndexStatusReady,
		RiskLevel:    domain.AgentMemoryRiskLow,
		Metadata: domain.AgentJSON{
			"source":               "agent_memory_chunks",
			"consolidation_reason": chunk.ConsolidationReason,
		},
		CreatedAt: chunk.CreatedAt,
		UpdatedAt: chunk.UpdatedAt,
	})
	if chunk.EmbeddingStatus == domain.AgentFactEmbeddingStatusPending {
		_, _ = r.CreateAgentFactIndexJob(context.Background(), domain.AgentFactIndexJob{
			JobType: domain.AgentFactIndexJobEmbed,
			Scope: domain.AgentJSON{
				"user_id":        chunk.UserID,
				"canonical_refs": []string{ref},
				"reason":         chunk.ConsolidationReason,
			},
			Status:    domain.AgentFactIndexJobPending,
			CreatedAt: chunk.CreatedAt,
			UpdatedAt: chunk.UpdatedAt,
		})
	}
	return chunk, nil
}

func (r *fakeAgentConversationRepository) CreateAgentTraceEvent(_ context.Context, event domain.AgentTraceEvent) (domain.AgentTraceEvent, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	event.ID = r.id()
	r.traceEvents = append(r.traceEvents, event)
	return event, nil
}

func fakeTraceEventExists(events []domain.AgentTraceEvent, name string, status domain.AgentTraceEventStatus) bool {
	for _, event := range events {
		if event.EventName == name && event.Status == status {
			return true
		}
	}
	return false
}

func fakeTraceEventByName(events []domain.AgentTraceEvent, name string, status domain.AgentTraceEventStatus) domain.AgentTraceEvent {
	for _, event := range events {
		if event.EventName == name && event.Status == status {
			return event
		}
	}
	return domain.AgentTraceEvent{}
}

func (r *fakeAgentConversationRepository) CreateAuditLog(_ context.Context, log domain.AgentAuditLog) (domain.AgentAuditLog, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	log.ID = r.id()
	r.audits = append(r.audits, log)
	return log, nil
}

func (r *fakeAgentConversationRepository) CreateAgentRun(_ context.Context, run domain.AgentRun) (domain.AgentRun, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	run.ID = r.id()
	r.runs = append(r.runs, run)
	return run, nil
}

func (r *fakeAgentConversationRepository) UpdateAgentRun(_ context.Context, run domain.AgentRun) (domain.AgentRun, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.runs {
		if r.runs[i].ID == run.ID {
			r.runs[i] = run
			return run, nil
		}
	}
	r.runs = append(r.runs, run)
	return run, nil
}

func (r *fakeAgentConversationRepository) CreateAgentRunContextTrace(_ context.Context, trace domain.AgentRunContextTrace) (domain.AgentRunContextTrace, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	trace.ID = r.id()
	r.contextTraces = append(r.contextTraces, trace)
	return trace, nil
}

func (r *fakeAgentConversationRepository) CreateAgentObservation(_ context.Context, observation domain.AgentObservation) (domain.AgentObservation, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	observation.ID = r.id()
	r.observations = append(r.observations, observation)
	return observation, nil
}

func (r *fakeAgentConversationRepository) CreateAgentArtifact(_ context.Context, artifact domain.AgentArtifact) (domain.AgentArtifact, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	artifact.ID = r.id()
	r.artifacts = append(r.artifacts, artifact)
	return artifact, nil
}

func (r *fakeAgentConversationRepository) CreateAgentPlan(_ context.Context, plan domain.AgentPlan, steps []domain.AgentPlanStep) (domain.AgentPlan, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.createPlanErr != nil {
		return domain.AgentPlan{}, r.createPlanErr
	}
	plan.ID = r.id()
	if plan.CreatedAt.IsZero() {
		plan.CreatedAt = time.Now().UTC()
	}
	if plan.UpdatedAt.IsZero() {
		plan.UpdatedAt = plan.CreatedAt
	}
	for index := range steps {
		steps[index].ID = r.id()
		steps[index].PlanID = plan.ID
		if steps[index].StepOrder == 0 {
			steps[index].StepOrder = index + 1
		}
	}
	plan.Steps = append([]domain.AgentPlanStep(nil), steps...)
	r.plans = append(r.plans, plan)
	return plan, nil
}

func (r *fakeAgentConversationRepository) ListAgentPlans(_ context.Context, userID int64, sessionID int64, turnID int64, limit int) ([]domain.AgentPlan, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	plans := make([]domain.AgentPlan, 0, len(r.plans))
	for _, plan := range r.plans {
		if userID > 0 && plan.UserID != userID {
			continue
		}
		if sessionID > 0 && plan.SessionID != sessionID {
			continue
		}
		if turnID > 0 && plan.TurnID != turnID {
			continue
		}
		plans = append(plans, plan)
	}
	sort.Slice(plans, func(i, j int) bool {
		if plans[i].CreatedAt.Equal(plans[j].CreatedAt) {
			return plans[i].ID > plans[j].ID
		}
		return plans[i].CreatedAt.After(plans[j].CreatedAt)
	})
	if limit > 0 && len(plans) > limit {
		plans = plans[:limit]
	}
	return plans, nil
}

func (r *fakeAgentConversationRepository) GetAgentPlan(_ context.Context, userID int64, planID int64) (domain.AgentPlan, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, plan := range r.plans {
		if plan.ID == planID && plan.UserID == userID {
			return plan, nil
		}
	}
	return domain.AgentPlan{}, domain.ErrNotFound
}

func (r *fakeAgentConversationRepository) ListAgentScheduledTasks(_ context.Context, options domain.AgentScheduledTaskListOptions) ([]domain.AgentScheduledTask, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	tasks := make([]domain.AgentScheduledTask, 0, len(r.scheduledTasks))
	for _, task := range r.scheduledTasks {
		if options.UserID > 0 && task.UserID != options.UserID {
			continue
		}
		tasks = append(tasks, task)
	}
	if options.Limit > 0 && len(tasks) > options.Limit {
		tasks = tasks[:options.Limit]
	}
	return tasks, nil
}

func (r *fakeAgentConversationRepository) UpdateAgentScheduledTask(_ context.Context, task domain.AgentScheduledTask) (domain.AgentScheduledTask, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for index := range r.scheduledTasks {
		if r.scheduledTasks[index].ID == task.ID && r.scheduledTasks[index].UserID == task.UserID {
			r.scheduledTasks[index] = task
			return task, nil
		}
	}
	return domain.AgentScheduledTask{}, domain.ErrNotFound
}

func (r *fakeAgentConversationRepository) UpdateAgentPlanStatus(_ context.Context, userID int64, planID int64, status domain.AgentPlanStatus, now time.Time, errorMessage string) (domain.AgentPlan, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.plans {
		if r.plans[i].ID == planID && r.plans[i].UserID == userID {
			r.plans[i].Status = status
			r.plans[i].ErrorMessage = errorMessage
			r.plans[i].UpdatedAt = now
			switch status {
			case domain.AgentPlanStatusCompleted:
				r.plans[i].CompletedAt = &now
			case domain.AgentPlanStatusFailed:
				r.plans[i].FailedAt = &now
			}
			return r.plans[i], nil
		}
	}
	return domain.AgentPlan{}, domain.ErrNotFound
}

func (r *fakeAgentConversationRepository) UpdateAgentPlanMetadata(_ context.Context, userID int64, planID int64, metadata domain.AgentJSON, now time.Time) (domain.AgentPlan, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.plans {
		if r.plans[i].ID == planID && r.plans[i].UserID == userID {
			r.plans[i].Metadata = cloneApprovalMetadata(metadata)
			r.plans[i].UpdatedAt = now
			return r.plans[i], nil
		}
	}
	return domain.AgentPlan{}, domain.ErrNotFound
}

func (r *fakeAgentConversationRepository) UpdateAgentPlanStepStatus(_ context.Context, userID int64, step domain.AgentPlanStep) (domain.AgentPlanStep, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.updatePlanStepErr != nil {
		return domain.AgentPlanStep{}, r.updatePlanStepErr
	}
	for planIndex := range r.plans {
		if r.plans[planIndex].UserID != userID {
			continue
		}
		for stepIndex := range r.plans[planIndex].Steps {
			if r.plans[planIndex].Steps[stepIndex].ID == step.ID {
				r.plans[planIndex].Steps[stepIndex] = step
				return step, nil
			}
		}
	}
	return domain.AgentPlanStep{}, domain.ErrNotFound
}

func (r *fakeAgentConversationRepository) ListAgentRunsByTurn(_ context.Context, userID int64, turnID int64) ([]domain.AgentRun, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	runs := make([]domain.AgentRun, 0, len(r.runs))
	for _, run := range r.runs {
		if run.TurnID == turnID {
			runs = append(runs, run)
		}
	}
	return runs, nil
}

func (r *fakeAgentConversationRepository) CreateAgentApproval(_ context.Context, approval domain.AgentApproval) (domain.AgentApproval, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	approval.ID = r.id()
	r.approvals = append(r.approvals, approval)
	return approval, nil
}

func (r *fakeAgentConversationRepository) CreateAgentCapabilityAuditLog(_ context.Context, log domain.AgentCapabilityAuditLog) (domain.AgentCapabilityAuditLog, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	log.ID = r.id()
	r.capabilityLogs = append(r.capabilityLogs, log)
	return log, nil
}

func (r *fakeAgentConversationRepository) GetAgentNotificationPreference(_ context.Context, userID int64) (domain.AgentNotificationPreference, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.preference.UserID == userID && userID > 0 {
		return r.preference, nil
	}
	return defaultAgentNotificationPreference(userID, time.Now().UTC()), nil
}

func fakeTranscriptRoleAllowed(role domain.AgentTranscriptRole, roles []domain.AgentTranscriptRole) bool {
	for _, allowed := range roles {
		if role == allowed {
			return true
		}
	}
	return false
}

func fakeAuditContains(audits []domain.AgentAuditLog, eventType string) bool {
	for _, audit := range audits {
		if audit.EventType == eventType {
			return true
		}
	}
	return false
}

func fakeAuditByType(audits []domain.AgentAuditLog, eventType string) domain.AgentAuditLog {
	for _, audit := range audits {
		if audit.EventType == eventType {
			return audit
		}
	}
	return domain.AgentAuditLog{}
}

func fakeContextTraceContains(traces []domain.AgentRunContextTrace, traceKind string) bool {
	for _, trace := range traces {
		if trace.TraceKind == traceKind {
			return true
		}
	}
	return false
}

func fakeObservationContains(observations []domain.AgentObservation, capabilityKey string, status string) bool {
	for _, observation := range observations {
		if observation.CapabilityKey == capabilityKey && observation.Status == status {
			return true
		}
	}
	return false
}

type fakeAgentExternalAccountResolver struct {
	account domain.ExternalAccount
	err     error
}

func (f *fakeAgentExternalAccountResolver) ResolveExternalAccount(_ context.Context, provider string, corpID string, agentID string, externalUserID string) (domain.ExternalAccount, error) {
	if f.err != nil {
		return domain.ExternalAccount{}, f.err
	}
	return f.account, nil
}

type fakeAgentUserContextProvider struct{}

func (fakeAgentUserContextProvider) BuildAgentUserContext(_ context.Context, userID int64) (UserContextResult, error) {
	return UserContextResult{
		User: AuthUserResponse{
			ID:          userID,
			Username:    "aroen",
			DisplayName: "aroen",
			Role:        string(domain.UserRoleOwner),
			Status:      string(domain.UserStatusActive),
		},
		Profile: UserProfileResponse{
			DisplayName: "aroen",
			TimeZone:    "Asia/Shanghai",
			Language:    "zh-CN",
			ReplyStyle:  "plain_text_short",
		},
		DataScope: UserDataScopeResponse{UserID: userID},
		Prompt:    UserPromptContext{PlainText: "当前用户：aroen\n数据边界：只能读取和操作 user_id=1 的数据。"},
	}, nil
}

func testAgentExternalAccount(now time.Time) domain.ExternalAccount {
	return domain.ExternalAccount{
		ID:             10,
		UserID:         1,
		Provider:       domain.AgentProviderWeChatWorkApp,
		CorpID:         "corp-a",
		AgentID:        "1000002",
		ExternalUserID: "zhangsan",
		BindingStatus:  domain.ExternalAccountBindingStatusActive,
		VerifiedAt:     &now,
		LastSeenAt:     &now,
	}
}

func waitForFakeAudit(t *testing.T, repository *fakeAgentConversationRepository, eventType string) {
	t.Helper()
	deadline := time.After(2 * time.Second)
	for {
		repository.mu.Lock()
		found := fakeAuditContains(repository.audits, eventType)
		snapshot := append([]domain.AgentAuditLog(nil), repository.audits...)
		repository.mu.Unlock()
		if found {
			return
		}
		select {
		case <-deadline:
			t.Fatalf("audit %q was not recorded: %#v", eventType, snapshot)
		default:
			time.Sleep(5 * time.Millisecond)
		}
	}
}

func waitForFakeTraceEvent(t *testing.T, repository *fakeAgentConversationRepository, name string, status domain.AgentTraceEventStatus) domain.AgentTraceEvent {
	t.Helper()
	deadline := time.After(2 * time.Second)
	for {
		repository.mu.Lock()
		event := fakeTraceEventByName(repository.traceEvents, name, status)
		snapshot := append([]domain.AgentTraceEvent(nil), repository.traceEvents...)
		repository.mu.Unlock()
		if event.ID != 0 {
			return event
		}
		select {
		case <-deadline:
			t.Fatalf("trace event %q was not recorded: %#v", name, snapshot)
		default:
			time.Sleep(5 * time.Millisecond)
		}
	}
}

func waitForWeChatTextMessage(t *testing.T, messages <-chan notifier.ChannelTextMessage, match func(notifier.ChannelTextMessage) bool) notifier.ChannelTextMessage {
	t.Helper()
	deadline := time.After(2 * time.Second)
	for {
		select {
		case message := <-messages:
			if match == nil || match(message) {
				return message
			}
		case <-deadline:
			t.Fatal("wechat text message was not received")
		}
	}
}

type fakeAgentConversationLLM struct {
	calls             int
	lastRequest       llm.ChatRequest
	response          llm.ChatResponse
	responses         []llm.ChatResponse
	feedbackResponses []llm.ChatResponse
	memoryResponses   []llm.ChatResponse
	routeResponses    []llm.ChatResponse
	feedbackDelay     time.Duration
	memoryDelay       time.Duration
	err               error
	planErr           error
	started           chan struct{}
	release           chan struct{}
	startOnce         sync.Once
	responseIdx       int
	feedbackIdx       int
	memoryIdx         int
	routeIdx          int
	planKeys          []string
	followupIntent    agentFollowupIntent
	followupAnswer    string
	followupDelay     time.Duration
}

// Chat 同时模拟主 Agent 规划调用和执行 Agent 调用。
// 规划调用返回结构化 PlanSpec，执行调用仍沿用各测试显式声明的 response。
func (f *fakeAgentConversationLLM) Chat(ctx context.Context, request llm.ChatRequest) (llm.ChatResponse, error) {
	if fakeIsAgentMemoryClassificationRequest(request) {
		if f.memoryDelay > 0 {
			select {
			case <-time.After(f.memoryDelay):
			case <-ctx.Done():
				return llm.ChatResponse{}, ctx.Err()
			}
		}
		if len(f.memoryResponses) > 0 {
			index := f.memoryIdx
			if index >= len(f.memoryResponses) {
				index = len(f.memoryResponses) - 1
			}
			f.memoryIdx++
			return f.memoryResponses[index], nil
		}
		return fakeAgentMemoryClassificationResponse(domain.AgentJSON{
			"should_capture":        false,
			"memory_kind":           "casual",
			"confidence":            0.6,
			"importance":            10,
			"risk_level":            "low",
			"summary":               "",
			"keywords":              []string{},
			"topic_decision":        "ignore",
			"topic_title":           "",
			"topic_summary":         "",
			"topic_intent":          "",
			"consolidation_reason":  "none",
			"should_create_chunk":   false,
			"requires_confirmation": false,
			"reason":                "unit_test_default_ignore",
		}), nil
	}
	f.calls++
	f.lastRequest = request
	if fakeIsAgentFollowupIntentRequest(request) {
		if f.followupDelay > 0 {
			select {
			case <-time.After(f.followupDelay):
			case <-ctx.Done():
				return llm.ChatResponse{}, ctx.Err()
			}
		}
		intent := f.followupIntent
		if intent == "" {
			intent = agentFollowupIntentNewTask
		}
		content, _ := json.Marshal(domain.AgentJSON{
			"intent":     string(intent),
			"confidence": 0.9,
			"reason":     "unit_test_decision",
		})
		return llm.ChatResponse{Provider: "openai_compatible", Model: "followup-model", Content: string(content)}, nil
	}
	if fakeIsAgentFollowupAnswerRequest(request) {
		answer := strings.TrimSpace(f.followupAnswer)
		if answer == "" {
			answer = "这是基于已有任务结果生成的追问答复。"
		}
		return llm.ChatResponse{Provider: "openai_compatible", Model: "followup-answer-model", Content: answer}, nil
	}
	if fakeIsAgentTaskRouteRequest(request) {
		if len(f.routeResponses) > 0 {
			index := f.routeIdx
			if index >= len(f.routeResponses) {
				index = len(f.routeResponses) - 1
			}
			f.routeIdx++
			return f.routeResponses[index], nil
		}
		return fakeAgentTaskRouteResponse(domain.AgentJSON{
			"task_type":               "deep_task",
			"confidence":              0.9,
			"needs_history_recall":    true,
			"needs_tools":             true,
			"requires_sub_agent":      true,
			"estimated_latency_class": "slow",
			"history_query":           "",
			"reason":                  "unit_test_default_deep_route",
		}), nil
	}
	if fakeIsMainAgentPlanSpecRequest(request) {
		if f.planErr != nil {
			return llm.ChatResponse{}, f.planErr
		}
		return fakeMainAgentPlanSpecResponse(request, f.fakePlanCapabilityKeys()), nil
	}
	if fakeIsAgentWeChatFeedbackRequest(request) {
		if f.feedbackDelay > 0 {
			select {
			case <-time.After(f.feedbackDelay):
			case <-ctx.Done():
				return llm.ChatResponse{}, ctx.Err()
			}
		}
		if len(f.feedbackResponses) > 0 {
			index := f.feedbackIdx
			if index >= len(f.feedbackResponses) {
				index = len(f.feedbackResponses) - 1
			}
			f.feedbackIdx++
			return f.feedbackResponses[index], nil
		}
		f.feedbackIdx++
		return fakeAgentWeChatFeedbackResponse(request), nil
	}
	if f.started != nil {
		f.startOnce.Do(func() { close(f.started) })
	}
	if f.release != nil {
		<-f.release
	}
	if f.err != nil {
		return llm.ChatResponse{}, f.err
	}
	if request.ToolChoice == "required" && len(request.Tools) > 0 {
		response := f.peekExecutionResponse()
		if len(response.ToolCalls) > 0 {
			f.responseIdx++
			return response, nil
		}
		return fakeRequiredToolCallResponse(request), nil
	}
	if len(f.responses) > 0 {
		index := f.responseIdx
		if index >= len(f.responses) {
			index = len(f.responses) - 1
		}
		f.responseIdx++
		return f.responses[index], nil
	}
	return f.response, nil
}

func (f *fakeAgentConversationLLM) peekExecutionResponse() llm.ChatResponse {
	if len(f.responses) > 0 {
		index := f.responseIdx
		if index >= len(f.responses) {
			index = len(f.responses) - 1
		}
		return f.responses[index]
	}
	return f.response
}

func fakeRequiredToolCallResponse(request llm.ChatRequest) llm.ChatResponse {
	tool := request.Tools[0]
	name := strings.TrimSpace(tool.Name)
	if name == "" {
		name = "conversation__query_history"
	}
	args := domain.AgentJSON{}
	switch name {
	case "web__search", "repo__search":
		args["query"] = fakeToolQueryFromRequest(request)
		args["limit"] = 5
	case "web__fetch_page", "web__extract_page":
		args["url"] = "https://example.com"
	case "repo__inspect_remote":
		args["repo"] = "owner/repo"
	case "agent__schedule_task":
		args["task_type"] = "reminder"
		args["goal"] = fakeToolQueryFromRequest(request)
		args["content"] = fakeToolQueryFromRequest(request)
		args["time_hint"] = "明天上午9点"
		args["confirmed"] = false
	case "agent__schedule_message":
		args["task_type"] = "reminder"
		args["content"] = fakeToolQueryFromRequest(request)
		args["time_hint"] = "明天上午9点"
		args["confirmed"] = false
	case "conversation__query_history":
		args["mode"] = "search"
		args["query"] = fakeToolQueryFromRequest(request)
		args["limit"] = 8
	case "source__query_latest_items":
		args["source_name"] = "测试来源"
		args["query"] = fakeToolQueryFromRequest(request)
		args["limit"] = 5
	default:
		args["query"] = fakeToolQueryFromRequest(request)
	}
	body, _ := json.Marshal(args)
	return llm.ChatResponse{
		Provider: "openai_compatible",
		Model:    "fake-required-tool-model",
		ToolCalls: []llm.ToolCall{
			{ID: "call-required-1", Name: name, Arguments: string(body)},
		},
	}
}

func fakeToolQueryFromRequest(request llm.ChatRequest) string {
	for index := len(request.Messages) - 1; index >= 0; index-- {
		message := request.Messages[index]
		if message.Role != "user" {
			continue
		}
		content := strings.TrimSpace(message.Content)
		if content != "" {
			return content
		}
	}
	return "测试任务"
}

// fakePlanCapabilityKeys 为测试规划阶段准备 capability scope。
// 优先使用测试显式指定的 planKeys；未指定时从下一次执行工具调用机械推导。
func (f *fakeAgentConversationLLM) fakePlanCapabilityKeys() []string {
	if len(f.planKeys) > 0 {
		return append([]string(nil), f.planKeys...)
	}
	response := f.response
	if len(f.responses) > 0 {
		index := f.responseIdx
		if index >= len(f.responses) {
			index = len(f.responses) - 1
		}
		response = f.responses[index]
	}
	return fakeCapabilityKeysFromToolCalls(response.ToolCalls)
}

// fakeIsMainAgentPlanSpecRequest 判断当前请求是否为新增的主 Agent 规划阶段。
// 该判断只服务单元测试桩，不进入生产路径。
func fakeIsMainAgentPlanSpecRequest(request llm.ChatRequest) bool {
	if len(request.Messages) == 0 {
		return false
	}
	return strings.Contains(request.Messages[0].Content, "主 Agent 规划器")
}

func fakeIsAgentWeChatFeedbackRequest(request llm.ChatRequest) bool {
	if len(request.Messages) == 0 {
		return false
	}
	return strings.Contains(request.Messages[0].Content, "企业微信短消息生成器")
}

func fakeIsAgentFollowupIntentRequest(request llm.ChatRequest) bool {
	if len(request.Messages) == 0 {
		return false
	}
	return strings.Contains(request.Messages[0].Content, "多轮消息决策器")
}

func fakeIsAgentFollowupAnswerRequest(request llm.ChatRequest) bool {
	if len(request.Messages) == 0 {
		return false
	}
	return strings.Contains(request.Messages[0].Content, "多轮追问答疑器")
}

func fakeIsAgentMemoryClassificationRequest(request llm.ChatRequest) bool {
	if len(request.Messages) == 0 {
		return false
	}
	return strings.Contains(request.Messages[0].Content, "长期记忆判定器")
}

func fakeIsAgentTaskRouteRequest(request llm.ChatRequest) bool {
	if len(request.Messages) == 0 {
		return false
	}
	return strings.Contains(request.Messages[0].Content, "任务分级器")
}

func fakeAgentTaskRouteResponse(payload domain.AgentJSON) llm.ChatResponse {
	body, _ := json.Marshal(payload)
	return llm.ChatResponse{Provider: "openai_compatible", Model: "task-router-model", Content: string(body)}
}

func fakeAgentMemoryClassificationResponse(payload domain.AgentJSON) llm.ChatResponse {
	body, _ := json.Marshal(payload)
	return llm.ChatResponse{Provider: "openai_compatible", Model: "memory-classifier-model", Content: string(body)}
}

func fakeAgentWeChatFeedbackResponse(request llm.ChatRequest) llm.ChatResponse {
	stage := "feedback"
	progressURL := ""
	approvalURL := ""
	actionKey := ""
	taskID := ""
	if len(request.Messages) > 1 {
		var wrapper map[string]any
		if err := json.Unmarshal([]byte(request.Messages[1].Content), &wrapper); err == nil {
			if payload, ok := wrapper["payload"].(map[string]any); ok {
				if value, ok := payload["stage"].(string); ok && strings.TrimSpace(value) != "" {
					stage = strings.TrimSpace(value)
				}
				if value, ok := payload["progress_url"].(string); ok {
					progressURL = strings.TrimSpace(value)
				}
				if value, ok := payload["approval_url"].(string); ok {
					approvalURL = strings.TrimSpace(value)
				}
				if control, ok := payload["control"].(map[string]any); ok {
					if value, ok := control["action_key"].(string); ok {
						actionKey = strings.TrimSpace(value)
					}
					switch value := control["scheduled_task_id"].(type) {
					case float64:
						taskID = strconv.FormatInt(int64(value), 10)
					case int64:
						taskID = strconv.FormatInt(value, 10)
					case int:
						taskID = strconv.Itoa(value)
					}
				}
			}
		}
	}
	parts := []string{"feedback:" + stage}
	if actionKey != "" {
		parts = append(parts, "action:"+actionKey)
	}
	if taskID != "" {
		parts = append(parts, "task:"+taskID)
	}
	if progressURL != "" {
		parts = append(parts, progressURL)
	}
	if approvalURL != "" {
		parts = append(parts, approvalURL)
	}
	return llm.ChatResponse{Provider: "openai_compatible", Model: "feedback-model", Content: strings.Join(parts, "\n")}
}

// fakeMainAgentPlanSpecResponse 构造符合生产 JSON 契约的测试计划。
// 该函数不根据用户文本做关键词分类，只根据测试预设的 capability 生成可执行计划。
func fakeMainAgentPlanSpecResponse(request llm.ChatRequest, capabilityKeys []string) llm.ChatResponse {
	goal := "测试任务"
	if len(request.Messages) > 1 {
		var payload map[string]any
		if err := json.Unmarshal([]byte(request.Messages[1].Content), &payload); err == nil {
			if value, ok := payload["user_message"].(string); ok && strings.TrimSpace(value) != "" {
				goal = strings.TrimSpace(value)
			}
		}
	}
	capabilityKeys = compactTestStrings(capabilityKeys)
	directAnswer := len(capabilityKeys) == 0
	subtasks := make([]domain.AgentJSON, 0, len(capabilityKeys))
	if len(capabilityKeys) > 0 {
		subtasks = append(subtasks, domain.AgentJSON{
			"title":            "执行模型规划的子任务",
			"prompt":           "根据用户目标和运行上下文执行所需工具，并返回可验证观察。",
			"context_summary":  "单元测试中的主 Agent 已完成结构化规划。",
			"capability_keys":  capabilityKeys,
			"expected_output":  "工具观察、事实依据或错误信息。",
			"failure_strategy": "工具失败时返回失败观察并交由主 Agent 汇总。",
			"max_retries":      1,
		})
	}
	payload := domain.AgentJSON{
		"goal":                     goal,
		"intent":                   "理解用户目标并生成可执行计划。",
		"task_type":                "test_planned_task",
		"complexity":               "standard",
		"requires_sub_agent":       len(capabilityKeys) > 0,
		"direct_answer_allowed":    directAnswer,
		"required_capabilities":    capabilityKeys,
		"subtasks":                 subtasks,
		"evidence_requirements":    []domain.AgentJSON{},
		"max_iterations":           1,
		"final_answer_constraints": []string{"只输出用户可读结果。"},
		"metadata":                 domain.AgentJSON{"source": "unit_test_fake_planner"},
	}
	content, _ := json.Marshal(payload)
	return llm.ChatResponse{Provider: "openai_compatible", Model: "planner-model", Content: string(content)}
}

// fakeCapabilityKeysFromToolCalls 把测试工具调用名转换为 capability key。
// 转换规则与运行时工具名编码保持一致，例如 conversation__query_history -> conversation.query_history。
func fakeCapabilityKeysFromToolCalls(calls []llm.ToolCall) []string {
	keys := make([]string, 0, len(calls))
	for _, call := range calls {
		name := strings.TrimSpace(call.Name)
		if name == "" {
			continue
		}
		keys = append(keys, strings.ReplaceAll(name, "__", "."))
	}
	return compactTestStrings(keys)
}

// compactTestStrings 去除测试数组中的空值和重复值。
// 该函数只用于稳定测试数据，不参与生产规划。
func compactTestStrings(values []string) []string {
	result := make([]string, 0, len(values))
	seen := map[string]struct{}{}
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	return result
}

type fakeAgentConversationSender struct {
	calls          int
	templateCalls  int
	sent           notifier.ChannelTextMessage
	sentTemplate   notifier.ChannelTemplateCardMessage
	sentMessages   []notifier.ChannelTextMessage
	sentTemplates  []notifier.ChannelTemplateCardMessage
	result         notifier.ChannelSendResult
	templateResult notifier.ChannelSendResult
	err            error
	templateErr    error
	sentEvents     chan notifier.ChannelTextMessage
	sentSignal     chan struct{}
	sentOnce       sync.Once
}

func (f *fakeAgentConversationSender) SendText(_ context.Context, message notifier.ChannelTextMessage) (notifier.ChannelSendResult, error) {
	f.calls++
	f.sent = message
	f.sentMessages = append(f.sentMessages, message)
	if f.sentEvents != nil {
		f.sentEvents <- message
	}
	if f.sentSignal != nil {
		f.sentOnce.Do(func() { close(f.sentSignal) })
	}
	if f.err != nil {
		return notifier.ChannelSendResult{}, f.err
	}
	return f.result, nil
}

func (f *fakeAgentConversationSender) SendTemplateCard(_ context.Context, message notifier.ChannelTemplateCardMessage) (notifier.ChannelSendResult, error) {
	f.templateCalls++
	f.sentTemplate = message
	f.sentTemplates = append(f.sentTemplates, message)
	if f.templateErr != nil {
		return notifier.ChannelSendResult{}, f.templateErr
	}
	if f.sentEvents != nil {
		f.sentEvents <- notifier.ChannelTextMessage{ToUser: message.ToUser, Content: message.FallbackText}
	}
	if f.sentSignal != nil {
		f.sentOnce.Do(func() { close(f.sentSignal) })
	}
	if f.templateResult.MessageID != "" || f.templateResult.ErrCode != 0 || f.templateResult.ErrMsg != "" {
		return f.templateResult, nil
	}
	return f.result, nil
}

type fakeAgentRecentItemsProvider struct {
	itemsBySource map[int64][]domain.Item
}

func (f *fakeAgentRecentItemsProvider) ListItems(_ context.Context, input ListItemsInput) (ListItemsResult, error) {
	items := f.itemsBySource[input.SourceID]
	if len(items) > input.Limit && input.Limit > 0 {
		items = items[:input.Limit]
	}
	return ListItemsResult{Items: items, Total: int64(len(items)), Limit: input.Limit, Offset: input.Offset}, nil
}

type fakeAgentSourceProvider struct {
	sources []domain.Source
}

func (f *fakeAgentSourceProvider) ListSources(_ context.Context, _ int64) ([]domain.Source, error) {
	return f.sources, nil
}

func agentConversationStringSliceContains(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func metadataStringSliceContains(value any, target string) bool {
	switch typed := value.(type) {
	case []string:
		return agentConversationStringSliceContains(typed, target)
	case []any:
		for _, item := range typed {
			if text, _ := item.(string); text == target {
				return true
			}
		}
	}
	return false
}
