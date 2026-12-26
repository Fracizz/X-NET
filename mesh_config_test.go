package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"x-net/internal/wire"
)

func testMeshConfig(t *testing.T, i int) MeshConfig {
	t.Helper()
	priv, _, err := wire.Generate()
	if err != nil {
		t.Fatal(err)
	}
	return MeshConfig{Name: fmt.Sprintf("pc-%d", i), Address: netip.MustParseAddr(fmt.Sprintf("10.89.0.%d", i)), Private: priv, Listen: ":16007"}
}

func testMeshCard(t *testing.T, c MeshConfig) string {
	t.Helper()
	s, err := meshCard(c)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func testRelayCode(host string) string {
	b, _ := json.Marshal(struct {
		Host        string
		Pin, Secret []byte
	}{host, bytes.Repeat([]byte{1}, 32), bytes.Repeat([]byte{2}, 32)})
	return "xnr1." + base64.RawURLEncoding.EncodeToString(b)
}

func TestMeshConfigEdits(t *testing.T) {
	dir := t.TempDir()
	c, err := loadMesh(dir)
	if err != nil || c.Address.IsValid() {
		t.Fatal("unexpected default")
	}
	edit := func(args ...string) string {
		t.Helper()
		prev, err := loadMesh(dir)
		if err != nil {
			t.Fatal(err)
		}
		next, out, err := meshEdit(dir, c, args)
		if err != nil {
			t.Fatalf("command %s: %v", args[0], err)
		}
		if !reflect.DeepEqual(prev, c) {
			t.Fatal("edit mutated live configuration")
		}
		c = next
		disk, err := loadMesh(dir)
		if err != nil || !reflect.DeepEqual(disk, c) {
			t.Fatal("persistence mismatch", err)
		}
		return out
	}
	reject := func(args ...string) {
		t.Helper()
		prev, err := loadMesh(dir)
		if err != nil {
			t.Fatal(err)
		}
		next, _, err := meshEdit(dir, c, args)
		if err == nil || !reflect.DeepEqual(next, prev) || !reflect.DeepEqual(prev, c) {
			t.Fatalf("unsafe edit %s", args[0])
		}
		disk, err := loadMesh(dir)
		if err != nil || !reflect.DeepEqual(disk, c) {
			t.Fatal("failed command changed persisted data")
		}
	}
	reject("card")
	for _, ip := range []string{"10.89.0.0", "10.89.0.255", "10.89.1.1", "2001:db8::1"} {
		reject("init", "home", ip)
	}
	reject("init", "home", "10.89.0.1", "0")
	edit("init", "home", "10.89.0.1")
	if c.Listen != ":16007" || c.AutoStart || len(c.Peers) > 0 || len(c.Relays) > 0 {
		t.Fatal("unsafe initial state")
	}
	reject("init", "replacement", "10.89.0.1")
	for _, s := range slices.Clone(c.Endpoints) {
		ep, err := meshEndpoint(s)
		if err != nil || ep.Port() != 16007 || !ep.Addr().IsPrivate() {
			t.Fatal("unexpected default endpoint")
		}
		edit("endpoint", "remove", s)
	}
	for _, s := range []string{"0.0.0.0:16007", "127.0.0.1:1", "224.0.0.1:5", "[::1]:6", "10.89.0.7:99", "127.1", "192.168.10.1:0"} {
		reject("endpoint", "add", s)
	}
	edit("endpoint", "add", "192.168.10.25:16007")
	edit("endpoint", "add", "192.168.10.25:16007")
	edit("endpoint", "add", "198.18.1.25:16008")
	if len(c.Endpoints) != 2 {
		t.Fatal("endpoint deduplication")
	}
	edit("autostart", "on")
	if !c.AutoStart {
		t.Fatal("startup disabled")
	}
	reject("autostart", "maybe")
	reject("relay", "add", "xnr1.invalid")
	edit("relay", "add", testRelayCode("192.168.5.6:16009"))
	edit("relay", "add", testRelayCode("relay.example.test:16009"))
	if len(c.Relays) != 2 {
		t.Fatal("relay count")
	}
	card := edit("card")
	if !strings.HasPrefix(card, meshCodePrefix) {
		t.Fatal("device code prefix")
	}
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(card, meshCodePrefix))
	var shape map[string]any
	if err != nil || json.Unmarshal(raw, &shape) != nil || len(shape) != 4 || shape["Key"] == nil || shape["Name"] == nil || shape["Address"] == nil || shape["Endpoints"] == nil {
		t.Fatal("unexpected device card fields")
	}
	pub, err := wire.Public(c.Private)
	decoded, parseErr := parseMeshCard(card)
	if err != nil || parseErr != nil || decoded.Key != pub {
		t.Fatal("wrong card key")
	}
	dump, _ := json.Marshal(c)
	if bytes.Contains(dump, []byte("Private")) || bytes.Contains(dump, []byte("xnr1.")) {
		t.Fatal("unsafe JSON export")
	}
	reject("add", card)
	reject("add", "xnp1.invalid")
	b, d := testMeshConfig(t, 2), testMeshConfig(t, 3)
	b.Endpoints = []string{"192.168.252.2:16007"}
	edit("add", testMeshCard(t, b))
	edit("add", testMeshCard(t, d))
	reject("add", testMeshCard(t, testMeshConfig(t, 2)))
	moved := b
	moved.Address = netip.MustParseAddr("10.89.0.4")
	reject("add", testMeshCard(t, moved))
	const (
		B      = "10.89.0.2"
		D      = "10.89.0.3"
		remote = "192.168.252.0/24"
		local  = "192.168.10.0/24"
	)
	reject("accept", B, local)
	reject("accept", B, "192.168.5.0/24")
	reject("accept", B, "10.89.0.2/32")
	reject("share", B, "0.0.0.0/0")
	reject("share", B, "192.168.10.25/24")
	edit("share", B, local)
	edit("share", D, local)
	edit("accept", B, remote)
	reject("accept", D, "192.168.252.17/32")
	reject("share", D, remote)
	b.Endpoints = []string{"198.18.2.2:16008"}
	b.Name = "renamed"
	edit("add", testMeshCard(t, b))
	if p := c.Peers[0]; p.Name != b.Name || !slices.Equal(p.Endpoints, b.Endpoints) || len(p.Shared) != 1 || len(p.Accepted) != 1 {
		t.Fatal("peer refresh lost grants")
	}
	edit("drop", B, remote)
	edit("unshare", D, local)
	edit("remove", B)
	if len(c.Peers) != 1 || len(c.Peers[0].Shared) != 0 {
		t.Fatal("revocation failed")
	}
	edit("autostart", "off")
	edit("relay", "remove", "RELAY.EXAMPLE.TEST:16009")
	if len(c.Relays) != 1 || c.AutoStart {
		t.Fatal("remove relay or startup")
	}
}

