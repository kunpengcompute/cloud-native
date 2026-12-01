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
	"net/http"

	"github.com/prometheus/common/version"
	"github.com/prometheus/exporter-toolkit/web"
)

// newWebHandler 使用独立路由，避免依赖包注册到 DefaultServeMux 的调试接口被发布。
func newWebHandler(metricsPath string, metrics http.Handler) (http.Handler, error) {
	mux := http.NewServeMux()
	if metricsPath == "/" {
		// 根指标路径只匹配根请求，不接管 /debug/pprof/ 等未知路径。
		mux.Handle("/{$}", metrics)
		return mux, nil
	}
	mux.Handle(metricsPath, metrics)
	landingPage, err := web.NewLandingPage(web.LandingConfig{
		Name:        "Kunpeng Performance Monitor",
		Description: "Performance Monitoring Exporter for Kunpeng Server",
		Version:     version.Info(),
		Profiling:   "false",
		Links: []web.LandingLinks{
			{Address: metricsPath, Text: "Metrics"},
		},
	})
	if err != nil {
		return nil, err
	}
	mux.Handle("/", landingPage)
	return mux, nil
}
