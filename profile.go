package main

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
)

// Preferences is the only profile data made available to the desktop view.
type Preferences struct {
	AutoStart, Tray bool
	// Retired tells a user of the former two-device mode to join again.
	Retired bool
	Problem string
}

type savedProfile struct {
	Tray bool
	// Credentials of the former two-device (A/B) mode. They are not used,
	// only kept until this device joins a multi-device network, so that an
	// older version can still be started again.
	Remember, RememberRoutes bool            `json:",omitempty"`
	Name, Code               string          `json:",omitempty"`
	Shared, Accepted         json.RawMessage `json:",omitempty"`
	Mappings                 json.RawMessage `json:",omitempty"`
}

type profile struct {
	mesh    meshManager
	mu      sync.Mutex
	file    string
	protect func([]byte) ([]byte, error)
	saved   savedProfile
	problem string
	guard   func() error
}

func readProfile(dir string, protect, unprotect func([]byte) ([]byte, error)) *profile {
	p := &profile{saved: savedProfile{Tray: true}, file: filepath.Join(dir, "desktop.dpapi"), protect: protect}
	f, err := os.Open(p.file)
	if errors.Is(err, os.ErrNotExist) {
		return p
	}
	p.problem = "无法读取已保存的设置，请重新配置"
	if err != nil {
		return p
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 16385))
	if err != nil || len(b) == 0 || len(b) > 16384 {
		return p
	}
	raw, err := unprotect(b)
	if err != nil {
		return p
	}
	defer clear(raw)
	var s savedProfile
	if json.Unmarshal(raw, &s) != nil {
		return p
	}
	if s.Code == "" {
		s = savedProfile{Tray: s.Tray}
	}
	p.saved, p.problem = s, ""
	return p
}

// A write is always an atomic replacement of the protected payload. When all
// preferences are back to defaults, remove the file instead.
func (p *profile) save(s savedProfile) error {
	if p.file == "" {
		p.saved = s
		return nil
	}
	err := func() error {
		if s.Tray && s.Code == "" {
			if err := os.Remove(p.file); !errors.Is(err, os.ErrNotExist) {
				return err
			}
			return nil
		}
		raw, err := json.Marshal(s)
		if err != nil {
			return err
		}
		defer clear(raw)
		return saveProtected(p.file, raw, p.protect)
	}()
	if err != nil {
		p.problem = "无法更新本机设置，请检查用户配置目录权限后重试"
		return errors.New(p.problem)
	}
	p.saved, p.problem = s, ""
	return nil
}

func saveProtected(path string, raw []byte, protect func([]byte) ([]byte, error)) error {
	b, err := protect(raw)
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".desktop-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(b)
	err = errors.Join(err, f.Sync(), f.Close())
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func (p *profile) preferences() Preferences {
	p.mu.Lock()
	defer p.mu.Unlock()
	return Preferences{Tray: p.saved.Tray, Retired: p.saved.Code != "", Problem: p.problem}
}

func (p *profile) setTray(tray bool) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	s := p.saved
	s.Tray = tray
	return p.save(s)
}

// retire forgets the credentials of the two-device mode. The caller holds mu.
func (p *profile) retire() {
	if p.saved.Code != "" {
		_ = p.save(savedProfile{Tray: p.saved.Tray}) // reported by preferences
	}
}
