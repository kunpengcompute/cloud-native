package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// 使用本地 HTTP 服务验证真实 HTTPClient 到文件报告的完整链路，不依赖 infra 进程。
// 此服务是测试夹具，其输出不作为真实平台性能样例。
func TestHTTPRunWritesBothReportsWithNewMetrics(t *testing.T) {
	for _, mode := range []string{"create-only", "create-delete"} {
		t.Run(mode, func(t *testing.T) {
			var mu sync.Mutex
			nextID := 0
			live := map[string]bool{}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("X-API-Key") != "integration-secret" {
					http.Error(w, "unauthorized", 401)
					return
				}
				mu.Lock()
				defer mu.Unlock()
				w.Header().Set("Content-Type", "application/json")
				switch {
				case r.Method == http.MethodPost && r.URL.Path == "/sandboxes":
					nextID++
					id := fmt.Sprintf("integration-%d", nextID)
					live[id] = true
					w.WriteHeader(http.StatusCreated)
					_ = json.NewEncoder(w).Encode(map[string]string{"sandboxID": id})
				case r.Method == http.MethodGet && r.URL.Path == "/sandboxes":
					refs := []map[string]string{}
					for id := range live {
						refs = append(refs, map[string]string{"sandboxID": id})
					}
					_ = json.NewEncoder(w).Encode(refs)
				case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/sandboxes/"):
					_ = json.NewEncoder(w).Encode(map[string]any{"sandboxID": strings.TrimPrefix(r.URL.Path, "/sandboxes/"), "ready": true})
				case r.Method == http.MethodDelete:
					delete(live, strings.TrimPrefix(r.URL.Path, "/sandboxes/"))
					w.WriteHeader(http.StatusNoContent)
				default:
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			dir := t.TempDir()
			jsonPath, mdPath := filepath.Join(dir, "result.json"), filepath.Join(dir, "result.md")
			var stdout, stderr bytes.Buffer
			code := run([]string{"--platform", "infra", "--api-url", server.URL, "--api-key", "integration-secret",
				"--scenario", "create", "--mode", mode, "--template", "test", "--requests", "5", "--concurrency", "5",
				"--warmup", "1", "--rounds", "1", "--output", jsonPath, "--markdown-output", mdPath}, &stdout, &stderr)
			if code != exitOK {
				t.Fatalf("CLI failed: %d, %s", code, stderr.String())
			}
			data, err := os.ReadFile(jsonPath)
			if err != nil {
				t.Fatal(err)
			}
			var report Report
			if err := json.Unmarshal(data, &report); err != nil {
				t.Fatal(err)
			}
			if report.Summary.Planned != 5 || report.Summary.Success != 5 || len(report.Rounds) != 2 {
				t.Fatalf("bad measured result: %+v", report)
			}
			for _, round := range report.Rounds {
				if round.E2EMS == nil || *round.E2EMS <= 0 || *round.E2EMS > round.WallMS {
					t.Fatalf("invalid E2E/wall: %+v", round)
				}
			}
			if mode == "create-only" && (report.MemoryDelta.NewInstances != 5 || report.MemoryDelta.PerInstanceMiB == nil) {
				t.Fatalf("missing growth: %+v", report.MemoryDelta)
			}
			if mode == "create-delete" && (report.MemoryDelta.PerInstanceMiB != nil || report.DeleteSummary.Planned != 5) {
				t.Fatalf("invalid deletion metrics: %+v", report)
			}
			md, err := os.ReadFile(mdPath)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(md, stdout.Bytes()) || bytes.Contains(md, []byte("| ---")) {
				t.Fatalf("stdout/file report mismatch or table remains: %s", md)
			}
			if strings.Contains(stdout.String()+stderr.String()+string(data), "integration-secret") {
				t.Fatal("API key leaked")
			}
			mu.Lock()
			remaining := len(live)
			created := nextID
			mu.Unlock()
			if created != 10 || remaining != 0 {
				t.Fatalf("warmup/measure resources not cleaned: created=%d, live=%d", created, remaining)
			}
		})
	}
}
