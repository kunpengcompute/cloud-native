package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const defaultPollInterval = time.Second

// HTTPError 保留平台返回的状态码和错误正文，便于报告定位 404/409/401 等问题。
type HTTPError struct {
	Platform   string
	Method     string
	Path       string
	StatusCode int
	Body       string
}

func (e *HTTPError) Error() string {
	if e.Body == "" {
		return fmt.Sprintf("%s %s: HTTP %d", e.Method, e.Path, e.StatusCode)
	}
	return fmt.Sprintf("%s %s: HTTP %d: %s", e.Method, e.Path, e.StatusCode, e.Body)
}

// HTTPClient 实现三套 E2B 兼容 API 的公共 HTTP 操作。
// 平台名称仅用于错误上下文；不在客户端内按平台猜测能力。
type HTTPClient struct {
	platform string
	baseURL  string
	apiKey   string
	// authHeader 是 API 密钥请求头名称：x-api-key（默认，官方 E2B 云与多数
	// 兼容平台使用）或 x-e2b-api-key（部分 E2B 兼容实现使用）。
	// 两处注入点：控制面 doJSON、数据面 RunCode。
	authHeader string
	http       *http.Client
	// executeBaseURL 是数据面（RunCode）端点地址。
	// CubeSandbox 数据面走 80 端口的 CubeProxy（Host 头虚拟域名路由），
	// 控制面 API 走 baseURL（如 3000 端口 cube-api，对 /execute 无路由）。
	// 空串表示未配置，RunCode 时按需推导。
	executeBaseURL string
	// G3：knownIDs 记录本客户端创建过的沙箱，用于区分 Delete 404 的两种语义：
	// 在账 ID 的 404 = 服务端已先行回收（幂等成功）；不在账 ID 的 404 = 从未存在/打错环境（报错）。
	knownMu sync.Mutex
	known   map[string]bool
}

// authHeaderName 归一认证头名称：空串/未识别值回退 x-api-key（默认，向后兼容）；
// x-e2b-api-key 供部分使用 X-E2B-API-Key 头的 E2B 兼容实现切换。
func authHeaderName(v string) string {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "x-e2b-api-key":
		return "X-E2B-API-Key"
	default:
		return "X-API-Key"
	}
}

