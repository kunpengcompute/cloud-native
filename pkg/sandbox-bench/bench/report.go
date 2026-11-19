package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ReportConfig 是脱敏后的配置视图，刻意不包含 APIKey。
type ReportConfig struct {
	Scenario    string `json:"scenario"`
	Platform    string `json:"platform"`
	APIURL      string `json:"api_url,omitempty"`
	Template    string `json:"template,omitempty"`
	Concurrency int    `json:"concurrency"`
	Requests    int    `json:"requests"`
	Warmup      int    `json:"warmup"`
	Rounds      int    `json:"rounds"`
	Mode        string `json:"mode"`
}

type Report struct {
	GeneratedAt   time.Time    `json:"generated_at"`
	Config        ReportConfig `json:"config"`
	Scenario      string       `json:"scenario"`
	Summary       Summary      `json:"summary"`
	DeleteSummary Summary      `json:"delete_summary,omitempty"`
	// S7：multi-image 的每镜像独立统计。
	ImageSummaries []ImageSummary  `json:"image_summaries,omitempty"`
	Rounds         []RoundResult   `json:"rounds"`
	Residuals      []string        `json:"residuals,omitempty"`
	Before         *NodeStat       `json:"before,omitempty"`
	After          *NodeStat       `json:"after,omitempty"`
	MemoryDelta    MemoryDeltaStat `json:"memory_delta"`
}

func NewReport(cfg Config, result ScenarioResult) Report {
	// S9：multi-image 的 mode 参数无意义（无 create-delete/create-only 之分），
	// 报告中显示 n/a 避免误导（此前恒显示 create-delete）。
	mode := cfg.Mode
	if cfg.Scenario == "multi-image" {
		mode = "n/a"
	}
	return Report{
		GeneratedAt: time.Now().UTC(),
		Config: ReportConfig{
			Scenario: cfg.Scenario, Platform: cfg.Platform, APIURL: cfg.APIURL,
			Template: cfg.Template, Concurrency: cfg.Concurrency, Requests: cfg.Requests,
			Warmup: cfg.Warmup, Rounds: cfg.Rounds,
			Mode: mode,
		},
		Scenario:       result.Scenario,
		Summary:        result.Summary,
		DeleteSummary:  result.DeleteSummary,
		ImageSummaries: result.ImageSummaries,
		Rounds:         result.Rounds,
		Residuals:      result.Residuals,
		Before:         result.Before,
		After:          result.After,
		MemoryDelta:    result.MemoryDelta,
	}
}

func (r Report) JSON() string {
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return "{}"
	}
	return string(data)
}

func (r Report) WriteJSON(path string) error {
	if err := ensureParent(path); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(r.JSON()+"\n"), 0o600)
}

// Markdown 以纵向文字逐项展示指标，终端和文件复用同一份报告。
func (r Report) Markdown() string {
	var b strings.Builder
	fmt.Fprint(&b, "# sandbox-bench2 测试报告\n\n")
	fmt.Fprintf(&b, "- 场景：%s\n- 平台：%s\n- 生成时间：%s\n", r.Scenario, r.Config.Platform, r.GeneratedAt.Format(time.RFC3339))
	fmt.Fprintf(&b, "- 模板：%s\n- 模式：%s\n- 并发数：%d\n- 预热轮数：%d\n- 正式轮数：%d\n\n", r.Config.Template, r.Config.Mode, r.Config.Concurrency, r.Config.Warmup, r.Config.Rounds)

	fmt.Fprint(&b, "## 正式测量汇总\n\n")
	writeSummaryText(&b, r.Summary, true)
	fmt.Fprintf(&b, "- 完整轮执行耗时（wall_ms）：%.2f ms\n", r.Summary.WallMS)
	fmt.Fprintf(&b, "- 整轮端到端耗时（e2e_ms）：%s\n", metricText(r.Summary.E2EMS, "ms"))
	fmt.Fprint(&b, "延迟只统计正式轮成功样本；吞吐使用正式轮 wall 总秒数作分母。\n\n")

	fmt.Fprint(&b, "## 前后资源观测\n\n")
	writeObservationText(&b, "before（预热前）", r.Before)
	writeObservationText(&b, "after（正式轮结束、最终清理前）", r.After)
	fmt.Fprint(&b, "### 内存增量\n\n")
	fmt.Fprintf(&b, "- 采集范围：运行 benchmark 的主机（%s）\n", r.MemoryDelta.Scope)
	fmt.Fprintf(&b, "- 实际新增存活实例数：%d\n", r.MemoryDelta.NewInstances)
	fmt.Fprintf(&b, "- 内存净增量：%s\n", metricText(r.MemoryDelta.DeltaMiB, "MiB"))
	fmt.Fprintf(&b, "- 单位实例内存增量：%s\n", metricText(r.MemoryDelta.PerInstanceMiB, "MiB/实例"))
	if r.MemoryDelta.UnavailableReason != "" {
		fmt.Fprintf(&b, "- 不可用原因：%s\n", r.MemoryDelta.UnavailableReason)
	}
	fmt.Fprint(&b, "\n该值来自前后单点观测；远端节点内存不在当前采集范围，负值反映内存回收或其他主机活动。\n\n")

	fmt.Fprint(&b, "## 轮次明细\n\n")
	phaseCounts := map[Phase]int{}
	for _, round := range r.Rounds {
		phaseCounts[round.Phase]++
		label := "正式目标轮"
		if round.Phase == PhaseWarmup {
			label = "预热目标轮（仅诊断，不计正式汇总）"
		}
		operation := round.Operation
		if operation == "" {
			operation = r.Scenario
		}
		fmt.Fprintf(&b, "### %s %d：%s\n\n", label, phaseCounts[round.Phase], operation)
		// 每轮独立计算目标延迟，使 pause 和 resume 也能分别查看分位数。
		summary := SummarizeTarget(round.Events, float64(round.Planned), round.WallMS)
		writeSummaryText(&b, summary, true)
		fmt.Fprintf(&b, "- 完整轮执行耗时（wall_ms）：%.2f ms\n", round.WallMS)
		fmt.Fprintf(&b, "- 整轮端到端耗时（e2e_ms）：%s\n\n", metricText(round.E2EMS, "ms"))
		if round.E2EMS == nil {
			fmt.Fprint(&b, "E2E 不可用：该轮没有执行目标操作。\n\n")
		}
		for _, event := range round.Events {
			if !event.Success {
				fmt.Fprintf(&b, "- seq=%d：%s（timed_out=%t，duration_ms=%.2f）\n", event.Seq, event.Error, event.TimedOut, event.DurationMS)
			}
		}
		b.WriteString("\n")
	}
	fmt.Fprint(&b, "wall 包含准备、目标、请求内清理和调度等待；E2E 是首个 target 开始到最后 target 返回的时间窗。\n\n")

	if r.DeleteSummary.Planned > 0 {
		fmt.Fprint(&b, "## 正式删除汇总\n\n")
		writeSummaryText(&b, r.DeleteSummary, false)
	}
	// S7：multi-image 的每镜像独立统计。
	if len(r.ImageSummaries) > 0 {
		fmt.Fprint(&b, "## 每镜像统计\n\n")
		fmt.Fprint(&b, "| 镜像 | 成功/计划 | Avg | P50 | P95 | Max |\n|---|---|---|---|---|---|\n")
		for _, is := range r.ImageSummaries {
			fmt.Fprintf(&b, "| %s | %d/%d | %s | %s | %s | %s |\n",
				is.Image, is.Summary.Success, is.Summary.Planned,
				metricText(is.Summary.AvgMS, "ms"), metricText(is.Summary.P50MS, "ms"),
				metricText(is.Summary.P95MS, "ms"), metricText(is.Summary.MaxMS, "ms"))
		}
		fmt.Fprint(&b, "\n")
	}
	fmt.Fprint(&b, "## 残留资源\n\n")
	if len(r.Residuals) == 0 {
		fmt.Fprint(&b, "无。\n")
	}
	for _, residual := range r.Residuals {
		fmt.Fprintf(&b, "- %s\n", residual)
	}
	return b.String()
}

