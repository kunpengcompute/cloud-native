package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sort"
	"sync"
	"time"
)

// Operation 是能力探测和场景声明共用的操作名。
type Operation string

const (
	OpCreate   Operation = "create"
	OpGet      Operation = "get"
	OpList     Operation = "list"
	OpDelete   Operation = "delete"
	OpPause    Operation = "pause"
	OpResume   Operation = "resume"
	OpSnapshot Operation = "snapshot"
	OpRollback Operation = "rollback"
	OpFork     Operation = "fork"
	// S6：run_code 能力（dirty-mb 脏页写入）。
	OpRunCode Operation = "run_code"
)

// ErrUnsupported 表示平台不支持该操作（如 E2B 无 run_code）。
var ErrUnsupported = errors.New("平台不支持该操作")

var allOperations = []Operation{
	OpCreate, OpGet, OpList, OpDelete, OpPause, OpResume, OpSnapshot, OpRollback, OpFork, OpRunCode,
}

// CreateRequest 是统一创建请求。TimeoutSeconds、AutoPause 和 Metadata 对应设计合同中的防护字段。
type CreateRequest struct {
	Template       string
	TimeoutSeconds int
	AutoPause      bool
	Metadata       map[string]string
}

type SandboxRef struct {
	ID       string `json:"id"`
	Template string `json:"template,omitempty"`
	Status   string `json:"status,omitempty"`
	// G2 双指标：PostMS 是 POST /sandboxes 的纯 HTTP 耗时（对齐官方 cube-bench 口径）；
	// ReadyMS 是创建后轮询至 ready 的耗时。仅 HTTPClient 填充，MockClient 为零。
	PostMS  float64 `json:"post_ms,omitempty"`
	ReadyMS float64 `json:"ready_ms,omitempty"`
}

type SandboxState struct {
	ID       string `json:"id"`
	Status   string `json:"status"`
	Ready    bool   `json:"ready"`
	Template string `json:"template,omitempty"`
}

type SnapshotRef struct {
	ID        string    `json:"id"`
	SourceID  string    `json:"source_id"`
	CreatedAt time.Time `json:"created_at"`
}

// Client 是场景层唯一依赖的 API 契约；真实平台差异不得泄漏到场景文件。
type Client interface {
	Create(context.Context, CreateRequest) (SandboxRef, error)
	Get(context.Context, string) (SandboxState, error)
	List(context.Context) ([]SandboxRef, error)
	Delete(context.Context, string) error
	Pause(context.Context, string) error
	Resume(context.Context, string) error
	Snapshot(context.Context, string, CreateRequest) (SnapshotRef, error)
	// G5：删除快照。快照存储为 template，走 DELETE /templates/{id}（对齐官方 SDK）。
	DeleteSnapshot(context.Context, string) error
	// S6：在沙箱内执行代码（dirty-mb 脏页写入依赖此接口）。
	// 支持的平台走 execute 端点；不支持时返回 ErrUnsupported。
	RunCode(context.Context, string, string) error
	Rollback(context.Context, string, SnapshotRef) error
	Fork(context.Context, string) (SandboxRef, error)
	Capabilities() CapabilitySet
}

// CapabilitySet 保存一次探测得到的能力和证据文本。
type CapabilitySet struct {
	Supported map[Operation]bool   `json:"supported"`
	Evidence  map[Operation]string `json:"evidence,omitempty"`
}

func (c CapabilitySet) Supports(op Operation) bool {
	return c.Supported != nil && c.Supported[op]
}

func allCapabilities(evidence string) CapabilitySet {
	supported := make(map[Operation]bool, len(allOperations))
	evidenceByOp := make(map[Operation]string, len(allOperations))
	for _, op := range allOperations {
		supported[op] = true
		evidenceByOp[op] = evidence
	}
	return CapabilitySet{Supported: supported, Evidence: evidenceByOp}
}

// MockClient 为离线测试提供确定性、线程安全的沙箱状态机。
type MockClient struct {
	mu        sync.Mutex
	nextID    int
	nextSnap  int
	sandboxes map[string]SandboxState
	snapshots map[string]SnapshotRef
}

