package main

import (
	"context"
	"errors"
	"os"
	"slices"
	"testing"
	"time"
)

func TestBench2RegistersSevenScenarios(t *testing.T) {
	names := []string{"create", "snapshot", "restore", "rollback", "clone", "pause-resume", "multi-image"}
	for _, name := range names {
		if _, ok := scenarioRegistry[name]; !ok {
			t.Errorf("missing scenario %q", name)
		}
	}
}

func TestRunScenarioMockCompletes(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Scenario = "create"
	cfg.Requests, cfg.Warmup, cfg.Rounds, cfg.Concurrency = 1, 1, 1, 1
	result, err := RunScenario(context.Background(), cfg, NewMockClient())
	if err != nil {
		t.Fatalf("RunScenario() error = %v", err)
	}
	if result.Summary.Success != 1 || len(result.Rounds) != 2 {
		t.Fatalf("unexpected result: %+v", result)
	}
}

// recordingClient 包装 MockClient 记录方法调用序列（直接顺序调用，无需加锁）。
type recordingClient struct {
	Client
	called []string
}

func (c *recordingClient) record(name string) { c.called = append(c.called, name) }

func (c *recordingClient) Create(ctx context.Context, req CreateRequest) (SandboxRef, error) {
	c.record("Create")
	return c.Client.Create(ctx, req)
}

func (c *recordingClient) Get(ctx context.Context, id string) (SandboxState, error) {
	c.record("Get")
	return c.Client.Get(ctx, id)
}

func (c *recordingClient) RunCode(ctx context.Context, id, code string) error {
	c.record("RunCode")
	return c.Client.RunCode(ctx, id, code)
}

func (c *recordingClient) Snapshot(ctx context.Context, id string, req CreateRequest) (SnapshotRef, error) {
	c.record("Snapshot")
	return c.Client.Snapshot(ctx, id, req)
}

// 选项 A（S6 口径修正）：snapshot 的 dirty 写入必须在 prepare 段（计时外），
// target 段只剩快照本体——prepare 调用了 RunCode、target 不再调用。
func TestSnapshotDirtyWrittenInPrepareNotTarget(t *testing.T) {
	client := &recordingClient{Client: NewMockClient()}
	cfg := DefaultConfig()
	cfg.DirtyMB = 16
	r := newResources()
	ledger := newLedger()
	ctx := context.Background()

	if err := prepareResource(ctx, "snapshot", cfg, client, 0, r, ledger); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(client.called, "RunCode") {
		t.Fatalf("dirty write must happen in prepare phase (outside timing), calls = %v", client.called)
	}
	client.called = nil

	if err := targetOperation(ctx, "snapshot", cfg, client, 0, r, ledger); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(client.called, "RunCode") {
		t.Fatalf("target phase must not write dirty pages (timed section), calls = %v", client.called)
	}
	if !slices.Equal(client.called, []string{"Snapshot"}) {
		t.Fatalf("target phase must only Snapshot, calls = %v", client.called)
	}
}

// 反向：rollback 的 dirty 仍在 target 内（计时内，对齐官方 rollback_one）。
func TestRollbackDirtyStillWrittenInTarget(t *testing.T) {
	client := &recordingClient{Client: NewMockClient()}
	cfg := DefaultConfig()
	cfg.DirtyMB = 16
	r := newResources()
	ledger := newLedger()
	ctx := context.Background()

	if err := prepareResource(ctx, "rollback", cfg, client, 0, r, ledger); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(client.called, "RunCode") {
		t.Fatalf("rollback prepare must not write dirty pages, calls = %v", client.called)
	}
	if err := targetOperation(ctx, "rollback", cfg, client, 0, r, ledger); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(client.called, "RunCode") {
		t.Fatalf("rollback dirty write must stay in target (timed), calls = %v", client.called)
	}
}

