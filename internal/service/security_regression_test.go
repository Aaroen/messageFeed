package service

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	wechatchannel "messagefeed/internal/channel/wechat"
	"messagefeed/internal/config"
	"messagefeed/internal/domain"
	"messagefeed/internal/llm"
)

func TestMCPManageRequiresOwner(t *testing.T) {
	nonOwner := func(context.Context, int64) (bool, error) { return false, nil }
	owner := func(context.Context, int64) (bool, error) { return true, nil }

	if tools := piInteractiveToolsForWebSearchMode("tools", true, false); containsString(tools, PiToolMCPManage) {
		t.Fatalf("非 owner 工具清单不得包含 mcp_manage：%v", tools)
	}
	if tools := piInteractiveToolsForWebSearchMode("tools", true, true); !containsString(tools, PiToolMCPManage) {
		t.Fatalf("owner 工具清单必须包含 mcp_manage：%v", tools)
	}

	svc := NewAgentConversationService(newFakeAgentConversationRepository(), WithAgentConversationOwnerChecker(nonOwner))
	if _, err := svc.ExecuteInternalTool(context.Background(), ExecuteInternalToolInput{
		UserID:    1,
		Tool:      PiToolMCPManage,
		Arguments: []byte(`{"action":"list"}`),
	}); err == nil || !isForbiddenAppError(err) {
		t.Fatalf("非 owner 执行 mcp_manage 必须返回 forbidden，得到 %v", err)
	}

	now := time.Date(2026, 3, 4, 8, 30, 0, 0, time.UTC)
	newApproval := func() domain.AgentApproval {
		return domain.AgentApproval{
			ID:        9,
			UserID:    1,
			Channel:   "web",
			Status:    domain.AgentApprovalStatusPending,
			ExpiresAt: now.Add(time.Hour),
			Metadata: domain.AgentJSON{
				"write_action": "mcp.manage",
				"action":       "add",
				"name":         "exa",
				"server":       map[string]any{"url": "https://mcp.exa.ai/mcp"},
			},
		}
	}
	applier := &fakeMcpApplier{result: McpApplyResult{Action: "add", Name: "exa"}}
	approvalSvc := NewAgentApprovalService(
		&fakeAgentApprovalStore{approval: newApproval()},
		WithAgentApprovalNow(func() time.Time { return now }),
		WithAgentApprovalMCPApplier(applier),
		WithAgentApprovalOwnerChecker(nonOwner),
	)
	detail, err := approvalSvc.DecideByID(context.Background(), 1, 9, AgentApprovalDecisionInput{Decision: string(domain.AgentApprovalDecisionApprove)})
	if err != nil {
		t.Fatalf("DecideByID() error = %v", err)
	}
	if detail.Metadata["write_execution"] != "failed" || len(applier.inputs) != 0 {
		t.Fatalf("非 owner 审批不得写入 MCP 配置：metadata=%+v inputs=%+v", detail.Metadata, applier.inputs)
	}

	ownerSvc := NewAgentApprovalService(
		&fakeAgentApprovalStore{approval: newApproval()},
		WithAgentApprovalNow(func() time.Time { return now }),
		WithAgentApprovalMCPApplier(applier),
		WithAgentApprovalOwnerChecker(owner),
	)
	ownerDetail, err := ownerSvc.DecideByID(context.Background(), 1, 9, AgentApprovalDecisionInput{Decision: string(domain.AgentApprovalDecisionApprove)})
	if err != nil {
		t.Fatalf("owner DecideByID() error = %v", err)
	}
	if ownerDetail.Metadata["write_execution"] != "succeeded" || len(applier.inputs) != 1 {
		t.Fatalf("owner 审批必须写入 MCP 配置：metadata=%+v inputs=%+v", ownerDetail.Metadata, applier.inputs)
	}
}

