package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestMemoryDeltaUsesActualAliveIncrease(t *testing.T) {
	for _, delta := range []float64{120, -60} {
		before := &NodeStat{UsedMB: 1000, AliveCount: 7}
		after := &NodeStat{UsedMB: 1000 + delta, AliveCount: 10}
		got := calculateMemoryDelta(before, after)
		if got.NewInstances != 3 || got.DeltaMiB == nil || *got.DeltaMiB != delta || got.PerInstanceMiB == nil || *got.PerInstanceMiB != delta/3 {
			t.Fatalf("must use alive delta, preserving signed memory delta: %+v", got)
		}
		report := NewReport(DefaultConfig(), ScenarioResult{Before: before, After: after, MemoryDelta: got})
		var decoded struct {
			MemoryDelta struct {
				PerInstanceMiB *float64 `json:"per_instance_mib"`
			} `json:"memory_delta"`
		}
		if err := json.Unmarshal([]byte(report.JSON()), &decoded); err != nil || decoded.MemoryDelta.PerInstanceMiB == nil || *decoded.MemoryDelta.PerInstanceMiB != delta/3 {
			t.Fatalf("JSON lost memory delta: %s, %v", report.JSON(), err)
		}
		if !strings.Contains(report.Markdown(), "MiB/实例") {
			t.Fatal("Markdown must output per-instance memory delta")
		}
	}
}

func TestMemoryDeltaUnavailableWithoutValidGrowthOrMemory(t *testing.T) {
	for _, tc := range []struct {
		name          string
		before, after *NodeStat
	}{
		{"missing before", nil, &NodeStat{UsedMB: 10, AliveCount: 1}},
		{"missing after", &NodeStat{}, nil},
		{"no growth", &NodeStat{AliveCount: 1}, &NodeStat{AliveCount: 1}},
		{"decreased", &NodeStat{AliveCount: 2}, &NodeStat{AliveCount: 1}},
		{"memory error", &NodeStat{MemoryError: "permission denied"}, &NodeStat{AliveCount: 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := calculateMemoryDelta(tc.before, tc.after)
			if got.PerInstanceMiB != nil || got.UnavailableReason == "" {
				t.Fatalf("unavailable sample must have null value and reason: %+v", got)
			}
		})
	}
}

func TestHostMemoryParserRejectsMissingAndInvalidValues(t *testing.T) {
	for _, text := range []string{
		"MemTotal: 4096 kB\n",
		"MemTotal: invalid kB\nMemAvailable: 1024 kB\n",
		"MemTotal: 1024 kB\nMemAvailable: 4096 kB\n",
		"MemTotal: NaN kB\nMemAvailable: 0 kB\n",
	} {
		if _, err := parseHostUsedMemoryMB(strings.NewReader(text)); err == nil {
			t.Fatalf("invalid sample must not silently become zero: %q", text)
		}
	}
	value, err := parseHostUsedMemoryMB(strings.NewReader("MemTotal: 4096 kB\nMemAvailable: 1024 kB\n"))
	if err != nil || value != 3 {
		t.Fatalf("expected 3 MiB, got %v, %v", value, err)
	}
}

func TestScenarioReportsActualGrowthForRetainedCreates(t *testing.T) {
	for _, mode := range []string{"create-only", "create-delete"} {
		cfg := DefaultConfig()
		cfg.Scenario, cfg.Mode = "create", mode
		cfg.Requests, cfg.Warmup, cfg.Rounds = 2, 1, 1
		result, err := RunScenario(context.Background(), cfg, NewMockClient())
		if err != nil {
			t.Fatal(err)
		}
		if mode == "create-only" && (result.MemoryDelta.NewInstances != 2 || result.MemoryDelta.PerInstanceMiB == nil) {
			t.Fatalf("retained creates must report actual growth: %+v", result.MemoryDelta)
		}
		if mode == "create-delete" && (result.MemoryDelta.NewInstances != 0 || result.MemoryDelta.PerInstanceMiB != nil) {
			t.Fatalf("deleted creates must not use planned count as divisor: %+v", result.MemoryDelta)
		}
	}
}
