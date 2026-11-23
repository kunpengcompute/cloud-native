package main

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"
)

type Phase string

const (
	PhaseWarmup  Phase = "warmup"
	PhaseMeasure Phase = "measure"
)

type Event struct {
	Seq        int     `json:"seq"`
	Phase      Phase   `json:"phase"`
	Success    bool    `json:"success"`
	TimedOut   bool    `json:"timed_out"`
	DurationMS float64 `json:"duration_ms"`
	Error      string  `json:"error,omitempty"`
	// G2 双指标（仅 create/restore/multi-image 的 target 填充）：
	// PostMS = POST 纯 HTTP 耗时（对齐官方 cube-bench）；ReadyMS = ready 轮询耗时。
	// DurationMS = PostMS + ReadyMS（全口径）。
	PostMS  float64 `json:"post_ms,omitempty"`
	ReadyMS float64 `json:"ready_ms,omitempty"`
	// S7：multi-image 场景的实际镜像 ID（per-image 统计的分组键）。
	Image string `json:"image,omitempty"`
}

type TargetRoundResult struct {
	Operation   string  `json:"operation,omitempty"`
	Phase       Phase   `json:"phase"`
	Planned     int     `json:"planned"`
	OK          int     `json:"ok"`
	Failed      int     `json:"failed"`
	NotExecuted int     `json:"not_executed"`
	WallMS      float64 `json:"wall_ms"`
	// E2EMS 是首个 target 开始到最后 target 返回的时间窗；没有 target 时为 null。
	E2EMS  *float64 `json:"e2e_ms"`
	Events []Event  `json:"events"`
}

type RoundResult = TargetRoundResult

