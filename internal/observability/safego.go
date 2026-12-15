package observability

import (
	"log/slog"
	"runtime/debug"
)

// SafeGo 启动后台协程并捕获 panic，避免单个后台任务崩溃终止整个进程。
func SafeGo(logger *slog.Logger, name string, fn func()) {
	if logger == nil {
		logger = slog.Default()
	}
	go func() {
		defer func() {
			if recovered := recover(); recovered != nil {
				logger.Error("background goroutine panic recovered",
					"goroutine", name,
					"panic", recovered,
					"stack", string(debug.Stack()),
				)
			}
		}()
		fn()
	}()
}
