//go:build windows && amd64

package adapter

import (
	"net/netip"
	"os"
	"slices"
	"testing"
	"time"

	"golang.org/x/sys/windows"
	"golang.zx2c4.com/wintun"
)

func requireCleanAdapters(t *testing.T) {
	t.Helper()
	if os.Getenv("XNET_TEST_WINTUN") != "1" {
		t.Skip("requires an elevated Windows session without a running X-Net")
	}
	found, err := listTunnelInterfaces()
	if err != nil || found != (tunnelInterfaces{}) {
		t.Fatalf("requires no existing X-Net adapters: %+v, %v", found, err)
	}
	t.Cleanup(func() {
		deadline := time.Now().Add(8 * time.Second)
		for {
			found, err := listTunnelInterfaces()
			if err != nil || time.Now().After(deadline) {
				t.Fatalf("checking adapter removal: %+v, %v", found, err)
			}
			if found == (tunnelInterfaces{}) {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
	})
}

// Opt-in: creates the real X-Net adapter. Run elevated on a Windows PC where
// X-Net is not running, with XNET_TEST_WINTUN=1. Exercise both in-place
// updates and immediate reopen after asynchronous adapter removal.
func TestWintunReplace(t *testing.T) {
	requireCleanAdapters(t)
	local := netip.MustParseAddr("10.89.0.250")
	overlay := netip.MustParsePrefix("10.89.0.0/24")
	for i, routes := range [][]netip.Prefix{{overlay}, {overlay, netip.MustParsePrefix("192.168.77.0/24")}, {overlay}} {
		start := time.Now()
		a, err := OpenMesh(local, routes, func([]byte) {})
		if err != nil {
			t.Fatalf("open %d: %v", i, err)
		}
		t.Logf("open %d took %v", i, time.Since(start).Round(time.Millisecond))
		if i == 0 {
			defer a.Close()
			if lock, err := claimTunnel(); err == nil {
				_ = windows.CloseHandle(lock)
				t.Fatal("allowed concurrent tunnel")
			}
			for _, want := range [][]netip.Prefix{{netip.MustParsePrefix("192.168.77.17/32")}, nil} {
				active, e := a.UpdateMesh(want)
				if e != nil || !slices.Equal(active, want) || a.Closed() {
					t.Fatalf("hot routes: %v, %v", active, e)
				}
			}
		}
		start = time.Now()
		a.Close()
		t.Logf("close %d took %v", i, time.Since(start).Round(time.Millisecond))
	}
}

func TestWintunDisconnected(t *testing.T) {
	requireCleanAdapters(t)
	if err := loadWintun(); err != nil {
		t.Fatal(err)
	}
	// No session, so this adapter occupies the name without carrying traffic.
	old, err := wintun.CreateAdapter(name, "WireGuard", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	a, err := OpenMesh(netip.MustParseAddr("10.89.0.250"), []netip.Prefix{netip.MustParsePrefix("10.89.0.0/24")}, func([]byte) {})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	found, err := listTunnelInterfaces()
	if err != nil || !found.taken[0] || !found.taken[1] || a.Closed() {
		t.Fatalf("expected untouched original and new fallback: %+v, %v", found, err)
	}
}
