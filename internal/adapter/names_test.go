package adapter

import (
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

func TestSelectTunnelName(t *testing.T) {
	for _, tc := range []struct {
		desc string
		down []string
		up   string
		want string
	}{
		{"unrelated", nil, "X-Net Office", "X-Net"},
		{"stale primary", []string{"x-NET"}, "", "X-Net 2"},
		{"multiple stale", []string{"X-Net 2", "X-Net"}, "", "X-Net 3"},
		{"prefer primary", []string{"X-Net 2"}, "", "X-Net"},
		{"active primary", nil, "X-Net", ""},
		{"active fallback", []string{"X-Net"}, "x-net 2", ""},
		{"active fallback alone", nil, "X-Net 3", ""},
		{"exhausted", tunnelNames[:], "", ""},
	} {
		t.Run(tc.desc, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var snapshot tunnelInterfaces
				for _, n := range tc.down {
					snapshot.record(n, true)
				}
				snapshot.record(tc.up, false)
				got, err := selectTunnelName(func() (tunnelInterfaces, error) { return snapshot, nil })
				if got != tc.want || (err != nil) != (tc.want == "") {
					t.Fatalf("name = %q, err = %v, want %q", got, err, tc.want)
				}
			})
		})
	}
}

func TestTunnelRemoval(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		got, err := selectTunnelName(func() (tunnelInterfaces, error) {
			var snapshot tunnelInterfaces
			if time.Since(start) < 200*time.Millisecond {
				snapshot.record(name, true)
			}
			return snapshot, nil
		})
		if err != nil || got != name {
			t.Fatalf("normal teardown: %q, %v", got, err)
		}
	})
}

func TestTunnelEnumerationFailure(t *testing.T) {
	failure := errors.New("enumeration failed")
	got, err := selectTunnelName(func() (tunnelInterfaces, error) { return tunnelInterfaces{}, failure })
	if got != "" || !errors.Is(err, failure) {
		t.Fatalf("name = %q, err = %v", got, err)
	}
}