// G5：snapshot 场景结束后，MockClient 中的快照必须被全部删除。
func TestSnapshotScenarioCleansUpSnapshots(t *testing.T) {
	client := NewMockClient()
	cfg := DefaultConfig()
	cfg.Scenario = "snapshot"
	cfg.Requests, cfg.Warmup, cfg.Rounds, cfg.Concurrency = 3, 1, 2, 3
	result, err := RunScenario(context.Background(), cfg, client)
	if err != nil {
		t.Fatal(err)
	}
	if result.Summary.Success != 6 {
		t.Fatalf("unexpected success count: %+v", result.Summary)
	}
	if n := len(client.snapshots); n != 0 {
		t.Fatalf("snapshots must all be cleaned up, but %d remain: %v", n, client.snapshots)
	}
	if n := len(client.sandboxes); n != 0 {
		t.Fatalf("source sandboxes must all be cleaned up, but %d remain: %v", n, client.sandboxes)
	}
}

// G7：残留检查按本 run 台账过滤——共享环境的他人沙箱不计入 Residuals/退出码。
func TestExternalSandboxDoesNotPolluteResiduals(t *testing.T) {
	client := NewMockClient()
	// 预置一个外部沙箱（模拟同事在共享平台上的实例）。
	client.mu.Lock()
	client.sandboxes["external-sb-1"] = SandboxState{ID: "external-sb-1", Status: "running", Ready: true, Template: "tpl-external"}
	client.mu.Unlock()

	cfg := DefaultConfig()
	cfg.Scenario = "create"
	cfg.Requests, cfg.Warmup, cfg.Rounds, cfg.Concurrency = 2, 0, 1, 2
	result, err := RunScenario(context.Background(), cfg, client)
	if err != nil {
		t.Fatal(err)
	}
	if result.Summary.Success != 2 {
		t.Fatalf("unexpected success: %+v", result.Summary)
	}
	// 外部沙箱不得计入 Residuals（本 run 清理完美时残留应为 0）。
	for _, r := range result.Residuals {
		if r == "external-sb-1" {
			t.Fatalf("external sandbox must not be counted as residual: %v", result.Residuals)
		}
	}
	// 外部沙箱应原样保留在 MockClient 中（bench2 不得删它）。
	if _, ok := client.sandboxes["external-sb-1"]; !ok {
		t.Fatal("external sandbox must survive (bench2 must not delete other people's sandboxes)")
	}
}

// G7 反向用例：本 run 台账内清理失败的沙箱（真残留）仍必须计入 Residuals。
func TestOwnedResidualStillReported(t *testing.T) {
	refs := []SandboxRef{
		{ID: "owned-1"},
		{ID: "external-1"},
		{ID: "owned-2"},
	}
	owned := map[string]struct{}{"owned-1": {}, "owned-2": {}}
	residuals, external := classifyResiduals(refs, func(id string) bool {
		_, ok := owned[id]
		return ok
	})
	if len(residuals) != 2 || len(external) != 1 {
		t.Fatalf("expect 2 residuals + 1 external, got residuals=%v external=%v", residuals, external)
	}
	for _, id := range []string{"owned-1", "owned-2"} {
		if !slices.Contains(residuals, id) {
			t.Errorf("residuals must contain %s: %v", id, residuals)
		}
	}
	if external[0] != "external-1" {
		t.Errorf("external must be exactly [external-1]: %v", external)
	}
	// owned 为 nil 时退化为旧行为（全部计入）——防御性约定。
	all, none := classifyResiduals(refs, nil)
	if len(all) != 3 || len(none) != 0 {
		t.Fatalf("nil owned must fall back to all-residual: %v %v", all, none)
	}
}

