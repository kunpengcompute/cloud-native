package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"
)

// Config 保存一次 benchmark 运行的全部参数。
// 规格由模板决定，因此这里只接收模板 ID，不额外接收 vCPU/内存参数。
type Config struct {
	Scenario string
	Platform string
	APIURL   string
	APIKey   string
	// AuthHeader 是 API 密钥请求头名称：x-api-key（默认）/ x-e2b-api-key。
	// 部分非官方 E2B 兼容实现可能使用 X-E2B-API-Key；实测官方 E2B 云与多数
	// 兼容平台均认 X-API-Key，未显式传值时保持 x-api-key 默认行为。
	// 非法值在 Validate 中 fail-fast。
	AuthHeader     string
	Template       string
	Concurrency    int
	Requests       int
	Warmup         int
	Rounds         int
	RequestBudget  time.Duration
	PrepareBudget  time.Duration
	CleanupBudget  time.Duration
	StopOnFailure  bool
	Output         string
	MarkdownOutput string
	TargetAlive    int
	ImagesFile     string
	Replicas       int
	Mode           string
	// S4：clone 场景模式。composite（默认）= 快照→从快照创建，对齐官方 SDK 的
	// clone() 三步组合（v0.7.3 实测无原生 fork 端点）；endpoint = POST /fork，
	// 供有原生 fork 端点的平台使用。
	CloneMode     string
	DirtyMB       int
	SnapshotID    string
	MarkerPath    string
	SampleSeconds int
	LogLevel      string
	imageIDs      []string
	// explicitFlags 记录用户在命令行显式设置的参数名（S9）。
	// 场景校验用它区分「显式传了默认值」和「没传」——例如 multi-image
	// 显式传 --requests/--mode 是静默失效陷阱，必须报错而非忽略。
	explicitFlags map[string]bool
}

// DefaultConfig 返回轻量默认值，便于本地 Mock 冒烟运行。
func DefaultConfig() Config {
	return Config{
		Platform:      "mock",
		Concurrency:   10,
		Requests:      100,
		Warmup:        3,
		Rounds:        3,
		RequestBudget: 60 * time.Second,
		// G4 分段预算：prepare（源沙箱 Create+ready 轮询）与 cleanup 独立于 target 预算，
		// 避免慢 prepare 吃光 target 预算导致超时归因失真。
		PrepareBudget: 120 * time.Second,
		CleanupBudget: 60 * time.Second,
		TargetAlive:   100,
		Replicas:      2,
		Mode:          "create-delete",
		// S4：composite 为默认——官方 SDK 的 clone() 就是快照+创建组合，
		// 且 CubeSandbox（含 v0.7.3）无原生 fork 端点。
		CloneMode:     "composite",
		MarkerPath:    "/tmp/sandbox-bench-marker",
		SampleSeconds: 60,
		LogLevel:      "info",
	}
}