func TestMeshConfigProtection(t *testing.T) {
	d := t.TempDir()
	args := []string{"init", "home", "10.89.0.1", "16011"}
	c, _, err := meshEdit(d, MeshConfig{}, args)
	if err != nil || c.Listen != ":16011" {
		t.Fatal("init", err)
	}
	if _, _, err := meshEdit(d, MeshConfig{}, args); err == nil {
		t.Fatal("stale update replaced identity")
	}
	path := filepath.Join(d, meshFilename)
	if runtime.GOOS == "windows" {
		b, err := os.ReadFile(path)
		if err != nil || bytes.Contains(b, []byte(base64.StdEncoding.EncodeToString(c.Private[:]))) {
			t.Fatal("missing DPAPI protection")
		}
	} else {
		st, err := os.Stat(path)
		if err != nil || st.Mode().Perm() != 0600 {
			t.Fatal("unsafe mode")
		}
		if err := os.Chmod(path, 0644); err != nil {
			t.Fatal(err)
		}
		if _, err := loadMesh(d); err == nil {
			t.Fatal("accepted public file")
		}
		if err := os.Chmod(path, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(path, []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadMesh(d); err == nil {
		t.Fatal("accepted malformed file")
	}
	if _, _, err := meshEdit(d, MeshConfig{}, args); err == nil {
		t.Fatal("overwrote unreadable identity")
	}
}

func TestMeshConfigPeerLimits(t *testing.T) {
	c := testMeshConfig(t, 1)
	for i := 2; i <= 17; i++ {
		p := testMeshConfig(t, i)
		key, err := wire.Public(p.Private)
		if err != nil {
			t.Fatal(err)
		}
		c.Peers = append(c.Peers, MeshPeer{Name: p.Name, Address: p.Address, Key: key})
	}
	if err := validateMesh(c); err != nil {
		t.Fatal(err)
	}
	c.Peers = append(c.Peers, MeshPeer{})
	if err := validateMesh(c); err == nil {
		t.Fatal("accepted too many peers")
	}
	c.Peers = c.Peers[:1]
	for _, bad := range [][32]byte{{}, {1}, {31: 0xff}} {
		c.Peers[0].Key = bad
		if err := validateMesh(c); err == nil {
			t.Fatal("accepted invalid public key")
		}
	}
}

func TestMeshConfigConcurrentInit(t *testing.T) {
	dir := t.TempDir()
	results := make(chan MeshConfig, 2)
	for _, ip := range []string{"10.89.0.1", "10.89.0.2"} {
		go func() {
			c, _, err := meshEdit(dir, MeshConfig{}, []string{"init", "node", ip})
			if err != nil {
				results <- MeshConfig{}
				return
			}
			results <- c
		}()
	}
	a, b := <-results, <-results
	if a.Address.IsValid() == b.Address.IsValid() {
		t.Fatal("expected a single authorized writer")
	}
	if !a.Address.IsValid() {
		a = b
	}
	got, err := loadMesh(dir)
	if err != nil || !reflect.DeepEqual(got, a) {
		t.Fatal("concurrent initialization replaced the winning identity")
	}
}

func TestMeshPreviewDoesNotUpdatePeer(t *testing.T) {
	var p profile
	p.mesh.c = testMeshConfig(t, 1)
	remote := testMeshConfig(t, 2)
	if err := p.mesh.c.edit([]string{"add", testMeshCard(t, remote)}); err != nil {
		t.Fatal(err)
	}
	remote.Name = "new-name"
	result, err := p.meshCommand([]string{"preview", testMeshCard(t, remote)})
	if err != nil || result.Peers[0].Name != remote.Name || p.mesh.c.Peers[0].Name != "pc-2" {
		t.Fatal("preview must be read-only", err)
	}
}
