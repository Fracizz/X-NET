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
	local := netip.MustParseAddr("10.88.0.1")
	p := netip.MustParsePrefix
	existing := []netip.Prefix{p("0.0.0.0/0"), p("192.168.1.0/24")}
	peer := p("10.88.0.2/32")
	for _, routes := range [][]netip.Prefix{{peer}, {peer, p("10.1.0.0/16"), p("172.16.0.0/12"), p("192.168.252.0/24")}} {
		if err := validate(local, routes, existing); err != nil {
			t.Fatal(err)
		}
	}
	for _, invalid := range []string{"10.88.0.0/30", "10.88.0.1/32", "10.88.0.3/32", "0.0.0.0/0", "127.0.0.1/32", "8.8.8.8/32", "172.16.0.0/11", "192.168.0.0/15", "192.168.1.3/32", "192.168.2.9/24", "192.168.0.0/16", "::/0", "fd00::/8"} {
		if err := validate(local, []netip.Prefix{peer, p(invalid)}, existing); err == nil {
			t.Errorf("accepted %v", invalid)
		}
	}
	if err := validate(local, []netip.Prefix{peer, peer}, nil); err == nil {
		t.Fatal("overlapping routes accepted")
	}
	for _, current := range []string{"10.88.0.0/24", "10.88.0.0/30", "10.88.0.2/32"} {
		if err := validate(local, []netip.Prefix{peer}, []netip.Prefix{p(current)}); err == nil {
			t.Fatalf("virtual range conflict with %v accepted", current)
		}
	}
}

// A PC on a 10.0.0.0/8 network, or behind a VPN that splits the default route,
// must still join the mesh and reach a narrower remote LAN.
func TestWideRoutes(t *testing.T) {
	p := netip.MustParsePrefix
	overlay, lan := p("10.89.0.0/24"), p("192.168.252.0/24")
	check := func(existing ...string) error {
		var table []netip.Prefix
		for _, s := range existing {
			table = append(table, p(s))
		}
		return validateMode(netip.MustParseAddr("10.89.0.1"), []netip.Prefix{overlay, lan}, table, true)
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
	local := netip.MustParseAddr("10.88.0.1")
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

func TestDynamicPair(t *testing.T) {
	ip := netip.MustParseAddr
	p := netip.MustParsePrefix
	for _, pair := range [][2]string{
		{"10.255.255.253", "10.255.255.254"},
		{"172.21.4.78", "172.21.4.77"},
		{"192.168.0.5", "192.168.0.6"},
	} {
		if err := validate(ip(pair[0]), []netip.Prefix{p(pair[1] + "/32")}, nil); err != nil {
			t.Fatal(err)
		}
	}
	for _, pair := range [][2]string{
		{"10.0.0.0", "10.0.0.1/32"},
		{"10.0.0.3", "10.0.0.2/32"},
		{"10.0.0.9", "10.0.0.2/32"},
		{"10.0.0.1", "10.0.0.2/31"},
		{"10.0.0.1", "10.0.0.1/32"},
		{"10.0.0.1", "10.1.0.0/16"},
		{"8.8.8.1", "8.8.8.2/32"},
		{"fd00::1", "fd00::2/128"},
	} {
		if err := validate(ip(pair[0]), []netip.Prefix{p(pair[1])}, nil); err == nil {
			t.Fatalf("accepted %v", pair)
		}
	}
	if err := validate(ip("10.0.0.1"), nil, nil); err == nil {
		t.Fatal("accepted missing peer")
	}
}

func TestMeshRouteChangesRetryWithoutReplacingAdapter(t *testing.T) {
	parse := netip.MustParsePrefix
	overlay, kept, blocked := parse("10.89.0.0/24"), parse("192.168.21.0/24"), parse("192.168.22.0/24")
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
