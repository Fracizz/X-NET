package adapter

import (
	"bytes"
	"encoding/binary"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestParseRoutes(t *testing.T) {
	out, err := parseRoutes([]byte(`[{"dst":"default","gateway":"192.168.2.1"},{"dst":"192.168.2.0/24"},{"type":"local","dst":"192.168.2.4","table":"local"}]`))
	want := []netip.Prefix{netip.MustParsePrefix("192.168.2.1/32"), netip.MustParsePrefix("192.168.2.0/24"), netip.MustParsePrefix("192.168.2.4/32")}
	if err != nil || !slices.Equal(out, want) {
		t.Fatalf("parsed %v: %v", out, err)
	}
	for _, invalid := range []string{`[{}]`, `[{"dst":"invalid"}]`, `null`, `[{"dst":"::0"}]`} {
		if _, err := parseRoutes([]byte(invalid)); err == nil {
			t.Fatal("ignored invalid routes", invalid)
		}
	}
}

func TestIPToolIgnoresPath(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	if err := os.WriteFile(filepath.Join(dir, "ip"), []byte("unused"), 0700); err != nil {
		t.Fatal(err)
	}
	if tool, err := ipTool(); err == nil && (!filepath.IsAbs(tool) || filepath.Dir(tool) == dir) {
		t.Fatal(tool)
	}
}

// This opt-in test must run in an isolated, initially empty network namespace.
func TestLinuxTunnel(t *testing.T) {
	if os.Getenv("XNET_TEST_TUN") != "1" {
		t.Skip("requires explicit isolated network namespace")
	}
	self, err := os.Readlink("/proc/self/ns/net")
	if err != nil {
		t.Fatal(err)
	}
	initNS, err := os.Readlink("/proc/1/ns/net")
	if err != nil || self == initNS {
		t.Fatal("must run under unshare -n")
	}
	ifs, err := net.Interfaces()
	if err != nil || len(ifs) != 1 || ifs[0].Name != "lo" {
		t.Fatal("new network namespace required")
	}
	tool, err := ipTool()
	if err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) string {
		t.Helper()
		b, err := runIP(tool, args...)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	// Use an existing route on another interface to exercise conflict refusal
	// and verify that closing the adapter does not remove unrelated routes.
	run("link", "set", "dev", "lo", "up")
	run("-4", "route", "add", "192.168.5.0/24", "dev", "lo")
	defer run("-4", "route", "del", "192.168.5.0/24", "dev", "lo")
	snapshot := run("-4", "route", "show", "table", "all")
	local := netip.MustParseAddr("172.19.18.10")
	peer := netip.MustParsePrefix("172.19.18.9/32")
	conflict := netip.MustParsePrefix("192.168.5.1/32")
	if dev, err := Open(local, []netip.Prefix{peer, conflict}, func([]byte) {}); err == nil {
		dev.Close()
		t.Fatal("existing route overridden")
	}
	if got := run("-4", "route", "show", "table", "all"); got != snapshot {
		t.Fatalf("unexpected change: %s", got)
	}

	packets := make(chan []byte, 4)
	routes := []netip.Prefix{peer, netip.MustParsePrefix("192.168.252.0/24")}
	a, err := Open(local, routes, func(packet []byte) { packets <- bytes.Clone(packet) })
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	if iface, err := net.InterfaceByName(name); err != nil || iface.MTU != mtu {
		t.Fatalf("interface %v %v", iface, err)
	}
	if existing, err := createDevice(); err == nil {
		existing.Close()
		t.Fatal("reopened existing TUN")
	}
	for _, remote := range []string{peer.Addr().String(), "192.168.252.125"} {
		result := run("-4", "route", "get", remote)
		if !strings.Contains(result, "dev "+name) || !strings.Contains(result, "src "+local.String()) {
			t.Fatal(result)
		}
		udp, err := net.Dial("udp4", remote+":8123")
		if err != nil {
			t.Fatal(err)
		}
		defer udp.Close()
		_ = udp.SetDeadline(time.Now().Add(2 * time.Second))
		if _, err := udp.Write([]byte("x-net")); err != nil {
			t.Fatal(err)
		}
		var packet []byte
		select {
		case packet = <-packets:
		case <-time.After(2 * time.Second):
			t.Fatal("packet not captured")
		}
		if len(packet) != 33 || packet[9] != 17 || string(packet[28:]) != "x-net" {
			t.Fatalf("unexpected packet %x", packet)
		}
		// Swap both address/port pairs. Their checksum sums are unchanged.
		for i := 0; i < 4; i++ {
			packet[12+i], packet[16+i] = packet[16+i], packet[12+i]
		}
		port := binary.BigEndian.Uint16(packet[20:])
		binary.BigEndian.PutUint16(packet[20:], 8123)
		binary.BigEndian.PutUint16(packet[22:], port)
		a.Write(packet)
		var reply [5]byte
		if _, err := udp.Read(reply[:]); err != nil || string(reply[:]) != "x-net" {
			t.Fatalf("invalid reply: %s, %v", reply, err)
		}
	}
	a.Close()
	if !a.Closed() {
		t.Fatal("still open")
	}
	if _, err := net.InterfaceByName(name); err == nil {
		t.Fatal("interface leaked")
	}
	if got := run("-4", "route", "show", "table", "all"); got != snapshot {
		t.Fatalf("route leak: %s", got)
	}
}
