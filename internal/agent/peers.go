package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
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
		return 0, errors.New("设备列表超过 1 MiB")
	}
	return out.buf.Write(b)
}

// Peers is user-initiated. The underlying CLI may refresh cached OS metadata
// from previously paired peers. No caller-supplied arguments are accepted.
func Peers() ([]Peer, error) {
	path, err := program()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "--json", "peer", "list")
	cmd.Env = append(os.Environ(), "AGENT_CLI_X_NO_UPDATE_CHECK=1")
	cmd.WaitDelay = time.Second
	background(cmd)
	var out listOutput
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, errors.New("读取 Agent CLI X 设备列表超时")
		}
		return nil, fmt.Errorf("读取 Agent CLI X 设备列表失败：%w", err)
	}
	return parsePeers(out.buf.Bytes())
}

func parsePeers(b []byte) ([]Peer, error) {
	var list []Peer
	if err := json.Unmarshal(b, &list); err != nil || list == nil {
		return nil, errors.New("Agent CLI X 返回的设备列表格式无效")
	}
	return list[:min(len(list), maxPeers)], nil
}
