package main

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"
)

func TestRunEmitsLifecycleLogsWithoutSecrets(t *testing.T) {
	var stdout, stderr bytes.Buffer
	rc := run([]string{
		"--platform", "mock",
		"--scenario", "create",
		"--api-key", "test-secret-key",
		"--requests", "1",
		"--concurrency", "1",
		"--warmup", "0",
		"--rounds", "1",
		"--log-level", "debug",
	}, &stdout, &stderr)
	if rc != exitOK {
		t.Fatalf("run() exit code = %d, logs = %s", rc, stderr.String())
	}
	logs := stderr.String()
	for _, marker := range []string{"run_started", "scenario_started", "round_started", "request_completed", "scenario_finished", "run_finished"} {
		if !strings.Contains(logs, marker) {
			t.Fatalf("logs missing %q: %s", marker, logs)
		}
	}
	if strings.Contains(logs, "test-secret-key") {
		t.Fatalf("API key leaked into logs: %s", logs)
	}
}

func TestRunTargetRoundLogsTargetError(t *testing.T) {
	var logs bytes.Buffer
	ctx := withLogger(context.Background(), newLogger(&logs, slog.LevelDebug))
	cfg := DefaultConfig()
	cfg.Concurrency = 1
	cfg.RequestBudget = time.Second
	result := runTargetRound(ctx, cfg, PhaseMeasure, 1,
		func(context.Context, int) error { return nil },
		func(context.Context, int) error { return context.DeadlineExceeded },
		func(context.Context, int) error { return nil }, nil,
	)
	if result.Failed != 1 {
		t.Fatalf("unexpected result: %+v", result)
	}
	if !strings.Contains(logs.String(), "request_target_failed") ||
		!strings.Contains(logs.String(), "seq=0") ||
		!strings.Contains(logs.String(), "context deadline exceeded") {
		t.Fatalf("target error log is not actionable: %s", logs.String())
	}
}
