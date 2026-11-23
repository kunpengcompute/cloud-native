package main

import "sort"

type TargetSummary struct {
	Planned     int      `json:"planned"`
	Success     int      `json:"success"`
	Failed      int      `json:"failed"`
	NotExecuted int      `json:"not_executed"`
	SuccessRate float64  `json:"success_rate"`
	AvgMS       *float64 `json:"avg_ms"`
	MinMS       *float64 `json:"min_ms"`
	P50MS       *float64 `json:"p50_ms"`
	P95MS       *float64 `json:"p95_ms"`
	P99MS       *float64 `json:"p99_ms"`
	MaxMS       *float64 `json:"max_ms"`
	Throughput  float64  `json:"throughput_per_sec"`
	// WallMS 是正式测量轮完整执行耗时总和；E2EMS 是正式轮 E2E 窗口总和。
	WallMS float64  `json:"wall_ms"`
	E2EMS  *float64 `json:"e2e_ms"`
	// G2 双指标：POST 纯 HTTP 口径（对齐官方 cube-bench）与 ready 轮询耗时。
	// 仅 create/restore/multi-image 类 target 填充；无样本时为 null。
	PostAvgMS  *float64 `json:"post_avg_ms,omitempty"`
	PostP50MS  *float64 `json:"post_p50_ms,omitempty"`
	PostP95MS  *float64 `json:"post_p95_ms,omitempty"`
	ReadyAvgMS *float64 `json:"ready_avg_ms,omitempty"`
	ReadyP50MS *float64 `json:"ready_p50_ms,omitempty"`
	ReadyP95MS *float64 `json:"ready_p95_ms,omitempty"`
}

// Aliases keep the report model readable while the runner remains target-operation based.
type Summary = TargetSummary

func SummarizeTarget(events []Event, planned, wallMS float64) TargetSummary {
	s := TargetSummary{Planned: int(planned)}
	var values []float64
	for _, e := range events {
		if e.Success {
			s.Success++
			values = append(values, e.DurationMS)
		} else {
			s.Failed++
		}
	}
	// 未派发请求没有 Event，不能把未执行数默认为零。
	s.NotExecuted = max(0, s.Planned-s.Success-s.Failed)
	if planned > 0 {
		s.SuccessRate = float64(s.Success) / planned
	}
	if wallMS > 0 {
		s.Throughput = float64(s.Success) / (wallMS / 1000)
	}
	if len(values) == 0 {
		return s
	}
	sort.Float64s(values)
	total := 0.0
	for _, v := range values {
		total += v
	}
	avg, min, max := total/float64(len(values)), values[0], values[len(values)-1]
	s.AvgMS = &avg
	s.MinMS = &min
	s.MaxMS = &max
	p50, p95, p99 := nearestRankTarget(values, 50), nearestRankTarget(values, 95), nearestRankTarget(values, 99)
	s.P50MS = &p50
	s.P95MS = &p95
	s.P99MS = &p99
	// G2 双指标：仅统计带 post_ms 样本的事件（create/restore/multi-image）。
	var postValues, readyValues []float64
	for _, e := range events {
		if e.Success && (e.PostMS > 0 || e.ReadyMS > 0) {
			postValues = append(postValues, e.PostMS)
			readyValues = append(readyValues, e.ReadyMS)
		}
	}
	if len(postValues) > 0 {
		sort.Float64s(postValues)
		postTotal := 0.0
		for _, v := range postValues {
			postTotal += v
		}
		postAvg := postTotal / float64(len(postValues))
		postP50 := nearestRankTarget(postValues, 50)
		postP95 := nearestRankTarget(postValues, 95)
		s.PostAvgMS, s.PostP50MS, s.PostP95MS = &postAvg, &postP50, &postP95
	}
	if len(readyValues) > 0 {
		sort.Float64s(readyValues)
		readyTotal := 0.0
		for _, v := range readyValues {
			readyTotal += v
		}
		readyAvg := readyTotal / float64(len(readyValues))
		readyP50 := nearestRankTarget(readyValues, 50)
		readyP95 := nearestRankTarget(readyValues, 95)
		s.ReadyAvgMS, s.ReadyP50MS, s.ReadyP95MS = &readyAvg, &readyP50, &readyP95
	}
	return s
}
func nearestRankTarget(values []float64, p int) float64 {
	i := (p*len(values) + 99) / 100
	if i < 1 {
		i = 1
	}
	return values[i-1]
}
