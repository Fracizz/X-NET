package main

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"x-net/internal/lan"
	"x-net/internal/relay"
	"x-net/internal/wire"
)

type Prefix = netip.Prefix

var defaultOverlay = netip.MustParsePrefix(relay.DefaultOverlay)

type State struct {
	Mesh                               *MeshView `json:",omitempty"`
	Suggested                          map[string]string
	Overlay                            string
	VirtualReady, PeerReady, Userspace bool
	Name, Address, Hub, Phase, Problem string
	PeerName, PeerAddress              string
	Shared, Offered, Accepted, Active  []Prefix
	Candidates                         []Candidate
	RTT                                int64
	Mappings                           []Mapping
	Path                               string
	Version                            string `json:",omitempty"` // set by the boot service
}
type runConfig struct {
	invite           relay.Invite
	name             string
	shared, accepted []Prefix
	mappings         []Mapping
}
type Desk struct {
	open  openPort
	ops   sync.Mutex
	mu    sync.Mutex
	state State
	check *tunnelCheck
	cfg   runConfig
	stop  context.CancelFunc
	done  chan struct{}
}

func computerName() string {
	name, _ := os.Hostname()
	if !validName(name) {
		name = "我的电脑"
	}
	return name
}
func newDesk() *Desk {
	name := computerName()
	return &Desk{open: openSystemPort, state: State{Name: name, Phase: "idle"}, cfg: runConfig{name: name}}
}
func validName(s string) bool {
	return strings.TrimSpace(s) != "" && utf8.RuneCountInString(s) <= 32 && len(s) <= 128 && strings.IndexFunc(s, unicode.IsControl) < 0
}
func valid(p, overlay Prefix) bool {
	if !p.Addr().Is4() || p.Masked() != p || p.Overlaps(overlay) {
		return false
	}
	for _, s := range []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16"} {
		v := netip.MustParsePrefix(s)
		if v.Contains(p.Addr()) && v.Bits() <= p.Bits() {
			return true
		}
	}
	return false
}
func check(ps []Prefix, overlay Prefix) error {
	if len(ps) > 32 {
		return errors.New("最多允许 32 个网段")
	}
	for i, p := range ps {
		if !valid(p, overlay) {
			return fmt.Errorf("仅支持规范的 IPv4 私网 CIDR，须避开 %v：%v", overlay, p)
		}
		for _, q := range ps[:i] {
			if p.Overlaps(q) {
				return fmt.Errorf("网段重叠：%v 和 %v", p, q)
			}
		}
	}
	return nil
}
func (d *Desk) Status() State {
	d.mu.Lock()
	s := d.state
	d.mu.Unlock()
	network, err := netip.ParsePrefix(s.Overlay)
	if err != nil {
		network = defaultOverlay
	}
	s.Candidates = candidates(network)
	s.Suggested = suggestions(s, network)
	s.Userspace = d.open == nil
	return s
}
func (d *Desk) set(f func(*State)) { d.mu.Lock(); defer d.mu.Unlock(); f(&d.state) }
func (d *Desk) halt() {
	if d.stop != nil {
		d.stop()
		<-d.done
		d.stop = nil
	}
}
func (d *Desk) run(args []string) (any, error) {
	d.ops.Lock()
	defer d.ops.Unlock()
	if len(args) == 0 {
		return nil, errors.New("缺少操作")
	}
	cfg := d.cfg
	switch args[0] {
	case "probe":
		return d.testService(args)
	case "peers":
		return d.peers(), nil
	case "ping":
		if len(args) > 2 {
			return nil, errors.New("用法：x-net ping [对端名称或虚拟 IP]")
		}
		target := ""
		if len(args) == 2 {
			target = args[1]
		}
		return d.ping(target)
	case "status":
		return d.Status(), nil
	case "disconnect":
		d.halt()
		d.cfg = runConfig{name: cfg.name}
		d.set(func(s *State) { *s = State{Name: cfg.name, Phase: "idle"} })
		return d.Status(), nil
	case "join":
		if len(args) != 3 || !validName(args[1]) {
			return nil, errors.New("请输入 1 到 32 字的设备名和邀请码")
		}
		i, e := relay.Parse(strings.TrimSpace(args[2]))
		if e != nil {
			return nil, e
		}
		cfg = runConfig{invite: i, name: strings.TrimSpace(args[1])}
	case "share", "unshare", "accept", "drop":
		if d.stop == nil || (len(args) != 2 && !(args[0] == "accept" && len(args) == 3)) {
			return nil, errors.New("请先加入网络，并指定一个网段")
		}
		p, e := netip.ParsePrefix(args[1])
		if e != nil {
			return nil, errors.New("请输入网段，例如 192.168.1.0/24")
		}
		share := args[0] == "share" || args[0] == "unshare"
		add := args[0] == "share" || args[0] == "accept"
		list := &cfg.accepted
		if share {
			list = &cfg.shared
		}
		if !share && add && len(args) == 3 {
			alias, err := netip.ParsePrefix(args[2])
			if err != nil {
				return nil, errors.New("请提供映射网段，例如 10.201.252.0/24")
			}
			if slices.Contains(*list, p) {
				return nil, errors.New("请先取消原接入，再修改映射")
			}
			cfg.mappings = append(slices.Clone(cfg.mappings), Mapping{p, alias})
		}
		if slices.Contains(*list, p) == add {
			return d.Status(), nil
		}
		if add {
			s := d.Status()
			if !share && s.Userspace {
				return nil, errors.New("仅共享模式无法接入网段，请使用标准模式启动客户端")
			}
			if !share && (s.Phase != "online" || !slices.Contains(s.Offered, p)) {
				return nil, errors.New("对端尚未通过加密验证或未共享该网段")
			}
			*list = append(slices.Clone(*list), p)
			if err := cfg.checkGrants(); err != nil {
				return nil, err
			}
		} else {
			if !share {
				cfg.mappings = slices.DeleteFunc(slices.Clone(cfg.mappings), func(m Mapping) bool { return m.Remote == p })
			}
			*list = slices.DeleteFunc(slices.Clone(*list), func(v Prefix) bool { return v == p })
		}
	default:
		return nil, errors.New("不支持的操作")
	}
	d.startLocked(cfg)
	return d.Status(), nil
}
func (d *Desk) restoreGrants(name, code string, shared, accepted []Prefix, mappings []Mapping) error {
	d.ops.Lock()
	defer d.ops.Unlock()
	i, e := relay.Parse(code)
	if e != nil || !validName(name) {
		return errors.New("保存的网络身份无效")
	}
	c := runConfig{invite: i, name: name, shared: slices.Clone(shared), accepted: slices.Clone(accepted), mappings: slices.Clone(mappings)}
	if e := c.checkGrants(); e != nil {
		return e
	}
	if d.open == nil && len(c.accepted) > 0 {
		return errors.New("仅共享模式不能恢复接入路由")
	}
	d.startLocked(c)
	return nil
}
func (d *Desk) startLocked(cfg runConfig) {
	d.halt()
	d.cfg = cfg
	ctx, cancel := context.WithCancel(context.Background())
	d.stop = cancel
	d.done = make(chan struct{})
	d.set(func(s *State) { *s = initial(cfg) })
	go func() { defer close(d.done); d.loop(ctx, cfg) }()
}
func initial(c runConfig) State {
	return State{Name: c.name, Overlay: c.invite.Overlay.String(), Address: c.invite.Address().String(), PeerAddress: c.invite.PeerAddress().String(), Hub: c.invite.Host, Shared: c.shared, Accepted: c.accepted, Mappings: c.mappings, Phase: "connecting"}
}
func (d *Desk) loop(ctx context.Context, c runConfig) {
	for ctx.Err() == nil {
		err := d.session(ctx, c)
		if ctx.Err() != nil {
			return
		}
		if errors.Is(err, relay.ErrInviteRevoked) {
			d.set(func(s *State) {
				*s = initial(c)
				s.Phase = "denied"
				s.Problem = "邀请码已失效，请向管理员获取新码"
			})
			return
		}
		d.set(func(s *State) { *s = initial(c); s.Phase = "retry"; s.Problem = err.Error() })
		select {
		case <-ctx.Done():
			return
		case <-time.After(3 * time.Second):
		}
	}
}
func (d *Desk) session(parent context.Context, c runConfig) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	priv, pub, err := wire.Generate()
	if err != nil {
		return err
	}
	ws, err := relay.Dial(ctx, c.invite, relay.Hello{Direct: os.Getenv("XNET_RELAY_ONLY") != "1", VirtualIP: true, Name: c.name, Key: pub, Shared: c.shared})
	if err != nil {
		return err
	}
	v := &virtualNetwork{invite: c.invite, mappings: c.mappings, open: d.open, hub: ws.HubIP()}
	var link *wire.Link
	var end func()
	reset := func() {
		if end != nil {
			end()
			end = nil
			link = nil
		}
		v.configure(nil)
		d.set(func(s *State) { *s = initial(c); s.Phase = "waiting"; v.publish(s) })
	}
	defer func() {
		if end != nil {
			end()
		}
		v.close()
	}()
	for {
		typ, b, err := ws.Read()
		if err != nil {
			return err
		}
		if typ == 2 {
			if link != nil {
				link.In(b)
			}
			continue
		}
		switch string(b) {
		case "ok", "offline":
			reset()
		case "busy":
			return errors.New("此邀请码正在使用，请在另一台设备使用另一枚邀请码")
		case "pong":
			continue
		default:
			var h relay.Hello
			if json.Unmarshal(b, &h) != nil || !validName(h.Name) || check(h.Shared, c.invite.Overlay) != nil {
				return errors.New("对端信息无效")
			}
			if end != nil {
				end()
				end = nil
			}
			link, end, err = d.connect(ctx, c, h, priv, ws.Send, cancel, v)
			if err != nil {
				return err
			}
		}
	}
}

