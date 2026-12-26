package lan

import (
	"context"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"

	"golang.org/x/sys/windows"
)

func echoCommand(ctx context.Context, ip string, size int) *exec.Cmd {
	dir, err := windows.GetSystemDirectory()
	if err != nil {
		return nil
	}
	cmd := exec.CommandContext(ctx, filepath.Join(dir, "PING.EXE"), "-4", "-n", "1", "-w", "2000", "-l", strconv.Itoa(size), ip)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return cmd
}
