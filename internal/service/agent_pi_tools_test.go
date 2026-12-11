package service

import (
	"context"
	"encoding/json"
	"testing"

	"messagefeed/internal/domain"
)

func TestExecuteInternalToolRecordsDirectPiToolRun(t *testing.T) {
	repository := newFakeAgentConversationRepository()
	svc := NewAgentConversationService(
		repository,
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
