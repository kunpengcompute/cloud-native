package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

type ScenarioSpec struct {
	Name string
	Run  func(context.Context, Config, Client) (ScenarioResult, error)
}

type ScenarioResult struct {
	Scenario      string              `json:"scenario"`
	Rounds        []TargetRoundResult `json:"rounds"`
	Summary       TargetSummary       `json:"summary"`
	DeleteSummary TargetSummary       `json:"delete_summary,omitempty"`
	// S7：multi-image 的每镜像独立统计（正式轮成功事件按 Image 分组）。
	ImageSummaries []ImageSummary  `json:"image_summaries,omitempty"`
	Residuals      []string        `json:"residuals,omitempty"`
	Before         *NodeStat       `json:"before,omitempty"`
	After          *NodeStat       `json:"after,omitempty"`
	MemoryDelta    MemoryDeltaStat `json:"memory_delta"`
}

// ImageSummary 是单个镜像的独立延迟统计。
type ImageSummary struct {
	Image   string        `json:"image"`
	Summary TargetSummary `json:"summary"`
}

var scenarioRegistry = map[string]ScenarioSpec{}

type resourceLedger struct {
	mu  sync.Mutex
	ids map[string]struct{}
	// G5：快照独立台账。快照存储为 template，List 只列沙箱，不删则永久残留。
	snaps map[string]struct{}
}

func newLedger() *resourceLedger {
	return &resourceLedger{ids: make(map[string]struct{}), snaps: make(map[string]struct{})}
}
func (l *resourceLedger) Add(id string) {
	if id == "" {
		return
	}
	l.mu.Lock()
	l.ids[id] = struct{}{}
	l.mu.Unlock()
}
func (l *resourceLedger) AddSnapshot(id string) {
	if id == "" {
		return
	}
	l.mu.Lock()
	l.snaps[id] = struct{}{}
	l.mu.Unlock()
}
func (l *resourceLedger) snapshotCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.snaps)
}

// Owns 判断沙箱 ID 是否在本 run 台账内（G7）。
// 残留检查用它区分「本 run 创建但清理失败」与「外部沙箱」：
// 前者是真残留、计入退出码；后者是共享环境的他人实例，只提示不计失败。
// 注意 Cleanup 会清空台账，因此 Owns 必须在 Cleanup 之前调用，
// 或使用 Cleanup 前的快照（见 OwnedSnapshot / classifyResiduals）。
func (l *resourceLedger) Owns(id string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	_, ok := l.ids[id]
	return ok
}

// OwnedSnapshot 返回台账内全部沙箱 ID 的拷贝（G7）。
// 供 Cleanup 清空台账之后仍能判定「哪些 ID 是本 run 的」。
func (l *resourceLedger) OwnedSnapshot() map[string]struct{} {
	l.mu.Lock()
	defer l.mu.Unlock()
	snapshot := make(map[string]struct{}, len(l.ids))
	for id := range l.ids {
		snapshot[id] = struct{}{}
	}
	return snapshot
}

// classifyResiduals 按 run 台账把 List 结果分为真残留与外部沙箱（G7）。
// mustOwn 在 List 之前对本 run 已知 ID 做快照（Cleanup 已清空台账时，
// 由调用方传入预先收集的 ID 集合）；快照外的沙箱一律视为外部——
// 共享环境下他人实例不得污染退出码，真泄漏也不应被外部噪音淹没。
func classifyResiduals(refs []SandboxRef, owned func(string) bool) (residuals, external []string) {
	for _, ref := range refs {
		if owned == nil || owned(ref.ID) {
			residuals = append(residuals, ref.ID)
		} else {
			external = append(external, ref.ID)
		}
	}
	return residuals, external
}

