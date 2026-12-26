//go:build unix

package agent

import (
	"os"
	"path/filepath"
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
