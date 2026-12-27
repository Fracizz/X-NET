package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"maps"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"x-net/internal/meshrelay"
	"x-net/internal/wire"
)

type MeshPeerView struct {
	Name, Address, Fingerprint, Path  string
	PathReason                        string `json:",omitempty"` // why traffic is relayed
	Online                            bool
	LatencyMS                         int64
	TxBytes, RxBytes, TxBps, RxBps    uint64
	RouteProblems                     map[string]string `json:",omitempty"`
	Shared, Accepted, Offered, Active []Prefix
	Mapped                            []Mapping         `json:",omitempty"`
	Suggested                         map[string]string `json:",omitempty"` // free ranges for conflicting offers
}
type MeshRelayView struct {
	Host    string
	Online  bool
	Problem string `json:",omitempty"`
}
type MeshView struct {
	Revoked                                     bool     `json:",omitempty"`
	SharedAll                                   []Prefix `json:",omitempty"`
	Admin                                       bool
	Managed                                     bool
	Running, VirtualReady, AutoStart            bool
	Name, Address, Listen, Fingerprint, Problem string
	Card                                        string `json:",omitempty"`
	Endpoints                                   []string
	Peers                                       []MeshPeerView
	Relays                                      []MeshRelayView
}
type meshManager struct {
	mu          sync.Mutex
	dir         string
	c           MeshConfig
	net         *meshNetwork
	problem     string
	managed     bool
	revoked     bool
	syncProblem string
	open        func(MeshConfig) (*meshNetwork, error) // replaced in tests
}

// eventDir holds the log. The boot service keeps it next to its identity, so
// that uninstalling with any version of X-Net removes both.
func (m *meshManager) eventDir() string {
	if m.dir != "" && machineScope(m.groupDir()) {
		return m.groupDir()
	}
	return m.dir
}

func meshFingerprint(key [32]byte) string {
	sum := sha256.Sum256(key[:])
	return hex.EncodeToString(sum[:12])
}
func (m *meshManager) view() MeshView {
	c := m.c
	s := MeshView{Revoked: m.managed && m.revoked, SharedAll: c.SharedAll, Managed: m.managed, Admin: m.managed && !m.revoked && c.Admin, AutoStart: c.AutoStart, Running: m.net != nil, Name: c.Name, Listen: c.Listen, Problem: m.problem, Endpoints: c.Endpoints}
	if !c.Address.IsValid() {
		return s
	}
	s.Address = c.Address.String()
	key, _ := wire.Public(c.Private)
	s.Fingerprint = meshFingerprint(key)
	var conflicts []Prefix
	if n := m.net; n != nil {
		n.mu.RLock()
		s.Problem = n.problem
		conflicts = n.conflicts
		n.mu.RUnlock()
		a := n.tun.Load()
		s.VirtualReady = a != nil && !a.Closed()
	}
	if m.syncProblem != "" {
		s.Problem = m.syncProblem + " " + s.Problem
	}
	for i, code := range c.Relays {
		h, _ := meshrelay.Validate(code)
		v := MeshRelayView{Host: h}
		if m.net != nil {
			v.Online, v.Problem = m.net.relays[i].Online(), m.net.relays[i].Problem()
		}
		s.Relays = append(s.Relays, v)
	}
	for i, spec := range c.Peers {
		v := MeshPeerView{Name: spec.Name, Address: spec.Address.String(), Fingerprint: meshFingerprint(spec.Key), Path: "offline", Shared: c.sharedWith(spec), Accepted: spec.Accepted, Mapped: spec.Mapped}
		if n := m.net; n != nil {
			p := n.peers[i]
			p.mu.RLock()
			v.TxBytes, v.RxBytes = p.tx.Load(), p.rx.Load()
			if p.live() {
				if time.Since(p.pongAt) < meshExpiry {
					v.LatencyMS = p.rtt
				}
				if time.Since(p.sampleAt) < 3*time.Second {
					v.TxBps, v.RxBps = p.txRate, p.rxRate
				}
				v.Online = true
				v.Path, v.PathReason = n.path(p)
				v.Offered = p.offered
				v.Accepted = spec.acceptedRoutes(v.Offered)
				v.RouteProblems = maps.Clone(p.skipped)
				if s.VirtualReady {
					v.Active = slices.Clone(p.active)
				}
			}
			p.mu.RUnlock()
		}
		v.routeProblems(s, conflicts)
		s.Peers = append(s.Peers, v)
	}
	return s
}

const conflictReason = "本机路由冲突，自动重试"

