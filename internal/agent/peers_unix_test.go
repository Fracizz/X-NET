//go:build unix

package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPeersCommand(t *testing.T) {
	dir := t.TempDir()
	cli := `#!/bin/sh
[ "$AGENT_CLI_X_NO_UPDATE_CHECK" = 1 ] || exit 10
[ "$*" = "--json peer list" ] || exit 11
printf '%s' '[{"name":"默认","os":"windows","node_id":"hidden"}]'
`
	if err := os.WriteFile(filepath.Join(dir, "agent-cli-x"), []byte(cli), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	peers, err := Peers()
	if err != nil || len(peers) != 1 || peers[0] != (Peer{Name: "默认", OS: "windows"}) {
		t.Fatalf("peers=%v err=%v", peers, err)
	}
}

func TestDesktopPair(t *testing.T) {
	dir := t.TempDir()
	cli := `#!/bin/sh
[ "$AGENT_CLI_X_FIREWALL" = off ] || exit 10
if [ "$*" = "--json peer list" ]; then
  printf '['
  i=0
  while [ "$i" -lt 50 ]; do printf '{"name":"old"},'; i=$((i+1)); done
  printf '{"name":"taken"}]'
  exit 0
fi
[ "$*" = "--json peer add office 10.89.0.2:54001 --fingerprint sha256:$FP --token -" ] || exit 11
IFS= read -r input
[ "$input" = "$TOKEN" ] || exit 12
touchfile="$DIR/paired"
echo paired > "$touchfile"
echo "$input" >&2
if [ "$FAIL" = yes ]; then exit 106; fi
printf '{"added":"office","info":{"os":"windows"}}'
`
	if err := os.WriteFile(filepath.Join(dir, "agent-cli-x"), []byte(cli), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	t.Setenv("DIR", dir)
	t.Setenv("FP", strings.Repeat("ab", 32))
	t.Setenv("TOKEN", strings.Repeat("cd", 24))
	p, err := ParseCode("xai1:10.89.0.2:54001:" + os.Getenv("FP") + ":" + os.Getenv("TOKEN"))
	if err != nil {
		t.Fatal(err)
	}
	online := func() bool { return true }
	if _, err := p.Pair("taken", online); err == nil || !strings.Contains(err.Error(), "名称已配对") {
		t.Fatal(err)
	}
	if _, err := p.Pair("office", func() bool { return false }); err == nil {
		t.Fatal("stale target accepted")
	}
	if _, err := os.Stat(filepath.Join(dir, "paired")); !os.IsNotExist(err) {
		t.Fatal("unexpected registration")
	}
	t.Setenv("FAIL", "yes")
	if _, err := p.Pair("office", online); err == nil || !strings.Contains(err.Error(), "指纹") || strings.Contains(err.Error(), p.token) {
		t.Fatal("unexpected fingerprint failure")
	}
	t.Setenv("FAIL", "no")
	peers, err := p.Pair("office", online)
	if err != nil || len(peers) != maxPeers || peers[0] != (Peer{"office", "windows"}) {
		t.Fatal("missing new peer", err)
	}
}
