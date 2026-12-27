package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"strings"
	"time"
)

// Peer is the complete metadata exposed to desktop views.
type Peer struct {
	Name string
	OS   string
}

const maxPeers = 50
const maxBytes = 1 << 20

type listOutput struct{ buf bytes.Buffer }

func (out *listOutput) Write(b []byte) (int, error) {
	if len(b) > maxBytes-out.buf.Len() {
		return 0, errors.New("组件输出超过 1 MiB")
	}
	return out.buf.Write(b)
}

// desktop runs a fixed Agent CLI X operation with bounded output. Never show
// raw output or stderr: both can contain credentials or local workspace paths.
func desktop(stdin string, args ...string) ([]byte, error) {
	path, err := program()
	if err != nil {
		return nil, errors.New("无法加载 Agent CLI X，请检查安装")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, append([]string{"--json"}, args...)...)
	cmd.Env = append(os.Environ(), "AGENT_CLI_X_NO_UPDATE_CHECK=1", "AGENT_CLI_X_FIREWALL=off")
	cmd.WaitDelay = time.Second
	background(cmd)
	var out listOutput
	cmd.Stdout = &out
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, errors.New("Agent CLI X 操作超时，请检查设备状态后重试")
		}
		return nil, err
	}
	return out.buf.Bytes(), nil
}

// Peers is user-initiated. The CLI may refresh cached OS metadata.
func Peers() ([]Peer, error) {
	b, err := desktop("", "peer", "list")
	if err != nil {
		return nil, err
	}
	return parsePeers(b)
}

func parsePeers(b []byte) ([]Peer, error) {
	list, err := allPeers(b)
	return list[:min(len(list), maxPeers)], err
}

func allPeers(b []byte) ([]Peer, error) {
	var list []Peer
	if err := json.Unmarshal(b, &list); err != nil || list == nil {
		return nil, errors.New("Agent CLI X 返回的设备列表格式无效")
	}
	return list, nil
}
