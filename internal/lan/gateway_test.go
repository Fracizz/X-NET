package lan

import (
	"context"
	"errors"
	"io"
	"net"
	"net/netip"
	"slices"
	"sync"
	"testing"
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
)

var peer = netip.MustParseAddr("100.65.2.1")
var target = netip.MustParseAddr("192.168.9.8")

func TestPrivateSubnet(t *testing.T) {
	for _, p := range []string{"0.0.0.0/0", "127.0.0.1/32", "10.0.0.0/7", "172.0.0.0/8", "192.168.0.0/15", "fd00::/8", "192.168.1.17/24"} {
		g, err := New(peer, []netip.Prefix{netip.MustParsePrefix(p)}, func([]byte) {})
		if err == nil {
			g.Close()
			t.Errorf("accepted %s", p)
		}
	}
}

func TestAllowlist(t *testing.T) {
	list := []netip.Prefix{netip.MustParsePrefix("192.168.9.0/24")}
	g, err := New(peer, list, func([]byte) {})
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	list[0] = netip.MustParsePrefix("0.0.0.0/0")
	if !g.allowed(peer, target) || g.allowed(peer.Next(), target) || g.allowed(peer, netip.MustParseAddr("192.168.10.8")) || g.allowed(peer, peer) {
		t.Fatal("source/destination admission failed")
	}
	g.Close()
	g.Close()
	g.In(nil)
	g.In([]byte{0x45})
}

// Use an in-memory IP stack on the peer side; map the one authorized service
// to a loopback listener so tests never connect to a physical LAN.
func TestRoundTrip(t *testing.T) {
	s := stack.New(stack.Options{
		NetworkProtocols:   []stack.NetworkProtocolFactory{ipv4.NewProtocol},
		TransportProtocols: []stack.TransportProtocolFactory{tcp.NewProtocol, udp.NewProtocol},
	})
	link := channel.New(64, mtu, "")
	defer link.Close()
	defer s.Destroy()
	if err := s.CreateNIC(1, link); err != nil {
		t.Fatal(err)
	}
	a := tcpip.ProtocolAddress{Protocol: ipv4.ProtocolNumber, AddressWithPrefix: tcpip.AddrFrom4(peer.As4()).WithPrefix()}
	if err := s.AddProtocolAddress(1, a, stack.AddressProperties{}); err != nil {
		t.Fatal(err)
	}
	s.AddRoute(tcpip.Route{Destination: header.IPv4EmptySubnet, NIC: 1})
	tcpServer, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer tcpServer.Close()
	udpServer, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer udpServer.Close()
	deadline := time.Now().Add(5 * time.Second)
	closed := make(chan struct{})
	go func() {
		defer close(closed)
		c, err := tcpServer.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		c.SetDeadline(deadline)
		io.Copy(c, c)
	}()
	go func() {
		var buf [512]byte
		for {
			n, addr, err := udpServer.ReadFrom(buf[:])
			if err != nil {
				return
			}
			udpServer.WriteTo(buf[:n], addr)
		}
	}()
	dial := func(ctx context.Context, network, addr string) (net.Conn, error) {
		if addr != "192.168.9.8:12345" {
			t.Errorf("unexpected destination %s", addr)
			return nil, errors.New("rejected")
		}
		var d net.Dialer
		return d.DialContext(ctx, network, map[string]string{"tcp4": tcpServer.Addr().String(), "udp4": udpServer.LocalAddr().String()}[network])
	}
	reply := func(data []byte) {
		pkt := stack.NewPacketBuffer(stack.PacketBufferOptions{Payload: buffer.MakeWithData(slices.Clone(data))})
		link.InjectInbound(ipv4.ProtocolNumber, pkt)
		pkt.DecRef()
	}
	g, err := newGateway(peer, []netip.Prefix{netip.PrefixFrom(target, 32)}, reply, dial)
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	ctx, cancel := context.WithDeadline(t.Context(), deadline)
	var pump sync.WaitGroup
	pump.Go(func() {
		for {
			pkt := link.ReadContext(ctx)
			if pkt == nil {
				return
			}
			v := pkt.ToView()
			pkt.DecRef()
			g.In(v.AsSlice())
			clear(v.AsSlice())
			v.Release()
		}
	})
	defer pump.Wait()
	defer cancel()

	addr := tcpip.FullAddress{NIC: 1, Addr: tcpip.AddrFrom4(target.As4()), Port: 12345}
	tcpConn, err := gonet.DialContextTCP(ctx, s, addr, ipv4.ProtocolNumber)
	if err != nil {
		t.Fatal(err)
	}
	defer tcpConn.Close()
	udpConn, err := gonet.DialUDP(s, nil, &addr, ipv4.ProtocolNumber)
	if err != nil {
		t.Fatal(err)
	}
	defer udpConn.Close()
	for _, c := range []net.Conn{tcpConn, udpConn} {
		c.SetDeadline(deadline)
		for _, data := range []string{"first", "again"} {
			if _, err := c.Write([]byte(data)); err != nil {
				t.Fatal(err)
			}
			buf := make([]byte, len(data))
			if _, err := io.ReadFull(c, buf); err != nil || string(buf) != data {
				t.Fatalf("%T: %q: %v", c, buf, err)
			}
		}
	}
	g.Close()
	select {
	case <-closed:
	case <-ctx.Done():
		t.Fatal("gateway did not close outbound TCP socket")
	}
}

func TestHotGrantCancellation(t *testing.T) {
	first := netip.MustParsePrefix("192.168.9.0/24")
	second := netip.MustParsePrefix("192.168.10.0/24")
	g, err := New(peer, []netip.Prefix{first, second}, func([]byte) {})
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	_, removed := g.lookup(first.Addr().Next())
	_, kept := g.lookup(second.Addr().Next())
	if err = g.UpdateShares([]netip.Prefix{second}); err != nil {
		t.Fatal(err)
	}
	if removed.Err() == nil || kept.Err() != nil || g.allowed(peer, target) {
		t.Fatal("incorrect flow cancellation")
	}
	if err = g.UpdateShares([]netip.Prefix{first, second}); err != nil {
		t.Fatal(err)
	}
	_, fresh := g.lookup(target)
	if fresh == removed || fresh.Err() != nil || kept.Err() != nil {
		t.Fatal("grant reused a canceled context")
	}
}
