package main

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sync"
)

// Preferences is the only profile data made available to the desktop view.
type Preferences struct {
	Remember, AutoStart, Tray, RememberRoutes bool
	Problem                                   string
}

// Persist only explicit grants, in the same encrypted record as the invite.
// Never persist peer offers, active routes, or administrator credentials.
type savedProfile struct {
	Remember, Tray, RememberRoutes bool
	Name, Code                     string
	Shared, Accepted               []Prefix
	Mappings                       []Mapping
}

type profile struct {
	mesh     meshManager
	d        *Desk
	mu       sync.Mutex
	file     string
	protect  func([]byte) ([]byte, error)
	saved    savedProfile
	problem  string
	restored bool
	guard    func() error
}

func readProfile(d *Desk, dir string, protect, unprotect func([]byte) ([]byte, error)) *profile {
	p := &profile{d: d, saved: savedProfile{Tray: true}, file: filepath.Join(dir, "desktop.dpapi"), protect: protect}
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
	if !s.Remember {
		s.Code, s.Name, s.RememberRoutes = "", "", false
	}
	if !s.RememberRoutes || s.Code == "" {
		s.Shared, s.Accepted, s.Mappings = nil, nil, nil
	}
	p.saved, p.problem = s, ""
	return p
}

// A write is always an atomic replacement of the protected payload. When all
// preferences are back to defaults, remove the cache instead.
func (p *profile) save(s savedProfile) error {
	if p.file == "" {
		return nil
	}
	if !s.Remember && s.Tray {
		err := os.Remove(p.file)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	raw, err := json.Marshal(s)
	if err != nil {
		return err
	}
	defer clear(raw)
	return saveProtected(p.file, raw, p.protect)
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
	return Preferences{Remember: p.saved.Remember, Tray: p.saved.Tray, RememberRoutes: p.saved.RememberRoutes, Problem: p.problem}
}

func (p *profile) set(remember, tray, rememberRoutes bool) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.guard != nil && remember {
		if err := p.guard(); err != nil {
			return err
		}
	}
	return p.update(remember, tray, rememberRoutes)
}

func (p *profile) update(remember, tray, rememberRoutes bool) error {
	s := savedProfile{Remember: remember, Tray: tray, RememberRoutes: remember && rememberRoutes}
	if remember {
		p.d.ops.Lock()
		if p.d.stop != nil {
			s.Name = p.d.cfg.name
			s.Code = p.d.cfg.invite.String()
			if s.RememberRoutes {
				s.Shared = slices.Clone(p.d.cfg.shared)
				s.Accepted = slices.Clone(p.d.cfg.accepted)
				s.Mappings = slices.Clone(p.d.cfg.mappings)
			}
		}
		p.d.ops.Unlock()
	}
	if err := p.save(s); err != nil {
		p.problem = "无法更新本机设置，请检查用户配置目录权限后重试"
		// Never leave a previous invite active after a switch or forget.
		if err := os.Remove(p.file); err == nil || errors.Is(err, os.ErrNotExist) {
			p.saved = savedProfile{Tray: true}
		} else {
			p.problem += "。旧凭据可能仍然保留"
		}
		return errors.New(p.problem)
	}
	p.saved, p.problem = s, ""
	return nil
}

// restore is called only by the Windows desktop. A manual action that arrived
// via local IPC before the UI was ready always takes precedence.
func (p *profile) restore() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.restored {
		return
	}
	p.restored = true
	if p.saved.Remember && p.saved.Code != "" {
		if p.guard != nil {
			if err := p.guard(); err != nil {
				p.problem = err.Error()
				return
			}
		}
		if err := p.d.restoreGrants(p.saved.Name, p.saved.Code, p.saved.Shared, p.saved.Accepted, p.saved.Mappings); err != nil {
			p.problem = "无法恢复已保存的网络或网段授权，请重新加入"
		}
	}
}

// Both GUI and local CLI actions enter here. The process shutdown path uses
// d.run directly, so an ordinary exit keeps explicitly remembered credentials.
func (p *profile) run(args []string) (any, error) {
	if p.file == "" || len(args) == 0 {
		return p.d.run(args)
	}
	switch args[0] {
	case "join", "disconnect", "share", "unshare", "accept", "drop":
	default:
		return p.d.run(args)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.guard != nil {
		if err := p.guard(); err != nil {
			return nil, err
		}
	}
	state, err := p.d.run(args)
	if err != nil {
		return state, err
	}
	p.restored = true
	switch args[0] {
	case "disconnect":
		err = p.update(false, p.saved.Tray, false)
	case "join":
		if p.saved.Remember {
			// Joining always clears the previous grants in Desk. A different
			// invitation also requires fresh consent to save future grants.
			rememberRoutes := p.saved.RememberRoutes
			p.d.ops.Lock()
			if p.saved.Code != "" && p.saved.Code != p.d.cfg.invite.String() {
				rememberRoutes = false
			}
			p.d.ops.Unlock()
			err = p.update(true, p.saved.Tray, rememberRoutes)
		}
	default:
		if p.saved.RememberRoutes {
			err = p.update(true, p.saved.Tray, true)
		}
	}
	return state, err
}