// G4：慢 prepare 不得吃光 target 预算。
// prepare 有独立预算，target 始终拿到满额 RequestBudget。
func TestSlowPrepareDoesNotConsumeTargetBudget(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Concurrency, cfg.Requests, cfg.Warmup, cfg.Rounds = 1, 1, 0, 1
	// prepare 预算 2s，独立吃掉 1.5s，target 仍拿满额 2s。
	cfg.PrepareBudget = 2 * time.Second
	cfg.RequestBudget = 2 * time.Second
	targetBudgetSeen := time.Duration(0)
	round := runTargetRound(context.Background(), cfg, PhaseMeasure, 1,
		func(ctx context.Context, _ int) error {
			// 慢 prepare：1.5s，在自己的 2s 预算内完成。
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(1500 * time.Millisecond):
			}
			return nil
		},
		func(ctx context.Context, _ int) error {
			// 记录 target 执行时刻其 ctx 的剩余预算。
			deadline, _ := ctx.Deadline()
			targetBudgetSeen = time.Until(deadline)
			// target 自己睡 1.2s：若与 prepare 共享 2s 预算（只剩 0.5s）必超时；
			// 独立预算下有 2s，稳稳完成。
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(1200 * time.Millisecond):
			}
			return nil
		},
		func(context.Context, int) error { return nil }, nil,
	)
	if round.Failed != 0 || round.OK != 1 {
		t.Fatalf("target must succeed under its own budget: ok=%d failed=%d", round.OK, round.Failed)
	}
	// target 开始时剩余预算应接近满额 2s（扣除调度开销），而不是共享模式的 0.5s。
	if targetBudgetSeen < 1500*time.Millisecond {
		t.Fatalf("target budget was consumed by prepare: only %v left (expect ~2s)", targetBudgetSeen)
	}
	if round.Events[0].TimedOut {
		t.Fatal("target must not be marked timed out")
	}
}

