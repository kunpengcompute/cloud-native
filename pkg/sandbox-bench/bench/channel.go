package main

import (
	"context"
	"fmt"
	"sync"
)

// MarkerChannel 是验证对象通道的最小契约，读写不参与业务请求计时。
type MarkerChannel interface {
	Write(context.Context, string, string, string) error
	Read(context.Context, string, string) (string, error)
}

// MemoryMarkerChannel 为离线 Mock 场景保存 marker；真实平台可替换为 client-proxy 实现。
type MemoryMarkerChannel struct {
	mu     sync.Mutex
	values map[string]string
}

func NewMemoryMarkerChannel() *MemoryMarkerChannel {
	return &MemoryMarkerChannel{values: make(map[string]string)}
}

func (m *MemoryMarkerChannel) Write(ctx context.Context, sandboxID, path, value string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.values[sandboxID+"\x00"+path] = value
	return nil
}

func (m *MemoryMarkerChannel) Read(ctx context.Context, sandboxID, path string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	value, ok := m.values[sandboxID+"\x00"+path]
	if !ok {
		return "", fmt.Errorf("marker %q 不存在", path)
	}
	return value, nil
}
