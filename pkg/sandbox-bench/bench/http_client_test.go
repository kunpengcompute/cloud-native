package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// G3：在账 ID 的 404 幂等成功；不在账 ID 的 404 报错。
func TestDelete404DistinguishesKnownAndUnknown(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/sandboxes":
			_ = json.NewEncoder(w).Encode(map[string]any{"sandboxID": "sb-1"})
		case r.Method == http.MethodDelete && r.URL.Path == "/sandboxes/sb-1":
			w.WriteHeader(http.StatusNotFound)
		case r.Method == http.MethodDelete && r.URL.Path == "/sandboxes/never-existed":
			w.WriteHeader(http.StatusNotFound)
		case r.Method == http.MethodGet:
			_ = json.NewEncoder(w).Encode(map[string]any{"sandboxID": "sb-1", "state": "running", "status": "running"})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	client, err := NewHTTPClient(Config{Platform: "cubesandbox", APIURL: server.URL, APIKey: "k"})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	// 创建后 Delete 404：在账 → 幂等成功。
	if _, err := client.Create(ctx, CreateRequest{Template: "tpl"}); err != nil {
		t.Fatal(err)
	}
	if err := client.Delete(ctx, "sb-1"); err != nil {
		t.Fatalf("known ID 404 must be idempotent success: %v", err)
	}

	// 从未创建的 ID Delete 404：不在账 → 报错。
	err = client.Delete(ctx, "never-existed")
	if err == nil {
		t.Fatal("unknown ID 404 must be an error, not silent success")
	}
	if !strings.Contains(err.Error(), "404") {
		t.Fatalf("error should mention 404: %v", err)
	}
}

// G2：Create 返回的 ref 携带 post_ms/ready_ms 双指标。
func TestCreateFillsPostAndReadyMetrics(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/sandboxes":
			_ = json.NewEncoder(w).Encode(map[string]any{"sandboxID": "sb-1"})
		case r.Method == http.MethodGet:
			_ = json.NewEncoder(w).Encode(map[string]any{"sandboxID": "sb-1", "state": "running", "status": "running"})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	client, err := NewHTTPClient(Config{Platform: "cubesandbox", APIURL: server.URL, APIKey: "k"})
	if err != nil {
		t.Fatal(err)
	}
	ref, err := client.Create(context.Background(), CreateRequest{Template: "tpl"})
	if err != nil {
		t.Fatal(err)
	}
	if ref.ID != "sb-1" {
		t.Fatalf("unexpected id: %s", ref.ID)
	}
	// httptest 本地往返极快，但两个指标都应被填充为非负值。
	if ref.PostMS < 0 || ref.ReadyMS < 0 {
		t.Fatalf("post/ready metrics must be non-negative: %+v", ref)
	}
	// 正常路径 ready 轮询首轮命中，ReadyMS 应接近 0（一次 Get 的耗时）。
	if ref.ReadyMS > 100 {
		t.Fatalf("ready_ms should be tiny on local server: %v", ref.ReadyMS)
	}
}