// ParseConfig 按 CLI > 环境变量 > 默认值的顺序装配配置。
func ParseConfig(args []string, getenv func(string) string) (Config, error) {
	if getenv == nil {
		getenv = os.Getenv
	}
	cfg := DefaultConfig()
	cfg.APIURL = getenv("E2B_API_URL")
	cfg.APIKey = getenv("E2B_API_KEY")
	cfg.Template = getenv("E2B_TEMPLATE_ID")

	fs := flag.NewFlagSet("sandbox-bench", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	fs.StringVar(&cfg.Scenario, "scenario", cfg.Scenario, "测试场景")
	fs.StringVar(&cfg.Scenario, "s", cfg.Scenario, "测试场景（短参数）")
	fs.StringVar(&cfg.Platform, "platform", cfg.Platform, "平台：mock/infra/agentenv/cubesandbox")
	fs.StringVar(&cfg.APIURL, "api-url", cfg.APIURL, "E2B API 地址")
	fs.StringVar(&cfg.APIKey, "api-key", cfg.APIKey, "E2B API 密钥")
	fs.StringVar(&cfg.AuthHeader, "auth-header", "x-api-key", "API 密钥请求头：x-api-key（默认）/ x-e2b-api-key（部分 E2B 兼容实现使用）")
	fs.StringVar(&cfg.Template, "template", cfg.Template, "模板 ID")
	fs.StringVar(&cfg.Template, "t", cfg.Template, "模板 ID（短参数）")
	fs.IntVar(&cfg.Concurrency, "concurrency", cfg.Concurrency, "最大并发请求数")
	fs.IntVar(&cfg.Concurrency, "c", cfg.Concurrency, "最大并发请求数（短参数）")
	fs.IntVar(&cfg.Requests, "requests", cfg.Requests, "每轮请求数")
	fs.IntVar(&cfg.Requests, "n", cfg.Requests, "每轮请求数（短参数）")
	fs.IntVar(&cfg.Warmup, "warmup", cfg.Warmup, "预热轮数")
	fs.IntVar(&cfg.Warmup, "w", cfg.Warmup, "预热轮数（短参数）")
	fs.IntVar(&cfg.Rounds, "rounds", cfg.Rounds, "正式轮数")
	fs.IntVar(&cfg.Rounds, "r", cfg.Rounds, "正式轮数（短参数）")
	fs.DurationVar(&cfg.RequestBudget, "request-budget", cfg.RequestBudget, "单请求 target 预算")
	fs.DurationVar(&cfg.PrepareBudget, "prepare-budget", cfg.PrepareBudget, "单请求 prepare 预算（源资源创建）")
	fs.DurationVar(&cfg.CleanupBudget, "cleanup-budget", cfg.CleanupBudget, "单请求 cleanup 预算")
	fs.BoolVar(&cfg.StopOnFailure, "stop-on-failure", cfg.StopOnFailure, "失败后停止派发")
	fs.StringVar(&cfg.Output, "output", cfg.Output, "JSON 报告路径")
	fs.StringVar(&cfg.MarkdownOutput, "markdown-output", cfg.MarkdownOutput, "Markdown 报告路径")
	fs.IntVar(&cfg.TargetAlive, "target-alive", cfg.TargetAlive, "密度场景目标存活数")
	fs.StringVar(&cfg.ImagesFile, "images-file", cfg.ImagesFile, "多镜像列表文件")
	fs.IntVar(&cfg.Replicas, "replicas", cfg.Replicas, "每个镜像副本数")
	fs.StringVar(&cfg.Mode, "mode", cfg.Mode, "create 场景模式")
	fs.StringVar(&cfg.CloneMode, "clone-mode", cfg.CloneMode, "clone 场景模式：composite（默认，官方 SDK 同款快照+创建组合）/ endpoint（原生 fork 端点）")
	fs.IntVar(&cfg.DirtyMB, "dirty-mb", cfg.DirtyMB, "快照前写入的脏页大小")
	fs.StringVar(&cfg.SnapshotID, "snapshot-id", cfg.SnapshotID, "恢复源快照 ID")
	fs.StringVar(&cfg.MarkerPath, "marker-path", cfg.MarkerPath, "验证对象路径")
	fs.IntVar(&cfg.SampleSeconds, "sample-seconds", cfg.SampleSeconds, "前后观测采样窗口秒数")
	fs.StringVar(&cfg.LogLevel, "log-level", cfg.LogLevel, "日志级别：debug/info/warn/error")
	if err := fs.Parse(args); err != nil {
		return Config{}, err
	}
	// S9：记录显式设置的 flag（含短参数归一到长名），供场景级校验
	// 区分「显式传了默认值」和「没传」。
	explicit := make(map[string]bool)
	fs.Visit(func(f *flag.Flag) {
		explicit[canonicalFlagName(f.Name)] = true
	})
	cfg.explicitFlags = explicit
	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// canonicalFlagName 把短参数归一到长参数名（-n → requests 等），
// 使场景校验对长短参数形式统一生效。
func canonicalFlagName(name string) string {
	shorts := map[string]string{
		"s": "scenario", "t": "template", "n": "requests",
		"c": "concurrency", "w": "warmup", "r": "rounds",
	}
	if long, ok := shorts[name]; ok {
		return long
	}
	return name
}

// Validate 做 fail-fast 参数检查，避免非法参数触发任何平台请求。
func (c Config) Validate() error {
	validScenarios := map[string]bool{
		"create": true, "density": true, "snapshot": true, "restore": true,
		"rollback": true, "clone": true, "pause-resume": true, "multi-image": true,
	}
	if !validScenarios[c.Scenario] {
		return errors.New("scenario 必须是 create、density、snapshot、restore、rollback、clone、pause-resume 或 multi-image")
	}
	if c.Platform != "mock" && c.Platform != "infra" && c.Platform != "agentenv" && c.Platform != "cubesandbox" {
		return fmt.Errorf("不支持的平台 %q", c.Platform)
	}
	if c.Mode != "create-delete" && c.Mode != "create-only" {
		return fmt.Errorf("mode 必须是 create-delete 或 create-only")
	}
	// S4：clone-mode fail-fast 校验。
	if c.CloneMode != "composite" && c.CloneMode != "endpoint" {
		return fmt.Errorf("clone-mode 必须是 composite 或 endpoint")
	}
	// 认证头 fail-fast 校验（x-api-key 默认 / x-e2b-api-key 供兼容实现使用）。
	if c.AuthHeader != "x-api-key" && c.AuthHeader != "x-e2b-api-key" {
		return fmt.Errorf("auth-header 必须是 x-api-key 或 x-e2b-api-key")
	}
	if c.Concurrency <= 0 || c.Requests <= 0 || c.Rounds <= 0 || c.Warmup < 0 {
		return errors.New("concurrency、requests、rounds 必须大于 0，warmup 不能小于 0")
	}
	if c.RequestBudget <= 0 {
		return errors.New("request-budget 必须大于 0")
	}
	if c.PrepareBudget <= 0 || c.CleanupBudget <= 0 {
		return errors.New("prepare-budget、cleanup-budget 必须大于 0")
	}
	if c.TargetAlive <= 0 || c.Replicas <= 0 || c.DirtyMB < 0 {
		return errors.New("target-alive、replicas 必须大于 0，dirty-mb 不能小于 0")
	}
	if c.SampleSeconds <= 0 {
		return errors.New("sample-seconds 必须大于 0")
	}
	if _, err := parseLogLevel(c.LogLevel); err != nil {
		return err
	}
	if c.Scenario == "restore" && strings.TrimSpace(c.SnapshotID) == "" {
		return errors.New("restore 场景需要 snapshot-id")
	}
	if c.Scenario == "multi-image" && strings.TrimSpace(c.ImagesFile) == "" {
		return errors.New("multi-image 场景需要 images-file")
	}
	// S9 静默失效拦截：这些参数在对应场景不参与任何逻辑，
	// 旧版静默忽略会让用户误以为生效（如 multi-image 传 --requests 50 实际只跑 镜像数×replicas）。
	if c.explicitFlags != nil {
		if c.Scenario == "multi-image" {
			if c.explicitFlags["requests"] {
				return errors.New("multi-image 场景不支持 --requests：每轮总量由 --images-file 的镜像数 × --replicas 决定")
			}
			if c.explicitFlags["mode"] {
				return errors.New("multi-image 场景不支持 --mode：本场景无 create-delete/create-only 之分，结束后统一清理")
			}
		}
		if c.Scenario == "pause-resume" && c.explicitFlags["requests"] {
			return errors.New("pause-resume 场景不支持 --requests：每轮并发数由 --concurrency 决定")
		}
		// clone 的 dirty 写入（S6 计划中的计时外口径）未实施——显式传 --dirty-mb
		// 属静默失效陷阱，直接报错而非忽略（同 S9 语义）。
		if c.Scenario == "clone" && c.explicitFlags["dirty-mb"] {
			return errors.New("clone 场景不支持 --dirty-mb：当前版本未实现克隆前的脏页写入，请使用 snapshot/rollback 场景")
		}
	}
	return nil
}
