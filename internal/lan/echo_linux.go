package lan

import (
	"context"
	"os/exec"
	"strconv"
)

func echoCommand(ctx context.Context, ip string, size int) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "/usr/bin/ping", "-4", "-n", "-c", "1", "-W", "2", "-s", strconv.Itoa(size), ip)
	cmd.Env = []string{"LC_ALL=C"}
	return cmd
}
