//go:build !windows

package agent

import "os/exec"

func background(*exec.Cmd) {}
