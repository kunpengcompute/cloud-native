package main

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// 单请求场景便于精确比较：E2E 应等于 target 耗时，wall 仍覆盖准备和清理。
func TestRoundE2EExcludesOuterPrepareAndCleanup(t *testing.T) {
	cfg := DefaultConfig()
	result := runTargetRound(context.Background(), cfg, PhaseMeasure, 1,
		func(context.Context, int) error { time.Sleep(10 * time.Millisecond); return nil },
		func(context.Context, int) error { time.Sleep(time.Millisecond); return nil },
		func(context.Context, int) error { time.Sleep(10 * time.Millisecond); return nil }, nil,
	)
	if result.E2EMS == nil || *result.E2EMS != result.Events[0].DurationMS {
		t.Fatalf("E2E must equal the only target duration: %+v", result)
	}
	if result.WallMS-*result.E2EMS < 20 {
		t.Fatalf("wall must retain prepare and cleanup time: %+v", result)
	}
	report := NewReport(cfg, ScenarioResult{Rounds: []TargetRoundResult{result}})
	if !strings.Contains(report.Markdown(), "端到端") {
		t.Fatal("Markdown report must show E2E")
	}
	var decoded struct {
		Rounds []struct {
			E2EMS *float64 `json:"e2e_ms"`
		} `json:"rounds"`
	}
	if err := json.Unmarshal([]byte(report.JSON()), &decoded); err != nil || decoded.Rounds[0].E2EMS == nil {
		t.Fatalf("JSON report lost E2E: %s, %v", report.JSON(), err)
	}
}

func TestRoundE2EIncludesFailedTargetsAndInterRequestGaps(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Concurrency = 1
	result := runTargetRound(context.Background(), cfg, PhaseMeasure, 2,
		func(context.Context, int) error { return nil },
		func(context.Context, int) error { return context.DeadlineExceeded },
		func(context.Context, int) error { time.Sleep(10 * time.Millisecond); return nil }, nil,
	)
	if result.E2EMS == nil || *result.E2EMS < 10 || result.Failed != 2 {
		t.Fatalf("E2E must cover failed targets and the gap before the next target: %+v", result)
	}
	if result.WallMS-*result.E2EMS < 10 {
		t.Fatalf("last cleanup must remain outside E2E: %+v", result)
	}
}

func TestRoundE2EIsNullWhenNoTargetRuns(t *testing.T) {
	for _, planned := range []int{0, 2} {
		result := runTargetRound(context.Background(), DefaultConfig(), PhaseMeasure, planned,
			func(context.Context, int) error { return context.DeadlineExceeded },
			func(context.Context, int) error { t.Fatal("target must not run"); return nil },
			func(context.Context, int) error { return nil }, nil,
		)
		if result.E2EMS != nil {
			t.Fatalf("no target means no E2E sample: %+v", result)
		}
	}
}

func TestRunTargetRoundTimesOnlyTargetOperation(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Concurrency = 2
	cfg.RequestBudget = time.Second
	var prepares atomic.Int32
	result := runTargetRound(context.Background(), cfg, PhaseMeasure, 2,
		func(context.Context, int) error { prepares.Add(1); time.Sleep(20 * time.Millisecond); return nil },
		func(context.Context, int) error { time.Sleep(5 * time.Millisecond); return nil },
		func(context.Context, int) error { return nil }, nil,
	)
	if result.OK != 2 || len(result.Events) != 2 {
		t.Fatalf("unexpected result: %+v", result)
	}
	if prepares.Load() != 2 {
		t.Fatalf("prepare count = %d", prepares.Load())
	}
	for _, event := range result.Events {
		if event.DurationMS >= 15 {
			t.Fatalf("prepare time leaked into target duration: %+v", event)
		}
	}
}

func TestRunTargetRoundHonorsStopOnFailure(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Concurrency = 1
	cfg.Requests = 3
	cfg.StopOnFailure = true
	result := runTargetRound(context.Background(), cfg, PhaseMeasure, 3,
		func(context.Context, int) error { return nil },
		func(_ context.Context, seq int) error {
			if seq == 0 {
				return context.DeadlineExceeded
			}
			return nil
		},
		func(context.Context, int) error { return nil }, nil,
	)
	if result.Failed != 1 || result.NotExecuted != 2 {
		t.Fatalf("unexpected stop result: %+v", result)
	}
}
