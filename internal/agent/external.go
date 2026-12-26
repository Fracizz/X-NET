//go:build !windows || !amd64

package agent

import "os/exec"

func program() (string, error) {
	return exec.LookPath("agent-cli-x")
}
