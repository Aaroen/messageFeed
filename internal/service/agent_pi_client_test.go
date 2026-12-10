package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestAgentPiClientStreamTurn(t *testing.T) {
	t.Run("streams thinking tool and text deltas", func(t *testing.T) {
		var receivedToken string
		var receivedReq AgentPiTurnRequest
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/v1/turns" {
				http.NotFound(w, r)
				return
			}
			receivedToken = r.Header.Get("X-Internal-Agent-Token")
			if err := json.NewDecoder(r.Body).Decode(&receivedReq); err != nil {
				t.Fatalf("decode request: %v", err)
			}
			w.Header().Set("Content-Type", "application/x-ndjson")
			_, _ = fmt.Fprintln(w, `{"type":"thinking_delta","delta":"先检索最近资讯"}`)
			_, _ = fmt.Fprintln(w, `{"type":"tool_start","tool_name":"feed_recent","tool_call_id":"call_1","arguments":{"limit":5}}`)
			_, _ = fmt.Fprintln(w, `{"type":"tool_end","tool_name":"feed_recent","tool_call_id":"call_1","result":"item 1","duration_ms":12}`)
			_, _ = fmt.Fprintln(w, `{"type":"text_delta","delta":"最近有 "}`)
			_, _ = fmt.Fprintln(w, `{"type":"text_delta","delta":"1 条新闻。"}`)
			_, _ = fmt.Fprintln(w, `{"type":"done","reply":"最近有 1 条新闻。","model_key":"openai/gpt-5","pi_session_file":"/data/messagefeed/pi-sessions/primary_user_1/abc.jsonl"}`)
		}))
		defer srv.Close()

		client := NewAgentPiClient(AgentPiClientOptions{
			BaseURL:         srv.URL,
			CallbackBaseURL: "http://127.0.0.1:60001",
			InternalToken:   "tok-123",
			Timeout:         5 * time.Second,
		})

		var events []AgentPiStreamEvent
		res, err := client.StreamTurn(context.Background(), AgentPiTurnRequest{
			SessionKey: "primary:user:1",
			SessionID:  10,
			TurnID:     20,
			UserID:     1,
			Message:    "今天有什么新消息？",
		}, func(ev AgentPiStreamEvent) error {
			events = append(events, ev)
			return nil
		})
		if err != nil {
			t.Fatalf("StreamTurn error: %v", err)
		}
		if receivedToken != "tok-123" {
			t.Fatalf("expected token tok-123, got %q", receivedToken)
		}
		if receivedReq.Callback.ToolExecuteURL != "http://127.0.0.1:60001/internal/agent-tools/execute" {
			t.Fatalf("unexpected callback url: %q", receivedReq.Callback.ToolExecuteURL)
		}
		if res.Reply != "最近有 1 条新闻。" || res.ModelKey != "openai/gpt-5" {
			t.Fatalf("unexpected result: %+v", res)
		}
		if len(events) != 6 {
			t.Fatalf("expected 6 events, got %d", len(events))
		}
	})

	t.Run("returns fallback when sidecar unavailable before stream", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "starting up", http.StatusServiceUnavailable)
		}))
		defer srv.Close()

		client := NewAgentPiClient(AgentPiClientOptions{
			BaseURL:       srv.URL,
			InternalToken: "tok-123",
			Timeout:       5 * time.Second,
		})
		_, err := client.StreamTurn(context.Background(), AgentPiTurnRequest{Message: "hi"}, nil)
		if !errors.Is(err, errPiEngineFallback) {
			t.Fatalf("expected errPiEngineFallback, got %v", err)
		}
	})

	t.Run("does not fallback when error occurs after streaming", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/x-ndjson")
			_, _ = fmt.Fprintln(w, `{"type":"text_delta","delta":"partial "}`)
			_, _ = fmt.Fprintln(w, `{"type":"error","error":"upstream disconnect","recoverable":true}`)
		}))
		defer srv.Close()

		client := NewAgentPiClient(AgentPiClientOptions{
			BaseURL:       srv.URL,
			InternalToken: "tok-123",
			Timeout:       5 * time.Second,
		})
		_, err := client.StreamTurn(context.Background(), AgentPiTurnRequest{Message: "hi"}, nil)
		if err == nil || errors.Is(err, errPiEngineFallback) {
			t.Fatalf("expected non-fallback error, got %v", err)
		}
	})
}

func TestExecuteInternalToolAllowlist(t *testing.T) {
	svc := &AgentConversationService{}
	for _, disallowed := range []string{"bash", "read", "write", "edit", "x.follow_user", "agent.schedule_task"} {
		_, err := svc.ExecuteInternalTool(context.Background(), ExecuteInternalToolInput{
			UserID: 1,
			Tool:   disallowed,
		})
		if err == nil || !strings.Contains(strings.ToLower(err.Error()), "not enabled") {
			t.Fatalf("tool %s expected forbidden error, got %v", disallowed, err)
		}
	}
}