// Cleanup 先删沙箱再删快照；对 paused 沙箱先 resume 唤醒再删（S2，对齐官方 connect-then-kill）。
// 删除顺序说明（137 实测教训）：rollback 的 checkpoint 快照被源沙箱持有 runtime ref
// （回滚后沙箱以快照为 backing），必须先删沙箱释放引用，快照才可删除；
// snapshot 场景的快照引用在创建后即释放，两种顺序均可，统一先沙箱后快照。
func (l *resourceLedger) Cleanup(ctx context.Context, client Client) []string {
	logger := loggerFromContext(ctx)
	l.mu.Lock()
	ids := make([]string, 0, len(l.ids))
	for id := range l.ids {
		ids = append(ids, id)
	}
	l.ids = make(map[string]struct{})
	snaps := make([]string, 0, len(l.snaps))
	for id := range l.snaps {
		snaps = append(snaps, id)
	}
	l.snaps = make(map[string]struct{})
	l.mu.Unlock()
	logger.Info("resource_cleanup_started", slog.Int("sandboxes", len(ids)), slog.Int("snapshots", len(snaps)))
	var residual []string
	for _, id := range ids {
		// S2：清理前查询状态，paused 沙箱先 resume 唤醒再删（对齐官方 connect-then-kill）。
		if state, err := client.Get(ctx, id); err == nil && strings.EqualFold(state.Status, "paused") {
			if err := client.Resume(ctx, id); err != nil {
				logger.Warn("resume_before_delete_failed", slog.String("sandbox_id", id), slog.Any("error", err))
			}
		}
		if err := client.Delete(ctx, id); err != nil {
			logger.Warn("resource_cleanup_failed", slog.String("sandbox_id", id), slog.Any("error", err))
			residual = append(residual, fmt.Sprintf("%s: %v", id, err))
		}
	}
	// G5：沙箱删除（引用释放）后再删快照。
	for _, id := range snaps {
		if err := client.DeleteSnapshot(ctx, id); err != nil {
			logger.Warn("snapshot_cleanup_failed", slog.String("snapshot_id", id), slog.Any("error", err))
			residual = append(residual, fmt.Sprintf("snapshot %s: %v", id, err))
		}
	}
	logger.Info("resource_cleanup_finished", slog.Int("sandboxes", len(ids)), slog.Int("snapshots", len(snaps)), slog.Int("residuals", len(residual)))
	return residual
}

type scenarioResources struct {
	mu        sync.Mutex
	primary   map[int]string
	snapshots map[int]SnapshotRef
	// G2 双指标暂存：seq → Create 的 post/ready 耗时（target 内写入，Event 填充用）。
	postMetrics map[int][2]float64
	// S7：seq → multi-image 的实际镜像 ID（per-image 统计分组键）。
	images map[int]string
}

func newResources() *scenarioResources {
	return &scenarioResources{primary: map[int]string{}, snapshots: map[int]SnapshotRef{}, postMetrics: map[int][2]float64{}, images: map[int]string{}}
}
func (r *scenarioResources) setPrimary(seq int, id string) {
	r.mu.Lock()
	r.primary[seq] = id
	r.mu.Unlock()
}
func (r *scenarioResources) primaryID(seq int) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.primary[seq]
}
func (r *scenarioResources) setSnapshot(seq int, s SnapshotRef) {
	r.mu.Lock()
	r.snapshots[seq] = s
	r.mu.Unlock()
}
func (r *scenarioResources) snapshot(seq int) SnapshotRef {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.snapshots[seq]
}
func (r *scenarioResources) setPostMetrics(seq int, postMS, readyMS float64) {
	r.mu.Lock()
	r.postMetrics[seq] = [2]float64{postMS, readyMS}
	r.mu.Unlock()
}
func (r *scenarioResources) takePostMetrics(seq int) (postMS, readyMS float64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	m, ok := r.postMetrics[seq]
	if !ok {
		return 0, 0
	}
	delete(r.postMetrics, seq)
	return m[0], m[1]
}
func (r *scenarioResources) setImage(seq int, image string) {
	r.mu.Lock()
	r.images[seq] = image
	r.mu.Unlock()
}
func (r *scenarioResources) takeImage(seq int) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	img, ok := r.images[seq]
	if !ok {
		return ""
	}
	delete(r.images, seq)
	return img
}

func init() {
	names := []string{"create", "snapshot", "restore", "rollback", "clone", "pause-resume", "multi-image"}
	for _, name := range names {
		n := name
		scenarioRegistry[name] = ScenarioSpec{Name: n, Run: func(ctx context.Context, cfg Config, client Client) (ScenarioResult, error) {
			return runScenarioByName(ctx, n, cfg, client)
		}}
	}
}

