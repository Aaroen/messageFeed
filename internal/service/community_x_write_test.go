package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"messagefeed/internal/agent"
	"messagefeed/internal/domain"
	"messagefeed/internal/repository"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestXSubscriptionListAndWriteOperations(t *testing.T) {
	sourceURL, route, name, err := xSubscription("list:123456789")
	if err != nil {
		t.Fatalf("xSubscription list: %v", err)
	}
	if sourceURL != "https://x.com/i/lists/123456789" || route != "/twitter/list/123456789" || name != "X List #123456789" {
		t.Fatalf("unexpected list subscription: %q %q %q", sourceURL, route, name)
	}

	var mu sync.Mutex
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		calls = append(calls, r.Method+" "+r.URL.Path+":"+body["handle"])
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(XWriteResult{
			OK:             true,
			Action:         strings.TrimPrefix(r.URL.Path, "/x/"),
			Handle:         body["handle"],
			UserID:         "u-42",
			ListID:         body["list_id"],
			Following:      r.URL.Path == "/x/follow",
			DailyRemaining: 9,
		})
	}))
	defer srv.Close()

	connector := testXBridgeConnector(t, srv.URL)

	res, err := connector.FollowUser(context.Background(), 1, "@OpenAI")
	if err != nil {
		t.Fatalf("FollowUser: %v", err)
	}
	if !res.OK || res.Handle != "openai" || res.UserID != "u-42" || res.DailyRemaining != 9 {
		t.Fatalf("unexpected follow result: %+v", res)
	}

	res, err = connector.UnfollowUser(context.Background(), 1, "openai")
	if err != nil {
		t.Fatalf("UnfollowUser: %v", err)
	}
	if !res.OK || res.Following {
		t.Fatalf("unexpected unfollow result: %+v", res)
	}

	if _, err := connector.AddListMember(context.Background(), 1, "12345", "openai"); err != nil {
		t.Fatalf("AddListMember: %v", err)
	}
	if _, err := connector.RemoveListMember(context.Background(), 1, "12345", "openai"); err != nil {
		t.Fatalf("RemoveListMember: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(calls) != 4 {
		t.Fatalf("expected 4 bridge calls, got %v", calls)
	}
}

func TestAgentXFollowToolCreatesApprovalWithoutWriting(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/x/user/karpathy" || r.Header.Get("Authorization") != "Bearer "+strings.Repeat("r", 32) {
			t.Errorf("unexpected bridge request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"user_id": "99", "account_id": "77"})
	}))
	defer srv.Close()

	connector := testXBridgeConnector(t, srv.URL)
	repo := newFakeAgentConversationRepository()
	executor := agentP0CapabilityExecutor{
		repository:   repo,
		xConnector:   connector,
		xApprovalURL: func(token string) string { return "https://messagefeed.example/agent/approvals/" + token },
		now:          func() time.Time { return time.Date(2026, 12, 1, 13, 0, 0, 0, time.UTC) },
	}

	result, err := executor.executeXFollowAction(context.Background(), agent.MCPCallToolInput{
		UserID:       1,
		SessionID:    10,
		TurnID:       20,
		RawArguments: `{"handle":"@karpathy","confirmed":true}`,
	}, true)
	if err != nil {
		t.Fatalf("executeXFollowAction: %v", err)
	}
	if result.Observation.Status != "approval_created" || !strings.Contains(result.TextContent(), "https://messagefeed.example/agent/approvals/") {
		t.Fatalf("unexpected result: %+v", result)
	}
	if status, err := agentPlanStepStatusForObservation(result.Observation); err != nil || status != domain.AgentPlanStepStatusCompleted {
		t.Fatalf("创建审批的计划步骤状态：%q, %v", status, err)
	}
	if len(repo.approvals) != 1 || repo.approvals[0].UserID != 1 || repo.approvals[0].Metadata["x_target_id"] != "99" || repo.approvals[0].Metadata["x_account_id"] != "77" || repo.approvals[0].Metadata["x_action"] != "x.follow_user" {
		t.Fatalf("unexpected approval: %+v", repo.approvals)
	}
}

func TestXLegacyBrowserPorts(test *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/status" || request.Host != "x-browser-1:1201" || request.Header.Get("Authorization") != "" {
			test.Errorf("旧浏览器读取请求：%s %s", request.Host, request.URL.Path)
		}
		_, _ = writer.Write([]byte(`{"connected":true}`))
	}))
	defer server.Close()
	connector, err := NewXConnector(`{"1":"http://x-browser-1:5800"}`)
	if err != nil {
		test.Fatal(err)
	}
	transport := connector.client.Transport.(*http.Transport)
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, server.Listener.Addr().String())
	}
	status, err := connector.Status(context.Background(), 1)
	if err != nil || !status.Connected || status.Mode != "browser" || connector.BrowserEndpoints[1].Port() != "5800" {
		test.Fatalf("旧浏览器绑定没有保留：%+v, %v", status, err)
	}
}

