package main

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"x-net/internal/adapter"
	"x-net/internal/lan"
	"x-net/internal/meshrelay"
	"x-net/internal/wire"
)

const meshExpiry = 7 * time.Second

// Each pair has independent pinned keys, an encrypted offer channel, a
// WireGuard device and an optional gateway. No peer is a transit router.
type meshLink struct {
	spec                           MeshPeer
	ctx                            context.Context
	cancel                         context.CancelFunc
	iceStarted                     bool
	tx, rx                         atomic.Uint64
	sampleAt                       time.Time
	prevTx, prevRx, txRate, rxRate uint64
	rtt                            int64
	pingAt, pongAt                 time.Time
	check                          tunnelCheck
	tunnel                         *wire.Link
	gw                             *lan.Gateway
	ice                            directPath
	endpoints                      []netip.AddrPort
	recentUDP                      atomic.Pointer[udpHint]
	lastProbe                      atomic.Int64
	mu                             sync.RWMutex
	last                           time.Time
	offered                        []Prefix
	allowed                        []Prefix // live LAN routes configured on this tunnel
	skipped                        map[string]string
	active                         []Prefix
	seen                           linkEvents
}

// linkEvents is the last recorded state of a peer, used by run only.
type linkEvents struct{ path, reason, problems string }
type udpHint struct {
	addr netip.AddrPort
	at   time.Time
}
type meshNetwork struct {
	ctx        context.Context
	cancel     context.CancelFunc
	c          MeshConfig
	pub        [32]byte
	udp        *net.UDPConn
	links      sync.RWMutex // protects peer membership and grants, before individual link locks
	dirty      atomic.Bool
	peers      []*meshLink
	keys       map[[32]byte]*meshLink
	relays     []*meshrelay.Client
	transports []netip.Addr
	tun        atomic.Pointer[adapter.Adapter]
	mu         sync.RWMutex
	problem    string
	// lastProblem outlives a retry, so that a lasting problem is logged once.
	lastProblem string
	conflicts   adapter.MeshConflicts
	relayState  []string // last recorded, used by run only
	done        sync.WaitGroup
	wake        chan struct{}
}

func openMeshNetwork(c MeshConfig) (*meshNetwork, error) {
	if err := validateMesh(c); err != nil {
		return nil, err
	}
	var socket *net.UDPConn
	if os.Getenv("XNET_RELAY_ONLY") == "1" {
		if len(c.Relays) == 0 {
			return nil, errors.New("仅中继模式需要先添加中继")
		}
	} else {
		addr, err := net.ResolveUDPAddr("udp4", c.Listen)
		if err != nil {
			return nil, err
		}
		socket, err = net.ListenUDP("udp4", addr)
		if err != nil {
			return nil, err
		}
	}
	var err error
	ctx, cancel := context.WithCancel(context.Background())
	m := &meshNetwork{ctx: ctx, cancel: cancel, c: c, udp: socket, keys: make(map[[32]byte]*meshLink), wake: make(chan struct{}, 1)}
	m.pub, _ = wire.Public(c.Private)
	if err = m.updatePeers(c); err != nil {
		m.close()
		return nil, err
	}
	nic, err := adapter.OpenMesh(c.Address, []Prefix{meshOverlay}, m.outbound)
	if err != nil {
		m.close()
		return nil, err
	}
	m.tun.Store(nic)
	// Do not accept packets while peers or the transport list are being built.
	ready := make(chan struct{})
	for _, code := range c.Relays {
		r := meshrelay.Start(ctx, code, m.pub, func(sender [32]byte, data []byte) {
			<-ready
			m.links.RLock()
			defer m.links.RUnlock()
			if peer := m.keys[sender]; peer != nil {
				peer.tunnel.In(data)
			}
		})
		m.relays = append(m.relays, r)
	}
	close(ready)
	if socket != nil {
		m.done.Go(m.readUDP)
	}
	m.done.Go(m.run)
	return m, nil
}
func (m *meshNetwork) close() {
	m.cancel()
	if m.udp != nil {
		m.udp.Close()
	}
	m.done.Wait()
	if nic := m.tun.Swap(nil); nic != nil {
		nic.Close()
	}
	m.links.Lock()
	defer m.links.Unlock()
	for _, p := range m.keys {
		p.close()
	}
	m.keys = nil
}
func (p *meshLink) close() {
	p.cancel()
	if p.gw != nil {
		p.gw.Close()
	}
	if p.tunnel != nil {
		p.tunnel.Close()
	}
}