func RunScenario(ctx context.Context, cfg Config, client Client) (ScenarioResult, error) {
	spec, ok := scenarioRegistry[cfg.Scenario]
	if !ok {
		return ScenarioResult{}, fmt.Errorf("未知场景 %q", cfg.Scenario)
	}
	result, err := spec.Run(ctx, cfg, client)
	// 所有场景（包括 pause-resume 专用流程）共用同一套观测派生口径。
	result.MemoryDelta = calculateMemoryDelta(result.Before, result.After)
	loggerFromContext(ctx).Info("memory_delta", slog.Int("new_instances", result.MemoryDelta.NewInstances),
		slog.Any("per_instance_mib", result.MemoryDelta.PerInstanceMiB), slog.String("unavailable_reason", result.MemoryDelta.UnavailableReason))
	return result, err
}

// summarizeRoundElapsed 把正式测量轮的 wall/e2e 放入总汇总；warmup 不进入该总览。
func summarizeRoundElapsed(rounds []TargetRoundResult, summary *TargetSummary) {
	var e2eTotal float64
	e2eAvailable := true
	for _, round := range rounds {
		if round.Phase != PhaseMeasure {
			continue
		}
		summary.WallMS += round.WallMS
		if round.E2EMS == nil {
			e2eAvailable = false
			continue
		}
		e2eTotal += *round.E2EMS
	}
	if e2eAvailable {
		summary.E2EMS = &e2eTotal
	}
}