func TestXApprovalOwnershipExecutionAndPersistencePostgres(test *testing.T) {
	databaseURL := os.Getenv("AGENT_COMPLETION_DATABASE_URL")
	if databaseURL == "" {
		test.Skip("设置 AGENT_COMPLETION_DATABASE_URL 后执行 PostgreSQL 验收")
	}
	database, err := gorm.Open(postgres.Open(databaseURL), &gorm.Config{})
	if err != nil {
		test.Fatal(err)
	}
	connection, err := database.DB()
	if err != nil {
		test.Fatal(err)
	}
	defer connection.Close()
	transaction := database.Begin()
	if transaction.Error != nil {
		test.Fatal(transaction.Error)
	}
	defer transaction.Rollback()
	var ownerID, otherID int64
	stamp := time.Now().UnixNano()
	for index, id := range []*int64{&ownerID, &otherID} {
		if err := transaction.Raw("INSERT INTO users (username, role) VALUES (?, 'user') RETURNING id", fmt.Sprintf("x-approval-%d-%d", stamp, index)).Scan(id).Error; err != nil {
			test.Fatal(err)
		}
	}
	ctx := context.Background()
	approvals := repository.NewAgentRepository(transaction)
	store := repository.NewAgentApprovalRepository(transaction)
	for _, scenario := range []struct {
		bridgeStatus int
		outcome      string
	}{
		{http.StatusOK, "succeeded"},
		{http.StatusConflict, "failed"},
		{http.StatusBadGateway, "unconfirmed"},
	} {
		var requests atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			requests.Add(1)
			var body map[string]string
			if err := json.NewDecoder(request.Body).Decode(&body); err != nil || body["account_id"] != "10" || body["target_id"] != "42" || body["handle"] != "openai" || request.URL.Path != "/x/follow" || request.Header.Get("Authorization") != "Bearer "+strings.Repeat("w", 32) {
				test.Error("审批执行请求没有携带绑定账号、目标账号或写入令牌")
				writer.WriteHeader(http.StatusBadRequest)
				return
			}
			writer.WriteHeader(scenario.bridgeStatus)
			if scenario.bridgeStatus == http.StatusOK {
				_ = json.NewEncoder(writer).Encode(XWriteResult{OK: true, UserID: "42"})
			}
		}))
		defer server.Close()
		connector := testXBridgeConnector(test, server.URL, ownerID)
		service := NewAgentApprovalService(store, WithAgentApprovalXConnector(connector))
		token := scenario.outcome + fmt.Sprint(stamp)
		approval, err := approvals.CreateAgentApproval(ctx, domain.AgentApproval{
			UserID: ownerID, Channel: "slack", ApprovalTokenHash: hashSecret(token),
			Status: domain.AgentApprovalStatusPending, ExpiresAt: time.Now().Add(time.Minute),
			Metadata: domain.AgentJSON{"x_action": "x.follow_user", "handle": "openai", "x_target_id": "42", "x_account_id": "10"},
		})
		if err != nil {
			test.Fatal(err)
		}
		input := AgentApprovalDecisionInput{Decision: "approve"}
		if _, err := service.Decide(ctx, otherID, token, input); domain.ClassifyError(err) != domain.ErrorKindConflict {
			test.Fatalf("跨用户审批返回 %v", err)
		}
		detail, err := service.Decide(ctx, ownerID, token, input)
		if err != nil || detail.Metadata["x_execution"] != scenario.outcome {
			test.Fatalf("审批执行结果：%+v, %v", detail, err)
		}
		detail, err = service.Get(ctx, ownerID, token)
		if err != nil || detail.Status != "approved" || detail.Metadata["x_execution"] != scenario.outcome {
			test.Fatalf("持久化审批结果：%+v, %v", detail, err)
		}
		if _, err := service.DecideByID(ctx, ownerID, approval.ID, input); domain.ClassifyError(err) != domain.ErrorKindConflict || requests.Load() != 1 {
			test.Fatalf("审批只允许执行一次：请求次数 %d，错误 %v", requests.Load(), err)
		}
		if _, err := service.Get(ctx, otherID, token); !errors.Is(err, domain.ErrNotFound) {
			test.Fatalf("跨用户查询审批返回 %v", err)
		}
	}
}

func testXBridgeConnector(t *testing.T, address string, userIDs ...int64) *XConnector {
	t.Helper()
	connector, err := NewXConnector("")
	if err != nil {
		t.Fatal(err)
	}
	userID := int64(1)
	if len(userIDs) > 0 {
		userID = userIDs[0]
	}
	bindings, err := json.Marshal(map[int64]xBridgeBinding{userID: {URL: address, ReadToken: strings.Repeat("r", 32)}})
	if err != nil {
		t.Fatal(err)
	}
	if err := connector.ConfigureBridge(string(bindings), fmt.Sprintf(`{"%d":"%s"}`, userID, strings.Repeat("w", 32))); err != nil {
		t.Fatal(err)
	}
	return connector
}
