package lan

import (
	"context"
	"net/netip"
	"slices"
	"testing"
	"time"

	"gvisor.dev/gvisor/pkg/tcpip"
	"gvisor.dev/gvisor/pkg/tcpip/checksum"
	"gvisor.dev/gvisor/pkg/tcpip/header"
)

func makeEcho(from, to netip.Addr) header.IPv4 {
	ip := header.IPv4(make([]byte, 37))
	ip.Encode(&header.IPv4Fields{
		TotalLength: uint16(len(ip)), TTL: 64, Protocol: uint8(header.ICMPv4ProtocolNumber), SrcAddr: tcpip.AddrFrom4(from.As4()), DstAddr: tcpip.AddrFrom4(to.As4()),
	})
	ip.SetChecksum(^ip.CalculateChecksum())
	msg := header.ICMPv4(ip.Payload())
	msg.SetType(header.ICMPv4Echo)
	msg.SetIdent(1234)
	msg.SetSequence(5)
	copy(msg.Payload(), "test ping")
	msg.SetChecksum(^checksum.Checksum(msg, 0))
	return ip
}

func TestEchoForwardsOnlyOnSuccess(t *testing.T) {
	for _, success := range []bool{true, false} {
		replies := make(chan header.IPv4, 1)
		g, err := New(peer, []netip.Prefix{netip.PrefixFrom(target, 32)}, func(b []byte) { replies <- slices.Clone(b) })
		if err != nil {
			t.Fatal(err)
		}
		defer g.Close()
		calls := 0
		g.ping = func(ctx context.Context, dst netip.Addr, size int) bool {
			calls++
			_, deadline := ctx.Deadline()
			if dst != target || size != 9 || !deadline {
				t.Error("wrong target, size or deadline")
			}
			return success
		}
		input := makeEcho(peer, target)
		g.In(input)
		clear(input)
		g.flows.Wait()
		if calls != 1 {
			t.Fatalf("got %d echo calls", calls)
		}
		if !success {
			if len(replies) != 0 {
				t.Fatal("failure generated a fake reply")
			}
			continue
		}
		if len(replies) != 1 {
			t.Fatal("missing echo reply")
		}
		ip := <-replies
		msg := header.ICMPv4(ip.Payload())
		if ip.SourceAddress().As4() != target.As4() || ip.DestinationAddress().As4() != peer.As4() || !ip.IsChecksumValid() ||
			msg.Type() != header.ICMPv4EchoReply || msg.Ident() != 1234 || msg.Sequence() != 5 || string(msg.Payload()) != "test ping" || checksum.Checksum(msg, 0) != 0xffff {
			t.Fatal("bad reflected echo")
		}
	}
}

func TestRejectInvalidEcho(t *testing.T) {
	g, err := New(peer, []netip.Prefix{netip.PrefixFrom(target, 24).Masked()}, func([]byte) { t.Error("unexpected reply") })
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	g.ping = func(context.Context, netip.Addr, int) bool { t.Error("unauthorized echo"); return false }
	g.In(makeEcho(peer.Next(), target))
	g.In(makeEcho(peer, netip.MustParseAddr("192.168.10.8")))
	g.In(makeEcho(peer, netip.MustParseAddr("192.168.9.255")))
	ip := makeEcho(peer, target)
	ip[10] ^= 1
	g.In(ip)
	ip = makeEcho(peer, target)
	ip[30] ^= 1
	g.In(ip)
	ip = makeEcho(peer, target)
	ip.SetFlagsFragmentOffset(header.IPv4FlagMoreFragments, 0)
	ip.SetChecksum(0)
	ip.SetChecksum(^ip.CalculateChecksum())
	g.In(ip)
	ip = makeEcho(peer, target)
	msg := header.ICMPv4(ip.Payload())
	msg.SetType(header.ICMPv4EchoReply)
	msg.SetChecksum(0)
	msg.SetChecksum(^checksum.Checksum(msg, 0))
	g.In(ip)
}

func TestEchoCancellation(t *testing.T) {
	g, err := New(peer, []netip.Prefix{netip.PrefixFrom(target, 32)}, func([]byte) { t.Error("late reply") })
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	started := make(chan struct{}, maxEchoWorkers+1)
	g.ping = func(ctx context.Context, _ netip.Addr, _ int) bool {
		started <- struct{}{}
		<-ctx.Done()
		return true
	}
	for range maxEchoWorkers + 1 {
		g.In(makeEcho(peer, target))
	}
	for range maxEchoWorkers {
		select {
		case <-started:
		case <-time.After(time.Second):
			t.Fatal("ping workers not launched")
		}
	}
	g.Close()
	if len(started) > 0 || g.active != 0 || g.echoes != 0 {
		t.Fatal("concurrency bound or cleanup failed")
	}
}

func TestEchoRate(t *testing.T) {
	g := Gateway{ctx: t.Context()}
	now := time.Now()
	for range maxEchoPerSecond {
		if !g.admitEcho(now) {
			t.Fatal("rate limited too soon")
		}
		g.finishEcho()
	}
	if g.admitEcho(now.Add(time.Second - time.Nanosecond)) {
		t.Fatal("over rate")
	}
	if !g.admitEcho(now.Add(time.Second)) {
		t.Fatal("limit not reset")
	}
	g.finishEcho()
}

func TestReceivedEcho(t *testing.T) {
	for _, s := range []string{"来自 192.168.9.8 的回复: 字节=32 时间<1ms TTL=128", "64 bytes from 192.168.9.8: icmp_seq=1 ttl=63"} {
		if !receivedEcho(s, target) {
			t.Error("missed valid response")
		}
	}
	for _, s := range []string{"Reply from 192.168.9.8: Destination host unreachable.", "192.168.9.88: ttl=123", "PING 192.168.9.8\nReply from 192.168.9.1: TTL=2", "Request timed out."} {
		if receivedEcho(s, target) {
			t.Error("false positive")
		}
	}
}
