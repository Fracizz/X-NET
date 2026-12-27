package adapter

import (
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"slices"
	"sync"
	"testing"
)

func TestRoutes(t *testing.T) {
	p, ip := netip.MustParsePrefix, netip.MustParseAddr
	local := ip("10.89.0.1")
	existing := []netip.Prefix{p("0.0.0.0/0"), p("192.168.1.0/24")}
	for _, routes := range [][]netip.Prefix{{overlay}, {overlay, p("10.1.0.0/16"), p("172.16.0.0/12"), p("192.168.252.0/24")}} {
		if err := validate(local, routes, existing); err != nil {
			t.Fatal(err)
		}
	}
	for _, invalid := range []string{"10.89.0.0/24", "10.89.0.7/32", "0.0.0.0/0", "127.0.0.1/32", "8.8.8.8/32", "172.16.0.0/11", "192.168.0.0/15", "192.168.1.3/32", "192.168.2.9/24", "::/0", "fd00::/8"} {
		if err := validate(local, []netip.Prefix{overlay, p(invalid)}, existing); err == nil {
			t.Errorf("accepted %v", invalid)
		}
	}
	lan := p("192.168.2.0/24")
	if err := validate(local, []netip.Prefix{overlay, lan, lan}, nil); err == nil {
		t.Fatal("overlapping routes accepted")
	}
	for _, bad := range []string{"10.89.0.0", "10.89.0.255", "10.88.0.1", "8.8.8.8", "fd00::1"} {
		if err := validate(ip(bad), []netip.Prefix{overlay}, nil); err == nil {
			t.Fatal("accepted local address", bad)
		}
	}
	for _, routes := range [][]netip.Prefix{nil, {lan}, {p("10.88.0.0/24")}} {
		if err := validate(local, routes, nil); err == nil {
			t.Fatal("accepted a missing overlay", routes)
		}
	}
}

// A PC on a 10.0.0.0/8 network, or behind a VPN that splits the default route,
// must still join the mesh and reach a narrower remote LAN.
func TestWideRoutes(t *testing.T) {
	p := netip.MustParsePrefix
	lan := p("192.168.252.0/24")
	check := func(existing ...string) error {
		var table []netip.Prefix
		for _, s := range existing {
			table = append(table, p(s))
		}
		return validate(netip.MustParseAddr("10.89.0.1"), []netip.Prefix{overlay, lan}, table)
	}
	if err := check("0.0.0.0/0", "0.0.0.0/1", "128.0.0.0/1", "10.0.0.0/8", "10.89.0.0/16", "192.168.0.0/16", "10.0.0.10/32"); err != nil {
		t.Fatal(err)
	}
	for _, current := range []string{"10.89.0.0/20", "10.89.0.0/24", "10.89.0.7/32"} {
		var optional MeshConflicts
		if err := check(current); err == nil || errors.As(err, &optional) {
			t.Fatalf("overlay conflict with %v: %v", current, err)
		}
	}
	// A real LAN, a narrower route, or a gateway inside the grant.
	for _, current := range []string{"192.168.248.0/21", "192.168.252.0/24", "192.168.252.128/25", "192.168.252.1/32"} {
		var optional MeshConflicts
		if err := check(current); !errors.As(err, &optional) || len(optional) != 1 || optional[0] != lan {
			t.Fatalf("LAN conflict with %v: %v", current, err)
		}
	}
}

type fakeDevice struct {
	packets        [][]byte
	writes, closes int
}

func (d *fakeDevice) Read(bufs [][]byte, sizes []int, offset int) (int, error) {
	if len(d.packets) == 0 {
		return 0, io.EOF
	}
	sizes[0] = copy(bufs[0][offset:], d.packets[0])
	d.packets = d.packets[1:]
	return 1, nil
}
func (d *fakeDevice) Write(p [][]byte, _ int) (int, error) { d.writes += len(p); return len(p), nil }
func (d *fakeDevice) Close() error                         { d.closes++; return nil }

func packet(src, dst netip.Addr) []byte {
	b := make([]byte, 28)
	b[0] = 0x45
	binary.BigEndian.PutUint16(b[2:], uint16(len(b)))
	copy(b[12:], src.AsSlice())
	copy(b[16:], dst.AsSlice())
	return b
}

func TestPacketFilterAndRelease(t *testing.T) {
	local := netip.MustParseAddr("10.89.0.1")
	target := netip.MustParseAddr("192.168.2.100")
	other := netip.MustParseAddr("192.168.1.100")
	d := &fakeDevice{packets: [][]byte{packet(local, target), packet(local, other), packet(other, target), nil}}
	releases := 0
	a := Adapter{local: local, routes: []netip.Prefix{netip.MustParsePrefix("192.168.2.0/24")}, dev: d, release: func() { releases++ }}
	var group sync.WaitGroup
	for range 10 {
		group.Go(func() {
			a.Write(packet(target, local))
			a.Write(packet(other, local))
			a.Write(packet(target, other))
			a.Write(packet(target, local)[:21])
		})
	}
	group.Wait()
	sent := 0
	a.read(func([]byte) { sent++ })
	a.Close()
	a.Write(packet(target, local))
	if releases != 1 || d.closes != 1 || d.writes != 10 || sent != 1 {
		t.Fatalf("releases=%d closes=%d writes=%d sent=%d", releases, d.closes, d.writes, sent)
	}
}

func TestWintunAsset(t *testing.T) {
	b, err := os.ReadFile("wintun.dll")
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprintf("%x", sha256.Sum256(b)) != "e5da8447dc2c320edc0fc52fa01885c103de8c118481f683643cacc3220dafce" {
		t.Fatal("unexpected Wintun DLL")
	}
}

func TestMeshRouteChangesRetryWithoutReplacingAdapter(t *testing.T) {
	parse := netip.MustParsePrefix
	kept, blocked := parse("192.168.21.0/24"), parse("192.168.22.0/24")
	table := []netip.Prefix{blocked}
	var changes []string
	var failDelete bool
	a := Adapter{
		local: netip.MustParseAddr("10.89.0.1"), routes: []netip.Prefix{overlay, kept},
		table: func() ([]netip.Prefix, error) { return table, nil },
		change: func(p netip.Prefix, add bool) error {
			if p != blocked {
				t.Fatalf("unrelated route changed: %v", p)
			}
			if add {
				changes = append(changes, "add")
				return nil
			}
			changes = append(changes, "del")
			if failDelete {
				return errors.New("temporary failure")
			}
			return nil
		},
	}
	want := []netip.Prefix{kept, blocked}
	active, err := a.UpdateMesh(want)
	var conflicts MeshConflicts
	if !errors.As(err, &conflicts) || !slices.Equal(active, want[:1]) || len(changes) != 0 {
		t.Fatal(active, err, changes)
	}
	table = nil
	if active, err = a.UpdateMesh(want); err != nil || !slices.Equal(active, want) {
		t.Fatal(active, err)
	}
	failDelete = true
	if active, err = a.UpdateMesh(want[:1]); err == nil || !slices.Equal(active, want[:1]) {
		t.Fatal(active, err)
	}
	failDelete = false
	if _, err = a.UpdateMesh(want[:1]); err != nil || !slices.Equal(changes, []string{"add", "del", "del"}) {
		t.Fatal(changes, err)
	}
}
