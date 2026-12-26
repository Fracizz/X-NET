package agent

import (
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

func background(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
}