// S1：Pause 轮询至 state=paused 才返回成功。
func TestPauseWaitsForPausedState(t *testing.T) {
	pauseCalls := 0
	getCalls := 0
	// 前两次 Get 返回 running，第三次返回 paused——验证轮询确实在等状态翻转。
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/pause"):
			pauseCalls++
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{}`))
		case r.Method == http.MethodGet:
			getCalls++
			state := "running"
			if getCalls >= 3 {
				state = "paused"
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"sandboxID": "sb-1", "state": state, "status": state})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	client, err := NewHTTPClient(Config{Platform: "cubesandbox", APIURL: server.URL, APIKey: "k"})
	if err != nil {
		t.Fatal(err)
	}
	// 记账以便 Pause 内部 Get 不受影响（Get 不查账，此处仅为语义完整）。
	client.remember("sb-1")
	if err := client.Pause(context.Background(), "sb-1"); err != nil {
		t.Fatalf("pause must succeed after state flips to paused: %v", err)
	}
	if pauseCalls != 1 {
		t.Fatalf("pause should be POSTed exactly once: %d", pauseCalls)
	}
	if getCalls < 3 {
		t.Fatalf("pause must poll until paused (>=3 gets): %d", getCalls)
	}
}

// 认证头可配置（--auth-header）：默认 X-API-Key（向后兼容，官方 E2B 云实测使用）；x-e2b-api-key 供部分兼容实现切换。
func TestAuthHeaderSelection(t *testing.T) {
	var gotHeader string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 记录收到的认证头名（无论哪个头名，密钥值都是 k）。
		if v := r.Header.Get("X-API-Key"); v != "" {
			gotHeader = "X-API-Key:" + v
		}
		if v := r.Header.Get("X-E2B-API-Key"); v != "" {
			gotHeader = "X-E2B-API-Key:" + v
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[]`)) // List 解析需要 JSON 数组体
	}))
	defer server.Close()

	ctx := context.Background()

	// 默认（未配置）：X-API-Key，向后兼容原行为。
	client, err := NewHTTPClient(Config{Platform: "cubesandbox", APIURL: server.URL, APIKey: "k"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.List(ctx); err != nil {
		t.Fatal(err)
	}
	if gotHeader != "X-API-Key:k" {
		t.Fatalf("default auth header must be X-API-Key, got %q", gotHeader)
	}

	// 显式 x-e2b-api-key：发送 X-E2B-API-Key。
	client, err = NewHTTPClient(Config{Platform: "cubesandbox", APIURL: server.URL, APIKey: "k", AuthHeader: "x-e2b-api-key"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.List(ctx); err != nil {
		t.Fatal(err)
	}
	if gotHeader != "X-E2B-API-Key:k" {
		t.Fatalf("x-e2b-api-key must send X-E2B-API-Key, got %q", gotHeader)
	}

	// 非法值（如 authorization）被 authHeaderName 回退为 X-API-Key，Validate 层拦截非法 CLI 值。
	if _, err := NewHTTPClient(Config{Platform: "cubesandbox", APIURL: server.URL, APIKey: "k", AuthHeader: "authorization"}); err != nil {
		t.Fatal(err)
	}
}

// S6：deriveExecuteBaseURL 把控制面地址的端口换成 80（CubeProxy），
// https 复用原地址；解析失败返回空串（RunCode 回退 baseURL）。
func TestDeriveExecuteBaseURL(t *testing.T) {
	cases := []struct {
		name, in, want string
	}{
		{"http 3000 → 80", "http://192.168.25.137:3000", "http://192.168.25.137:80"},
		{"http 已是 80", "http://192.168.25.137:80", "http://192.168.25.137:80"},
		{"http 无端口", "http://192.168.25.137", "http://192.168.25.137:80"},
		{"https 复用", "https://cube.example.com", "https://cube.example.com"},
		{"https 带端口也复用", "https://cube.example.com:8443", "https://cube.example.com:8443"},
		{"非法输入回退空串", "://bad url", ""},
		{"尾部斜杠先被 NewHTTPClient trim，不在此处理", "http://10.0.0.1:3000/", "http://10.0.0.1:80/"},
	}
	for _, tc := range cases {
		if got := deriveExecuteBaseURL(tc.in); got != tc.want {
			t.Errorf("%s: deriveExecuteBaseURL(%q) = %q, want %q", tc.name, tc.in, got, tc.want)
		}
	}
}

// S6：RunCode 走 execute 端点 + Host 头虚拟域名路由 + ndjson 流解析。
// executeBaseURL 为空时回退 baseURL——本用例借该回退路径连 httptest server，
// 验证 Host 头、请求体、ndjson 事件解析与 error 事件报错。
func TestRunCodePostsToExecuteWithVirtualHost(t *testing.T) {
	type capturedReq struct {
		host     string
		apiKey   string
		body     map[string]any
		ndjson   []string
		holdOpen bool // true 时写完一行后挂住连接不关流（模拟长执行）
		httpOK   bool // false 时 handler 返回 404（模拟无 /execute 路由的平台）
	}
	var captured capturedReq
	captured.httpOK = true // 默认返回 200；4xx 用例显式置 false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/execute" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		captured.host = r.Host
		captured.apiKey = r.Header.Get("X-API-Key")
		_ = json.NewDecoder(r.Body).Decode(&captured.body)
		if !captured.httpOK {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/x-ndjson")
		for _, line := range captured.ndjson {
			_, _ = w.Write([]byte(line + "\n"))
		}
		if captured.holdOpen {
			// 模拟长执行：flush 已写内容后挂住，不主动结束响应。
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			<-r.Context().Done() // 客户端断开（ctx 超时）才结束
		}
	}))
	defer server.Close()

	client, err := NewHTTPClient(Config{Platform: "cubesandbox", APIURL: server.URL, APIKey: "k"})
	if err != nil {
		t.Fatal(err)
	}
	// httptest 监听随机端口：把 executeBaseURL 清空以走「回退 baseURL」分支，
	// 从而把数据面请求导向本测试 server（真实平台的 80 端口推导由
	// TestDeriveExecuteBaseURL 纯函数覆盖）。
	client.executeBaseURL = ""
	ctx := context.Background()

	// 成功路径：stdout 事件 → nil。
	captured.ndjson = []string{
		`{"type": "number_of_executions", "count": 1}`,
		`{"type": "stdout", "text": "42\n"}`,
	}
	if err := client.RunCode(ctx, "sb-1", "print(1+41)"); err != nil {
		t.Fatalf("RunCode success path: %v", err)
	}
	if captured.host != "49999-sb-1.cube.app" {
		t.Fatalf("Host header must be virtual-domain routed: %q", captured.host)
	}
	if captured.apiKey != "k" {
		t.Fatalf("X-API-Key must be sent: %q", captured.apiKey)
	}
	if code, _ := captured.body["code"].(string); code != "print(1+41)" {
		t.Fatalf("code must be forwarded: %v", captured.body)
	}
	if lang, ok := captured.body["language"]; ok && lang != nil {
		t.Fatalf("language must be null: %v", lang)
	}

	// error 事件路径：流内 type=error → 报错。
	captured.ndjson = []string{
		`{"type": "stdout", "text": "x"}`,
		`{"type": "error", "name": "RuntimeError: boom"}`,
	}
	err = client.RunCode(ctx, "sb-1", "raise RuntimeError('boom')")
	if err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("error event must surface as error: %v", err)
	}

	// HTTP 4xx 路径：非 2xx 返回 HTTPError。
	captured.ndjson, captured.httpOK = nil, false
	err = client.RunCode(ctx, "sb-1", "print(1)")
	if err == nil || !strings.Contains(err.Error(), "404") {
		t.Fatalf("HTTP error must surface 404: %v", err)
	}

	// 超时路径：server 挂住不关流（模拟长执行），ctx 超时必须报错而非挂死。
	captured.ndjson, captured.holdOpen = []string{`{"type": "stdout"}`}, true
	ctxTimeout, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	err = client.RunCode(ctxTimeout, "sb-1", "while True: pass")
	if err == nil {
		t.Fatal("ctx timeout must surface as error")
	}
}