func runScenarioByName(ctx context.Context, name string, cfg Config, client Client) (result ScenarioResult, err error) {
	logger := loggerFromContext(ctx)
	started := time.Now()
	result = ScenarioResult{Scenario: name}
	logger.Info("scenario_started", slog.String("scenario", name))
	defer func() {
		logger.Info("scenario_finished", slog.String("scenario", name), slog.Duration("duration", time.Since(started)), slog.Int("failed", result.Summary.Failed), slog.Int("residuals", len(result.Residuals)), slog.Any("error", err))
	}()
	observer := NewObserver()
	before, err := observer.Observe(ctx, client)
	if err != nil {
		logger.Error("before_observation_failed", slog.Any("error", err))
		return result, err
	}
	result.Before = &before
	logger.Info("before_observation_completed", slog.Int("alive", before.AliveCount), slog.Float64("used_mb", before.UsedMB))
	planned := cfg.Requests
	if name == "pause-resume" {
		planned = cfg.Concurrency
	}
	if name == "multi-image" {
		ids, loadErr := loadImageIDs(cfg.ImagesFile)
		if loadErr != nil {
			logger.Error("image_list_load_failed", slog.String("path", cfg.ImagesFile), slog.Any("error", loadErr))
			return result, loadErr
		}
		cfg.imageIDs = ids
		planned = len(ids) * cfg.Replicas
	}
	ledger := newLedger()
	resources := newResources()
	if name == "pause-resume" {
		return runPauseResumeScenario(ctx, cfg, client, result, ledger, resources, planned)
	}
	allEvents := []Event{}
	var totalWall float64
	var deleteEvents []Event
	var deleteWall float64
	var deleteMu sync.Mutex
	runPhase := func(phase Phase) TargetRoundResult {
		// 删除吞吐分母按轮窗口计（最早删除开始 ~ 最晚删除结束）：
		// 逐请求累加会把并发重叠时间重复计入分母，低估并发删除速度。
		var delFirstStart, delLastEnd time.Time
		prepare := func(opCtx context.Context, seq int) error {
			return prepareResource(opCtx, name, cfg, client, seq, resources, ledger)
		}
		target := func(opCtx context.Context, seq int) error {
			return targetOperation(opCtx, name, cfg, client, seq, resources, ledger)
		}
		cleanup := func(opCtx context.Context, seq int) error {
			if name == "create" && cfg.Mode == "create-delete" {
				id := resources.primaryID(seq)
				if id == "" {
					// 创建未返回可用 ID 时不虚构一次成功删除。
					return nil
				}
				started := time.Now()
				err := client.Delete(opCtx, id)
				finished := time.Now()
				duration := float64(finished.Sub(started).Microseconds()) / 1000
				deleteMu.Lock()
				// warmup 删除仍执行，但不参与正式删除指标。
				if phase == PhaseMeasure {
					if delFirstStart.IsZero() || started.Before(delFirstStart) {
						delFirstStart = started
					}
					if delLastEnd.IsZero() || finished.After(delLastEnd) {
						delLastEnd = finished
					}
					deleteEvents = append(deleteEvents, Event{Seq: seq, Phase: phase, Success: err == nil, DurationMS: duration, Error: errorText(err)})
				}
				deleteMu.Unlock()
				return err
			}
			return nil
		}
		// G2：create/restore/multi-image 的 target 记录了 post/ready 双指标，注入 Event。
		// S7：multi-image 同时注入实际镜像 ID，供 per-image 统计分组。
		enrich := func(e Event) Event {
			if name == "create" || name == "multi-image" || name == "restore" {
				if postMS, readyMS := resources.takePostMetrics(e.Seq); postMS > 0 || readyMS > 0 {
					e.PostMS, e.ReadyMS = postMS, readyMS
				}
			}
			if name == "multi-image" {
				if img := resources.takeImage(e.Seq); img != "" {
					e.Image = img
				}
			}
			return e
		}
		round := runTargetRound(ctx, cfg, phase, planned, prepare, target, cleanup, enrich)
		round.Operation = name
		// 正式轮的删除窗口计入吞吐分母；warmup 轮不参与（窗口变量未采样，保持零值）。
		if phase == PhaseMeasure && !delFirstStart.IsZero() && delLastEnd.After(delFirstStart) {
			deleteWall += float64(delLastEnd.Sub(delFirstStart).Microseconds()) / 1000
		}
		return round
	}
	for i := 0; i < cfg.Warmup; i++ {
		round := runPhase(PhaseWarmup)
		result.Rounds = append(result.Rounds, round)
		result.Residuals = append(result.Residuals, ledger.Cleanup(ctx, client)...)
		resources = newResources()
	}
	for i := 0; i < cfg.Rounds; i++ {
		round := runPhase(PhaseMeasure)
		result.Rounds = append(result.Rounds, round)
		allEvents = append(allEvents, round.Events...)
		totalWall += round.WallMS
		// G6：源累积类场景正式轮之间也清场（对齐官方每轮 kill 全部源沙箱再重建），
		// 防止源沙箱跨轮累积导致后轮负载不同构。
		// 注意范围：create-only/multi-image 的保留实例是测量语义的一部分，
		// 不做轮间清理；create-delete 模式
		// 资源在请求内 cleanup 已删空，此处为幂等空操作。
		// wall/e2e 统计不受影响——清理在 round.WallMS 采样之后。
		if accumulatesSources(name) {
			result.Residuals = append(result.Residuals, ledger.Cleanup(ctx, client)...)
			resources = newResources()
		}
	}
	after, err := observer.Observe(ctx, client)
	// 收尾观测是辅助数据，失败不得阻断资源回收：观测失败也必须走台账清理，
	// 否则 create-only/multi-image 等场景的存活实例既不清理也不入残留列表。
	// Summary/删除汇总等测量统计在观测之前完成——观测失败时测量数据随 result 照常返回。
	observeErr := err
	if observeErr != nil {
		logger.Error("after_observation_failed", slog.Any("error", observeErr))
	} else {
		result.After = &after
		logger.Info("after_observation_completed", slog.Int("alive", after.AliveCount), slog.Float64("used_mb", after.UsedMB))
	}
	result.Summary = SummarizeTarget(allEvents, float64(cfg.Rounds*planned), totalWall)
	summarizeRoundElapsed(result.Rounds, &result.Summary)
	// S7：multi-image 的每镜像独立统计——聚合 P95 掩盖镜像差异（模板冷热/大小），
	// 分组后可直接回答"哪个镜像慢"。
	if name == "multi-image" {
		result.ImageSummaries = summarizeByImage(allEvents)
	}
	if len(deleteEvents) > 0 {
		result.DeleteSummary = SummarizeTarget(deleteEvents, float64(len(deleteEvents)), deleteWall)
	}
	// G7：Cleanup 会清空台账，先快照 owned 集合供残留分类使用。
	// parent ctx 可能已取消（观测失败常见诱因），清理用 WithoutCancel 的独立预算，
	// 否则清理请求会随已取消的 ctx 一并失败。
	ownedSnapshot := ledger.OwnedSnapshot()
	cleanupCtx, cleanupCancel := context.WithTimeout(context.WithoutCancel(ctx), cfg.CleanupBudget)
	failedIDs := ledger.Cleanup(cleanupCtx, client)
	cleanupCancel()
	if len(failedIDs) > 0 {
		logger.Warn("final_cleanup_failed", slog.Any("failed_ids", failedIDs))
		result.Residuals = append(result.Residuals, failedIDs...)
	}
	if refs, listErr := client.List(ctx); listErr != nil {
		logger.Warn("residual_list_failed", slog.Any("error", listErr))
		result.Residuals = append(result.Residuals, listErr.Error())
	} else {
		residuals, external := classifyResiduals(refs, func(id string) bool {
			_, ok := ownedSnapshot[id]
			return ok
		})
		result.Residuals = append(result.Residuals, residuals...)
		// G7：外部沙箱不属于本 run，只提示不计入退出码。
		for _, id := range external {
			logger.Info("external_sandbox_skipped", slog.String("sandbox_id", id), slog.String("reason", "非本 run 创建（共享环境他人实例），不计入残留"))
		}
	}
	logger.Info("scenario_summary", slog.Int("planned", result.Summary.Planned), slog.Int("success", result.Summary.Success), slog.Int("failed", result.Summary.Failed), slog.Float64("throughput_per_sec", result.Summary.Throughput))
	return result, observeErr
}

