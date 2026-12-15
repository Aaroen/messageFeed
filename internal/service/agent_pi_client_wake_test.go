package service

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// 回归：侧车空闲退出后首次请求必然连接被拒，唤醒成功后必须在同一回合内重发并完成流式读取。
func TestAgentPiClientRetriesAfterSidecarWake(t *testing.T) {
	var hits int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			_, _ = w.Write([]byte(`{"ok":true}`))
			return
		}
		atomic.AddInt32(&hits, 1)
		w.Header().Set("Content-Type", "application/x-ndjson")
		_, _ = fmt.Fprintln(w, `{"type":"text_delta","delta":"ok?"}`)
		_, _ = fmt.Fprintln(w, `{"type":"done","reply":"ok?"}`)
	}))
	defer server.Close()

	var refused int32
	client := NewAgentPiClient(AgentPiClientOptions{
		BaseURL:       server.URL,
		InternalToken: "tok",
		Timeout:       5 * time.Second,
		WakeCmd:       "true",
	})
	client.httpClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if atomic.CompareAndSwapInt32(&refused, 0, 1) {
			return nil, &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connect: connection refused")}
		}
		return http.DefaultTransport.RoundTrip(req)
	})}

	result, err := client.StreamTurn(context.Background(), AgentPiTurnRequest{Message: "ok?"}, nil)
	if err != nil {
		t.Fatalf("StreamTurn() error = %v", err)
	}
	if result.Reply != "ok?" {
		t.Fatalf("reply = %q", result.Reply)
	}
	if atomic.LoadInt32(&hits) != 1 {
		t.Fatalf("重发次数 = %d，期望 1", hits)
	}
}

// 回归：唤醒命令执行了但侧车没有起来时，必须带唤醒结果快速失败，不能静默挂起。
func TestAgentPiClientReportsWakeFailure(t *testing.T) {
	closed, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	deadAddr := closed.Addr().String()
	closed.Close()

	marker := filepath.Join(t.TempDir(), "wake.log")
	client := NewAgentPiClient(AgentPiClientOptions{
		BaseURL: "http://" + deadAddr,
		Timeout: 800 * time.Millisecond,
		WakeCmd: fmt.Sprintf("printf started >> %s", marker),
	})

	start := time.Now()
	_, err = client.StreamTurn(context.Background(), AgentPiTurnRequest{Message: "ok?"}, nil)
	elapsed := time.Since(start)
	if !errors.Is(err, errPiEngineFallback) {
		t.Fatalf("期望 errPiEngineFallback，得到 %v", err)
	}
	if !strings.Contains(err.Error(), "wake failed") {
		t.Fatalf("错误信息缺少唤醒结果：%v", err)
	}
	if _, statErr := os.Stat(marker); statErr != nil {
		t.Fatalf("唤醒命令未执行：%v", statErr)
	}
	if elapsed > 3*time.Second {
		t.Fatalf("失败耗时 %s，超过快速失败预期", elapsed)
	}
}

// 回归：未配置唤醒命令时连接被拒必须立即返回 fallback。
func TestAgentPiClientFailsFastWithoutWakeCmd(t *testing.T) {
	closed, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	deadAddr := closed.Addr().String()
	closed.Close()

	client := NewAgentPiClient(AgentPiClientOptions{BaseURL: "http://" + deadAddr, Timeout: 2 * time.Second})
	_, err = client.StreamTurn(context.Background(), AgentPiTurnRequest{Message: "ok?"}, nil)
	if !errors.Is(err, errPiEngineFallback) {
		t.Fatalf("期望 errPiEngineFallback，得到 %v", err)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }
