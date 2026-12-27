package main

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"x-net/internal/relay"
)

// Only the desktop opens this separate, user-protected store. Never expose the
// management code to network status, the command pipe or the tunnel service.
type hubManager struct {
	mu                 sync.Mutex
	code               string
	file               string
	protect, unprotect func([]byte) ([]byte, error)
	remember           bool
}

var errHubSave = errors.New("无法加密保存管理码，请检查用户配置目录权限")
var errHubRead = errors.New("无法读取已保存的管理码，请确认 Windows 账户或重新输入管理码")

// Defer decryption and remote validation until the user opens Hub management.
func (m *hubManager) initStore(dir string, protect, unprotect func([]byte) ([]byte, error)) bool {
	m.file = filepath.Join(dir, "hub-admin.dpapi")
	m.protect, m.unprotect = protect, unprotect
	_, err := os.Lstat(m.file)
	m.remember = !errors.Is(err, os.ErrNotExist)
	return m.remember
}

func (m *hubManager) load() (string, error) {
	info, err := os.Lstat(m.file)
	if err != nil || !info.Mode().IsRegular() {
		return "", errHubRead
	}
	f, err := os.Open(m.file)
	if err != nil {
		return "", errHubRead
	}
	defer f.Close()
	const limit = 8192
	cipher, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || len(cipher) == 0 || len(cipher) > limit {
		return "", errHubRead
	}
	raw, err := m.unprotect(cipher)
	if err != nil {
		return "", errHubRead
	}
	defer clear(raw)
	code := string(raw)
	if !relay.IsAdminCode(code) {
		return "", errHubRead
	}
	return code, nil
}

func (m *hubManager) store(code string) error {
	if code == "" {
		if m.file != "" {
			if err := os.Remove(m.file); err != nil && !errors.Is(err, os.ErrNotExist) {
				return errors.New("无法删除已保存的管理码，请检查用户配置目录权限后重试")
			}
		}
		m.remember = false
		return nil
	}
	raw := []byte(code)
	defer clear(raw)
	if m.file == "" || m.protect == nil || saveProtected(m.file, raw, m.protect) != nil {
		return errHubSave
	}
	m.remember = true
	return nil
}

func (m *hubManager) login(ctx context.Context, code string, remember bool) (relay.Management, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	code = strings.TrimSpace(code)
	result, err := relay.Manage(ctx, code, "status")
	if err != nil {
		return relay.Management{}, err
	}
	saved := ""
	if remember {
		saved = code
	}
	if err = m.store(saved); err != nil {
		return relay.Management{}, err
	}
	m.code = code
	return result, nil
}

func (m *hubManager) manage(ctx context.Context, action string) (relay.Management, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	code := m.code
	if code == "" && m.remember && action == "status" {
		var err error
		if code, err = m.load(); err != nil {
			return relay.Management{}, err
		}
	}
	if code == "" {
		return relay.Management{}, errors.New("请先输入 Hub 管理码")
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	v, err := relay.Manage(ctx, code, action)
	if err != nil {
		return v, err
	}
	m.code = code
	if action == "rotate-admin" || action == "rotate-revoke" {
		m.code = v.Invite
		if m.remember {
			// The Hub has already rotated the code. Return it even on a disk error.
			return v, m.store(m.code)
		}
	}
	return v, nil
}

func (m *hubManager) logout() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.store(""); err != nil {
		return err
	}
	m.code = ""
	return nil
}

// Use the authenticated session only after explicit confirmation. Do not
// promote an existing member if another client joined between display and click.
func (m *hubManager) join(p *profile) error {
	return m.joinWith(func(code string) error {
		p.mesh.mu.Lock()
		defer p.mesh.mu.Unlock()
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.mesh.managed && !p.mesh.revoked {
			return errors.New("本机已加入 Hub 网络，请查看「设备」")
		}
		return p.groupCommand([]string{"join", code})
	})
}

func (m *hubManager) joinWith(enroll func(string) error) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.code == "" {
		return errors.New("请先连接 Hub 管理")
	}
	return enroll(m.code)
}