// runTargetRound 只测 target 闭包；prepare 在计时外执行，符合 Cube benchmark 的窄操作口径。
// enrich（可选）在 Event 构造后调用，用于补充 target 层的派生指标（如 G2 双指标）。
func runTargetRound(parent context.Context, cfg Config, phase Phase, planned int,
	prepare func(context.Context, int) error,
	target func(context.Context, int) error,
	cleanup func(context.Context, int) error,
	enrich func(Event) Event,
) TargetRoundResult {
	result := TargetRoundResult{Phase: phase, Planned: planned}
	logger := loggerFromContext(parent)
	logger.Info("round_started", slog.String("phase", string(phase)), slog.Int("planned", planned), slog.Int("concurrency", cfg.Concurrency))
	if planned <= 0 {
		logger.Warn("round_skipped", slog.String("phase", string(phase)), slog.String("reason", "no planned requests"))
		return result
	}
	startWall := time.Now()
	sem := make(chan struct{}, cfg.Concurrency)
	events := make(chan Event, planned)
	var wg sync.WaitGroup
	var mu sync.Mutex
	var firstTargetStart, lastTargetEnd time.Time
	stopped := false
	for seq := 0; seq < planned; seq++ {
		mu.Lock()
		stop := stopped
		mu.Unlock()
		if stop {
			result.NotExecuted = planned - seq
			logger.Warn("requests_not_executed", slog.String("phase", string(phase)), slog.Int("from_seq", seq), slog.Int("count", result.NotExecuted), slog.String("reason", "stop_on_failure"))
			break
		}
		sem <- struct{}{}
		mu.Lock()
		if stopped {
			mu.Unlock()
			<-sem
			result.NotExecuted = planned - seq
			logger.Warn("requests_not_executed", slog.String("phase", string(phase)), slog.Int("from_seq", seq), slog.Int("count", result.NotExecuted), slog.String("reason", "stop_on_failure"))
			break
		}
		mu.Unlock()
		wg.Add(1)
		go func(seq int) {
			defer wg.Done()
			defer func() { <-sem }()
			// G4 分段预算：prepare / target / cleanup 各自独立预算，
			// 防止慢 prepare（源沙箱 Create+轮询 30s+）吃光 target 预算、
			// 超时被误记到 target 头上（timed_out 归因失真）。
			// targetCtx 在 prepare 成功后才创建——target 预算从 target 开始起算，
			// 不被 prepare 消耗。
			prepareCtx, prepareCancel := context.WithTimeout(parent, cfg.PrepareBudget)
			logger.Debug("request_started", slog.String("phase", string(phase)), slog.Int("seq", seq), slog.Duration("target_budget", cfg.RequestBudget), slog.Duration("prepare_budget", cfg.PrepareBudget), slog.Duration("cleanup_budget", cfg.CleanupBudget))
			if err := prepare(prepareCtx, seq); err != nil {
				prepareCancel()
				logger.Warn("request_prepare_failed", slog.String("phase", string(phase)), slog.Int("seq", seq), slog.Any("error", err))
				events <- Event{Seq: seq, Phase: phase, Error: err.Error()}
				mu.Lock()
				if cfg.StopOnFailure {
					stopped = true
				}
				mu.Unlock()
				return
			}
			prepareCancel()
			targetCtx, targetCancel := context.WithTimeout(parent, cfg.RequestBudget)
			defer targetCancel()
			started := time.Now()
			err := target(targetCtx, seq)
			finished := time.Now()
			duration := finished.Sub(started)
			// 在 target 返回后合并单调时钟边界，锁等待不进入单请求耗时。
			// 并发下完成顺序不等于开始顺序，必须分别取最早和最晚时间。
			mu.Lock()
			if firstTargetStart.IsZero() || started.Before(firstTargetStart) {
				firstTargetStart = started
			}
			if lastTargetEnd.IsZero() || finished.After(lastTargetEnd) {
				lastTargetEnd = finished
			}
			mu.Unlock()
			// 仅 target 段截止时间超时记为 timed_out；手动取消等其他错误不计入超时。
			timedOut := false
			if ctxErr := targetCtx.Err(); ctxErr != nil {
				timedOut = errors.Is(ctxErr, context.DeadlineExceeded)
			}
			event := Event{Seq: seq, Phase: phase, Success: err == nil, TimedOut: timedOut, DurationMS: float64(duration.Microseconds()) / 1000}
			if enrich != nil {
				event = enrich(event)
			}
			if err != nil {
				event.Error = err.Error()
				logger.Warn("request_target_failed", slog.String("phase", string(phase)), slog.Int("seq", seq), slog.Duration("duration", duration), slog.Bool("timed_out", timedOut), slog.Any("error", err))
				mu.Lock()
				if cfg.StopOnFailure {
					stopped = true
				}
				mu.Unlock()
			}
			// cleanup 预算从 cleanup 实际开始时计：若在 target 前创建，
			// target 耗时会侵占清理预算，导致 target 成功后清理一进来就超时。
			cleanupCtx, cleanupCancel := context.WithTimeout(parent, cfg.CleanupBudget)
			cleanupErr := cleanup(cleanupCtx, seq)
			cleanupCancel()
			if cleanupErr != nil && event.Success {
				logger.Warn("request_cleanup_failed", slog.String("phase", string(phase)), slog.Int("seq", seq), slog.Any("error", cleanupErr))
				event.Success = false
				event.Error = cleanupErr.Error()
			}
			if event.Success {
				logger.Debug("request_completed", slog.String("phase", string(phase)), slog.Int("seq", seq), slog.Duration("duration", duration))
			} else if err == nil {
				logger.Warn("request_completed_with_error", slog.String("phase", string(phase)), slog.Int("seq", seq), slog.Duration("duration", duration), slog.String("error", event.Error))
			}
			events <- event
		}(seq)
	}
	wg.Wait()
	close(events)
	for event := range events {
		result.Events = append(result.Events, event)
		if event.Success {
			result.OK++
		} else {
			result.Failed++
		}
	}
	result.WallMS = float64(time.Since(startWall).Microseconds()) / 1000
	if !firstTargetStart.IsZero() {
		e2eMS := float64(lastTargetEnd.Sub(firstTargetStart).Microseconds()) / 1000
		result.E2EMS = &e2eMS
	}
	logger.Debug("round_e2e", slog.Any("e2e_ms", result.E2EMS))
	logger.Info("round_finished", slog.String("phase", string(phase)), slog.Int("planned", result.Planned), slog.Int("ok", result.OK), slog.Int("failed", result.Failed), slog.Int("not_executed", result.NotExecuted), slog.Float64("wall_ms", result.WallMS))
	return result
}
