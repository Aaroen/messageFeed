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
			SessionKey:           "primary:user:1",
			SessionID:            10,
			TurnID:               20,
			UserID:               1,
			Message:              "今天有什么新消息？",
			SearchBackendContext: "当前默认搜索后端：Keenable",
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
		if receivedReq.SearchBackendContext != "当前默认搜索后端：Keenable" {
			t.Fatalf("unexpected search backend context: %q", receivedReq.SearchBackendContext)
		}
		if res.Reply != "最近有 1 条新闻。" || res.ModelKey != "openai/gpt-5" {
			t.Fatalf("unexpected result: %+v", res)
		}
		if len(events) != 6 {
			t.Fatalf("expected 6 events, got %d", len(events))
		}
	})

	t.Run("reads NDJSON frames larger than 1MB including trailing frame without newline", func(t *testing.T) {
		bigToolResult := strings.Repeat("tool-result-", 150*1024)
		bigReply := strings.Repeat("reply-", 180*1024)
		toolFrame, err := json.Marshal(map[string]any{
			"type":      "tool_end",
			"tool_name": "feed_recent",
			"result":    bigToolResult,
		})
		if err != nil {
			t.Fatalf("marshal tool frame: %v", err)
		}
		doneFrame, err := json.Marshal(map[string]any{
			"type":  "done",
			"reply": bigReply,
		})
		if err != nil {
			t.Fatalf("marshal done frame: %v", err)
		}
		if len(toolFrame) <= 1024*1024 || len(doneFrame) <= 1024*1024 {
			t.Fatalf("test frames must exceed 1MB: tool=%d done=%d", len(toolFrame), len(doneFrame))
		}
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/x-ndjson")
			_, _ = w.Write(toolFrame)
			_, _ = w.Write([]byte("\n"))
			_, _ = w.Write(doneFrame)
		}))
		defer srv.Close()

		client := NewAgentPiClient(AgentPiClientOptions{
			BaseURL:       srv.URL,
			InternalToken: "tok-large",
			Timeout:       10 * time.Second,
		})
		res, err := client.StreamTurn(context.Background(), AgentPiTurnRequest{Message: "hi"}, nil)
		if err != nil {
			t.Fatalf("StreamTurn large frame error: %v", err)
		}
		if res.Reply != bigReply {
			t.Fatalf("large done reply length = %d, want %d", len(res.Reply), len(bigReply))
		}
		if len(res.ToolResults) != 1 || res.ToolResults[0].ToolName != "feed_recent" || !strings.HasPrefix(res.ToolResults[0].Result, "tool-result-") {
			t.Fatalf("large tool result not parsed: %+v", res.ToolResults)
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

	t.Run("accepts turn_started compaction_start and heartbeat before text", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/x-ndjson")
			_, _ = fmt.Fprintln(w, `{"type":"turn_started"}`)
			_, _ = fmt.Fprintln(w, `{"type":"compaction_start"}`)
			_, _ = fmt.Fprintln(w, `{"type":"heartbeat"}`)
			_, _ = fmt.Fprintln(w, `{"type":"text_delta","delta":"恢复正常"}`)
			_, _ = fmt.Fprintln(w, `{"type":"done","reply":"恢复正常"}`)
		}))
		defer srv.Close()

		client := NewAgentPiClient(AgentPiClientOptions{
			BaseURL:       srv.URL,
			InternalToken: "tok-123",
			Timeout:       5 * time.Second,
		})
		res, err := client.StreamTurn(context.Background(), AgentPiTurnRequest{Message: "hi"}, nil)
		if err != nil {
			t.Fatalf("StreamTurn error: %v", err)
		}
		if res.Reply != "恢复正常" {
			t.Fatalf("unexpected reply: %q", res.Reply)
		}
	})

	t.Run("returns fallback when stream only sends keepalive frames", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/x-ndjson")
			_, _ = fmt.Fprintln(w, `{"type":"turn_started"}`)
			_, _ = fmt.Fprintln(w, `{"type":"heartbeat"}`)
		}))
		defer srv.Close()

		client := NewAgentPiClient(AgentPiClientOptions{
			BaseURL:       srv.URL,
			InternalToken: "tok-123",
			Timeout:       5 * time.Second,
		})
		_, err := client.StreamTurn(context.Background(), AgentPiTurnRequest{Message: "hi"}, nil)
		if !errors.Is(err, errPiEngineFallback) {
			t.Fatalf("expected errPiEngineFallback for keepalive-only stream, got %v", err)
		}
	})
}

func TestAgentPiClientCompactSession(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/sessions/compact" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("X-Internal-Agent-Token") != "tok-compact" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		var req AgentPiCompactRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatalf("decode compact request: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		if req.Force {
			_ = json.NewEncoder(w).Encode(AgentPiCompactResult{
				Status:          "compacted",
				SessionFile:     "/data/s.jsonl",
				FileBytesBefore: 4000000,
				FileBytesAfter:  400000,
				TokensBefore:    222000,
				TokensAfter:     26000,
			})
			return
		}
		_ = json.NewEncoder(w).Encode(AgentPiCompactResult{
			Status: "skipped",
			Reason: "below_threshold",
		})
	}))
	defer srv.Close()

	client := NewAgentPiClient(AgentPiClientOptions{
		BaseURL:       srv.URL,
		InternalToken: "tok-compact",
		Timeout:       5 * time.Second,
	})
	res, err := client.CompactSession(context.Background(), AgentPiCompactRequest{
		SessionKey: "primary:user:1",
		Force:      true,
		LLM:        AgentPiLLMConfig{Provider: "magpie", Model: "group/deepseek-flash", APIKey: "k"},
	})
	if err != nil {
		t.Fatalf("CompactSession error: %v", err)
	}
	if res.Status != "compacted" || res.TokensBefore != 222000 || res.TokensAfter != 26000 {
		t.Fatalf("unexpected compact result: %+v", res)
	}
	skipped, err := client.CompactSession(context.Background(), AgentPiCompactRequest{
		SessionKey: "primary:user:1",
		Force:      false,
		LLM:        AgentPiLLMConfig{Provider: "magpie", Model: "group/deepseek-flash", APIKey: "k"},
	})
	if err != nil {
		t.Fatalf("CompactSession skipped error: %v", err)
	}
	if skipped.Status != "skipped" || skipped.Reason != "below_threshold" {
		t.Fatalf("unexpected skipped result: %+v", skipped)
	}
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
