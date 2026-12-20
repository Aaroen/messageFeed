package service

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"messagefeed/internal/domain"
)

type blockingProactiveToolManager struct {
	started chan struct{}
}

func (m *blockingProactiveToolManager) HandleToolCall(ctx context.Context, _ int64, _ string) (string, map[string]any, error) {
	if m.started != nil {
		close(m.started)
	}
	<-ctx.Done()
	return "", nil, ctx.Err()
}

func TestExecuteInternalToolEnforcesTimeoutAndClosesExecutorRun(t *testing.T) {
	prev := internalToolTimeoutOverride
	internalToolTimeoutOverride = 80 * time.Millisecond
	t.Cleanup(func() { internalToolTimeoutOverride = prev })

	repository := newFakeAgentConversationRepository()
	blocker := &blockingProactiveToolManager{started: make(chan struct{})}
	svc := NewAgentConversationService(
		repository,
		WithAgentConversationProactiveService(blocker),
	)

	start := time.Now()
	res, err := svc.ExecuteInternalTool(context.Background(), ExecuteInternalToolInput{
		UserID:          1,
		SessionID:       11,
		TurnID:          303,
		ControllerRunID: 33,
		CallID:          "call_timeout_proactive",
		Tool:            PiToolProactiveRules,
		Arguments:       json.RawMessage(`{"action":"run_now","rule_id":9}`),
	})
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("expected structured timeout result without transport error, got %v", err)
	}
	if elapsed >= time.Second {
		t.Fatalf("expected timeout in <1s, took %v", elapsed)
	}
	if res.OK {
		t.Fatalf("expected ok=false on timeout, got %#v", res)
	}
	if res.Error != "tool_timeout" {
		t.Fatalf("expected error=tool_timeout, got %q (content=%q)", res.Error, res.Content)
	}
	if !strings.Contains(res.Content, "执行超时") {
		t.Fatalf("expected Chinese timeout message, got %q", res.Content)
	}

	var toolRun domain.AgentRun
	for _, run := range repository.runs {
		if run.TaskPacket["capability_key"] == "agent.proactive_rules" {
			toolRun = run
		}
	}
	if toolRun.ID == 0 {
		t.Fatalf("expected executor run to be recorded: %#v", repository.runs)
	}
	if toolRun.Status != domain.AgentRunStatusFailed {
		t.Fatalf("expected timed out executor run status=failed, got %q", toolRun.Status)
	}
}

func TestExecuteInternalToolRecordsDirectPiToolRun(t *testing.T) {
	repository := newFakeAgentConversationRepository()
	svc := NewAgentConversationService(
		repository,
		WithAgentConversationOwnerChecker(ownerCheckerFor(1)),
		WithAgentConversationSlackSender(&fakeSlackSender{}),
		WithAgentConversationSlackDefaultChannel("C_DEFAULT"),
	)

	res, err := svc.ExecuteInternalTool(context.Background(), ExecuteInternalToolInput{
		UserID:          1,
		SessionID:       11,
		TurnID:          22,
		ControllerRunID: 33,
		CallID:          "call_direct_notify",
		Tool:            PiToolNotificationSend,
		Arguments:       json.RawMessage(`{"message":"直连推送记录测试。"}`),
	})
	if err != nil {
		t.Fatalf("ExecuteInternalTool error: %v", err)
	}
	if !res.OK {
		t.Fatalf("expected ok=true, got error=%s content=%s", res.Error, res.Content)
	}

	var toolRun domain.AgentRun
	for _, run := range repository.runs {
		if run.TaskPacket["capability_key"] == "notification.send_message" {
			toolRun = run
		}
	}
	if toolRun.ID == 0 {
		t.Fatalf("direct pi tool run was not recorded: %#v", repository.runs)
	}
	if toolRun.Role != domain.AgentRunRoleExecutor || toolRun.ParentRunID != 33 || toolRun.SessionID != 11 || toolRun.TurnID != 22 {
		t.Fatalf("unexpected run identity: %#v", toolRun)
	}
	if toolRun.Status != domain.AgentRunStatusSucceeded {
		t.Fatalf("expected succeeded run, got %q", toolRun.Status)
	}
	if len(repository.observations) != 1 {
		t.Fatalf("expected 1 observation, got %#v", repository.observations)
	}
	observation := repository.observations[0]
	if observation.RunID != toolRun.ID || observation.CapabilityKey != "notification.send_message" || observation.Status != "succeeded" {
		t.Fatalf("unexpected observation: %#v", observation)
	}
}