func errorText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// accumulatesSources 判断场景的 prepare 是否会在正式轮之间累积源沙箱。
// snapshot/rollback/clone/pause-resume/restore 每轮为每个 seq 新建源实例/恢复实例，
// 不清理则跨轮累积；create/multi-image 的保留实例是测量语义，不属于此类。
func accumulatesSources(name string) bool {
	switch name {
	case "snapshot", "rollback", "clone", "pause-resume", "restore":
		return true
	}
	return false
}

func runPauseResumeScenario(ctx context.Context, cfg Config, client Client, result ScenarioResult, ledger *resourceLedger, resources *scenarioResources, planned int) (ScenarioResult, error) {
	logger := loggerFromContext(ctx)
	var events []Event
	var wall float64
	for i := 0; i < cfg.Warmup; i++ {
		pause := runTargetRound(ctx, cfg, PhaseWarmup, planned, func(opCtx context.Context, seq int) error {
			return prepareResource(opCtx, "pause-resume", cfg, client, seq, resources, ledger)
		}, func(opCtx context.Context, seq int) error { return client.Pause(opCtx, resources.primaryID(seq)) }, func(context.Context, int) error { return nil }, nil)
		resume := runTargetRound(ctx, cfg, PhaseWarmup, planned, func(context.Context, int) error { return nil }, func(opCtx context.Context, seq int) error { return client.Resume(opCtx, resources.primaryID(seq)) }, func(context.Context, int) error { return nil }, nil)
		pause.Operation, resume.Operation = "pause", "resume"
		result.Rounds = append(result.Rounds, pause, resume)
		result.Residuals = append(result.Residuals, ledger.Cleanup(ctx, client)...)
		resources = newResources()
	}
	for i := 0; i < cfg.Rounds; i++ {
		pause := runTargetRound(ctx, cfg, PhaseMeasure, planned, func(opCtx context.Context, seq int) error {
			return prepareResource(opCtx, "pause-resume", cfg, client, seq, resources, ledger)
		}, func(opCtx context.Context, seq int) error { return client.Pause(opCtx, resources.primaryID(seq)) }, func(context.Context, int) error { return nil }, nil)
		resume := runTargetRound(ctx, cfg, PhaseMeasure, planned, func(context.Context, int) error { return nil }, func(opCtx context.Context, seq int) error { return client.Resume(opCtx, resources.primaryID(seq)) }, func(context.Context, int) error { return nil }, nil)
		pause.Operation, resume.Operation = "pause", "resume"
		result.Rounds = append(result.Rounds, pause, resume)
		events = append(events, pause.Events...)
		events = append(events, resume.Events...)
		wall += pause.WallMS + resume.WallMS
		// G6+S2：轮末清场，Cleanup 内部对 paused 沙箱先 resume 唤醒再删。
		result.Residuals = append(result.Residuals, ledger.Cleanup(ctx, client)...)
		resources = newResources()
	}
	after, err := NewObserver().Observe(ctx, client)
	if err != nil {
		logger.Error("after_observation_failed", slog.String("scenario", "pause-resume"), slog.Any("error", err))
		return result, err
	}
	result.After = &after
	logger.Info("after_observation_completed", slog.String("scenario", "pause-resume"), slog.Int("alive", after.AliveCount), slog.Float64("used_mb", after.UsedMB))
	// G7：Cleanup 会清空台账，先快照 owned 集合供残留分类使用。
	ownedSnapshot := ledger.OwnedSnapshot()
	result.Residuals = append(result.Residuals, ledger.Cleanup(ctx, client)...)
	if refs, e := client.List(ctx); e != nil {
		logger.Warn("residual_list_failed", slog.String("scenario", "pause-resume"), slog.Any("error", e))
		result.Residuals = append(result.Residuals, e.Error())
	} else {
		residuals, external := classifyResiduals(refs, func(id string) bool {
			_, ok := ownedSnapshot[id]
			return ok
		})
		result.Residuals = append(result.Residuals, residuals...)
		for _, id := range external {
			logger.Info("external_sandbox_skipped", slog.String("sandbox_id", id), slog.String("reason", "非本 run 创建（共享环境他人实例），不计入残留"))
		}
	}
	result.Summary = SummarizeTarget(events, float64(cfg.Rounds*planned*2), wall)
	summarizeRoundElapsed(result.Rounds, &result.Summary)
	logger.Info("scenario_summary", slog.String("scenario", "pause-resume"), slog.Int("planned", result.Summary.Planned), slog.Int("success", result.Summary.Success), slog.Int("failed", result.Summary.Failed), slog.Float64("throughput_per_sec", result.Summary.Throughput))
	return result, nil
}

