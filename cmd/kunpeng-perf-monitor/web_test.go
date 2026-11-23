// Copyright (c) 2026 Huawei Technologies Co., Ltd.
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/exporter-toolkit/web"
	"golang.org/x/crypto/bcrypt"
)

func TestPprofNotRegisteredByDefault(t *testing.T) {
	// 默认启动不应向全局路由注册任何 profiling 处理器。
	for _, path := range []string{"/debug/pprof/", "/debug/pprof/heap", "/debug/pprof/cmdline", "/debug/pprof/goroutine", "/debug/pprof/profile", "/debug/pprof/trace"} {
		_, pattern := http.DefaultServeMux.Handler(httptest.NewRequest(http.MethodGet, path, nil))
		if pattern != "" {
			t.Errorf("profiling path %s is registered by default: %s", path, pattern)
		}
	}
}

func TestWebHandlerIsolatesRoutes(t *testing.T) {
	// 模拟未来依赖向全局 mux 注册调试接口，验证它不会进入指标服务。
	previousMux := http.DefaultServeMux
	http.DefaultServeMux = http.NewServeMux()
	http.DefaultServeMux.HandleFunc("/debug/pprof/", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("global profiler"))
	})
	t.Cleanup(func() { http.DefaultServeMux = previousMux })

	for _, metricsPath := range []string{"/metrics", "/custom/metrics", "/"} {
		t.Run(metricsPath, func(t *testing.T) {
			metrics := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte("test_metric 1\n"))
			})
			handler, err := newWebHandler(metricsPath, metrics)
			if err != nil {
				t.Fatal(err)
			}
			for _, path := range []string{metricsPath, "/", "/missing", "/debug/pprof", "/debug/pprof/", "/debug/pprof/heap", "/debug/pprof/allocs", "/debug/pprof/goroutine", "/debug/pprof/cmdline", "/debug/pprof/profile", "/debug/pprof/symbol", "/debug/pprof/trace", "/debug/pprof/threadcreate", "/debug/pprof/block", "/debug/pprof/mutex"} {
				recorder := httptest.NewRecorder()
				handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
				want := http.StatusNotFound
				if path == metricsPath || path == "/" {
					want = http.StatusOK
				}
				if recorder.Code != want {
					t.Errorf("GET %s: status %d, want %d", path, recorder.Code, want)
				}
				if path == metricsPath && recorder.Body.String() != "test_metric 1\n" {
					t.Errorf("GET %s did not reach the metrics handler", path)
				}
				if path == "/" && strings.Contains(recorder.Body.String(), "debug/pprof") {
					t.Error("landing page still advertises profiling endpoints")
				}
			}
		})
	}
}

func TestWebHandlerHTTPSAuthentication(t *testing.T) {
	// 使用真实 toolkit 服务，覆盖认证在路由之前执行的 401/404 区别。
	dir := t.TempDir()
	certPEM, keyPEM := newTestCertificate(t)
	certFile := filepath.Join(dir, "tls.crt")
	keyFile := filepath.Join(dir, "tls.key")
	for name, data := range map[string][]byte{certFile: certPEM, keyFile: keyPEM} {
		if err := os.WriteFile(name, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	// 每次生成临时测试凭据，避免在源码中保留固定密码。
	password := rand.Text()
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	configFile := filepath.Join(dir, "web-config.yaml")
	config := fmt.Sprintf("tls_server_config:\n  cert_file: %q\n  key_file: %q\nbasic_auth_users:\n  prometheus: %s\n", certFile, keyFile, hash)
	if err := os.WriteFile(configFile, []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	if err := web.Validate(configFile); err != nil {
		t.Fatal(err)
	}
	handler, err := newWebHandler("/metrics", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("test_metric 1\n"))
	}))
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: handler, ReadHeaderTimeout: time.Second, ErrorLog: log.New(io.Discard, "", 0)}
	done := make(chan error, 1)
	go func() {
		done <- web.Serve(listener, server, &web.FlagConfig{WebConfigFile: &configFile}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	}()
	t.Cleanup(func() {
		_ = server.Close()
		select {
		case err := <-done:
			if err != http.ErrServerClosed {
				t.Errorf("HTTPS server stopped unexpectedly: %v", err)
			}
		case <-time.After(3 * time.Second):
			t.Error("HTTPS server did not stop")
		}
	})
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(certPEM) {
		t.Fatal("could not load the test CA")
	}
	transport := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, ServerName: "kunpeng-perf-monitor-devkit.default.svc", MinVersion: tls.VersionTLS12}}
	t.Cleanup(transport.CloseIdleConnections)
	client := &http.Client{Transport: transport, Timeout: 3 * time.Second}
	baseURL := "https://" + listener.Addr().String()
	for _, tc := range []struct {
		name, path, password string
		want                 int
	}{
		{"anonymous metrics", "/metrics", "", 401},
		{"wrong credentials", "/metrics", "wrong-password", 401},
		{"authorized metrics", "/metrics", password, 200},
		{"anonymous profiler", "/debug/pprof/heap", "", 401},
		{"authorized profiler", "/debug/pprof/heap", password, 404},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req, err := http.NewRequest(http.MethodGet, baseURL+tc.path, nil)
			if err != nil {
				t.Fatal(err)
			}
			if tc.password != "" {
				req.SetBasicAuth("prometheus", tc.password)
			}
			resp, err := client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := resp.Body.Close(); err != nil {
					t.Errorf("close response body: %v", err)
				}
			}()
			body, err := io.ReadAll(resp.Body)
			if err != nil {
				t.Fatal(err)
			}
			if resp.StatusCode != tc.want {
				t.Errorf("status %d, want %d", resp.StatusCode, tc.want)
			}
			if tc.want == 200 && string(body) != "test_metric 1\n" {
				t.Error("authorized request did not return metrics")
			}
		})
	}
	t.Run("untrusted certificate", func(t *testing.T) {
		untrustedTransport := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: x509.NewCertPool(), ServerName: "kunpeng-perf-monitor-devkit.default.svc", MinVersion: tls.VersionTLS12}}
		defer untrustedTransport.CloseIdleConnections()
		untrustedClient := &http.Client{Transport: untrustedTransport, Timeout: 3 * time.Second}
		resp, err := untrustedClient.Get(baseURL + "/metrics")
		if err == nil {
			if err := resp.Body.Close(); err != nil {
				t.Errorf("close unexpected response body: %v", err)
			}
			t.Fatal("request with an untrusted certificate unexpectedly succeeded")
		}
		var unknownAuthority x509.UnknownAuthorityError
		if !errors.As(err, &unknownAuthority) {
			t.Fatalf("expected untrusted CA rejection, got %v", err)
		}
	})
}

func newTestCertificate(t *testing.T) ([]byte, []byte) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		DNSNames:              []string{"kunpeng-perf-monitor-devkit.default.svc"},
		NotBefore:             time.Now().Add(-time.Minute),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})
}
