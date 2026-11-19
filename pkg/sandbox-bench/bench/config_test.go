package main

import (
	"strings"
	"testing"
)

// S9：ParseConfig 必须收集显式设置的 flag（含短参数归一到长名），
// 供场景级静默失效校验使用。
func TestParseConfigCollectsExplicitFlags(t *testing.T) {
	cfg, err := ParseConfig([]string{
		"-s", "create", "-n", "50", "-c", "5", "--rounds", "2",
	}, func(string) string { return "" })
	if err != nil {
		t.Fatalf("ParseConfig() error = %v", err)
	}
	for _, want := range []string{"scenario", "requests", "concurrency", "rounds"} {
		if !cfg.explicitFlags[want] {
			t.Errorf("explicitFlags[%s] 应为 true（实际 %v）", want, cfg.explicitFlags)
		}
	}
	// 未显式设置的 flag 不得出现在集合中（否则会把"没传"误判为"显式传了"）。
	if cfg.explicitFlags["mode"] {
		t.Error("未显式设置 --mode，explicitFlags[mode] 不应为 true")
	}
}

// S9 回归：multi-image 传 --requests 曾静默失效（实际只跑 镜像数×replicas，
// 日志却打印 requests=50），必须 fail-fast。
func TestMultiImageRejectsExplicitRequests(t *testing.T) {
	_, err := ParseConfig([]string{
		"--scenario", "multi-image", "--images-file", "images.txt",
		"--replicas", "2", "--requests", "50",
	}, func(string) string { return "" })
	if err == nil || !strings.Contains(err.Error(), "multi-image 场景不支持 --requests") {
		t.Fatalf("显式传 --requests 应报错，实际 err = %v", err)
	}
	// 短参数形式同样拦截。
	_, err = ParseConfig([]string{
		"--scenario", "multi-image", "--images-file", "images.txt",
		"-n", "50",
	}, func(string) string { return "" })
	if err == nil || !strings.Contains(err.Error(), "multi-image 场景不支持 --requests") {
		t.Fatalf("短参数 -n 同样应报错，实际 err = %v", err)
	}
}

// S9 回归：multi-image 传 --mode 曾静默失效（报告还恒显示 create-delete）。
func TestMultiImageRejectsExplicitMode(t *testing.T) {
	_, err := ParseConfig([]string{
		"--scenario", "multi-image", "--images-file", "images.txt",
		"--mode", "create-only",
	}, func(string) string { return "" })
	if err == nil || !strings.Contains(err.Error(), "multi-image 场景不支持 --mode") {
		t.Fatalf("显式传 --mode 应报错，实际 err = %v", err)
	}
}

// S9 回归：pause-resume 传 --requests 曾静默失效（并发实际取 --concurrency）。
func TestPauseResumeRejectsExplicitRequests(t *testing.T) {
	_, err := ParseConfig([]string{
		"--scenario", "pause-resume", "--requests", "20",
	}, func(string) string { return "" })
	if err == nil || !strings.Contains(err.Error(), "pause-resume 场景不支持 --requests") {
		t.Fatalf("显式传 --requests 应报错，实际 err = %v", err)
	}
	// 短参数形式同样拦截。
	_, err = ParseConfig([]string{
		"-s", "pause-resume", "-n", "20",
	}, func(string) string { return "" })
	if err == nil || !strings.Contains(err.Error(), "pause-resume 场景不支持 --requests") {
		t.Fatalf("短参数 -n 同样应报错，实际 err = %v", err)
	}
}

// S9 延伸：clone 传 --dirty-mb 曾静默失效（S6 计划中的克隆前脏页写入未实施）。
func TestCloneRejectsExplicitDirtyMB(t *testing.T) {
	_, err := ParseConfig([]string{
		"--scenario", "clone", "--dirty-mb", "32",
	}, func(string) string { return "" })
	if err == nil || !strings.Contains(err.Error(), "clone 场景不支持 --dirty-mb") {
		t.Fatalf("clone 显式传 --dirty-mb 应报错，实际 err = %v", err)
	}
	// clone 不传 --dirty-mb 不误报；snapshot/rollback 显式传是合法的。
	if _, err := ParseConfig([]string{
		"--scenario", "clone",
	}, func(string) string { return "" }); err != nil {
		t.Fatalf("仅传必填参数的 clone 不应报错，实际 err = %v", err)
	}
	if _, err := ParseConfig([]string{
		"--scenario", "rollback", "--dirty-mb", "32",
	}, func(string) string { return "" }); err != nil {
		t.Fatalf("rollback 场景传 --dirty-mb 不应报错，实际 err = %v", err)
	}
}

