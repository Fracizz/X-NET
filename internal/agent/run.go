// Package agent provides the explicit ai command and a read-only desktop peer list.
package agent

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
)

// Run forwards the original argument vector and standard streams. It does not
// pair peers, start the service, or derive credentials from the X-Net invite.
func Run(args []string) int {
	path, err := program()
	if err != nil {
		fmt.Fprintln(os.Stderr, "X-Net ai:", err)
		return 127
	}
	return run(path, args, os.Stdin, os.Stdout, os.Stderr)
}

func run(path string, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	cmd := exec.Command(path, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, stdout, stderr
	cmd.Env = append(os.Environ(), "AGENT_CLI_X_NO_UPDATE_CHECK=1")
	err := cmd.Run()
	if err == nil {
		return 0
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exit.ExitCode()
	}
	fmt.Fprintln(stderr, "X-Net ai:", err)
	return 126
}
