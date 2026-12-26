package main

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"x-net/internal/relay"
)

// One unlocked desktop window. Never put the admin credential in network
// status, local control responses, a saved client profile, or browser storage.
type hubManager struct {
	mu   sync.Mutex
	code string
}

func (m *hubManager) login(ctx context.Context, code string) (relay.Management, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.code = ""
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	code = strings.TrimSpace(code)
	result, err := relay.Manage(ctx, code, "status")
	if err == nil {
		m.code = code
	}
	return result, err
}

func (m *hubManager) manage(ctx context.Context, action string) (relay.Management, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.code == "" {
		return relay.Management{}, errors.New("请先输入 Hub 管理码")
	}
	switch action {
	case "status", "rotate-a", "rotate-b", "invite-a", "invite-b":
	default:
		return relay.Management{}, errors.New("未知的 Hub 操作")
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return relay.Manage(ctx, m.code, action)
}
func (m *hubManager) logout() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.code = ""
}
