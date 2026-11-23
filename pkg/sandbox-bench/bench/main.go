package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
)

const (
	exitOK            = 0
	exitFailed        = 1
	exitInvalidConfig = 2
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run 将 CLI 入口封装成可测试函数，真实平台请求错误按普通失败处理。
func run(args []string, out, errOut io.Writer) (exitCode int) {
	cfg, err := ParseConfig(args, os.Getenv)
	if err != nil {
		fmt.Fprintln(errOut, err)
		return exitInvalidConfig
	}
	level, err := parseLogLevel(cfg.LogLevel)
	if err != nil {
		fmt.Fprintln(errOut, err)
		return exitInvalidConfig
	}
	logger := newLogger(errOut, level)
	ctx := withLogger(context.Background(), logger)
	logger.Info("run_started",
		slog.String("scenario", cfg.Scenario),
		slog.String("platform", cfg.Platform),
		slog.String("api_url", cfg.APIURL),
		slog.String("template", cfg.Template),
		slog.Int("concurrency", cfg.Concurrency),
		slog.Int("requests", cfg.Requests),
		slog.Int("warmup", cfg.Warmup),
		slog.Int("rounds", cfg.Rounds),
		slog.String("mode", cfg.Mode),
		slog.String("log_level", cfg.LogLevel),
	)
	defer func() {
		logger.Info("run_finished", slog.Int("exit_code", exitCode))
	}()
	client, err := NewConfiguredClient(cfg)
	if err != nil {
		logger.Error("client_init_failed", slog.Any("error", err))
		fmt.Fprintln(errOut, err)
		return exitFailed
	}
	logger.Debug("client_initialized", slog.String("client_type", fmt.Sprintf("%T", client)))
	result, err := RunScenario(ctx, cfg, client)
	if err != nil {
		logger.Error("scenario_run_failed", slog.Any("error", err))
		fmt.Fprintln(errOut, err)
		return exitFailed
	}
	report := NewReport(cfg, result)
	if cfg.Output != "" {
		if err := report.WriteJSON(cfg.Output); err != nil {
			logger.Error("json_report_write_failed", slog.String("path", cfg.Output), slog.Any("error", err))
			fmt.Fprintln(errOut, err)
			return exitFailed
		}
		logger.Info("json_report_written", slog.String("path", cfg.Output))
	}
	if cfg.MarkdownOutput != "" {
		if err := report.WriteMarkdown(cfg.MarkdownOutput); err != nil {
			logger.Error("markdown_report_write_failed", slog.String("path", cfg.MarkdownOutput), slog.Any("error", err))
			fmt.Fprintln(errOut, err)
			return exitFailed
		}
		logger.Info("markdown_report_written", slog.String("path", cfg.MarkdownOutput))
	}
	fmt.Fprint(out, report.Markdown())
	if result.Summary.Failed > 0 || len(result.Residuals) > 0 {
		logger.Warn("run_completed_with_failures", slog.Int("failed", result.Summary.Failed), slog.Int("residuals", len(result.Residuals)))
		return exitFailed
	}
	logger.Info("run_completed_successfully")
	return exitOK
}
