package relay_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"net"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"x-net/internal/lan"
	"x-net/internal/relay"
	"x-net/internal/wire"

	"github.com/gorilla/websocket"
	"gvisor.dev/gvisor/pkg/tcpip"
	"gvisor.dev/gvisor/pkg/tcpip/header"
)

func testHub(t *testing.T) *relay.Hub {
	t.Helper()
	server := httptest.NewUnstartedServer(nil)
	t.Cleanup(server.Close)
	h, err := relay.Load(filepath.Join(t.TempDir(), "hub.json"), server.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	server.Config.Handler = h
	server.TLS = h.TLS
	server.StartTLS()
	return h
}

func TestCredentialRejection(t *testing.T) {
	h := testHub(t)
	for _, field := range []string{"pin", "token"} {
		t.Run(field, func(t *testing.T) {
			bad := h.Codes[0]
			if field == "pin" {
				bad.Pin = bad.Token
			} else {
				bad.Token = bad.Pin
			}
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			if _, err := relay.Dial(ctx, bad, relay.Hello{Name: "test"}); err == nil || ctx.Err() != nil {
				t.Fatalf("expected prompt rejection, got %v", err)
			}
		})
	}
}

// Accept only the two random test datagrams from this same host. There are no
// routes, virtual interfaces or other hosts involved in this test.
func echoUDP(t *testing.T, probes [2][]byte) netip.AddrPort {
	t.Helper()
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		t.Fatal(err)
	}
	var ip netip.Addr
	for _, a := range addrs {
		if p, err := netip.ParsePrefix(a.String()); err == nil && p.Addr().Is4() && p.Addr().IsPrivate() {
			ip = p.Addr()
			break
		}
	}
	if !ip.IsValid() {
		t.Skip("no local private IPv4 address")
	}
	sock, err := net.ListenUDP("udp4", net.UDPAddrFromAddrPort(netip.AddrPortFrom(ip, 0)))
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	t.Cleanup(func() { sock.Close(); <-done })
	go func() {
		defer close(done)
		var buf [256]byte
		for {
			n, from, err := sock.ReadFromUDPAddrPort(buf[:])
			if err != nil {
				return
			}
			if from.Addr() == ip && (bytes.Equal(buf[:n], probes[0]) || bytes.Equal(buf[:n], probes[1])) {
				sock.WriteToUDPAddrPort(buf[:n], from)
			}
		}
	}()
	return sock.LocalAddr().(*net.UDPAddr).AddrPort()
}

func datagram(src netip.Addr, dst netip.AddrPort, data []byte) []byte {
	p := make([]byte, header.IPv4MinimumSize+header.UDPMinimumSize+len(data))
	ip := header.IPv4(p)
	ip.Encode(&header.IPv4Fields{
		SrcAddr: tcpip.AddrFrom4(src.As4()), DstAddr: tcpip.AddrFrom4(dst.Addr().As4()),
		TTL: 64, Protocol: uint8(header.UDPProtocolNumber), TotalLength: uint16(len(p)),
	})
	ip.SetChecksum(^ip.CalculateChecksum())
	udp := header.UDP(ip.Payload())
	udp.Encode(&header.UDPFields{SrcPort: 24001, DstPort: dst.Port(), Length: uint16(len(udp))})
	copy(udp.Payload(), data)
	return p
}

func TestBidirectionalEncryptedSubnet(t *testing.T) {
	probes := [2][]byte{make([]byte, 32), make([]byte, 32)}
	for _, probe := range probes {
		rand.Read(probe)
	}
	dst := echoUDP(t, probes)
	h := testHub(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	var sockets [2]relay.Session
	var private [2][32]byte
	var hello [2]relay.Hello
	var stop [2]context.CancelFunc
	vips := [2]netip.Addr{h.Codes[0].Address(), h.Codes[1].Address()}
	for i := range sockets {
		var err error
		hello[i].Name = []string{"home", "office"}[i]
		hello[i].Shared = []netip.Prefix{netip.PrefixFrom(dst.Addr(), 32)}
		private[i], hello[i].Key, err = wire.Generate()
		if err != nil {
			t.Fatal(err)
		}
		invite, err := relay.Parse(h.Codes[i].String())
		if err != nil {
			t.Fatal(err)
		}
		var sub context.Context
		sub, stop[i] = context.WithCancel(ctx)
		sockets[i], err = relay.Dial(sub, invite, hello[i])
		if err != nil {
			t.Fatal(err)
		}
		if typ, msg, err := sockets[i].Read(); err != nil || typ != websocket.TextMessage || string(msg) != "ok" {
			t.Fatalf("slot %d did not join: %v", i, err)
		}
	}

	var links [2]*wire.Link
	var replies [2]chan []byte
	for i, s := range sockets {
		typ, msg, err := s.Read()
		var peer relay.Hello
		if err != nil || typ != websocket.TextMessage || json.Unmarshal(msg, &peer) != nil ||
			peer.Name != hello[1-i].Name || peer.Key != hello[1-i].Key || !slices.Equal(peer.Shared, hello[1-i].Shared) {
			t.Fatalf("slot %d received incorrect peer metadata: %v", i, err)
		}
		replies[i] = make(chan []byte, 2)
		gateway, err := lan.New(vips[1-i], hello[i].Shared, func(p []byte) { links[i].Write(p) })
		if err != nil {
			t.Fatal(err)
		}
		defer gateway.Close()
		allowed := append(peer.Shared, netip.PrefixFrom(vips[1-i], 32))
		links[i], err = wire.New(private[i], peer.Key, allowed, s.Send, func(p []byte) {
			if header.IPv4(p).DestinationAddress().As4() == vips[i].As4() {
				select {
				case replies[i] <- bytes.Clone(p):
				default:
				}
			} else {
				gateway.In(p)
			}
		})
		if err != nil {
			t.Fatal(err)
		}
		defer links[i].Close()
	}
	var readers sync.WaitGroup
	defer func() { cancel(); readers.Wait() }()
	offline := make(chan int, 2)
	for i, s := range sockets {
		readers.Go(func() {
			for {
				typ, p, err := s.Read()
				if err != nil {
					return
				}
				if typ == websocket.TextMessage {
					if string(p) == "offline" {
						offline <- i
						return
					}
					continue
				}
				for _, probe := range probes {
					if bytes.Contains(p, probe) {
						t.Error("plaintext probe visible to Hub")
						return
					}
				}
				links[i].In(p)
			}
		})
	}
	for i, link := range links {
		link.Write(datagram(vips[i], dst, probes[i]))
		select {
		case p := <-replies[i]:
			ip := header.IPv4(p)
			udp := header.UDP(ip.Payload())
			if ip.SourceAddress().As4() != dst.Addr().As4() || udp.SourcePort() != dst.Port() || udp.DestinationPort() != 24001 || !bytes.Equal(udp.Payload(), probes[i]) {
				t.Fatalf("slot %d: unexpected UDP response", i)
			}
		case <-ctx.Done():
			t.Fatalf("timeout waiting for slot %d echo", i)
		}
	}
	stop[0]()
	select {
	case i := <-offline:
		if i != 1 {
			t.Fatalf("offline received by wrong peer %d", i)
		}
	case <-ctx.Done():
		t.Fatal("remaining peer did not receive offline")
	}
}