// suggestMappings finds a free range for every offer that collides with this
// device's own networks or another peer's. Nothing is installed: the adapter
// checks the full routing table after the user confirms.
func (s *MeshView) suggestMappings(local []Candidate) {
	busy := append([]Prefix{meshOverlay}, s.SharedAll...)
	for _, c := range local {
		busy = append(busy, c.CIDR)
	}
	for _, v := range s.Peers {
		busy = append(busy, v.Shared...)
		busy = append(busy, v.Offered...)
		for _, m := range v.Mapped {
			busy = append(busy, m.Local)
		}
	}
	for i := range s.Peers {
		v := &s.Peers[i]
		for _, r := range v.Offered {
			reason := v.RouteProblems[r.String()]
			if !strings.HasPrefix(reason, "与") && reason != conflictReason {
				continue
			}
			if alias, ok := freeRange(r, busy); ok {
				if v.Suggested == nil {
					v.Suggested = make(map[string]string)
				}
				v.Suggested[r.String()] = alias.String()
				busy = append(busy, alias)
			}
		}
	}
}
func (v *MeshPeerView) routeProblems(s MeshView, conflicts []Prefix) {
	for _, r := range v.Accepted {
		if slices.Contains(v.Active, r) || v.RouteProblems[r.String()] != "" {
			continue
		}
		var reason string
		switch {
		case !s.Running:
			reason = "网络已停止"
		case !v.Online:
			reason = "对端离线"
		case !slices.Contains(v.Offered, r):
			reason = "对方未共享"
		case !s.VirtualReady:
			reason = "虚拟网卡未就绪"
		case slices.Contains(conflicts, localRoute(r, v.Mapped)):
			reason = conflictReason
		case s.Problem != "":
			reason = "路由未安装，自动重试"
		default:
			reason = "正在安装路由"
		}
		if v.RouteProblems == nil {
			v.RouteProblems = make(map[string]string)
		}
		v.RouteProblems[r.String()] = reason
	}
}
func (m *meshManager) stop() {
	m.syncProblem = ""
	if m.net != nil {
		m.net.close()
		m.net = nil
		events.Info("网络已停止", "ip", m.c.Address)
	}
}

// load reads the saved identity without starting the network.
func (m *meshManager) load(dir string) error {
	m.dir = dir
	c, e := loadMesh(m.groupDir())
	if e == nil && c.Address.IsValid() {
		if len(c.Relays) != 1 {
			return errors.New("Hub 设备配置不完整")
		}
		m.managed = true
	} else if e == nil {
		c, e = loadMesh(dir)
	}
	if e != nil {
		return e
	}
	m.c = c
	return nil
}
func (p *profile) setupMesh(dir string) {
	m := &p.mesh
	if e := m.load(dir); e != nil {
		m.problem = e.Error()
		return
	}
	if m.c.AutoStart {
		if err := p.upMesh(); err != nil {
			m.problem = err.Error()
		}
	}
}
func (p *profile) upMesh() error {
	m := &p.mesh
	if m.net != nil {
		return nil
	}
	if p.guard != nil {
		if err := p.guard(); err != nil {
			return err
		}
	}
	open := m.open
	if open == nil {
		open = openMeshNetwork
	}
	n, e := open(m.c)
	if e != nil {
		if m.problem != e.Error() {
			events.Error("网络启动失败", "error", e)
		}
		m.problem = e.Error()
		return e
	}
	events.Info("网络已启动", "name", m.c.Name, "ip", m.c.Address, "devices", len(m.c.Peers))
	m.net = n
	m.problem = ""
	p.retire()
	if m.managed {
		go p.watchGroup(n)
	}
	return nil
}
func (p *profile) meshCommand(args []string) (MeshView, error) {
	m := &p.mesh
	if len(args) == 0 {
		return MeshView{}, errors.New("请使用 mesh status、init、card、add、up 或 down")
	}
	if args[0] == "join" || args[0] == "leave" || args[0] == "forget" || args[0] == "rename" || args[0] == "hub" {
		if e := p.groupCommand(args); e != nil {
			return MeshView{}, e
		}
		return m.view(), nil
	}
	switch args[0] {
	case "share", "unshare", "accept", "drop", "map":
		// The desktop appends the fingerprint it showed when asking.
		if args[0] == "map" && len(args) == 5 || args[0] != "map" && len(args) == 4 {
			if !m.managed || !slices.ContainsFunc(m.c.Peers, func(peer MeshPeer) bool {
				return peer.Address.String() == args[1] && meshFingerprint(peer.Key) == args[len(args)-1]
			}) {
				return MeshView{}, errors.New("设备身份已变更，请重新确认授权")
			}
			args = args[:len(args)-1]
		}
	}
	if m.managed {
		switch args[0] {
		case "status", "up", "down", "autostart", "share", "unshare", "accept", "drop", "map":
		default:
			return MeshView{}, errors.New("当前设备由 Hub 管理，设备列表会自动同步")
		}
	}
	switch args[0] {
	case "status":
		v := m.view()
		v.suggestMappings(candidates(meshOverlay))
		return v, nil
	case "preview":
		if len(args) != 2 {
			return MeshView{}, errors.New("请提供设备卡")
		}
		peer, e := parseMeshCard(args[1])
		if e != nil {
			return MeshView{}, e
		}
		tmp := m.c
		tmp.Peers = slices.Clone(m.c.Peers)
		if e = tmp.edit([]string{"add", args[1]}); e != nil {
			return MeshView{}, e
		}
		if e = validateMesh(tmp); e != nil {
			return MeshView{}, e
		}
		return MeshView{Peers: []MeshPeerView{{Name: peer.Name, Address: peer.Address.String(), Fingerprint: meshFingerprint(peer.Key)}}}, nil
	case "card":
		_, code, e := meshEdit(m.storageDir(), m.c, args)
		return MeshView{Card: code}, e
	case "up":
		if len(args) != 1 || !m.c.Address.IsValid() {
			return MeshView{}, errors.New("请先初始化多设备网络")
		}
		if e := p.upMesh(); e != nil {
			return MeshView{}, e
		}
		return m.view(), nil
	case "down":
		m.stop()
		if !m.c.AutoStart {
			return m.view(), nil
		}
		args = []string{"autostart", "off"}
	case "share":
		// Automatic routes are intentionally absent from the persisted config.
		// Never export one as a local share to a third device.
		if len(args) == 3 {
			if r, err := netip.ParsePrefix(args[2]); err == nil {
				for _, peer := range m.view().Peers {
					if slices.ContainsFunc(localRoutes(peer.Active, peer.Mapped), r.Overlaps) {
						return MeshView{}, errors.New("不能转发已接入的网段，请先关闭接入")
					}
				}
			}
		}
	case "accept", "map":
		if args[0] == "map" && len(args) == 4 && args[3] == "off" {
			break
		}
		if args[0] == "accept" && len(args) != 3 || args[0] == "map" && len(args) != 4 {
			return MeshView{}, errors.New("请指定对端和网段，映射时还需提供本机使用的网段")
		}
		ip, e := netip.ParsePrefix(args[2])
		if e != nil || !slices.ContainsFunc(m.view().Peers, func(v MeshPeerView) bool {
			return v.Online && v.Address == args[1] && slices.Contains(v.Offered, ip)
		}) {
			return MeshView{}, errors.New("尚未收到该设备的有效共享授权")
		}
	case "autostart":
		if len(args) == 2 && args[1] == "on" && m.net == nil {
			return MeshView{}, errors.New("请先成功启动多设备网络")
		}
	}
	next, _, e := meshEdit(m.storageDir(), m.c, args)
	if e != nil {
		return MeshView{}, e
	}
	m.c = next
	if m.net != nil && args[0] != "autostart" && args[0] != "relay" {
		if e = m.refreshPeers(); e != nil {
			return MeshView{}, e
		}
	} else if m.net != nil && args[0] != "autostart" {
		m.stop()
		if e = p.upMesh(); e != nil {
			return MeshView{}, e
		}
	}
	return m.view(), nil
}