func prepareResource(ctx context.Context, name string, cfg Config, client Client, seq int, r *scenarioResources, ledger *resourceLedger) error {
	switch name {
	case "create", "multi-image":
		return nil
	case "restore":
		return nil
	default:
		// G1：不再下发 timeout（TimeoutSeconds=0 时 HTTP 层省略该字段），服务端默认 TTL 优先。
		req := CreateRequest{Template: cfg.Template, Metadata: map[string]string{"run_id": fmt.Sprintf("bench2-%s-%d", name, seq)}}
		ref, err := client.Create(ctx, req)
		if err != nil {
			// G2/C1：POST 成功但轮询失败时 ref 已带 ID，入账防孤儿。
			if ref.ID != "" {
				ledger.Add(ref.ID)
			}
			return err
		}
		r.setPrimary(seq, ref.ID)
		ledger.Add(ref.ID)
		if _, err = client.Get(ctx, ref.ID); err != nil {
			return err
		}
		// S6：snapshot 的脏页写入在计时外（prepare 段，对齐官方 bench_snapshot_dirty——
		// 先写脏页、后单独计时快照）；rollback 的 dirty 在 target 内（计时内，
		// 对齐 bench_rollback_concurrency 的 rollback_one：run_code 与 rollback 同计时段）。
		if name == "snapshot" && cfg.DirtyMB > 0 {
			if err := writeDirtyPages(ctx, client, ref.ID, cfg.DirtyMB); err != nil {
				return err
			}
		}
		if name == "rollback" {
			snap, err := client.Snapshot(ctx, ref.ID, CreateRequest{})
			if err != nil {
				return err
			}
			r.setSnapshot(seq, snap)
			// G5：rollback 的 checkpoint 快照同样入台账，防止跨轮累积残留。
			ledger.AddSnapshot(snap.ID)
		}
		return nil
	}
}