// Protocol 253 is reserved here for in-tunnel liveness. No probe reaches the LAN.
func probe(src, dst netip.Addr, kind byte, ts int64) []byte {
	b := make([]byte, 29)
	b[0] = 0x45
	b[3] = 29
	b[8] = 64
	b[9] = 253
	b[20] = kind
	copy(b[12:], src.AsSlice())
	copy(b[16:], dst.AsSlice())
	binary.BigEndian.PutUint64(b[21:], uint64(ts))
	return b
}
func (d *Desk) connect(parent context.Context, c runConfig, h relay.Hello, priv [32]byte, send func([]byte) error, abort func(), v *virtualNetwork) (*wire.Link, func(), error) {
	me, peer := c.invite.Address(), c.invite.PeerAddress()
	var routes []Prefix
	for _, p := range c.accepted {
		if slices.Contains(h.Shared, p) {
			routes = append(routes, p)
		}
	}
	// Only the tunnel address can initiate a forwarded LAN flow. Responses
	// arriving from accepted prefixes are restricted to the local adapter.
	path := &directPath{incoming: make(chan iceOffer, 2)}
	var peerReady atomic.Bool
	var gw *lan.Gateway
	var link *wire.Link
	check := new(tunnelCheck)
	pongs := make(chan int64, 1)
	firstRequest := make(chan struct{}, 1)
	ready := make(chan struct{})
	heartbeat := func(kind byte, ts int64) []byte {
		if h.VirtualIP && v.ready() {
			kind |= 128
		}
		return probe(me, peer, kind, ts)
	}
	recv := func(b []byte) {
		<-ready
		src, dst := netip.AddrFrom4([4]byte(b[12:])), netip.AddrFrom4([4]byte(b[16:]))
		if dst == me {
			if src == peer && b[9] == 253 && len(b) > 21 && b[20] == 3 {
				path.signal(b[21:])
			} else if src == peer && b[9] == 253 && len(b) == 29 {
				ts := int64(binary.BigEndian.Uint64(b[21:]))
				// The high bit announces a working OS adapter, separately from the handshake.
				peerReady.Store(b[20]&128 != 0)
				if b[20]&127 == 1 {
					link.Write(heartbeat(2, ts))
					select {
					case firstRequest <- struct{}{}:
					default:
					}
				} else if b[20]&127 == 2 {
					if ts < 0 {
						check.receive(ts)
						return
					}
					select {
					case pongs <- ts:
					default:
					}
				}
			} else {
				v.receive(b)
			}
		} else if gw != nil && src == peer {
			gw.In(b)
		}
	}
	var err error
	link, err = wire.New(priv, h.Key, append(slices.Clone(routes), netip.PrefixFrom(peer, 32)), path.send(send), recv)
	if err != nil {
		return nil, nil, err
	}
	if len(c.shared) > 0 {
		gw, err = lan.New(peer, c.shared, link.Write)
		if err != nil {
			close(ready)
			link.Close()
			return nil, nil, err
		}
	}
	ctx, cancel := context.WithCancel(parent)
	check.ctx = ctx
	check.send = func(id int64) { link.Write(heartbeat(1, id)) }
	v.link.Store(link)
	close(ready)
	done := make(chan struct{})
	d.set(func(s *State) {
		*s = initial(c)
		v.publish(s)
		s.PeerName = h.Name
		s.Offered = h.Shared
		s.Phase = "verifying"
		d.check = check
	})
	go func() {
		defer close(done)
		// A initiates the first handshake. Simultaneous WG initiations can
		// delay confirmation until a retry on slower links.
		if c.invite.Slot == 1 {
			select {
			case <-ctx.Done():
				return
			case <-firstRequest:
			case <-time.After(2 * time.Second):
			}
		}
		started := time.Now()
		stamp := func() int64 { return time.Since(started).Nanoseconds() }
		ticker := time.NewTicker(3 * time.Second)
		defer ticker.Stop()
		last := time.Now()
		verified := false
		ts := stamp()
		link.Write(heartbeat(1, ts))
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if n := v.nic.Load(); n != nil && n.port.Closed() {
					abort()
					return
				}
				if time.Since(last) > 15*time.Second {
					abort()
					return
				}
				ts = stamp()
				link.Write(heartbeat(1, ts))
			case r := <-pongs:
				if r != ts {
					continue
				}
				last = time.Now()
				latency := max(1, (stamp()-ts)/1e6)
				if !verified && len(routes) > 0 {
					v.configure(routes)
				}
				if !verified && h.Direct && os.Getenv("XNET_RELAY_ONLY") != "1" {
					go path.run(ctx, c, v.hub, link)
				}
				verified = true
				d.set(func(s *State) {
					s.Phase = "online"
					s.RTT = latency
					s.Path = path.path()
					s.PeerReady = h.VirtualIP && peerReady.Load()
					v.publish(s)
				})
			}
		}
	}()
	return link, func() {
		cancel()
		<-done
		d.mu.Lock()
		d.check = nil
		d.mu.Unlock()
		v.link.Store(nil)
		link.Close()
		if gw != nil {
			gw.Close()
		}

	}, nil
}