// The new configuration is already durable. Fail closed on a partial update.
func (m *meshManager) refreshPeers() error {
	if err := m.net.updatePeers(m.c); err != nil {
		m.stop()
		m.problem = err.Error()
		return err
	}
	return nil
}
func (p *profile) dispatch(args []string) (any, error) {
	if len(args) > 0 && args[0] == "check" {
		return p.checkPeer(args[1:])
	}
	if len(args) >= 2 && args[0] == "mesh" {
		switch args[1] {
		case "invite", "invitations", "revoke", "manage":
			return p.mesh.adminCommand(args[1:])
		}
	}
	m := &p.mesh
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(args) == 0 {
		return nil, errors.New("缺少命令")
	}
	if args[0] == "mesh" {
		p.mu.Lock()
		defer p.mu.Unlock()
		return p.meshCommand(args[1:])
	}
	s := m.view()
	switch args[0] {
	case "status":
		local := candidates(meshOverlay)
		s.suggestMappings(local)
		return State{Name: computerName(), Candidates: local, Mesh: &s}, nil
	case "diagnose":
		if len(args) != 1 {
			return nil, errors.New("用法：x-net diagnose [文件]")
		}
		return diagnosis(State{Name: computerName(), Mesh: &s}, m.eventDir()), nil
	case "peers":
		return append([]MeshPeerView{}, s.Peers...), nil
	case "probe":
		return testMeshService(s, args)
	case "ping":
		if len(args) == 2 && s.VirtualReady {
			for _, v := range s.Peers {
				if v.Online && v.Address == args[1] {
					return systemPeerPing(v.Address)
				}
			}
		}
		return nil, errors.New("请指定在线设备的虚拟 IP")
	case "join", "share", "unshare", "accept", "drop", "disconnect":
		return nil, errors.New("双端网络已移除，请改用 x-net mesh 命令，邀请码以 xni1. 开头")
	}
	return nil, errors.New("不支持的命令，请运行 x-net help 查看用法")
}
func (p *profile) closeMesh() { p.mesh.mu.Lock(); defer p.mesh.mu.Unlock(); p.mesh.stop() }
