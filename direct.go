package main

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"net"
	"net/netip"
	"os"
	"slices"
	"sync/atomic"
	"time"

	"github.com/pion/ice/v4"
	"github.com/pion/logging"
	"github.com/pion/stun/v4"
	"x-net/internal/adapter"
	"x-net/internal/wire"
)

// Exchange ICE credentials exclusively inside the authenticated WireGuard
// channel. The existing WebSocket stays up for revocation and fallback.
type iceOffer struct {
	User, Pass string
	Candidates []string
}
type directPath struct {
	blocked  atomic.Pointer[[]Prefix]
	incoming chan iceOffer
	conn     atomic.Pointer[ice.Conn]
}

func (p *directPath) path() string {
	if p.conn.Load() != nil {
		return "direct"
	}
	return "relay"
}
func (p *directPath) send(relay func([]byte) error) func([]byte) error {
	return func(b []byte) error {
		if c := p.conn.Load(); c != nil {
			if n, e := c.Write(b); e == nil && n == len(b) {
				return nil
			}
			p.conn.CompareAndSwap(c, nil)
		}
		return relay(b)
	}
}
func (p *directPath) signal(data []byte) {
	var o iceOffer
	if json.Unmarshal(data, &o) != nil || len(o.User) < 4 || len(o.Pass) < 22 || len(o.Candidates) == 0 || len(o.Candidates) > 12 {
		return
	}
	select {
	case p.incoming <- o:
	default:
	}
}
func allowedDirect(ip net.IP, blocked []Prefix) bool {
	a, ok := netip.AddrFromSlice(ip)
	if !ok {
		return false
	}
	a = a.Unmap()
	return a.IsGlobalUnicast() && !slices.ContainsFunc(blocked, func(p Prefix) bool { return p.Contains(a) })
}
func stunForHub(hub netip.Addr) string {
	if override, ok := os.LookupEnv("XNET_STUN"); ok {
		return override
	}
	if !hub.Is4() || hub.IsLoopback() {
		return ""
	}
	return netip.AddrPortFrom(hub, 16005).String()
}
func (p *directPath) run(ctx context.Context, c runConfig, hub netip.Addr, l *wire.Link) {
	blocked := append(localRoutes(c.accepted, c.mappings), c.invite.Overlay)
	p.connectICE(ctx, c.invite.Address(), c.invite.PeerAddress(), blocked, c.invite.Slot == 0, hub, l)
}
func (p *directPath) connectICE(ctx context.Context, me, peer netip.Addr, blocked []Prefix, controlling bool, hub netip.Addr, l *wire.Link) {
	filter := func(ip net.IP) bool {
		if current := p.blocked.Load(); current != nil {
			return allowedDirect(ip, *current)
		}
		return allowedDirect(ip, blocked)
	}
	log := logging.NewDefaultLoggerFactory()
	log.DefaultLogLevel = logging.LogLevelDisabled
	opts := []ice.AgentOption{
		ice.WithLoggerFactory(log), ice.WithMulticastDNSMode(ice.MulticastDNSModeDisabled),
		ice.WithNetworkTypes([]ice.NetworkType{ice.NetworkTypeUDP4, ice.NetworkTypeUDP6}),
		ice.WithInterfaceFilter(func(name string) bool { return !adapter.IsTunnelName(name) }),
		ice.WithIPFilter(filter), ice.WithRemoteIPFilter(filter),
		ice.WithKeepaliveInterval(time.Second), ice.WithDisconnectedTimeout(3500 * time.Millisecond),
		ice.WithFailedTimeout(12 * time.Second), ice.WithSTUNGatherTimeout(2 * time.Second),
	}
	types := []ice.CandidateType{ice.CandidateTypeHost}
	if addr, err := netip.ParseAddrPort(stunForHub(hub)); err == nil && addr.Port() != 0 {
		if url, e := stun.ParseURI("stun:" + addr.String()); e == nil {
			opts = append(opts, ice.WithUrls([]*stun.URI{url}))
			types = append(types, ice.CandidateTypeServerReflexive)
		}
	}
	a, e := ice.NewAgentWithOptions(append(opts, ice.WithCandidateTypes(types))...)
	if e != nil {
		return
	}
	defer a.Close()
	var connected atomic.Bool
	failed := make(chan struct{}, 1)
	if a.OnConnectionStateChange(func(s ice.ConnectionState) {
		if s == ice.ConnectionStateFailed {
			select {
			case failed <- struct{}{}:
			default:
			}
		}
		connected.Store(s == ice.ConnectionStateConnected || s == ice.ConnectionStateCompleted)
		if !connected.Load() {
			p.conn.Store(nil)
		}
	}) != nil {
		return
	}
	user, pwd, e := a.GetLocalUserCredentials()
	if e != nil {
		return
	}
	local := iceOffer{User: user, Pass: pwd}
	gathered := make(chan struct{})
	if a.OnCandidate(func(x ice.Candidate) {
		if x == nil {
			close(gathered)
			return
		}
		if x.Type() == ice.CandidateTypeServerReflexive || len(local.Candidates) < 12 {
			if x.Type() == ice.CandidateTypeServerReflexive {
				local.Candidates = append([]string{x.Marshal()}, local.Candidates[:min(len(local.Candidates), 11)]...)
			} else {
				local.Candidates = append(local.Candidates, x.Marshal())
			}
		}
	}) != nil || a.GatherCandidates() != nil {
		return
	}
	select {
	case <-ctx.Done():
		return
	case <-gathered:
	case <-time.After(7 * time.Second):
		return
	}
	var body []byte
	for len(local.Candidates) > 0 {
		body, _ = json.Marshal(local)
		if len(body)+21 <= wire.MTU {
			break
		}
		local.Candidates = local.Candidates[:len(local.Candidates)-1]
	}
	if len(local.Candidates) == 0 {
		return
	}
	packet := append(probe(me, peer, 3, 0)[:21], body...)
	binary.BigEndian.PutUint16(packet[2:], uint16(len(packet)))
	l.Write(packet)
	resend := time.NewTicker(time.Second)
	defer resend.Stop()
	deadline := time.NewTimer(16 * time.Second)
	defer deadline.Stop()
	var conn *ice.Conn
	defer p.conn.Store(nil)
	for {
		select {
		case <-ctx.Done():
			return
		case <-failed:
			return
		case <-deadline.C:
			if conn == nil || !connected.Load() {
				return
			}
		case <-resend.C:
			if conn != nil && connected.Load() {
				if remote, ok := conn.RemoteAddr().(*net.UDPAddr); ok && !filter(remote.IP) {
					return
				}
				p.conn.Store(conn)
			} else {
				l.Write(packet)
			}
		case remote := <-p.incoming:
			if conn != nil {
				continue
			}
			for _, s := range remote.Candidates {
				x, err := ice.UnmarshalCandidate(s)
				if err != nil || !filter(net.ParseIP(x.Address())) || x.Port() <= 0 || x.Port() > 65535 ||
					(x.NetworkType() != ice.NetworkTypeUDP4 && x.NetworkType() != ice.NetworkTypeUDP6) ||
					(x.Type() != ice.CandidateTypeHost && x.Type() != ice.CandidateTypeServerReflexive) {
					continue
				}
				_ = a.AddRemoteCandidate(x)
			}
			if controlling {
				conn, e = a.StartDial(remote.User, remote.Pass)
			} else {
				conn, e = a.StartAccept(remote.User, remote.Pass)
			}
			if e != nil {
				return
			}
			l.Write(packet)
			go func(sock *ice.Conn) {
				var b [1500]byte
				for {
					n, err := sock.Read(b[:])
					if err != nil {
						return
					}
					l.In(b[:n])
				}
			}(conn)
		}
	}
}