func targetOperation(ctx context.Context, name string, cfg Config, client Client, seq int, r *scenarioResources, ledger *resourceLedger) error {
	switch name {
	case "create", "multi-image":
		template := cfg.Template
		if name == "multi-image" {
			template = cfg.imageIDs[(seq/cfg.Replicas)%len(cfg.imageIDs)]
			// S7：记录实际镜像，供 per-image 统计分组。
			r.setImage(seq, template)
		}
		// G1：不再下发 timeout/autoPause，请求体最小化。
		// G2/C1：Create 失败时 ref 里可能已有 ID（POST 成功、轮询失败），入账防孤儿。
		ref, err := client.Create(ctx, CreateRequest{Template: template, Metadata: map[string]string{"run_id": fmt.Sprintf("bench2-%s-%d", name, seq)}})
		if err != nil {
			if ref.ID != "" {
				ledger.Add(ref.ID)
			}
			return err
		}
		r.setPostMetrics(seq, ref.PostMS, ref.ReadyMS)
		r.setPrimary(seq, ref.ID)
		ledger.Add(ref.ID)
		return nil
	case "restore":
		// G1：不再下发 timeout/autoPause，请求体最小化。
		// G2/C1：Create 失败时 ref 里可能已有 ID（POST 成功、轮询失败），
		// 入账以便场景末清理，避免孤儿沙箱。
		ref, err := client.Create(ctx, CreateRequest{Template: cfg.SnapshotID})
		if err != nil {
			if ref.ID != "" {
				ledger.Add(ref.ID)
			}
			return err
		}
		r.setPostMetrics(seq, ref.PostMS, ref.ReadyMS)
		r.setPrimary(seq, ref.ID)
		ledger.Add(ref.ID)
		return nil
	case "snapshot":
		// S6：脏页写入已移至 prepare 段（计时外，对齐官方 bench_snapshot_dirty——
		// 先写脏页、后单独计时快照操作本体）。
		snap, err := client.Snapshot(ctx, r.primaryID(seq), CreateRequest{})
		if err != nil {
			return err
		}
		// G5：快照入台账，场景末/每轮末自动删除，不留残留。
		ledger.AddSnapshot(snap.ID)
		return nil
	case "rollback":
		// S6：脏页写入计入回滚计时（对齐官方 bench_rollback_concurrency.py——
		// rollback_one 中 run_code 与 rollback 在同一计时段内）。
		if cfg.DirtyMB > 0 {
			if err := writeDirtyPages(ctx, client, r.primaryID(seq), cfg.DirtyMB); err != nil {
				return err
			}
		}
		return client.Rollback(ctx, r.primaryID(seq), r.snapshot(seq))
	case "clone":
		// S4 双模式：composite（默认）对齐官方 SDK clone() = 快照→从快照创建；
		// endpoint 走原生 fork 端点（CubeSandbox ≤v0.7.3 无此端点）。
		if cfg.CloneMode == "endpoint" {
			ref, err := client.Fork(ctx, r.primaryID(seq))
			if err != nil {
				return err
			}
			ledger.Add(ref.ID)
			return nil
		}
		// composite 三步：① 源沙箱建临时快照 ② 以快照为模板创建克隆
		// ③ 克隆入账。临时快照同样入快照台账——清理阶段先删克隆沙箱
		// （释放引用）再删快照，与 stage3 的 130409 删除顺序教训一致。
		snap, err := client.Snapshot(ctx, r.primaryID(seq), CreateRequest{})
		if err != nil {
			return err
		}
		ledger.AddSnapshot(snap.ID)
		ref, err := client.Create(ctx, CreateRequest{Template: snap.ID, Metadata: map[string]string{"run_id": fmt.Sprintf("bench2-clone-%d", seq)}})
		if err != nil {
			// POST 成功但轮询失败时 ref 已带 ID，入账防孤儿（G2/C1）。
			if ref.ID != "" {
				ledger.Add(ref.ID)
			}
			return err
		}
		ledger.Add(ref.ID)
		return nil
	case "pause-resume":
		return client.Pause(ctx, r.primaryID(seq))
	default:
		return nil
	}
}

// writeDirtyPages 在沙箱内写入 dirtyMB MB 脏页到 /dev/shm/dirty（tmpfs 内存页），
// 对齐官方 bench 脚本的 run_code 写法。
func writeDirtyPages(ctx context.Context, client Client, sandboxID string, dirtyMB int) error {
	code := fmt.Sprintf("open('/dev/shm/dirty','wb').write(b'x' * %d)", dirtyMB*1024*1024)
	return client.RunCode(ctx, sandboxID, code)
}

// summarizeByImage 把正式测量轮的成功事件按镜像分组统计（S7）。
func summarizeByImage(events []Event) []ImageSummary {
	groups := map[string][]Event{}
	var order []string
	for _, e := range events {
		if e.Image == "" {
			continue
		}
		if _, ok := groups[e.Image]; !ok {
			order = append(order, e.Image)
		}
		groups[e.Image] = append(groups[e.Image], e)
	}
	sort.Strings(order)
	out := make([]ImageSummary, 0, len(order))
	for _, img := range order {
		evs := groups[img]
		s := SummarizeTarget(evs, float64(len(evs)), 0)
		out = append(out, ImageSummary{Image: img, Summary: s})
	}
	return out
}

func loadImageIDs(path string) ([]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, line := range splitNonEmpty(string(data)) {
		ids = append(ids, line)
	}
	if len(ids) == 0 {
		return nil, fmt.Errorf("images-file 没有镜像")
	}
	return ids, nil
}
func splitNonEmpty(s string) []string {
	var out []string
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			out = append(out, line)
		}
	}
	return out
}