// S9 反向用例：不显式传 requests/mode 的 multi-image 不得误报
// （默认值恰好为 100/create-delete，不能把"没传"当成"显式传了"）。
func TestMultiImageAcceptsDefaultsWithoutExplicitFlags(t *testing.T) {
	cfg, err := ParseConfig([]string{
		"--scenario", "multi-image", "--images-file", "images.txt",
	}, func(string) string { return "" })
	if err != nil {
		t.Fatalf("仅传必填参数的 multi-image 不应报错，实际 err = %v", err)
	}
	if cfg.Requests != 100 || cfg.Mode != "create-delete" {
		t.Fatalf("默认值应保持不变（requests=100, mode=create-delete），实际 %+v", cfg)
	}
	// pause-resume 不传 --requests 也不得误报。
	if _, err := ParseConfig([]string{
		"--scenario", "pause-resume",
	}, func(string) string { return "" }); err != nil {
		t.Fatalf("仅传必填参数的 pause-resume 不应报错，实际 err = %v", err)
	}
	// 其他场景显式传 --requests/--mode 是合法的，不受影响。
	if _, err := ParseConfig([]string{
		"--scenario", "create", "--requests", "50", "--mode", "create-only",
	}, func(string) string { return "" }); err != nil {
		t.Fatalf("create 场景传 --requests/--mode 不应报错，实际 err = %v", err)
	}
}

// S9：multi-image 报告的 mode 字段显示 n/a（此前恒显示 create-delete 误导读者）。
func TestMultiImageReportModeIsNA(t *testing.T) {
	cfg, err := ParseConfig([]string{
		"--scenario", "multi-image", "--images-file", "images.txt",
	}, func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	report := NewReport(cfg, ScenarioResult{Scenario: "multi-image"})
	if report.Config.Mode != "n/a" {
		t.Fatalf("multi-image 报告 mode 应为 n/a，实际 %q", report.Config.Mode)
	}
	// create 场景保持原样。
	cfg, err = ParseConfig([]string{"--scenario", "create"}, func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	report = NewReport(cfg, ScenarioResult{Scenario: "create"})
	if report.Config.Mode != "create-delete" {
		t.Fatalf("create 报告 mode 应保持 create-delete，实际 %q", report.Config.Mode)
	}
}

// --auth-header 合法值校验：非法值 fail-fast；两个合法值通过。
func TestAuthHeaderValidate(t *testing.T) {
	for _, bad := range []string{"authorization", "bearer", "X-E2B-API-KEY-2", " "} {
		_, err := ParseConfig([]string{"--scenario", "create", "--auth-header", bad}, func(string) string { return "" })
		if err == nil {
			t.Fatalf("auth-header %q must be rejected", bad)
		}
	}
	for _, ok := range []string{"x-api-key", "x-e2b-api-key"} {
		_, err := ParseConfig([]string{"--scenario", "create", "--auth-header", ok}, func(string) string { return "" })
		if err != nil {
			t.Fatalf("auth-header %q must be accepted: %v", ok, err)
		}
	}
}

func TestCloneModeRejectsInvalidValue(t *testing.T) {
	_, err := ParseConfig([]string{"--scenario", "clone", "--clone-mode", "snapshot-based"}, func(string) string { return "" })
	if err == nil {
		t.Fatal("clone-mode 非法值必须报错")
	}
	if !strings.Contains(err.Error(), "clone-mode") {
		t.Fatalf("报错应指向 clone-mode，实际: %v", err)
	}
	// 合法两值均不报错。
	for _, mode := range []string{"composite", "endpoint"} {
		if _, err := ParseConfig([]string{"--scenario", "clone", "--clone-mode", mode}, func(string) string { return "" }); err != nil {
			t.Fatalf("clone-mode=%s 应合法，实际报错: %v", mode, err)
		}
	}
}
