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
// channel. The relay connection stays up for fallback.
type iceOffer struct {
	User, Pass string
	Candidates []string
}
type directPath struct {
	blocked  atomic.Pointer[[]Prefix]
	incoming chan iceOffer
	conn     atomic.Pointer[ice.Conn]
	problem  atomic.Pointer[string] // why the last attempt failed
}

func (p *directPath) fail(reason string) { p.problem.Store(&reason) }

// reason explains to the user why traffic still uses the relay.
func (p *directPath) reason() string {
	if s := p.problem.Load(); s != nil {
		return *s
	}
	return "正在尝试直连"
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

// Proxy software in TUN mode answers DNS queries with addresses from this
// range. A mapping observed through it belongs to the proxy, not this device.
var fakeIPs = netip.MustParsePrefix("198.18.0.0/15")

// stunServer selects the address discovery service on the relay's machine.
// The connected address also covers relays that are configured by name. An
// empty server comes with the reason, if it is worth telling the user.
func stunServer(host string, relay netip.Addr) (server, problem string) {
	if override, ok := os.LookupEnv("XNET_STUN"); ok {
		if _, port, err := net.SplitHostPort(override); err != nil || port == "" || port == "0" {
			return "", "已关闭公网地址发现"
		}
		return override, ""
	}
	_, err := netip.ParseAddrPort(host)
	switch {
	case !relay.IsValid() || relay.IsLoopback():
		return "", ""
	case !relay.Is4():
		return "", "中继使用 IPv6 地址，无法获取本机公网 IPv4 地址"
	case err != nil && fakeIPs.Contains(relay):
		return "", "本机代理软件接管了 Hub 域名，请为它添加直连规则"
	}
	return netip.AddrPortFrom(relay, 16005).String(), ""
}

// connectICE makes one attempt and keeps the direct connection until it fails.
func (p *directPath) connectICE(ctx context.Context, me, peer netip.Addr, controlling bool, server, stunProblem string, l *wire.Link) {
	filter := func(ip net.IP) bool {
		if current := p.blocked.Load(); current != nil {
			return allowedDirect(ip, *current)
		}
		return allowedDirect(ip, []Prefix{meshOverlay})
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
	if server != "" {
		if url, e := stun.ParseURI("stun:" + server); e == nil {
			opts = append(opts, ice.WithUrls([]*stun.URI{url}))
			types = append(types, ice.CandidateTypeServerReflexive)
			stunProblem = "未能从 " + server + "（UDP）获取本机公网地址，请升级 Hub 并放行该端口"
		}
	}
	a, e := ice.NewAgentWithOptions(append(opts, ice.WithCandidateTypes(types))...)
	if e != nil {
		p.fail("无法启动直连检测：" + e.Error())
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
		if x.Type() == ice.CandidateTypeServerReflexive {
			stunProblem = ""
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
		p.fail("本机没有可用于直连的网络地址")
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
	var established, peerMapped bool
	explain := func() {
		switch {
		case established:
			p.fail("直连已中断，正在重试")
		case conn == nil:
			p.fail("对方没有响应直连请求，对方可能设置了仅使用中继")
		case stunProblem != "":
			p.fail(stunProblem)
		case !peerMapped:
			p.fail("对方未获取到公网地址，请在对方设备上查看原因")
		default:
			p.fail("两端网络的 UDP 无法互通，可能受 NAT 类型或防火墙限制")
		}
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-failed:
			explain()
			return
		case <-deadline.C:
			if conn == nil || !connected.Load() {
				explain()
				return
			}
		case <-resend.C:
			if conn != nil && connected.Load() {
				if remote, ok := conn.RemoteAddr().(*net.UDPAddr); ok && !filter(remote.IP) {
					return
				}
				established = true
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
				peerMapped = peerMapped || x.Type() == ice.CandidateTypeServerReflexive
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
