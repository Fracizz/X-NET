package adapter

import (
	"net/netip"
	"os"
	"slices"
	"testing"
	"time"
)

// Opt-in: creates the real X-Net adapter. Run elevated on a Windows PC where
// X-Net is not running, with XNET_TEST_WINTUN=1. Exercise both in-place
// updates and immediate reopen after asynchronous adapter removal.
func TestWintunReplace(t *testing.T) {
	if os.Getenv("XNET_TEST_WINTUN") != "1" {
		t.Skip("requires an elevated Windows session without a running X-Net")
	}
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
	if err := waitRemoved(removalTimeout); err != nil {
		t.Fatal(err)
	}
}
