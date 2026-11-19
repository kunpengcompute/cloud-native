package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"log/slog"
	"math"
	"os"
	"strconv"
	"strings"
)

// NodeStat 是前后观测的最小数据模型；真实节点内存采样可在后续适配器中扩展。
type NodeStat struct {
	UsedMB      float64 `json:"used_mb"`
	AliveCount  int     `json:"alive_count"`
	MemoryError string  `json:"memory_error,omitempty"`
}

// MemoryDeltaStat 描述本次前后观测的净变化，内存来自 bench 所在主机。
// UsedMB 的历史字段实际为 MiB；保留字段兼容性，派生指标使用明确的 MiB 单位。
type MemoryDeltaStat struct {
	Scope             string   `json:"scope"`
	NewInstances      int      `json:"new_instances"`
	DeltaMiB          *float64 `json:"delta_mib"`
	PerInstanceMiB    *float64 `json:"per_instance_mib"`
	UnavailableReason string   `json:"unavailable_reason,omitempty"`
}

func calculateMemoryDelta(before, after *NodeStat) MemoryDeltaStat {
	result := MemoryDeltaStat{Scope: "benchmark_host"}
	if before == nil || after == nil {
		result.UnavailableReason = "缺少 before 或 after 资源观测"
		return result
	}
	result.NewInstances = after.AliveCount - before.AliveCount
	if before.MemoryError != "" || after.MemoryError != "" ||
		math.IsNaN(before.UsedMB) || math.IsNaN(after.UsedMB) ||
		math.IsInf(before.UsedMB, 0) || math.IsInf(after.UsedMB, 0) {
		result.UnavailableReason = "before 或 after 内存采集失败或数值无效"
		return result
	}
	delta := after.UsedMB - before.UsedMB
	result.DeltaMiB = &delta
	if result.NewInstances <= 0 {
		result.UnavailableReason = "实际新增存活实例数不大于 0，无法计算单位实例内存增量"
		return result
	}
	// 保留负值，显式反映宿主机后台活动和采样噪声，不裁剪成零。
	perInstance := delta / float64(result.NewInstances)
	result.PerInstanceMiB = &perInstance
	return result
}

// Observer 把环境观测从场景和计时路径中隔离出来。
type Observer interface {
	Observe(context.Context, Client) (NodeStat, error)
}

// NodeObserver 统计存活实例数，并读取运行节点的 Linux 内存口径。
type NodeObserver struct{}

func NewObserver() NodeObserver { return NodeObserver{} }

func (NodeObserver) Observe(ctx context.Context, client Client) (NodeStat, error) {
	logger := loggerFromContext(ctx)
	refs, err := client.List(ctx)
	if err != nil {
		logger.Warn("resource_observation_list_failed", slog.Any("error", err))
		return NodeStat{}, err
	}
	usedMB, memoryErr := readHostUsedMemoryMB()
	if memoryErr != nil {
		logger.Warn("host_memory_observation_failed", slog.Any("error", memoryErr))
	}
	logger.Debug("resource_observation_sample", slog.Int("alive", len(refs)), slog.Float64("used_mb", usedMB))
	return NodeStat{UsedMB: usedMB, AliveCount: len(refs), MemoryError: errorText(memoryErr)}, nil
}

func readHostUsedMemoryMB() (float64, error) {
	file, err := os.Open("/proc/meminfo")
	if err != nil {
		return 0, err
	}
	defer file.Close()
	return parseHostUsedMemoryMB(file)
}

// parseHostUsedMemoryMB 拒绝缺字段或异常数据，避免采集失败产生伪造的 0 MiB。
func parseHostUsedMemoryMB(reader io.Reader) (float64, error) {
	values := make(map[string]float64)
	scanner := bufio.NewScanner(reader)
	for scanner.Scan() {
		key, rest, ok := strings.Cut(scanner.Text(), ":")
		if !ok {
			continue
		}
		fields := strings.Fields(rest)
		if len(fields) == 0 {
			continue
		}
		value, parseErr := strconv.ParseFloat(fields[0], 64)
		if parseErr == nil {
			values[key] = value
		}
	}
	if err := scanner.Err(); err != nil {
		return 0, err
	}
	total, hasTotal := values["MemTotal"]
	available, hasAvailable := values["MemAvailable"]
	if !hasTotal || !hasAvailable || total <= 0 || available < 0 || available > total ||
		math.IsNaN(total) || math.IsNaN(available) || math.IsInf(total, 0) || math.IsInf(available, 0) {
		return 0, fmt.Errorf("/proc/meminfo 的 MemTotal 或 MemAvailable 缺失或无效")
	}
	return (total - available) / 1024, nil
}