func NewHTTPClient(cfg Config) (*HTTPClient, error) {
	if strings.TrimSpace(cfg.APIURL) == "" {
		return nil, errors.New("真实平台需要 api-url 或 E2B_API_URL")
	}
	baseURL := strings.TrimRight(strings.TrimSpace(cfg.APIURL), "/")
	if _, err := url.ParseRequestURI(baseURL); err != nil {
		return nil, fmt.Errorf("无效的 api-url: %w", err)
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.MaxConnsPerHost = 256
	transport.MaxIdleConnsPerHost = 256
	transport.MaxIdleConns = 256
	return &HTTPClient{
		platform:       cfg.Platform,
		baseURL:        baseURL,
		apiKey:         cfg.APIKey,
		authHeader:     authHeaderName(cfg.AuthHeader),
		executeBaseURL: deriveExecuteBaseURL(baseURL),
		http:           &http.Client{Transport: transport},
		known:          make(map[string]bool),
	}, nil
}

// deriveExecuteBaseURL 从控制面 baseURL 推导数据面 proxy 地址：
// 保留协议和 host，把端口替换为 80（CubeProxy 监听端口）。
// 例：http://192.168.25.137:3000 → http://192.168.25.137:80。
// 无法解析时回退为空串（RunCode 再回退到 baseURL，兼容旧路径）。
func deriveExecuteBaseURL(baseURL string) string {
	u, err := url.ParseRequestURI(baseURL)
	if err != nil {
		return ""
	}
	if u.Scheme == "https" {
		// https 环境数据面与控制面同端口（TLS 卸载在网关），直接复用。
		return baseURL
	}
	u.Host = net.JoinHostPort(u.Hostname(), "80")
	return u.String()
}

func NewConfiguredClient(cfg Config) (Client, error) {
	if cfg.Platform == "mock" {
		return NewMockClient(), nil
	}
	return NewHTTPClient(cfg)
}

func (c *HTTPClient) Create(ctx context.Context, req CreateRequest) (SandboxRef, error) {
	// G1：请求体最小化，对齐官方 SDK 语义——只下发必要字段。
	// 历史教训：allow_internet_access=true 显式下发会触发 CubeSandbox v0.6.0 旧网络策略
	// 路径，导致健康探测失败（HTTP 408），必须省略。
	body := map[string]any{
		"templateID": req.Template,
	}
	// timeout 仅显式设置时下发（对齐官方 SDK：仅 False 值才下发，服务端默认 TTL 优先）。
	if req.TimeoutSeconds > 0 {
		body["timeout"] = req.TimeoutSeconds
	}
	if len(req.Metadata) > 0 {
		body["metadata"] = req.Metadata
	}
	postStart := time.Now()
	data, err := c.doJSON(ctx, http.MethodPost, "/sandboxes", body)
	postMS := float64(time.Since(postStart).Microseconds()) / 1000
	if err != nil {
		return SandboxRef{}, err
	}
	ref, err := decodeSandboxRef(data)
	if err != nil {
		return SandboxRef{}, fmt.Errorf("创建响应解析失败: %w", err)
	}
	if ref.ID == "" {
		return SandboxRef{}, errors.New("创建响应缺少 sandboxID")
	}
	// G3：创建成功即记账，Delete 404 时区分"服务端先行回收"与"从未存在"。
	c.remember(ref.ID)
	// G2 双指标：PostMS 对齐官方 cube-bench"响应返回即完成"口径。
	ref.PostMS = postMS
	readyStart := time.Now()
	if _, err := c.waitReady(ctx, ref.ID); err != nil {
		// G2/C1：POST 已成功、沙箱已在服务端存在，轮询失败时保留 ID（含 PostMS）供上层清理，
		// 避免孤儿沙箱（ID 丢失导致无法回收）。
		ref.ReadyMS = float64(time.Since(readyStart).Microseconds()) / 1000
		return ref, err
	}
	ref.ReadyMS = float64(time.Since(readyStart).Microseconds()) / 1000
	return ref, nil
}

// remember 记录本客户端创建过的沙箱 ID。
func (c *HTTPClient) remember(id string) {
	c.knownMu.Lock()
	c.known[id] = true
	c.knownMu.Unlock()
}

// isKnown 查询 ID 是否为本客户端创建过。
func (c *HTTPClient) isKnown(id string) bool {
	c.knownMu.Lock()
	defer c.knownMu.Unlock()
	return c.known[id]
}

func (c *HTTPClient) Get(ctx context.Context, id string) (SandboxState, error) {
	path := "/sandboxes/" + url.PathEscape(id)
	data, err := c.doJSON(ctx, http.MethodGet, path, nil)
	if err != nil {
		return SandboxState{}, err
	}
	return decodeSandboxState(data)
}

func (c *HTTPClient) List(ctx context.Context) ([]SandboxRef, error) {
	data, err := c.doJSON(ctx, http.MethodGet, "/sandboxes", nil)
	if err != nil {
		return nil, err
	}
	var rawList []json.RawMessage
	if err := json.Unmarshal(data, &rawList); err != nil {
		var envelope map[string]json.RawMessage
		if err := json.Unmarshal(data, &envelope); err != nil {
			return nil, fmt.Errorf("列表响应解析失败: %w", err)
		}
		for _, key := range []string{"sandboxes", "items", "data"} {
			if value, ok := envelope[key]; ok {
				if err := json.Unmarshal(value, &rawList); err == nil {
					break
				}
			}
		}
	}
	refs := make([]SandboxRef, 0, len(rawList))
	for _, item := range rawList {
		ref, err := decodeSandboxRef(item)
		if err != nil {
			return nil, fmt.Errorf("列表项解析失败: %w", err)
		}
		if ref.ID != "" {
			refs = append(refs, ref)
		}
	}
	return refs, nil
}

func (c *HTTPClient) Delete(ctx context.Context, id string) error {
	path := "/sandboxes/" + url.PathEscape(id)
	_, err := c.doJSON(ctx, http.MethodDelete, path, nil)
	var httpErr *HTTPError
	if errors.As(err, &httpErr) && httpErr.StatusCode == http.StatusNotFound {
		// G3：区分两种 404——
		// 在账 ID：服务端已先行回收（TTL 等），幂等成功，但记录 warn 供排查；
		// 不在账 ID：从未存在或打错环境，报错，不再静默计为清理成功。
		if c.isKnown(id) {
			logger := loggerFromContext(ctx)
			logger.Warn("delete_idempotent_404", slog.String("sandbox_id", id), slog.String("reason", "服务端已先行回收"))
			return nil
		}
		return fmt.Errorf("删除不存在的沙箱 %q（404）：ID 可能有误或请求打错了环境: %w", id, err)
	}
	return err
}

func (c *HTTPClient) Pause(ctx context.Context, id string) error {
	if _, err := c.doJSON(ctx, http.MethodPost, "/sandboxes/"+url.PathEscape(id)+"/pause", map[string]any{}); err != nil {
		return err
	}
	// S1：对齐官方 SDK pause(wait=True) 语义——轮询至 state=paused 才算完成。
	// pause 含全量内存拷贝，正是本场景的核心测量对象；纯 POST 受理口径会系统性偏小。
	return c.waitState(ctx, id, "paused")
}

// waitState 轮询沙箱状态直至达到目标值；ctx 超时由调用方的 request-budget 约束。
func (c *HTTPClient) waitState(ctx context.Context, id, want string) error {
	logger := loggerFromContext(ctx)
	ticker := time.NewTicker(defaultPollInterval)
	defer ticker.Stop()
	for {
		state, err := c.Get(ctx, id)
		if err != nil {
			return err
		}
		if strings.EqualFold(state.Status, want) {
			logger.Debug("sandbox_state_reached", slog.String("sandbox_id", id), slog.String("state", state.Status))
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func (c *HTTPClient) Resume(ctx context.Context, id string) error {
	_, err := c.doJSON(ctx, http.MethodPost, "/sandboxes/"+url.PathEscape(id)+"/resume", map[string]any{"autoPause": false})
	return err
}

func (c *HTTPClient) Snapshot(ctx context.Context, id string, req CreateRequest) (SnapshotRef, error) {
	// 三套 E2B 兼容实现均接受空 JSON；CreateRequest 参数保留用于未来扩展 snapshot name/backend。
	data, err := c.doJSON(ctx, http.MethodPost, "/sandboxes/"+url.PathEscape(id)+"/snapshots", map[string]any{})
	if err != nil {
		return SnapshotRef{}, err
	}
	return decodeSnapshotRef(data, id)
}

// DeleteSnapshot 删除快照。快照存储为 template，走 DELETE /templates/{id}
// （对齐官方 SDK delete_snapshot，G5）。
func (c *HTTPClient) DeleteSnapshot(ctx context.Context, id string) error {
	path := "/templates/" + url.PathEscape(id)
	_, err := c.doJSON(ctx, http.MethodDelete, path, nil)
	var httpErr *HTTPError
	if errors.As(err, &httpErr) && httpErr.StatusCode == http.StatusNotFound {
		// 404 = 快照已不存在，幂等成功（快照无 knownIDs 记账，场景层保证只删自己创建的）。
		logger := loggerFromContext(ctx)
		logger.Warn("delete_snapshot_idempotent_404", slog.String("snapshot_id", id))
		return nil
	}
	return err
}

// RunCode 在沙箱内执行代码（S6：dirty-mb 脏页写入依赖）。
// 数据面走 CubeProxy 虚拟域名路由：Host 头 = 49999-{sandboxID}.{domain}，
// 请求发到 API 网关的 /execute，由 proxy 按 Host 转发到对应沙箱（137 实测通路）。
// 返回 ndjson 流，读到底即完成；流中出现 error 事件时报错。
func (c *HTTPClient) RunCode(ctx context.Context, id, code string) error {
	host := fmt.Sprintf("49999-%s.cube.app", id)
	// S6：数据面端点走 CubeProxy（80 端口），非控制面 baseURL（3000 端口 cube-api
	// 对 /execute 无路由，会返回 404）。executeBaseURL 为空时回退 baseURL。
	executeBase := c.executeBaseURL
	if executeBase == "" {
		executeBase = c.baseURL
	}
	endpoint := executeBase + "/execute"
	body := map[string]any{"code": code, "language": nil}
	data, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Host = host
	req.Header.Set("Content-Type", "application/json")
	if c.apiKey != "" {
		req.Header.Set(c.authHeader, c.apiKey)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("execute 请求失败（沙箱 %s）: %w", id, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return &HTTPError{StatusCode: resp.StatusCode, Method: http.MethodPost, Path: "/execute", Body: fmt.Sprintf("sandbox %s", id)}
	}
	// ndjson 流：读到 EOF；解析 error 事件。
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	var execErr string
	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		var ev struct {
			Type string `json:"type"`
			Name string `json:"name"`
		}
		if json.Unmarshal(line, &ev) == nil && ev.Type == "error" {
			execErr = ev.Name
		}
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("execute 流读取失败（沙箱 %s）: %w", id, err)
	}
	if execErr != "" {
		return fmt.Errorf("沙箱 %s 代码执行错误: %s", id, execErr)
	}
	return nil
}

func (c *HTTPClient) Rollback(ctx context.Context, id string, snapshot SnapshotRef) error {
	_, err := c.doJSON(ctx, http.MethodPost, "/sandboxes/"+url.PathEscape(id)+"/rollback", map[string]any{"snapshotID": snapshot.ID})
	return err
}

func (c *HTTPClient) Fork(ctx context.Context, id string) (SandboxRef, error) {
	data, err := c.doJSON(ctx, http.MethodPost, "/sandboxes/"+url.PathEscape(id)+"/fork", map[string]any{"count": 1})
	if err != nil {
		// S5/S4：404 大概率是平台无 fork 端点（CubeSandbox 实测至 v0.7.3 均无），
		// 给出组合模式提示（composite 现已是 clone 场景默认）。
		var httpErr *HTTPError
		if errors.As(err, &httpErr) && httpErr.StatusCode == http.StatusNotFound {
			return SandboxRef{}, fmt.Errorf("fork 端点返回 404（平台可能不支持 fork 端点，CubeSandbox 实测至 v0.7.3 均无此端点），请改用 --clone-mode composite（快照+创建组合，官方 SDK clone() 同款路径）: %w", err)
		}
		return SandboxRef{}, err
	}
	var results []json.RawMessage
	if err := json.Unmarshal(data, &results); err != nil {
		// 某些兼容实现可能直接返回单个 sandbox 对象。
		ref, decodeErr := decodeSandboxRef(data)
		if decodeErr != nil {
			return SandboxRef{}, fmt.Errorf("fork 响应解析失败: %w", err)
		}
		return ref, nil
	}
	if len(results) == 0 {
		return SandboxRef{}, errors.New("fork 响应为空")
	}
	var item struct {
		Sandbox json.RawMessage `json:"sandbox"`
		Error   *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(results[0], &item); err != nil {
		return SandboxRef{}, fmt.Errorf("fork 结果解析失败: %w", err)
	}
	if item.Error != nil {
		return SandboxRef{}, fmt.Errorf("fork 失败 (%d): %s", item.Error.Code, item.Error.Message)
	}
	if len(item.Sandbox) > 0 {
		return decodeSandboxRef(item.Sandbox)
	}
	return decodeSandboxRef(results[0])
}

func (c *HTTPClient) Capabilities() CapabilitySet {
	// 不在本地预判平台能力；每个操作都直接请求，由 HTTPError 反映平台结果。
	return allCapabilities("runtime HTTP request")
}

// waitReady 轮询沙箱直至 ready。
// G2：轮询间隔从固定 1s 改为 100ms 起步指数退避（100ms→200→400→800→1s 封顶），
// 降低就绪时间的秒级量化噪声；首个 Get 在退避循环外立即执行（首轮无等待）。
func (c *HTTPClient) waitReady(ctx context.Context, id string) (SandboxState, error) {
	logger := loggerFromContext(ctx)
	state, err := c.Get(ctx, id)
	if err != nil {
		return SandboxState{}, err
	}
	if state.Ready {
		logger.Debug("sandbox_ready", slog.String("sandbox_id", id), slog.String("status", state.Status))
		return state, nil
	}
	interval := 100 * time.Millisecond
	const maxInterval = time.Second
	for {
		select {
		case <-ctx.Done():
			return SandboxState{}, ctx.Err()
		case <-time.After(interval):
			logger.Debug("sandbox_ready_poll", slog.String("sandbox_id", id), slog.Duration("interval", interval))
			state, err = c.Get(ctx, id)
			if err != nil {
				return SandboxState{}, err
			}
			if state.Ready {
				return state, nil
			}
			interval *= 2
			if interval > maxInterval {
				interval = maxInterval
			}
		}
	}
}

func (c *HTTPClient) doJSON(ctx context.Context, method, path string, body any) ([]byte, error) {
	logger := loggerFromContext(ctx)
	started := time.Now()
	logger.Debug("http_request_started", slog.String("method", method), slog.String("path", path))
	var payload io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		payload = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, payload)
	if err != nil {
		logger.Warn("http_request_build_failed", slog.String("method", method), slog.String("path", path), slog.Any("error", err))
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.apiKey != "" {
		req.Header.Set(c.authHeader, c.apiKey)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		logger.Warn("http_request_failed", slog.String("method", method), slog.String("path", path), slog.Duration("duration", time.Since(started)), slog.Any("error", err))
		return nil, err
	}
	defer resp.Body.Close()
	data, readErr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if readErr != nil {
		logger.Warn("http_response_read_failed", slog.String("method", method), slog.String("path", path), slog.Duration("duration", time.Since(started)), slog.Any("error", readErr))
		return nil, readErr
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		level := slog.LevelWarn
		message := "http_response_error"
		if method == http.MethodDelete && resp.StatusCode == http.StatusNotFound {
			// Delete 对 404 按幂等成功处理，避免把重复清理误报为异常。
			level = slog.LevelDebug
			message = "http_delete_already_gone"
		}
		logger.Log(ctx, level, message, slog.String("method", method), slog.String("path", path), slog.Int("status", resp.StatusCode), slog.Duration("duration", time.Since(started)))
		return nil, &HTTPError{Platform: c.platform, Method: method, Path: path, StatusCode: resp.StatusCode, Body: strings.TrimSpace(string(data))}
	}
	logger.Debug("http_response_received", slog.String("method", method), slog.String("path", path), slog.Int("status", resp.StatusCode), slog.Duration("duration", time.Since(started)), slog.Int("body_bytes", len(data)))
	return data, nil
}

func decodeSandboxRef(data []byte) (SandboxRef, error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return SandboxRef{}, err
	}
	if nested, ok := raw["sandbox"]; ok {
		return decodeSandboxRef(nested)
	}
	ref := SandboxRef{ID: firstString(raw, "sandboxID", "sandbox_id", "id"), Template: firstString(raw, "templateID", "template_id", "template"), Status: firstString(raw, "state", "status")}
	return ref, nil
}

func decodeSandboxState(data []byte) (SandboxState, error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return SandboxState{}, err
	}
	state := SandboxState{ID: firstString(raw, "sandboxID", "sandbox_id", "id"), Template: firstString(raw, "templateID", "template_id", "template"), Status: firstString(raw, "state", "status")}
	if ready, ok := raw["ready"]; ok {
		// ready 字段格式异常时保持默认 false，回退到下方 status 推断。
		if err := json.Unmarshal(ready, &state.Ready); err != nil {
			state.Ready = false
		}
	}
	if !state.Ready {
		state.Ready = strings.EqualFold(state.Status, "running") || strings.EqualFold(state.Status, "ready")
	}
	return state, nil
}

func decodeSnapshotRef(data []byte, sourceID string) (SnapshotRef, error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return SnapshotRef{}, err
	}
	if nested, ok := raw["snapshot"]; ok {
		return decodeSnapshotRef(nested, sourceID)
	}
	id := firstString(raw, "snapshotID", "snapshot_id", "id")
	if id == "" {
		return SnapshotRef{}, errors.New("响应缺少 snapshotID")
	}
	return SnapshotRef{ID: id, SourceID: sourceID, CreatedAt: time.Now()}, nil
}

func firstString(raw map[string]json.RawMessage, keys ...string) string {
	for _, key := range keys {
		if value, ok := raw[key]; ok {
			var text string
			if json.Unmarshal(value, &text) == nil && text != "" {
				return text
			}
		}
	}
	return ""
}
