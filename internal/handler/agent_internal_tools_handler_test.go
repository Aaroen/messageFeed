package handler

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"messagefeed/internal/domain"
	"messagefeed/internal/service"

	"github.com/gin-gonic/gin"
)

type stubInternalToolsService struct {
	called bool
	input  service.ExecuteInternalToolInput
	result service.ExecuteInternalToolResult
	err    error
}

func (s *stubInternalToolsService) ExecuteInternalTool(_ context.Context, input service.ExecuteInternalToolInput) (service.ExecuteInternalToolResult, error) {
	s.called = true
	s.input = input
	if s.err != nil {
		return service.ExecuteInternalToolResult{}, s.err
	}
	return s.result, nil
}

func newTestInternalToolRouter(svc agentInternalToolsService, token string) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	registerInternalAgentToolRoutes(r, svc, token)
	return r
}

func TestInternalAgentToolsHandlerGuards(t *testing.T) {
	payload := `{"user_id":1,"tool":"feed_recent","arguments":{"limit":5}}`

	t.Run("disabled when token empty returns 404", func(t *testing.T) {
		svc := &stubInternalToolsService{}
		r := newTestInternalToolRouter(svc, "")
		req := httptest.NewRequest(http.MethodPost, "/internal/agent-tools/execute", bytes.NewBufferString(payload))
		req.RemoteAddr = "127.0.0.1:51234"
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("expected 404, got %d", rec.Code)
		}
	})

	t.Run("non loopback remote addr returns 403", func(t *testing.T) {
		svc := &stubInternalToolsService{}
		r := newTestInternalToolRouter(svc, "secret-token")
		req := httptest.NewRequest(http.MethodPost, "/internal/agent-tools/execute", bytes.NewBufferString(payload))
		req.RemoteAddr = "198.51.100.2:443"
		req.Header.Set("X-Internal-Agent-Token", "secret-token")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("expected 403, got %d", rec.Code)
		}
		if svc.called {
			t.Fatal("expected service not to be called")
		}
	})

	t.Run("tls request returns 403", func(t *testing.T) {
		svc := &stubInternalToolsService{}
		r := newTestInternalToolRouter(svc, "secret-token")
		req := httptest.NewRequest(http.MethodPost, "/internal/agent-tools/execute", bytes.NewBufferString(payload))
		req.RemoteAddr = "127.0.0.1:51234"
		req.TLS = &tls.ConnectionState{}
		req.Header.Set("X-Internal-Agent-Token", "secret-token")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("expected 403, got %d", rec.Code)
		}
	})

	t.Run("proxy forwarded header from loopback returns 403", func(t *testing.T) {
		for _, hdr := range []string{"Cf-Connecting-Ip", "Cf-Ray", "X-Forwarded-For", "Forwarded"} {
			svc := &stubInternalToolsService{}
			r := newTestInternalToolRouter(svc, "secret-token")
			req := httptest.NewRequest(http.MethodPost, "/internal/agent-tools/execute", bytes.NewBufferString(payload))
			req.RemoteAddr = "127.0.0.1:51234"
			req.Header.Set("X-Internal-Agent-Token", "secret-token")
			req.Header.Set(hdr, "203.0.113.10")
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)
			if rec.Code != http.StatusForbidden {
				t.Fatalf("header %s: expected 403, got %d", hdr, rec.Code)
			}
		}
	})

	t.Run("invalid token returns 401", func(t *testing.T) {
		svc := &stubInternalToolsService{}
		r := newTestInternalToolRouter(svc, "secret-token")
		req := httptest.NewRequest(http.MethodPost, "/internal/agent-tools/execute", bytes.NewBufferString(payload))
		req.RemoteAddr = "127.0.0.1:51234"
		req.Header.Set("X-Internal-Agent-Token", "wrong-token")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401, got %d", rec.Code)
		}
	})

	t.Run("forbidden tool returns 403", func(t *testing.T) {
		svc := &stubInternalToolsService{
			err: domain.NewAppError(domain.ErrorKindForbidden, "agent_internal_tool_forbidden", "tool forbidden", "test", false, nil),
		}
		r := newTestInternalToolRouter(svc, "secret-token")
		req := httptest.NewRequest(http.MethodPost, "/internal/agent-tools/execute", bytes.NewBufferString(`{"user_id":1,"tool":"bash"}`))
		req.RemoteAddr = "127.0.0.1:51234"
		req.Header.Set("X-Internal-Agent-Token", "secret-token")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("expected 403, got %d", rec.Code)
		}
	})

	t.Run("valid loopback request forwards to service", func(t *testing.T) {
		svc := &stubInternalToolsService{
			result: service.ExecuteInternalToolResult{
				OK:         true,
				Tool:       "feed_recent",
				Capability: "feed.query_recent_items",
				Content:    "recent items",
			},
		}
		r := newTestInternalToolRouter(svc, "secret-token")
		req := httptest.NewRequest(http.MethodPost, "/internal/agent-tools/execute", bytes.NewBufferString(payload))
		req.RemoteAddr = "[::1]:51234"
		req.Header.Set("X-Internal-Agent-Token", "secret-token")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d body=%s", rec.Code, rec.Body.String())
		}
		if !svc.called || svc.input.UserID != 1 || svc.input.Tool != "feed_recent" {
			t.Fatalf("unexpected service input: %+v", svc.input)
		}
		var envelope struct {
			Data service.ExecuteInternalToolResult `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &envelope); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if !envelope.Data.OK || envelope.Data.Content != "recent items" {
			t.Fatalf("unexpected data payload: %+v", envelope.Data)
		}
	})
}
