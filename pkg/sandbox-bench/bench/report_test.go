package main

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestMarkdownUsesVerticalMetricsAndIncludesDiagnostics(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Scenario = "create"
	e2e := 12.5
	before := &NodeStat{UsedMB: 1024, AliveCount: 1}
	after := &NodeStat{UsedMB: 1224, AliveCount: 3}
	events := []Event{{Seq: 0, Success: true, DurationMS: 10}, {Seq: 1, Error: "POST /sandboxes: HTTP 500"}}
	result := ScenarioResult{
		Scenario: "create", Summary: SummarizeTarget(events, 3, 20),
		Before: before, After: after, MemoryDelta: calculateMemoryDelta(before, after),
		Rounds:    []TargetRoundResult{{Phase: PhaseMeasure, Planned: 3, OK: 1, Failed: 1, NotExecuted: 1, WallMS: 20, E2EMS: &e2e, Events: events}},
		Residuals: []string{"sandbox-leftover"},
	}
	text := NewReport(cfg, result).Markdown()
	if strings.Contains(text, "| ---") || strings.Contains(text, "| 计划 |") {
		t.Fatalf("wide tables must be removed: %s", text)
	}
	for _, metric := range []string{"sandbox-bench2", "计划请求数：3", "未执行请求数：1", "P95", "wall_ms", "e2e_ms", "12.50 ms", "GiB", "100.00 MiB/实例", "seq=1", "HTTP 500", "sandbox-leftover"} {
		if !strings.Contains(text, metric) {
			t.Errorf("report missing %q: %s", metric, text)
		}
	}
}

func TestFormalSummaryIncludesWallAndE2E(t *testing.T) {
	cfg := DefaultConfig()
	wall := 100.0
	e2e := 80.0
	result := ScenarioResult{
		Scenario: "create",
		Summary:  TargetSummary{Planned: 2, Success: 2, SuccessRate: 1, WallMS: wall, E2EMS: &e2e},
		Rounds:   []TargetRoundResult{{Phase: PhaseMeasure, Operation: "create", Planned: 1, WallMS: 40, E2EMS: &e2e}},
	}
	report := NewReport(cfg, result)
	text := report.Markdown()
	if !strings.Contains(text, "正式测量汇总") || !strings.Contains(text, "完整轮执行耗时（wall_ms）：100.00 ms") || !strings.Contains(text, "整轮端到端耗时（e2e_ms）：80.00 ms") {
		t.Fatalf("formal summary must contain round elapsed metrics: %s", text)
	}
	var decoded struct {
		Summary struct {
			WallMS float64  `json:"wall_ms"`
			E2EMS  *float64 `json:"e2e_ms"`
		} `json:"summary"`
	}
	if err := json.Unmarshal([]byte(report.JSON()), &decoded); err != nil || decoded.Summary.WallMS != wall || decoded.Summary.E2EMS == nil || *decoded.Summary.E2EMS != e2e {
		t.Fatalf("JSON summary missing wall/e2e: %s, %v", report.JSON(), err)
	}
}

func TestMarkdownExplainsUnavailableResourcesAndE2E(t *testing.T) {
	cfg := DefaultConfig()
	result := ScenarioResult{
		MemoryDelta: calculateMemoryDelta(&NodeStat{}, &NodeStat{}),
		Before:      &NodeStat{MemoryError: "read failed"},
		Rounds:      []TargetRoundResult{{Phase: PhaseMeasure, Failed: 1}},
	}
	text := NewReport(cfg, result).Markdown()
	for _, want := range []string{"不可用", "实际新增存活实例数不大于 0", "read failed", "e2e_ms"} {
		if !strings.Contains(text, want) {
			t.Errorf("report missing %q: %s", want, text)
		}
	}
}

func TestPauseResumeReportIdentifiesEachOperation(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Scenario, cfg.Concurrency, cfg.Warmup, cfg.Rounds = "pause-resume", 1, 0, 1
	result, err := RunScenario(context.Background(), cfg, NewMockClient())
	if err != nil {
		t.Fatal(err)
	}
	if result.Rounds[0].Operation != "pause" || result.Rounds[1].Operation != "resume" {
		t.Fatalf("pause and resume rounds must be distinguishable: %+v", result.Rounds)
	}
	text := NewReport(cfg, result).Markdown()
	if !strings.Contains(text, "pause") || !strings.Contains(text, "resume") {
		t.Fatal(text)
	}
}

func TestDeleteSummaryExcludesWarmup(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Scenario, cfg.Warmup, cfg.Rounds, cfg.Requests = "create", 2, 1, 1
	result, err := RunScenario(context.Background(), cfg, NewMockClient())
	if err != nil {
		t.Fatal(err)
	}
	if result.DeleteSummary.Planned != 1 || result.DeleteSummary.Success != 1 {
		t.Fatalf("warmup deletes must not contaminate measured summary: %+v", result.DeleteSummary)
	}
}

type failedCreateClient struct{ *MockClient }

func (failedCreateClient) Create(context.Context, CreateRequest) (SandboxRef, error) {
	return SandboxRef{}, errors.New("creation rejected")
}

func TestDeleteSummaryDoesNotInventDeletesForFailedCreates(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Scenario, cfg.Warmup, cfg.Requests, cfg.Rounds = "create", 0, 1, 1
	result, err := RunScenario(context.Background(), cfg, failedCreateClient{NewMockClient()})
	if err != nil {
		t.Fatal(err)
	}
	if result.Summary.Failed != 1 || result.DeleteSummary.Planned != 0 {
		t.Fatalf("failed Create has no ID to delete: %+v", result)
	}
}
