package main

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"x-net/internal/relay"
	"x-net/internal/wire"
)

// A stopped manual mesh stays intact while the Hub network is in use.
func (m *meshManager) groupDir() string { return filepath.Join(m.dir, "hub-network") }
func (m *meshManager) storageDir() string {
	if m.managed {
		return m.groupDir()
	}
	return m.dir
}

// Only the exact same public key at the same address keeps its grants.
// A recycled address or a matching display name confers no access.
func groupConfig(c MeshConfig, members []relay.Member) (MeshConfig, bool, error) {
	key, err := wire.Public(c.Private)
	if err != nil {
		return c, false, err
	}
	next := c
	next.Peers = nil
	found := false
	restart := len(members) != len(c.Peers)+1
	for _, v := range members {
		if v.Key == key {
			if found || c.Address.IsValid() && c.Address != v.Address {
				return c, false, errors.New("Hub 返回的本机地址与原身份不符")
			}
			found = true
			next.Address, next.Name = v.Address, v.Name
			continue
		}
		peer := MeshPeer{Key: v.Key, Address: v.Address, Name: v.Name}
		idx := len(next.Peers)
		if idx >= len(c.Peers) || c.Peers[idx].Key != v.Key || c.Peers[idx].Address != v.Address {
			restart = true
		}
		for _, old := range c.Peers {
			if old.Key == v.Key && old.Address == v.Address {
				peer.Shared, peer.Accepted = old.Shared, old.Accepted
				break
			}
		}
		next.Peers = append(next.Peers, peer)
	}
	if !found {
		return c, false, errors.New("Hub 未返回本机身份")
	}
	if reflect.DeepEqual(c, next) {
		return c, false, nil
	}
	return next, restart, validateMesh(next)
}

func (p *profile) groupCommand(args []string) error {
	m := &p.mesh
	if args[0] == "join" {
		if len(args) != 2 {
			return errors.New("请通过标准输入提供 Hub 组网码")
		}
		if m.managed {
			return errors.New("已保存 Hub 网络，请直接启动或先退出原网络")
		}
		if m.net != nil || m.c.AutoStart {
			return errors.New("请先停止当前多设备网络")
		}
		if err := p.checkMeshStart(); err != nil {
			return err
		}
		device, err := relay.NewDeviceCode(args[1])
		if err != nil {
			return err
		}
		priv, pub, err := wire.Generate()
		if err != nil {
			return err
		}
		c := MeshConfig{Private: priv, Listen: ":16007", Relays: []string{device}, AutoStart: true}
		members, err := relay.SyncGroup(context.Background(), device, pub, computerName(), args[1], false)
		if err != nil {
			return err
		}
		c, _, err = groupConfig(c, members)
		if err == nil {
			err = saveMesh(m.groupDir(), MeshConfig{}, c)
		}
		if err != nil {
			_, _ = relay.SyncGroup(context.Background(), device, pub, "", "", true)
			return err
		}
		m.c, m.managed = c, true
		return p.upMesh()
	}
	if !m.managed {
		return errors.New("本机尚未加入 Hub 多设备网络")
	}
	key, err := wire.Public(m.c.Private)
	if err != nil {
		return err
	}
	if args[0] == "leave" {
		if len(args) != 1 {
			return errors.New("用法：mesh leave")
		}
		manual, err := loadMesh(m.dir)
		if err != nil {
			return err
		}
		if _, err = relay.SyncGroup(context.Background(), m.c.Relays[0], key, "", "", true); err != nil {
			return err
		}
		m.stop()
		if err = saveMesh(m.groupDir(), m.c, MeshConfig{}); err != nil {
			return err
		}
		m.c, m.managed, m.problem = manual, false, ""
		return nil
	}
	if len(args) != 2 || !validName(args[1]) {
		return errors.New("请输入 1 至 32 字的设备名称")
	}
	members, err := relay.SyncGroup(context.Background(), m.c.Relays[0], key, strings.TrimSpace(args[1]), "", false)
	if err != nil {
		return err
	}
	return p.installGroup(members)
}

func (p *profile) installGroup(members []relay.Member) error {
	m := &p.mesh
	next, restart, err := groupConfig(m.c, members)
	if err != nil {
		return err
	}
	if reflect.DeepEqual(next, m.c) {
		return nil
	}
	if err = saveMesh(m.groupDir(), m.c, next); err != nil {
		return err
	}
	m.c = next
	if restart && m.net != nil {
		m.stop()
		return p.upMesh()
	}
	return nil
}

// Fetch outside the command locks. Discard old replies after a rename, stop,
// network change or leave. A name-only update leaves all tunnels running.
func (p *profile) watchGroup(n *meshNetwork) {
	m := &p.mesh
	tick := time.NewTicker(4 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-n.ctx.Done():
			return
		case <-tick.C:
		}
		m.mu.Lock()
		if m.net != n {
			m.mu.Unlock()
			return
		}
		before := m.c
		m.mu.Unlock()
		members, err := relay.SyncGroup(n.ctx, n.c.Relays[0], n.pub, "", "", false)
		m.mu.Lock()
		if m.net != n {
			m.mu.Unlock()
			return
		}
		if reflect.DeepEqual(before, m.c) {
			if err == nil {
				p.mu.Lock()
				err = p.installGroup(members)
				p.mu.Unlock()
			}
			m.syncProblem = ""
			if err != nil {
				m.syncProblem = "同步 Hub 设备失败：" + err.Error()
			}
		}
		m.mu.Unlock()
	}
}
