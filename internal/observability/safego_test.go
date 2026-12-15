package observability

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
	"time"
)

func TestSafeGoRecoversPanic(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, nil))
	done := make(chan struct{})
	SafeGo(logger, "test.panic", func() {
		defer close(done)
		panic("boom")
	})
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("goroutine did not finish")
	}
	// recover 在闭包内 defer 之后执行，等待日志写入。
	deadline := time.Now().Add(5 * time.Second)
	for buf.Len() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	output := buf.String()
	if !strings.Contains(output, "test.panic") {
		t.Fatalf("log output missing goroutine name: %s", output)
	}
	if !strings.Contains(output, "boom") {
		t.Fatalf("log output missing panic value: %s", output)
	}
}

func TestSafeGoRunsNormally(t *testing.T) {
	done := make(chan struct{})
	SafeGo(nil, "test.normal", func() { close(done) })
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("goroutine did not finish")
	}
}