func TestFetchAgentWebURLBlocksPrivateNetwork(t *testing.T) {
	for _, rawURL := range []string{
		"http://127.0.0.1:15721/v1",
		"http://localhost:8080/",
		"http://169.254.169.254/latest/meta-data/",
		"http://10.0.0.5/internal",
	} {
		if _, _, _, _, err := fetchAgentWebURL(context.Background(), rawURL); err == nil {
			t.Fatalf("内网地址必须被拦截：%s", rawURL)
		}
	}
}

func TestAgentLLMConfigRequiresSecretAndBlocksPrivateBaseURL(t *testing.T) {
	svc := NewAgentLLMConfigService(newAgentLLMConfigMemoryStore())
	auth := CurrentAuth{Authenticated: true, User: domain.User{ID: 7}}
	if _, err := svc.CreateConfig(context.Background(), auth, CreateAgentLLMProviderConfigInput{
		Name:     "local",
		Provider: "openai_compatible",
		BaseURL:  "https://llm.example/v1",
		Model:    "default",
		APIKey:   "sk-test",
	}); err == nil || appErrorCode(err) != "agent_llm_config_secret_required" {
		t.Fatalf("缺少 LLM_CONFIG_SECRET 时必须拒绝保存 api key，得到 %v", err)
	}

	if _, err := llm.FetchModels(context.Background(), "http://127.0.0.1:15721/v1", "k", false); err == nil {
		t.Fatal("默认配置下必须拦截内网 BaseURL")
	}
	if _, err := llm.FetchModels(context.Background(), "http://127.0.0.1:15721/v1", "k", true); err == nil || !strings.Contains(err.Error(), "127.0.0.1") {
		t.Fatalf("显式允许内网后应到达网络层，得到 %v", err)
	}
}

func TestFactIndexBackfillRequiresOwner(t *testing.T) {
	svc := NewAgentSessionService(&fakeAgentProgressRepository{})
	_, err := svc.RunFactIndexBackfill(context.Background(), CurrentAuth{
		Authenticated: true,
		User:          domain.User{ID: 5, Role: domain.UserRoleUser},
	}, AgentFactIndexBackfillInput{Limit: 10})
	if !isForbiddenAppError(err) {
		t.Fatalf("非 owner 重建事实索引必须返回 forbidden，得到 %v", err)
	}
}

func TestWeChatILinkRequiresSecretAndBlocksNonAllowlistedURL(t *testing.T) {
	store := newMemoryWeChatStore()
	svc := NewWeChatSettingsService(store, config.Config{})
	if _, err := svc.StartLogin(context.Background(), 1); err == nil || appErrorCode(err) != "wechat_config_secret_required" {
		t.Fatalf("缺少 WECHAT_CONFIG_SECRET 时必须 fail-closed 拒绝启动登录，得到 %v", err)
	}

	blocked := []string{
		"https://evil.example/x",
		"https://127.0.0.1/x",
		"http://ilinkai.weixin.qq.com/x",
		"https://user:pass@ilinkai.weixin.qq.com/x",
		"https://ilinkai.weixin.qq.com:8443/x",
	}
	for _, raw := range blocked {
		if err := wechatchannel.ValidateAllowedURL(raw, []string{"weixin.qq.com"}); err == nil {
			t.Fatalf("非白名单或不安全个人微信 URL 必须被拦截：%s", raw)
		}
	}

	allowed := []string{
		"https://ilinkai.weixin.qq.com/ilink/bot/getupdates",
		"https://novac2c.cdn.weixin.qq.com/c2c/download",
	}
	for _, raw := range allowed {
		if err := wechatchannel.ValidateAllowedURL(raw, []string{"weixin.qq.com"}); err != nil {
			t.Fatalf("合法官方微信域名应当放行 %s: %v", raw, err)
		}
	}
}

func containsString(items []string, target string) bool {
	for _, item := range items {
		if item == target {
			return true
		}
	}
	return false
}

func isForbiddenAppError(err error) bool {
	var appErr *domain.AppError
	return errors.As(err, &appErr) && appErr.Kind == domain.ErrorKindForbidden
}

func appErrorCode(err error) string {
	var appErr *domain.AppError
	if !errors.As(err, &appErr) {
		return ""
	}
	return appErr.Code
}