// writeSummaryText 使用一个指标一行的排版，避免宽表在终端或窄屏中折行。
func writeSummaryText(b *strings.Builder, s Summary, includeThroughput bool) {
	fmt.Fprintf(b, "- 计划请求数：%d\n- 成功请求数：%d\n- 失败请求数：%d\n- 未执行请求数：%d\n- 成功率：%.2f%%\n", s.Planned, s.Success, s.Failed, s.NotExecuted, s.SuccessRate*100)
	if includeThroughput {
		fmt.Fprintf(b, "- 吞吐：%.2f 次/秒（基于 wall）\n", s.Throughput)
	}
	for _, metric := range []struct {
		label string
		value *float64
	}{
		{"平均值 Avg", s.AvgMS}, {"最小值 Min", s.MinMS}, {"P50", s.P50MS},
		{"P95", s.P95MS}, {"P99", s.P99MS}, {"最大值 Max", s.MaxMS},
	} {
		fmt.Fprintf(b, "- 单请求耗时 %s：%s\n", metric.label, metricText(metric.value, "ms"))
	}
	// G2 双指标：post_ms 对齐官方 cube-bench"响应返回即完成"口径，可直接跨工具对表。
	if s.PostAvgMS != nil {
		fmt.Fprintf(b, "- 创建 POST 纯 HTTP 耗时（post_ms，对齐官方口径）：Avg %s / P50 %s / P95 %s\n",
			metricText(s.PostAvgMS, "ms"), metricText(s.PostP50MS, "ms"), metricText(s.PostP95MS, "ms"))
		fmt.Fprintf(b, "- 创建后 ready 轮询耗时（ready_ms）：Avg %s / P50 %s / P95 %s\n",
			metricText(s.ReadyAvgMS, "ms"), metricText(s.ReadyP50MS, "ms"), metricText(s.ReadyP95MS, "ms"))
	}
	b.WriteString("\n")
}

func writeObservationText(b *strings.Builder, label string, stat *NodeStat) {
	fmt.Fprintf(b, "### %s\n\n", label)
	if stat == nil {
		fmt.Fprint(b, "资源观测不可用。\n\n")
		return
	}
	fmt.Fprintf(b, "- 存活实例数：%d\n", stat.AliveCount)
	if stat.MemoryError != "" {
		fmt.Fprintf(b, "- 已用内存：不可用（%s）\n\n", stat.MemoryError)
		return
	}
	// 历史 JSON used_mb 字段实际为 MiB，面向用户同时展示 GiB 和 MiB。
	fmt.Fprintf(b, "- 已用内存：%.3f GiB（%.2f MiB）\n\n", stat.UsedMB/1024, stat.UsedMB)
}

func metricText(value *float64, unit string) string {
	if value == nil {
		return "不可用"
	}
	return fmt.Sprintf("%.2f %s", *value, unit)
}

func (r Report) WriteMarkdown(path string) error {
	if err := ensureParent(path); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(r.Markdown()), 0o600)
}

func ensureParent(path string) error {
	dir := filepath.Dir(path)
	if dir == "." || dir == "" {
		return nil
	}
	return os.MkdirAll(dir, 0o755)
}
