package agent

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestAgentHelper(t *testing.T) {
	if os.Getenv("XNET_TEST_CHILD") != "yes" {
		return
	}
	_, _ = io.Copy(os.Stdout, os.Stdin)
	fmt.Fprintln(os.Stderr, os.Getenv("AGENT_CLI_X_NO_UPDATE_CHECK"))
	_ = json.NewEncoder(os.Stderr).Encode(os.Args[3:])
	os.Exit(23)
}
func TestRunRaw(t *testing.T) {
	t.Setenv("XNET_TEST_CHILD", "yes")
	path, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	var out, errs bytes.Buffer
	input := []byte("input\x00\n")
	args := []string{"--json", "exec", "office machine", "echo %PATH% & test", "公司"}
	code := run(path, append([]string{"-test.run=^TestAgentHelper$", "--"}, args...), bytes.NewReader(input), &out, &errs)
	want, _ := json.Marshal(args)
	if code != 23 || !bytes.Equal(input, out.Bytes()) || errs.String() != "1\n"+string(want)+"\n" {
		t.Fatalf("code=%d out=%q err=%q", code, out.String(), errs.String())
	}
}

func TestPeers(t *testing.T) {
	row := `{"name":"test","os":"linux","fingerprint":"hidden","addr":"secret","node_name":"other"}`
	peers, err := parsePeers([]byte("[" + strings.Repeat(row+",", 53) + row + "]"))
	if err != nil || len(peers) != 50 {
		t.Fatalf("peers=%d err=%v", len(peers), err)
	}
	p, _ := json.Marshal(peers[0])
	if string(p) != `{"Name":"test","OS":"linux"}` {
		t.Fatalf("unexpected fields %s", p)
	}
	for _, in := range []string{"null", "oops", "{}"} {
		if _, err := parsePeers([]byte(in)); err == nil {
			t.Fatal("accepted", in)
		}
	}
	var out listOutput
	if _, err = out.Write(make([]byte, maxBytes+1)); err == nil {
		t.Fatal("uncapped stdout")
	}
}

func TestMaterialize(t *testing.T) {
	dir := t.TempDir()
	app, err := os.ReadFile("agent-cli-x-windows-amd64.exe")
	if err != nil {
		t.Fatal(err)
	}
	license, err := os.ReadFile("LICENSE-agent-cli-x.txt")
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 3 {
		wg.Go(func() {
			if _, err := materialize(dir, app, license); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	path, err := materialize(dir, app, license)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(path) != "agent-cli-x.exe" {
		t.Fatal(path)
	}
	if err = os.WriteFile(path, make([]byte, len(app)), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := materialize(dir, app, license); err == nil {
		t.Fatal("modified cache accepted")
	}
	if _, err := materialize(dir, app[:128], license); err == nil {
		t.Fatal("wrong artifact accepted")
	}
}
