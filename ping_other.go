//go:build !windows

package main

import (
	"context"
	"os/exec"
)

func pingCommand(ctx context.Context, ip string) (*exec.Cmd, error) {
	return exec.CommandContext(ctx, "/usr/bin/ping", "-4", "-n", "-c", "1", "-W", "3", ip), nil
}
