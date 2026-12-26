//go:build !linux && !windows

package control

import (
	"net"
	"os"
	"path/filepath"
)

func socketPath(dir *os.File) string { return filepath.Join(dir.Name(), "ctl") }

// Rely on the owner-only directory on systems without Linux SO_PEERCRED.
func sameUser(net.Conn) bool { return true }
