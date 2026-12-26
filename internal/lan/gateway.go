// Package lan terminates authorized TCP and UDP flows in an isolated IPv4
// stack. ICMP echo is relayed separately using a bounded local ping.
package lan

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/netip"
	"slices"
	"sync"
	"time"

	"gvisor.dev/gvisor/pkg/buffer"
	"gvisor.dev/gvisor/pkg/tcpip"
	"gvisor.dev/gvisor/pkg/tcpip/adapters/gonet"
	"gvisor.dev/gvisor/pkg/tcpip/header"
	"gvisor.dev/gvisor/pkg/tcpip/link/channel"
	"gvisor.dev/gvisor/pkg/tcpip/network/ipv4"
	"gvisor.dev/gvisor/pkg/tcpip/stack"
	"gvisor.dev/gvisor/pkg/tcpip/transport/tcp"
	"gvisor.dev/gvisor/pkg/tcpip/transport/udp"
	"gvisor.dev/gvisor/pkg/waiter"
)

const (
	mtu      = 1280
	maxFlows = 256
)

type dialFunc func(context.Context, string, string) (net.Conn, error)

type Gateway struct {
	peer    netip.Addr
	grants  map[netip.Prefix]grant
	dial    dialFunc
	ctx     context.Context
	cancel  context.CancelFunc
	s       *stack.Stack
	link    *channel.Endpoint
	packets chan []byte
	loops   sync.WaitGroup

	once      sync.Once
	mu        sync.Mutex
	active    int
	ping      func(context.Context, netip.Addr, int) bool
	reply     func([]byte)
	replyMu   sync.Mutex
	echoes    int
	pingLimit time.Time
	pingCount int
	flows     sync.WaitGroup
}

func privateSubnet(p netip.Prefix) bool {
	if !p.Addr().Is4() || p != p.Masked() {
		return false
	}
	// Check the entire prefix; a private first IP alone is insufficient.
	for _, space := range []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16"} {
		r := netip.MustParsePrefix(space)
		if p.Bits() >= r.Bits() && r.Contains(p.Addr()) {
			return true
		}
	}
	return false
}

// New grants only the specified peer access to the supplied private subnets.
// UpdateShares preserves flows for unchanged grants.
// reply must return promptly and must not close the gateway synchronously.
func New(peer netip.Addr, shared []netip.Prefix, reply func([]byte)) (*Gateway, error) {
	d := &net.Dialer{Timeout: 8 * time.Second}
	return newGateway(peer, shared, reply, d.DialContext)
}

func newGateway(peer netip.Addr, shared []netip.Prefix, reply func([]byte), dial dialFunc) (*Gateway, error) {
	if !peer.Is4() || !peer.IsGlobalUnicast() || reply == nil {
		return nil, fmt.Errorf("无效的对端地址或回调")
	}
	for _, p := range shared {
		if !privateSubnet(p) {
			return nil, fmt.Errorf("仅支持明确的 IPv4 私有网段，无法共享 %s", p)
		}
	}
	s := stack.New(stack.Options{
		NetworkProtocols:   []stack.NetworkProtocolFactory{ipv4.NewProtocol},
		TransportProtocols: []stack.TransportProtocolFactory{tcp.NewProtocol, udp.NewProtocol},
	})
	link := channel.New(256, mtu, "")
	err := s.CreateNIC(1, link)
	if err == nil {
		err = s.SetPromiscuousMode(1, true)
	}
	if err == nil {
		err = s.SetSpoofing(1, true)
	}
	if err != nil {
		s.Destroy()
		link.Close()
		return nil, fmt.Errorf("初始化用户态网卡失败: %v", err)
	}
	s.AddRoute(tcpip.Route{Destination: header.IPv4EmptySubnet, NIC: 1})
	ctx, cancel := context.WithCancel(context.Background())
	g := &Gateway{peer: peer, dial: dial, reply: reply, ping: systemEcho, ctx: ctx, cancel: cancel, s: s, link: link, packets: make(chan []byte, 256)}
	_ = g.UpdateShares(shared)
	s.SetTransportProtocolHandler(tcp.ProtocolNumber, tcp.NewForwarder(s, 0, 64, g.tcp).HandlePacket)
	s.SetTransportProtocolHandler(udp.ProtocolNumber, udp.NewForwarder(s, g.udp).HandlePacket)
	g.loops.Go(func() {
		for {
			select {
			case <-ctx.Done():
				return
			case data := <-g.packets:
				pkt := stack.NewPacketBuffer(stack.PacketBufferOptions{Payload: buffer.MakeWithData(data)})
				link.InjectInbound(ipv4.ProtocolNumber, pkt)
				pkt.DecRef()
			}
		}
	})
	g.loops.Go(func() {
		for {
			pkt := link.ReadContext(ctx)
			if pkt == nil {
				return
			}
			view := pkt.ToView()
			pkt.DecRef()
			g.respond(view.AsSlice())
			view.Release()
		}
	})
	return g, nil
}

type grant struct {
	ctx    context.Context
	cancel context.CancelFunc
}