// S7：multi-image 的每镜像独立统计（含 dirty-mb=0 的 RunCode 不触发的回归）。
func TestMultiImagePerImageSummaries(t *testing.T) {
	tmp := t.TempDir()
	imagesFile := tmp + "/images.txt"
	if err := os.WriteFile(imagesFile, []byte("tpl-a\ntpl-b\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	client := NewMockClient()
	cfg := DefaultConfig()
	cfg.Scenario = "multi-image"
	cfg.ImagesFile = imagesFile
	cfg.Replicas, cfg.Warmup, cfg.Rounds, cfg.Concurrency = 2, 1, 1, 4
	result, err := RunScenario(context.Background(), cfg, client)
	if err != nil {
		t.Fatal(err)
	}
	if result.Summary.Success != 4 {
		t.Fatalf("unexpected success: %+v", result.Summary)
	}
	if len(result.ImageSummaries) != 2 {
		t.Fatalf("expect 2 image summaries, got %d: %+v", len(result.ImageSummaries), result.ImageSummaries)
	}
	for _, is := range result.ImageSummaries {
		if is.Summary.Success != 2 {
			t.Fatalf("image %s expect 2 successes, got %d", is.Image, is.Summary.Success)
		}
	}
}

// G6：snapshot 场景正式轮之间清场，源沙箱不得跨轮累积（Mock 下通过沙箱零残留验证）。
func TestSourceSandboxesDoNotAccumulateAcrossRounds(t *testing.T) {
	client := NewMockClient()
	cfg := DefaultConfig()
	cfg.Scenario = "rollback"
	cfg.Requests, cfg.Warmup, cfg.Rounds, cfg.Concurrency = 2, 1, 3, 2
	result, err := RunScenario(context.Background(), cfg, client)
	if err != nil {
		t.Fatal(err)
	}
	if result.Summary.Success != 6 {
		t.Fatalf("unexpected success count: %+v", result.Summary)
	}
	// rollback 的 checkpoint 快照也不得残留（G5）。
	if n := len(client.snapshots); n != 0 {
		t.Fatalf("checkpoint snapshots must all be cleaned up, but %d remain", n)
	}
	if n := len(client.sandboxes); n != 0 {
		t.Fatalf("source sandboxes must all be cleaned up, but %d remain", n)
	}
}

// restore 场景级回归：以快照为模板恢复（Create with snapshotID），
// 恢复出的沙箱结束后必须全部清理，且快照本身不被删除（源快照由外部管理）。
func TestRestoreScenarioCleansUpRestoredSandboxes(t *testing.T) {
	client := NewMockClient()
	// 预置一个外部源快照（模拟用户手工创建的恢复源）。
	client.mu.Lock()
	client.snapshots["snap-external-1"] = SnapshotRef{ID: "snap-external-1", SourceID: "src", CreatedAt: time.Now()}
	client.mu.Unlock()

	cfg := DefaultConfig()
	cfg.Scenario = "restore"
	cfg.SnapshotID = "snap-external-1"
	cfg.Requests, cfg.Warmup, cfg.Rounds, cfg.Concurrency = 2, 1, 2, 2
	result, err := RunScenario(context.Background(), cfg, client)
	if err != nil {
		t.Fatal(err)
	}
	if result.Summary.Success != 4 {
		t.Fatalf("unexpected success count: %+v", result.Summary)
	}
	if n := len(client.sandboxes); n != 0 {
		t.Fatalf("restored sandboxes must all be cleaned up, but %d remain: %v", n, client.sandboxes)
	}
	// 源快照必须原样存活——restore 只清理恢复出的沙箱，不清理源。
	if _, ok := client.snapshots["snap-external-1"]; !ok {
		t.Fatal("source snapshot must not be deleted by restore scenario")
	}
}

// S4：clone composite 模式（默认）——三步组合（快照→从快照创建→清理）。
// 临时快照入台账，结束后必须与克隆沙箱一起全部清理（130409 顺序：先沙箱后快照）。
func TestCloneCompositeCleansUpTempSnapshots(t *testing.T) {
	client := NewMockClient()
	cfg := DefaultConfig()
	cfg.Scenario = "clone"
	cfg.CloneMode = "composite"
	cfg.Requests, cfg.Warmup, cfg.Rounds, cfg.Concurrency = 2, 1, 2, 2
	result, err := RunScenario(context.Background(), cfg, client)
	if err != nil {
		t.Fatal(err)
	}
	if result.Summary.Success != 4 {
		t.Fatalf("unexpected success: %+v", result.Summary)
	}
	if n := len(client.snapshots); n != 0 {
		t.Fatalf("temp snapshots must all be cleaned up, but %d remain: %v", n, client.snapshots)
	}
	if n := len(client.sandboxes); n != 0 {
		t.Fatalf("sandboxes (source+clone) must all be cleaned up, but %d remain: %v", n, client.sandboxes)
	}
}

// S4：clone endpoint 模式保留——Mock 的 Fork 走原生端点路径，仍能完整跑通并清理。
func TestCloneEndpointModeStillWorks(t *testing.T) {
	client := NewMockClient()
	cfg := DefaultConfig()
	cfg.Scenario = "clone"
	cfg.CloneMode = "endpoint"
	cfg.Requests, cfg.Warmup, cfg.Rounds, cfg.Concurrency = 2, 0, 1, 2
	result, err := RunScenario(context.Background(), cfg, client)
	if err != nil {
		t.Fatal(err)
	}
	if result.Summary.Success != 2 {
		t.Fatalf("unexpected success: %+v", result.Summary)
	}
	if n := len(client.sandboxes); n != 0 {
		t.Fatalf("sandboxes must all be cleaned up, but %d remain: %v", n, client.sandboxes)
	}
	// endpoint 模式不产生快照，快照账本应始终为空。
	if n := len(client.snapshots); n != 0 {
		t.Fatalf("endpoint mode must not create snapshots, but %d remain: %v", n, client.snapshots)
	}
}

// 意见 1（cleanup 预算独立）：target 耗时超过 CleanupBudget 时不得侵占清理预算。
// cleanup 预算从清理实际开始时计，target 睡 80ms 后清理仍拿到满额 30ms 预算，事件保持成功。
func TestTargetDurationDoesNotConsumeCleanupBudget(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Concurrency, cfg.Requests, cfg.Warmup, cfg.Rounds = 1, 1, 0, 1
	cfg.CleanupBudget = 30 * time.Millisecond
	round := runTargetRound(context.Background(), cfg, PhaseMeasure, 1,
		func(context.Context, int) error { return nil },
		func(ctx context.Context, _ int) error {
			// target 睡 80ms：超过 CleanupBudget（30ms），但在自己的 60s 预算内成功。
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(80 * time.Millisecond):
			}
			return nil
		},
		func(ctx context.Context, _ int) error {
			// 清理一进来就检查剩余预算：应仍有接近满额的 30ms。
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return nil
		}, nil,
	)
	if round.Failed != 0 || round.OK != 1 {
		t.Fatalf("cleanup budget must not be consumed by target: ok=%d failed=%d", round.OK, round.Failed)
	}
	if round.Events[0].Error != "" {
		t.Fatalf("event must stay successful, error=%q", round.Events[0].Error)
	}
}

// 意见 3（删除吞吐口径）：并发删除的吞吐分母取轮窗口（最早开始~最晚结束），
// 而非逐请求耗时累加——并发重叠时间不得重复计入分母。
type slowDeleteClient struct {
	Client
}

func (c *slowDeleteClient) Delete(ctx context.Context, id string) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(40 * time.Millisecond):
	}
	return c.Client.Delete(ctx, id)
}

