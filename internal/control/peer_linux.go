package control

import (
	"fmt"
	"net"
	"os"

	"golang.org/x/sys/unix"
)

// Use an open directory for both bind and dial so long config paths don't
// exceed sockaddr_un.sun_path and path changes don't redirect cleanup.
func socketPath(dir *os.File) string {
	return fmt.Sprintf("/proc/self/fd/%d/ctl", dir.Fd())
}

func sameUser(c net.Conn) bool {
	raw, err := c.(*net.UnixConn).SyscallConn()
	if err != nil {
		return false
	}
	ok := false
	err = raw.Control(func(fd uintptr) {
		u, err := unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
		ok = err == nil && int(u.Uid) == os.Geteuid()
	})
	return err == nil && ok
}
