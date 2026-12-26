package main

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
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
	spec      MeshPeer
	tunnel    *wire.Link
	gw        *lan.Gateway
	ice       directPath
	endpoints []netip.AddrPort
	recentUDP atomic.Pointer[udpHint]
	lastProbe atomic.Int64
	mu        sync.RWMutex
	last      time.Time
	offered   []Prefix
	active    []Prefix
}
type udpHint struct {
	addr netip.AddrPort
	at   time.Time
}
type meshNetwork struct {
	ctx     context.Context
	cancel  context.CancelFunc
	c       MeshConfig
	pub     [32]byte
	udp     *net.UDPConn
	peers   []*meshLink
	keys    map[[32]byte]*meshLink
	relays  []*meshrelay.Client
	blocked []Prefix
	tun     atomic.Pointer[adapter.Adapter]
	mu      sync.RWMutex
	problem string
	done    sync.WaitGroup
	wake    chan struct{}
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
	m := &meshNetwork{ctx: ctx, cancel: cancel, c: c, udp: socket, keys: make(map[[32]byte]*meshLink), wake: make(chan struct{}, 1), blocked: []Prefix{meshOverlay}}
	m.pub, _ = wire.Public(c.Private)
	for _, spec := range c.Peers {
		m.blocked = append(m.blocked, spec.Accepted...)
	}
	for _, spec := range c.Peers {
		p := &meshLink{spec: spec, ice: directPath{incoming: make(chan iceOffer, 2)}}
		for _, raw := range spec.Endpoints {
			ep, e := netip.ParseAddrPort(raw)
			if e == nil && allowedDirect(ep.Addr().AsSlice(), m.blocked) {
				p.endpoints = append(p.endpoints, ep)
			}
		}
		m.peers = append(m.peers, p)
		m.keys[spec.Key] = p
		allowed := append(slices.Clone(spec.Accepted), netip.PrefixFrom(spec.Address, 32))
		p.tunnel, err = wire.New(c.Private, spec.Key, allowed, p.ice.send(func(b []byte) error { return m.send(p, b) }), func(b []byte) { m.receive(p, b) })
		if err != nil {
			m.close()
			return nil, err
		}
		if len(spec.Shared) > 0 {
			p.gw, err = lan.New(spec.Address, spec.Shared, p.tunnel.Write)
			if err != nil {
				m.close()
				return nil, err
			}
		}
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
	for _, p := range m.peers {
		if p.tunnel != nil {
			p.tunnel.Close()
		}
		if p.gw != nil {
			p.gw.Close()
		}
	}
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
		p := m.keys[[32]byte(b[:32])]
		if p == nil || !slices.Contains(p.endpoints, src) {
			continue
		}
		p.recentUDP.Store(&udpHint{src, time.Now()})
		p.tunnel.In(b[32:n])
	}
}
func (m *meshNetwork) send(p *meshLink, b []byte) error {
	if m.ctx.Err() != nil {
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
func (m *meshNetwork) outbound(b []byte) {
	if len(b) < 20 || m.ctx.Err() != nil {
		return
	}
	dst := netip.AddrFrom4([4]byte(b[16:20]))
	for _, p := range m.peers {
		p.mu.RLock()
		ok := p.live() && (dst == p.spec.Address || containsRoute(p.active, dst))
		p.mu.RUnlock()
		if ok {
			p.tunnel.Write(b)
			return
		}
	}
}
func (m *meshNetwork) receive(p *meshLink, b []byte) {
	if len(b) < 20 || m.ctx.Err() != nil {
		return
	}
	src, dst := netip.AddrFrom4([4]byte(b[12:16])), netip.AddrFrom4([4]byte(b[16:20]))
	if dst != m.c.Address {
		if src == p.spec.Address && p.gw != nil {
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
		case 4:
			var offers []Prefix
			if json.Unmarshal(b[21:], &offers) != nil || check(offers, meshOverlay) != nil {
				return
			}
			p.mu.Lock()
			changed := !p.live() || !slices.Equal(p.offered, offers)
			p.last = time.Now()
			p.offered = offers
			p.mu.Unlock()
			if changed {
				select {
				case m.wake <- struct{}{}:
				default:
				}
			}
		}
		return
	}
	p.mu.RLock()
	ok := p.live() && (src == p.spec.Address || containsRoute(p.active, src))
	p.mu.RUnlock()
	if nic := m.tun.Load(); ok && nic != nil {
		nic.Write(b)
	}
}
func (m *meshNetwork) run() {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	var installed []Prefix
	var retry time.Time
	sent := make(map[*meshLink]bool)
	// Stagger initial handshakes on high-latency links. If one side is
	// restarting it must also be able to initiate after a short delay.
	var firstSend time.Time
	for {
		var desired []Prefix
		for _, p := range m.peers {
			p.mu.RLock()
			online := p.live()
			if online {
				for _, route := range p.spec.Accepted {
					if slices.Contains(p.offered, route) {
						desired = append(desired, route)
					}
				}
			}
			p.mu.RUnlock()
			if online && !sent[p] && len(m.relays) > 0 && m.udp != nil {
				sent[p] = true
				var ip netip.Addr
				if host, e := meshrelay.Validate(m.c.Relays[0]); e == nil {
					if ep, e := netip.ParseAddrPort(host); e == nil {
						ip = ep.Addr()
					}
				}
				m.done.Go(func() {
					p.ice.connectICE(m.ctx, m.c.Address, p.spec.Address, m.blocked, m.c.Address.Less(p.spec.Address), ip, p.tunnel)
				})
			}
		}
		nic := m.tun.Load()
		if !slices.Equal(desired, installed) || nic == nil || nic.Closed() || (!retry.IsZero() && time.Now().After(retry)) {
			installed = slices.Clone(desired)
			retry = time.Time{}
			if m.install(desired) != nil {
				retry = time.Now().Add(15 * time.Second)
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
			payload, _ := json.Marshal(p.spec.Shared)
			pkt := append(probe(m.c.Address, p.spec.Address, 4, 0)[:21], payload...)
			binary.BigEndian.PutUint16(pkt[2:], uint16(len(pkt)))
			p.tunnel.Write(pkt)
		}
		select {
		case <-m.ctx.Done():
			return
		case <-m.wake:
		case <-tick.C:
		}
	}
}
func (m *meshNetwork) install(desired []Prefix) error {
	for _, p := range m.peers {
		p.mu.Lock()
		p.active = nil
		p.mu.Unlock()
	}
	if nic := m.tun.Swap(nil); nic != nil {
		nic.Close()
	}
	nic, err := adapter.OpenMesh(m.c.Address, append([]Prefix{meshOverlay}, desired...), m.outbound)
	var conflicts adapter.MeshConflicts
	if errors.As(err, &conflicts) {
		desired = slices.DeleteFunc(slices.Clone(desired), func(p Prefix) bool { return slices.Contains(conflicts, p) })
		nic, err = adapter.OpenMesh(m.c.Address, append([]Prefix{meshOverlay}, desired...), m.outbound)
	}
	if err != nil && len(desired) > 0 {
		var fallback error
		nic, fallback = adapter.OpenMesh(m.c.Address, []Prefix{meshOverlay}, m.outbound)
		err = errors.Join(err, fallback)
	}
	m.tun.Store(nic)
	m.mu.Lock()
	m.problem = ""
	if err != nil {
		m.problem = err.Error()
	} else if len(conflicts) > 0 {
		m.problem = conflicts.Error()
	}
	m.mu.Unlock()
	if err == nil {
		for _, p := range m.peers {
			p.mu.Lock()
			for _, r := range p.spec.Accepted {
				if slices.Contains(desired, r) {
					p.active = append(p.active, r)
				}
			}
			p.mu.Unlock()
		}
	}
	return err
}
