package lan

import (
	"context"
	"encoding/binary"
	"net/netip"
	"slices"
	"strings"
	"time"

	"gvisor.dev/gvisor/pkg/tcpip/checksum"
	"gvisor.dev/gvisor/pkg/tcpip/header"
)

const (
	maxEchoWorkers   = 4
	maxEchoPerSecond = 8
)

func (g *Gateway) admitEcho(now time.Time) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.ctx.Err() != nil || g.echoes >= maxEchoWorkers || g.active >= maxFlows {
		return false
	}
	if !now.Before(g.pingLimit) {
		g.pingLimit = now.Add(time.Second)
		g.pingCount = 0
	}
	if g.pingCount >= maxEchoPerSecond {
		return false
	}
	g.pingCount++
	g.echoes++
	g.active++
	g.flows.Add(1)
	return true
}

func (g *Gateway) finishEcho() {
	g.mu.Lock()
	g.echoes--
	g.active--
	g.mu.Unlock()
	g.flows.Done()
}

// Called after peer and destination checks in In. Only unfragmented unicast
// Echo requests with no IP options reach the system ping utility.
func (g *Gateway) echo(ip header.IPv4) {
	if ip.HeaderLength() != header.IPv4MinimumSize || ip.FragmentOffset() != 0 || ip.More() ||
		ip.TTL() == 0 || !ip.IsChecksumValid() {
		return
	}
	msg := header.ICMPv4(ip.Payload())
	if len(msg) < header.ICMPv4MinimumSize || msg.Type() != header.ICMPv4Echo || msg.Code() != 0 || checksum.Checksum(msg, 0) != 0xffff {
		return
	}
	dst := netip.AddrFrom4(ip.DestinationAddress().As4())
	p, parent := g.lookup(dst)
	if parent == nil {
		return
	}
	if p.Bits() <= 30 {
		hostMask := ^uint32(0) >> p.Bits()
		if binary.BigEndian.Uint32(dst.AsSlice())&hostMask == hostMask {
			return
		}
	}
	if !g.admitEcho(time.Now()) {
		return
	}
	out := slices.Clone(ip)
	go func() {
		defer g.finishEcho()
		ctx, cancel := context.WithTimeout(parent, 3*time.Second)
		defer cancel()
		reply := header.ICMPv4(out.Payload())
		if !g.ping(ctx, dst, len(reply.Payload())) || ctx.Err() != nil {
			return
		}
		// Preserve the peer's identifier, sequence number and payload.
		src := out.SourceAddress()
		out.SetSourceAddress(out.DestinationAddress())
		out.SetDestinationAddress(src)
		out.SetTTL(64)
		out.SetChecksum(0)
		out.SetChecksum(^out.CalculateChecksum())
		reply.SetType(header.ICMPv4EchoReply)
		reply.SetChecksum(0)
		reply.SetChecksum(^checksum.Checksum(reply, 0))
		g.respond(out)
	}()
}

// Some Windows versions exit successfully for ICMP destination-unreachable.
// Require a TTL and the exact numeric source on the same reply line.
func receivedEcho(out string, target netip.Addr) bool {
	for line := range strings.SplitSeq(out, "\n") {
		if !strings.Contains(strings.ToUpper(line), "TTL=") {
			continue
		}
		for _, word := range strings.FieldsFunc(line, func(r rune) bool { return (r < '0' || r > '9') && r != '.' }) {
			if word == target.String() {
				return true
			}
		}
	}
	return false
}

func systemEcho(ctx context.Context, target netip.Addr, size int) bool {
	cmd := echoCommand(ctx, target.String(), size)
	if cmd == nil {
		return false
	}
	out, err := cmd.Output()
	return err == nil && receivedEcho(string(out), target)
}
