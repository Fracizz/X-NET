package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"x-net/internal/meshrelay"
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
	membershipChanged := len(members) != len(c.Peers)+1
	for _, v := range members {
		if v.Key == key {
			if found || c.Address.IsValid() && c.Address != v.Address {
				return c, false, errors.New("Hub 返回的本机地址与原身份不符")
			}
			found = true
			next.Address, next.Name, next.Admin = v.Address, v.Name, v.Admin
			continue
		}
		peer := MeshPeer{Key: v.Key, Address: v.Address, Name: v.Name}
		idx := len(next.Peers)
		if idx >= len(c.Peers) || c.Peers[idx].Key != v.Key || c.Peers[idx].Address != v.Address {
			membershipChanged = true
		}
		for _, old := range c.Peers {
			if old.Key == v.Key && old.Address == v.Address {
				peer.Shared, peer.Accepted, peer.Dropped, peer.Mapped = old.Shared, old.Accepted, old.Dropped, old.Mapped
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
	return next, membershipChanged, validateMesh(next)
}

// A device keeps the identity it offered until the Hub's answer is known.
// Retrying after a lost reply then finds the registration already made,
// instead of consuming another use and leaving an unknown device behind.
type pendingJoin struct {
	Device  string
	Private []byte
}

func (m *meshManager) pendingFile() string {
	return filepath.Join(m.groupDir(), "pending"+filepath.Ext(meshFilename))
}

func (m *meshManager) clearPending() { _ = os.Remove(m.pendingFile()) }

func (m *meshManager) joinIdentity(code, host string, pin []byte) (string, [32]byte, error) {
	if b, err := os.ReadFile(m.pendingFile()); err == nil && len(b) <= 16384 {
		raw, err := openMeshData(m.groupDir(), b)
		var old pendingJoin
		if err == nil && json.Unmarshal(raw, &old) == nil && len(old.Private) == 32 {
			if _, oldPin, token, err := meshrelay.DeviceCredentials(old.Device); err == nil && bytes.Equal(oldPin, pin) {
				device, err := meshrelay.DeviceCode(host, pin, token)
				return device, [32]byte(old.Private), err
			}
		}
	}
	device, err := relay.NewDeviceCode(code)
	if err != nil {
		return "", [32]byte{}, err
	}
	private, _, err := wire.Generate()
	if err != nil {
		return "", private, err
	}
	raw, err := json.Marshal(pendingJoin{device, private[:]})
	if err != nil {
		return "", private, err
	}
	defer clear(raw)
	return device, private, saveProtected(m.pendingFile(), raw, func(b []byte) ([]byte, error) { return protectMeshData(m.groupDir(), b) })
}

// useHub stores a verified new address of the same Hub, whose certificate
// fingerprint has not changed.
func (p *profile) useHub(device string) error {
	m := &p.mesh
	next := m.c
	next.Relays = []string{device}
	if err := validateMesh(next); err != nil {
		return err
	}
	if err := saveMesh(m.groupDir(), m.c, next); err != nil {
		return err
	}
	m.c = next
	if m.net == nil {
		return nil
	}
	m.stop()
	return p.upMesh()
}

func (p *profile) moveHub(host string) error {
	m := &p.mesh
	_, pin, token, err := meshrelay.DeviceCredentials(m.c.Relays[0])
	if err != nil {
		return err
	}
	device, err := meshrelay.DeviceCode(strings.TrimSpace(host), pin, token)
	if err != nil {
		return errors.New("请输入 Hub 的新地址，例如 hub.example.com:16004")
	}
	key, err := wire.Public(m.c.Private)
	if err != nil {
		return err
	}
	// The pinned certificate proves that this is the original Hub.
	members, err := relay.SyncGroup(context.Background(), device, key, "", "", false)
	if err != nil {
		return fmt.Errorf("无法通过新地址连接原 Hub，设置未更改：%w", err)
	}
	if err = p.useHub(device); err != nil {
		return err
	}
	return p.installGroup(members)
}

// rejoin handles a code pasted on a device that already has an identity. It
// reports true if that identity was removed by the Hub and must be replaced.
func (p *profile) rejoin(code, host string, pin []byte) (bool, error) {
	m := &p.mesh
	if m.revoked {
		return true, nil
	}
	current, currentPin, token, err := meshrelay.DeviceCredentials(m.c.Relays[0])
	if err != nil {
		return false, err
	}
	if !bytes.Equal(pin, currentPin) {
		return false, errors.New("本机已加入其他 Hub 网络，请先退出原网络")
	}
	key, err := wire.Public(m.c.Private)
	if err != nil {
		return false, err
	}
	device, moved := m.c.Relays[0], host != current
	if moved {
		if device, err = meshrelay.DeviceCode(host, pin, token); err != nil {
			return false, err
		}
	}
	sync := func(credential string) ([]relay.Member, error) {
		return relay.SyncGroup(context.Background(), device, key, "", credential, false)
	}
	// Never spend an invitation while this device is still a member.
	admin := relay.IsAdminCode(code)
	var members []relay.Member
	if admin {
		members, err = sync(code)
	}
	if !admin || errors.Is(err, relay.ErrJoinDenied) {
		denied := err
		if members, err = sync(""); err == nil && admin {
			err = denied
		}
	}
	if errors.Is(err, relay.ErrDeviceRemoved) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	if moved {
		if err = p.useHub(device); err != nil {
			return false, err
		}
	}
	if err = p.installGroup(members); err != nil || admin || moved {
		return false, err
	}
	return false, errors.New("本机已在此网络中，无需重复加入。邀请码未使用，可留给其他设备")
}

func (p *profile) joinGroup(code string) error {
	m := &p.mesh
	host, pin, err := relay.CodeHost(code)
	if err != nil {
		return err
	}
	var old MeshConfig
	if m.managed {
		if replace, err := p.rejoin(code, host, pin); err != nil || !replace {
			return err
		}
		m.stop()
		old = m.c
	} else if m.net != nil || m.c.AutoStart {
		return errors.New("请先停止当前多设备网络")
	}
	if p.guard != nil {
		if err := p.guard(); err != nil {
			return err
		}
	}
	device, private, err := m.joinIdentity(code, host, pin)
	if err != nil {
		return err
	}
	pub, err := wire.Public(private)
	if err != nil {
		return err
	}
	members, err := relay.SyncGroup(context.Background(), device, pub, computerName(), code, false)
	switch {
	case errors.Is(err, relay.ErrJoinDenied):
		m.clearPending()
		return err
	case errors.Is(err, relay.ErrGroupFull):
		return err
	case err != nil:
		return fmt.Errorf("加入未完成，请用同一份码重试，不会重复占用名额：%w", err)
	}
	c := MeshConfig{Private: private, Listen: ":16007", Relays: []string{device}, AutoStart: true}
	c, _, err = groupConfig(c, members)
	if err == nil {
		err = saveMesh(m.groupDir(), old, c)
	}
	if err != nil {
		if _, e := relay.SyncGroup(context.Background(), device, pub, "", "", true); e == nil {
			m.clearPending()
		}
		return err
	}
	m.clearPending()
	m.c, m.managed, m.revoked, m.problem = c, true, false, ""
	return p.upMesh()
}

func (p *profile) groupCommand(args []string) error {
	m := &p.mesh
	if args[0] == "join" {
		if len(args) != 2 {
			return errors.New("请通过标准输入提供组网邀请码或 Hub 管理码")
		}
		return p.joinGroup(args[1])
	}
	if !m.managed {
		return errors.New("本机尚未加入 Hub 多设备网络")
	}
	key, err := wire.Public(m.c.Private)
	if err != nil {
		return err
	}
	if args[0] == "hub" {
		if len(args) != 2 {
			return errors.New("用法：mesh hub HOST:PORT")
		}
		return p.moveHub(args[1])
	}
	if args[0] == "leave" || args[0] == "forget" {
		if len(args) != 1 {
			return errors.New("用法：mesh leave 或 mesh forget")
		}
		manual, err := loadMesh(m.dir)
		if err != nil {
			return err
		}
		if args[0] == "leave" {
			if _, err = relay.SyncGroup(context.Background(), m.c.Relays[0], key, "", "", true); err != nil {
				return err
			}
		}
		m.stop()
		if err = saveMesh(m.groupDir(), m.c, MeshConfig{}); err != nil {
			return err
		}
		m.c, m.managed, m.problem, m.revoked = manual, false, "", false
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
	next, membershipChanged, err := groupConfig(m.c, members)
	if err != nil {
		return err
	}
	if reflect.DeepEqual(next, m.c) {
		return nil
	}
	if err = saveMesh(m.groupDir(), m.c, next); err != nil {
		// Never continue serving a revoked member on a stale roster.
		if membershipChanged {
			m.stop()
			m.problem = err.Error()
		}
		return err
	}
	m.c = next
	if membershipChanged && m.net != nil {
		return m.refreshPeers()
	}
	return nil
}

// Fetch outside the command locks. Discard old replies after a rename, stop,
// network change or leave. A name-only update leaves all tunnels running.
func (p *profile) watchGroup(n *meshNetwork) {
	m := &p.mesh
	tick := time.NewTimer(0)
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
		tick.Reset(4 * time.Second)
		m.mu.Lock()
		if m.net != n {
			m.mu.Unlock()
			return
		}
		if reflect.DeepEqual(before, m.c) {
			if err == nil {
				p.mu.Lock()
				err = p.installGroup(members)
				if err == nil {
					m.revoked = false
				}
				p.mu.Unlock()
			}
			previous := m.syncProblem
			m.syncProblem = ""
			if err != nil {
				m.syncProblem = "同步 Hub 设备失败：" + err.Error()
			}
			if m.syncProblem != previous {
				events.Info("Hub 同步", "problem", m.syncProblem)
			}
			if err != nil {
				if errors.Is(err, relay.ErrDeviceRemoved) {
					m.revoked = true
					m.stop()
					m.problem = err.Error()
				}
			}
		}
		m.mu.Unlock()
	}
}