func NewMockClient() *MockClient {
	return &MockClient{
		sandboxes: make(map[string]SandboxState),
		snapshots: make(map[string]SnapshotRef),
	}
}

func (m *MockClient) Create(ctx context.Context, req CreateRequest) (SandboxRef, error) {
	if err := ctx.Err(); err != nil {
		return SandboxRef{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.nextID++
	id := fmt.Sprintf("mock-sandbox-%d", m.nextID)
	m.sandboxes[id] = SandboxState{ID: id, Status: "running", Ready: true, Template: req.Template}
	return SandboxRef{ID: id, Template: req.Template, Status: "running"}, nil
}

func (m *MockClient) Get(ctx context.Context, id string) (SandboxState, error) {
	if err := ctx.Err(); err != nil {
		return SandboxState{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	state, ok := m.sandboxes[id]
	if !ok {
		return SandboxState{}, fmt.Errorf("sandbox %q 不存在", id)
	}
	return state, nil
}

func (m *MockClient) List(ctx context.Context) ([]SandboxRef, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	refs := make([]SandboxRef, 0, len(m.sandboxes))
	for _, state := range m.sandboxes {
		refs = append(refs, SandboxRef{ID: state.ID, Template: state.Template, Status: state.Status})
	}
	sort.Slice(refs, func(i, j int) bool { return refs[i].ID < refs[j].ID })
	return refs, nil
}

func (m *MockClient) Delete(ctx context.Context, id string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.sandboxes, id)
	return nil
}

func (m *MockClient) Pause(ctx context.Context, id string) error {
	return m.setStatus(ctx, id, "paused", true)
}

func (m *MockClient) Resume(ctx context.Context, id string) error {
	return m.setStatus(ctx, id, "running", true)
}

func (m *MockClient) setStatus(ctx context.Context, id, status string, ready bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	state, ok := m.sandboxes[id]
	if !ok {
		return fmt.Errorf("sandbox %q 不存在", id)
	}
	state.Status, state.Ready = status, ready
	m.sandboxes[id] = state
	return nil
}

func (m *MockClient) Snapshot(ctx context.Context, id string, _ CreateRequest) (SnapshotRef, error) {
	if _, err := m.Get(ctx, id); err != nil {
		return SnapshotRef{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.nextSnap++
	snapshot := SnapshotRef{ID: fmt.Sprintf("mock-snapshot-%d", m.nextSnap), SourceID: id, CreatedAt: time.Now()}
	m.snapshots[snapshot.ID] = snapshot
	return snapshot, nil
}

func (m *MockClient) DeleteSnapshot(ctx context.Context, id string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.snapshots[id]; !ok {
		// 快照不存在时按幂等成功处理（与沙箱 Delete 语义一致）。
		return nil
	}
	delete(m.snapshots, id)
	return nil
}

func (m *MockClient) RunCode(ctx context.Context, id, _ string) error {
	if _, err := m.Get(ctx, id); err != nil {
		return err
	}
	return nil
}

func (m *MockClient) Rollback(ctx context.Context, id string, snapshot SnapshotRef) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.sandboxes[id]; !ok {
		return fmt.Errorf("sandbox %q 不存在", id)
	}
	if _, ok := m.snapshots[snapshot.ID]; !ok {
		return fmt.Errorf("snapshot %q 不存在", snapshot.ID)
	}
	return nil
}

func (m *MockClient) Fork(ctx context.Context, id string) (SandboxRef, error) {
	state, err := m.Get(ctx, id)
	if err != nil {
		return SandboxRef{}, err
	}
	return m.Create(ctx, CreateRequest{Template: state.Template})
}

func (m *MockClient) Capabilities() CapabilitySet {
	return allCapabilities("mock state machine")
}

func NewClient(platform string) (Client, error) {
	if platform == "mock" {
		return NewMockClient(), nil
	}
	cfg := DefaultConfig()
	cfg.Platform = platform
	cfg.APIURL = os.Getenv("E2B_API_URL")
	cfg.APIKey = os.Getenv("E2B_API_KEY")
	return NewConfiguredClient(cfg)
}