// Each prefix owns its dials, streams and echo workers. A revoked grant
// cannot be revived by adding the same network again.
func (g *Gateway) UpdateShares(shared []netip.Prefix) error {
	for _, p := range shared {
		if !privateSubnet(p) {
			return fmt.Errorf("无效共享网段 %v", p)
		}
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.ctx.Err() != nil {
		return context.Canceled
	}
	if g.grants == nil {
		g.grants = make(map[netip.Prefix]grant)
	}
	for p, v := range g.grants {
		if !slices.Contains(shared, p) {
			v.cancel()
			delete(g.grants, p)
		}
	}
	for _, p := range shared {
		if _, ok := g.grants[p]; !ok {
			ctx, cancel := context.WithCancel(g.ctx)
			g.grants[p] = grant{ctx, cancel}
		}
	}
	return nil
}

func (g *Gateway) lookup(dst netip.Addr) (netip.Prefix, context.Context) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for p, v := range g.grants {
		if p.Contains(dst) {
			return p, v.ctx
		}
	}
	return netip.Prefix{}, nil
}
func (g *Gateway) allowed(src, dst netip.Addr) bool {
	_, ctx := g.lookup(dst)
	return src == g.peer && dst != src && ctx != nil
}

// Echo workers and the TCP/UDP stack share a serial reply callback.
func (g *Gateway) respond(packet []byte) {
	g.replyMu.Lock()
	defer g.replyMu.Unlock()
	if g.ctx.Err() == nil {
		g.reply(packet)
	}
}

// In queues one IPv4 packet without retaining the caller's buffer.
func (g *Gateway) In(packet []byte) {
	ip := header.IPv4(packet)
	if len(packet) > mtu || !ip.IsValid(len(packet)) || int(ip.TotalLength()) != len(packet) ||
		!g.allowed(netip.AddrFrom4(ip.SourceAddress().As4()), netip.AddrFrom4(ip.DestinationAddress().As4())) || g.ctx.Err() != nil {
		return
	}
	// Never inject ICMP into the promiscuous stack. It could synthesize an
	// echo reply for an address that is not responding on the remote LAN.
	switch ip.Protocol() {
	case uint8(header.ICMPv4ProtocolNumber):
		g.echo(ip)
		return
	case uint8(tcp.ProtocolNumber), uint8(udp.ProtocolNumber):
	default:
		return
	}
	select {
	case g.packets <- slices.Clone(packet):
	default:
	}
}

// Recheck the parsed flow tuple at the point of admission and bound socket use.
func (g *Gateway) admit(id stack.TransportEndpointID) (string, context.Context) {
	dst := netip.AddrFrom4(id.LocalAddress.As4())
	_, ctx := g.lookup(dst)
	if id.LocalPort == 0 || ctx == nil || netip.AddrFrom4(id.RemoteAddress.As4()) != g.peer || dst == g.peer {
		return "", nil
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if ctx.Err() != nil || g.active >= maxFlows {
		return "", nil
	}
	g.active++
	g.flows.Add(1)
	return netip.AddrPortFrom(dst, id.LocalPort).String(), ctx
}

func (g *Gateway) done() {
	g.mu.Lock()
	g.active--
	g.mu.Unlock()
	g.flows.Done()
}

func (g *Gateway) tcp(r *tcp.ForwarderRequest) {
	addr, ctx := g.admit(r.ID())
	if ctx == nil {
		r.Complete(true)
		return
	}
	defer g.done()
	// A refused destination must not appear as an established connection.
	out, err := g.dial(ctx, "tcp4", addr)
	if err != nil {
		r.Complete(true)
		return
	}
	defer out.Close()
	var wq waiter.Queue
	ep, e := r.CreateEndpoint(&wq)
	r.Complete(e != nil)
	if e != nil {
		return
	}
	in := gonet.NewTCPConn(&wq, ep)
	defer in.Close()
	stop := context.AfterFunc(ctx, func() { out.Close(); in.Close() })
	defer stop()
	var both sync.WaitGroup
	pump := func(dst, src net.Conn) {
		_, err := io.Copy(dst, src)
		if writer, ok := dst.(interface{ CloseWrite() error }); ok && err == nil {
			writer.CloseWrite()
			return
		}
		dst.Close()
		src.Close()
	}
	both.Go(func() { pump(in, out) })
	pump(out, in)
	both.Wait()
}

func (g *Gateway) udp(r *udp.ForwarderRequest) {
	addr, ctx := g.admit(r.ID())
	if ctx == nil {
		return
	}
	// Register synchronously so following datagrams find this same flow.
	var wq waiter.Queue
	ep, e := r.CreateEndpoint(&wq)
	if e != nil {
		g.done()
		return
	}
	in := gonet.NewUDPConn(&wq, ep)
	go func() {
		defer g.done()
		defer in.Close()
		out, err := g.dial(ctx, "udp4", addr)
		if err != nil {
			return
		}
		defer out.Close()
		closeBoth := func() { out.Close(); in.Close() }
		stop := context.AfterFunc(ctx, closeBoth)
		defer stop()
		expire := func() {
			deadline := time.Now().Add(60 * time.Second)
			in.SetDeadline(deadline)
			out.SetDeadline(deadline)
		}
		expire()
		pump := func(dst, src net.Conn) {
			defer closeBoth()
			buf := make([]byte, 65535)
			for {
				n, err := src.Read(buf)
				if err != nil {
					return
				}
				expire()
				if _, err = dst.Write(buf[:n]); err != nil {
					return
				}
			}
		}
		var both sync.WaitGroup
		both.Go(func() { pump(in, out) })
		pump(out, in)
		both.Wait()
	}()
}

// Close stops admission, cancels dials and tears down existing sessions.
func (g *Gateway) Close() {
	g.once.Do(func() {
		g.mu.Lock()
		g.cancel()
		g.mu.Unlock()
		g.loops.Wait()
		g.s.Close()
		g.flows.Wait()
		g.s.Wait()
		g.link.Close()
	})
}
