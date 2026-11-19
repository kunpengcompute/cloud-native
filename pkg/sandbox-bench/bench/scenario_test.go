package main

import (
	"context"
	"os"
	"slices"
	"testing"
	"time"
)

func TestBench2RegistersEightScenarios(t *testing.T) {
	names := []string{"create", "density", "snapshot", "restore", "rollback", "clone", "pause-resume", "multi-image"}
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

// G5：snapshot 场景结束后，MockClient 中的快照必须被全部删除（此前快照零清理）。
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
// 旧实现 List 全平台沙箱，他人实例会把 failed=0 的 run 判为失败（真机三次复现）。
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

// G4：慢 prepare（占满旧共享预算的大头）不得吃光 target 预算。
// 旧实现三段共享 60s：prepare 耗 5s 后 target 只剩残余。新实现 prepare 有独立预算，
// target 始终拿到满额 RequestBudget。
func TestSlowPrepareDoesNotConsumeTargetBudget(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Concurrency, cfg.Requests, cfg.Warmup, cfg.Rounds = 1, 1, 0, 1
	// 总预算 2s，prepare 独立吃掉 1.5s——旧共享模式下 target 只剩 0.5s。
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