func (m *meshNetwork) notify() {
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

func (m *meshNetwork) updatePeers(c MeshConfig) error {
	m.links.Lock()
	defer m.links.Unlock()
	transports, err := c.transportAddrs()
	if err != nil {
		return err
	}
	m.transports = transports
	var peers []*meshLink
	keys := make(map[[32]byte]*meshLink)
	for _, spec := range c.Peers {
		spec.Shared = c.sharedWith(spec)
		p := m.keys[spec.Key]
		fresh := p == nil || p.spec.Address != spec.Address
		if fresh {
			p = &meshLink{spec: spec, ice: directPath{incoming: make(chan iceOffer, 2)}}
			p.ctx, p.cancel = context.WithCancel(m.ctx)
			p.check.ctx = p.ctx
			p.check.send = func(id int64) {
				p.tunnel.Write(probe(m.c.Address, p.spec.Address, 5, id))
			}
			// Register before allocating resources so failure cleanup owns this link.
			if old := m.keys[spec.Key]; old != nil {
				old.close()
			}
			m.keys[spec.Key] = p
		}
		var err error
		if fresh {
			allowed := []Prefix{netip.PrefixFrom(spec.Address, 32)}
			p.tunnel, err = wire.New(m.c.Private, spec.Key, allowed, p.ice.send(func(b []byte) error { return m.send(p, b) }), func(b []byte) { m.receive(p, b) })
			if err != nil {
				return err
			}
		}
		if p.gw == nil && len(spec.Shared) > 0 {
			p.gw, err = lan.New(spec.Address, spec.Shared, p.writeData)
		} else if p.gw != nil && !slices.Equal(p.spec.Shared, spec.Shared) {
			err = p.gw.UpdateShares(spec.Shared)
		}
		if err != nil {
			return err
		}
		p.spec.Shared, p.spec.Accepted, p.spec.Dropped = spec.Shared, spec.Accepted, spec.Dropped
		p.spec.Endpoints = spec.Endpoints
		mapped := p.spec.Mapped
		p.spec.Mapped = spec.Mapped
		p.mu.Lock()
		p.active = slices.DeleteFunc(p.active, func(r Prefix) bool {
			return slices.Contains(spec.Dropped, r) || localRoute(r, mapped) != localRoute(r, spec.Mapped)
		})
		p.mu.Unlock()
		peers = append(peers, p)
		keys[spec.Key] = p
	}
	for k, p := range m.keys {
		if keys[k] != p {
			p.close()
		}
	}
	m.peers, m.keys = peers, keys
	m.dirty.Store(true)
	m.notify()
	return nil
}
func (p *meshLink) writeData(b []byte) {
	p.tx.Add(uint64(len(b)))
	p.tunnel.Write(b)
}

func (p *meshLink) hint() *udpHint {
	if h := p.recentUDP.Load(); h != nil && time.Since(h.at) < 3500*time.Millisecond {
		return h
	}
	return nil
}

// The outer public key demultiplexes datagrams only. An untrusted hint
// cannot mark a device online, authenticate IP packets or grant access.
func (m *meshNetwork) readUDP() {
	var b [1500]byte
	for {
		n, src, err := m.udp.ReadFromUDPAddrPort(b[:])
		if err != nil {
			if m.ctx.Err() != nil {
				return
			}
			continue
		}
		if n < 48 || n > 32+wire.MTU+32 {
			continue
		}
		m.links.RLock()
		p := m.keys[[32]byte(b[:32])]
		if p == nil || !slices.Contains(p.endpoints, src) {
			m.links.RUnlock()
			continue
		}
		p.recentUDP.Store(&udpHint{src, time.Now()})
		p.tunnel.In(b[32:n])
		m.links.RUnlock()
	}
}
func (m *meshNetwork) send(p *meshLink, b []byte) error {
	m.links.RLock()
	defer m.links.RUnlock()
	if p.ctx.Err() != nil {
		return context.Canceled
	}
	if m.udp != nil && len(p.endpoints) > 0 {
		var pkt [1500]byte
		copy(pkt[:], m.pub[:])
		copy(pkt[32:], b)
		if h := p.hint(); h != nil {
			if _, e := m.udp.WriteToUDPAddrPort(pkt[:32+len(b)], h.addr); e == nil {
				return nil
			}
		} else {
			// While relaying, probe static candidates at most once a second.
			// Never duplicate a whole transfer onto unreachable LANs.
			now := time.Now().Unix()
			last := p.lastProbe.Load()
			if len(m.relays) == 0 || (last != now && p.lastProbe.CompareAndSwap(last, now)) {
				for _, ep := range p.endpoints {
					_, _ = m.udp.WriteToUDPAddrPort(pkt[:32+len(b)], ep)
				}
			}
		}
	}
	// Fan out encrypted datagrams over configured backup paths. WireGuard
	// rejects duplicates. A working direct path skips the relay entirely.
	for _, r := range m.relays {
		r.Send(p.spec.Key, b)
	}
	return nil
}

func (p *meshLink) live() bool { return time.Since(p.last) < meshExpiry }
func containsRoute(ps []Prefix, ip netip.Addr) bool {
	return slices.ContainsFunc(ps, func(prefix Prefix) bool { return prefix.Contains(ip) })
}

// routesLocal reports whether ip, as used on this device, lies in an active
// LAN of the peer.
func (p *meshLink) routesLocal(ip netip.Addr) bool {
	return slices.ContainsFunc(p.active, func(r Prefix) bool { return localRoute(r, p.spec.Mapped).Contains(ip) })
}
func (m *meshNetwork) outbound(b []byte) {
	if len(b) < 20 || m.ctx.Err() != nil {
		return
	}
	m.links.RLock()
	defer m.links.RUnlock()
	dst := netip.AddrFrom4([4]byte(b[16:20]))
	for _, p := range m.peers {
		p.mu.RLock()
		ok := p.live() && (dst == p.spec.Address || p.routesLocal(dst))
		p.mu.RUnlock()
		if ok {
			p.writeData(translate(b, p.spec.Mapped, false))
			return
		}
	}
}
func (m *meshNetwork) receive(p *meshLink, b []byte) {
	if len(b) < 20 || m.ctx.Err() != nil {
		return
	}
	m.links.RLock()
	defer m.links.RUnlock()
	if p.ctx.Err() != nil {
		return
	}
	src, dst := netip.AddrFrom4([4]byte(b[12:16])), netip.AddrFrom4([4]byte(b[16:20]))
	if dst != m.c.Address {
		if src == p.spec.Address && p.gw != nil {
			p.rx.Add(uint64(len(b)))
			p.gw.In(b)
		}
		return
	}
	if src == p.spec.Address && b[9] == 253 {
		if len(b) <= 21 || b[0] != 0x45 {
			return
		}
		switch b[20] {
		case 3:
			p.ice.signal(b[21:])
		case 5, 6:
			if len(b) != 29 {
				return
			}
			ts := int64(binary.BigEndian.Uint64(b[21:]))
			p.mu.Lock()
			if b[20] == 5 {
				p.tunnel.Write(probe(m.c.Address, p.spec.Address, 6, ts))
			} else if ts < 0 {
				p.check.receive(ts)
			} else if !p.pingAt.IsZero() && ts == p.pingAt.UnixNano() {
				p.rtt = max(1, time.Since(p.pingAt).Milliseconds())
				p.pongAt = time.Now()
				p.pingAt = time.Time{}
			}
			p.mu.Unlock()
		case 4:
			var offers []Prefix
			if json.Unmarshal(b[21:], &offers) != nil || check(offers, meshOverlay) != nil {
				return
			}
			p.mu.Lock()
			changed := !p.live() || !slices.Equal(p.offered, offers)
			p.last = time.Now()
			p.offered = offers
			if changed {
				p.active = slices.DeleteFunc(p.active, func(r Prefix) bool { return !slices.Contains(offers, r) })
			}
			p.mu.Unlock()
			if changed {
				m.dirty.Store(true)
				m.notify()
			}
		}
		return
	}
	p.mu.RLock()
	ok := p.live() && (src == p.spec.Address || containsRoute(p.active, src))
	p.mu.RUnlock()
	if nic := m.tun.Load(); ok && nic != nil {
		p.rx.Add(uint64(len(b)))
		nic.Write(translate(b, p.spec.Mapped, true))
	}
}
func (m *meshNetwork) run() {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	var retry time.Time

	// Stagger initial handshakes on high-latency links. If one side is
	// restarting it must also be able to initiate after a short delay.
	var firstSend time.Time
	for {
		m.links.Lock()
		changed := m.dirty.Swap(false)
		for _, p := range m.peers {
			if len(p.offered) > 0 && !p.live() {
				p.mu.Lock()
				p.offered, p.active = nil, nil
				p.mu.Unlock()
				changed = true
			}
		}
		nic := m.tun.Load()
		if changed || nic == nil || nic.Closed() || (!retry.IsZero() && time.Now().After(retry)) {
			retry = time.Time{}
			if m.install() != nil {
				retry = time.Now().Add(5 * time.Second)
			}
		}
		m.links.Unlock()

		m.links.RLock()
		for _, p := range m.peers {
			p.mu.RLock()
			online := p.live()
			p.mu.RUnlock()
			if online && !p.iceStarted && len(m.relays) > 0 && m.udp != nil {
				p.iceStarted = true
				m.done.Go(func() {
					for p.ctx.Err() == nil {
						server, problem := m.stunServer()
						p.ice.connectICE(p.ctx, m.c.Address, p.spec.Address, m.c.Address.Less(p.spec.Address), server, problem, p.tunnel)
						select {
						case <-p.ctx.Done():
							return
						case <-time.After(3 * time.Second):
						}
					}
				})
			}
		}
		haveRelay := slices.ContainsFunc(m.relays, func(r *meshrelay.Client) bool { return r.Online() })
		for _, p := range m.peers {
			if !haveRelay && p.ice.conn.Load() == nil && (m.udp == nil || len(p.endpoints) == 0) {
				continue
			}
			if firstSend.IsZero() {
				firstSend = time.Now()
			}
			if m.c.Address.Compare(p.spec.Address) > 0 && time.Since(firstSend) < 2500*time.Millisecond {
				p.mu.RLock()
				live := p.live()
				p.mu.RUnlock()
				if !live {
					continue
				}
			}
			p.sample(m.c.Address)
			payload, _ := json.Marshal(p.spec.Shared)
			pkt := append(probe(m.c.Address, p.spec.Address, 4, 0)[:21], payload...)
			binary.BigEndian.PutUint16(pkt[2:], uint16(len(pkt)))
			p.tunnel.Write(pkt)
		}
		m.record()
		m.links.RUnlock()
		select {
		case <-m.ctx.Done():
			return
		case <-m.wake:
		case <-tick.C:
		}
	}
}

// stunServer uses the first relay this device is connected to.
func (m *meshNetwork) stunServer() (server, problem string) {
	for i, r := range m.relays {
		if r.Online() {
			host, _ := meshrelay.Validate(m.c.Relays[i])
			return stunServer(host, r.Remote())
		}
	}
	return stunServer("", netip.Addr{})
}

// path reports how traffic reaches p, and why not directly. The caller holds
// p.mu.
func (m *meshNetwork) path(p *meshLink) (path, reason string) {
	switch {
	case !p.live():
		return "offline", ""
	case p.hint() != nil || p.ice.conn.Load() != nil || len(m.relays) == 0:
		return "direct", ""
	case m.udp == nil:
		return "relay", "本机已设置为仅使用中继"
	}
	return "relay", p.ice.reason()
}

// record logs every change once. The caller holds links.
func (m *meshNetwork) record() {
	if m.relayState == nil {
		m.relayState = make([]string, len(m.relays))
	}
	for i, r := range m.relays {
		host, _ := meshrelay.Validate(m.c.Relays[i])
		state := "已连接"
		if !r.Online() {
			state = r.Problem()
		}
		if state != "" && state != m.relayState[i] {
			events.Info("中继", "host", host, "state", state)
		}
		m.relayState[i] = state
	}
	for _, p := range m.peers {
		p.mu.RLock()
		path, reason := m.path(p)
		var problems string
		if path != "offline" && len(p.skipped) > 0 {
			problems = fmt.Sprint(p.skipped) // maps print in key order
		}
		p.mu.RUnlock()
		now := linkEvents{path, reason, problems}
		if now != p.seen && (path != "offline" || p.seen.path != "") {
			events.Info("设备", "name", p.spec.Name, "ip", p.spec.Address, "path", path, "reason", reason, "routes", problems)
			p.seen = now
		}
	}
}
func (p *meshLink) sample(me netip.Addr) {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now()
	if now.Sub(p.sampleAt) < time.Second*9/10 {
		return
	}
	tx, rx := p.tx.Load(), p.rx.Load()
	if !p.sampleAt.IsZero() {
		elapsed := now.Sub(p.sampleAt).Seconds()
		p.txRate = uint64(float64(tx-p.prevTx) / elapsed)
		p.rxRate = uint64(float64(rx-p.prevRx) / elapsed)
	}
	p.sampleAt, p.prevTx, p.prevRx = now, tx, rx
	if p.live() && (p.pingAt.IsZero() || now.Sub(p.pingAt) > 3*time.Second) {
		p.pingAt = now
		p.tunnel.Write(probe(me, p.spec.Address, 5, now.UnixNano()))
	}
}

// Called with links locked so the route owner cannot change between updating
// WireGuard and installing the corresponding system routes.
func (m *meshNetwork) install() error {
	plans := m.planRoutes()
	var desired []Prefix
	var tunnelErr error
	for _, p := range m.peers {
		want := plans[p].routes
		if !slices.Equal(p.allowed, want) {
			allowed := append(slices.Clone(want), netip.PrefixFrom(p.spec.Address, 32))
			if err := p.tunnel.UpdateAllowed(allowed); err != nil {
				tunnelErr = errors.Join(tunnelErr, err)
				continue
			}
			p.allowed = want
		}
		desired = append(desired, localRoutes(want, p.spec.Mapped)...)
	}
	nic := m.tun.Load()
	var err error
	if nic == nil || nic.Closed() {
		nic, err = adapter.OpenMesh(m.c.Address, []Prefix{meshOverlay}, m.outbound)
		m.tun.Store(nic)
	}
	var active []Prefix
	if err == nil {
		active, err = nic.UpdateMesh(desired)
	}
	// A skipped LAN must not suppress working direct paths on that network.
	blocked := append(slices.Clone(active), meshOverlay)
	for _, p := range m.peers {
		p.endpoints = nil
		for _, raw := range p.spec.Endpoints {
			if ep, e := netip.ParseAddrPort(raw); e == nil && allowedDirect(ep.Addr().AsSlice(), blocked) {
				p.endpoints = append(p.endpoints, ep)
			}
		}
		if h := p.hint(); h != nil && !slices.Contains(p.endpoints, h.addr) {
			p.recentUDP.Store(nil)
		}
		p.ice.blocked.Store(&blocked)
	}

	err = errors.Join(err, tunnelErr)
	m.mu.Lock()
	m.problem = ""
	m.conflicts = nil
	previous := m.lastProblem
	if err != nil {
		m.problem = err.Error()
		errors.As(err, &m.conflicts)
	}
	m.lastProblem = m.problem
	if m.problem != previous {
		events.Info("虚拟网卡和路由", "problem", m.problem)
	}
	m.mu.Unlock()
	for _, p := range m.peers {
		p.mu.Lock()
		p.active = nil
		p.skipped = plans[p].skipped
		for _, r := range plans[p].routes {
			if p.live() && slices.Contains(active, localRoute(r, p.spec.Mapped)) {
				p.active = append(p.active, r)
			}
		}
		p.mu.Unlock()
	}
	return err
}
