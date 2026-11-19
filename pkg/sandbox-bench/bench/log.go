package main

import (
	"context"
	"io"
	"log/slog"
	"strings"
)

// loggerContextKey 用于把一次运行的 logger 传入场景、round 和 HTTP 客户端。
type loggerContextKey struct{}

var discardLogger = slog.New(slog.NewTextHandler(io.Discard, nil))

// newLogger 创建写入指定输出的结构化 logger。默认使用 text 格式，便于直接阅读和 grep。
func newLogger(w io.Writer, level slog.Level) *slog.Logger {
	if w == nil {
		w = io.Discard
	}
	return slog.New(slog.NewTextHandler(w, &slog.HandlerOptions{Level: level}))
}

func withLogger(ctx context.Context, logger *slog.Logger) context.Context {
	if logger == nil {
		logger = discardLogger
	}
	return context.WithValue(ctx, loggerContextKey{}, logger)
}

func loggerFromContext(ctx context.Context) *slog.Logger {
	if ctx != nil {
		if logger, ok := ctx.Value(loggerContextKey{}).(*slog.Logger); ok && logger != nil {
			return logger
		}
	}
	return discardLogger
}

// parseLogLevel 只接受稳定的四档级别，避免拼写错误导致日志静默丢失。
func parseLogLevel(value string) (slog.Level, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "debug":
		return slog.LevelDebug, nil
	case "info", "":
		return slog.LevelInfo, nil
	case "warn", "warning":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	default:
		return 0, &invalidLogLevelError{value: value}
	}
}

type invalidLogLevelError struct{ value string }

func (e *invalidLogLevelError) Error() string {
	return "log-level 必须是 debug、info、warn 或 error"
}