func TestDeleteThroughputUsesRoundWindow(t *testing.T) {
	client := &slowDeleteClient{Client: NewMockClient()}
	cfg := DefaultConfig()
	cfg.Scenario = "create"
	cfg.Mode = "create-delete"
	// 并发 2、每轮 2 请求：两个删除同时开始、各约 40ms（窗口 ≈ 40ms）。
	// 旧口径分母 = 40+40 = 80ms，吞吐减半；新口径分母 ≈ 40ms。
	cfg.Requests, cfg.Warmup, cfg.Rounds, cfg.Concurrency = 2, 0, 1, 2
	result, err := RunScenario(context.Background(), cfg, client)
	if err != nil {
		t.Fatal(err)
	}
	if result.DeleteSummary.Planned == 0 || result.DeleteSummary.Success != 2 {
		t.Fatalf("unexpected delete summary: %+v", result.DeleteSummary)
	}
	// 单请求时延仍为逐请求耗时（~40ms 量级），分位数口径不变。
	if result.DeleteSummary.AvgMS == nil || *result.DeleteSummary.AvgMS < 30 {
		t.Fatalf("per-request delete latency must stay ~40ms, avg=%v", result.DeleteSummary.AvgMS)
	}
	// 吞吐分母必须是轮窗口（~40ms → 吞吐 ≈ 50/s），旧累加口径分母 ~80ms（吞吐 ≈ 25/s）。
	if result.DeleteSummary.Throughput < 30 {
		t.Fatalf("throughput must use round window (~40ms denominator, ~50/s), got %v", result.DeleteSummary.Throughput)
	}
}

// 意见 2（收尾观测失败不阻断清理）：观测 List 报错时，台账清理仍须执行，
// 清理失败的实例写入 Residuals，且观测错误照常返回。
type listErrWrapper struct {
	Client
	calls int
}

// 仅收尾观测（第二次 List）失败：第一次是场景开跑前的 before 观测，必须放行。
func (w *listErrWrapper) List(ctx context.Context) ([]SandboxRef, error) {
	w.calls++
	if w.calls >= 2 {
		return nil, errors.New("list unavailable")
	}
	return w.Client.List(ctx)
}

func TestObserveFailureStillRunsLedgerCleanup(t *testing.T) {
	inner := NewMockClient()
	wrapped := &listErrWrapper{Client: inner}
	cfg := DefaultConfig()
	cfg.Scenario = "create"
	cfg.Mode = "create-only"
	cfg.Requests, cfg.Warmup, cfg.Rounds, cfg.Concurrency = 1, 0, 1, 1
	result, err := RunScenario(context.Background(), cfg, wrapped)
	// 观测错误必须照常返回（不吞掉）。
	if err == nil {
		t.Fatal("observe error must be returned")
	}
	// create-only 的实例在观测失败时也必须被台账清理（而非留在平台上）。
	if n := len(inner.sandboxes); n != 0 {
		t.Fatalf("ledger cleanup must run despite observe failure, %d sandboxes remain: %v", n, inner.sandboxes)
	}
	// result 仍要返回（含已完成的测量数据），供上层写报告。
	if result.Summary.Success != 1 {
		t.Fatalf("measurement data must survive observe failure: %+v", result.Summary)
	}
}
