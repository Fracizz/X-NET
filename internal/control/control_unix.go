//go:build !windows

package control

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/unix"
)

func checkedDir(dir string, create bool) (string, error) {
	base, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	private := filepath.Join(base, ".ipc")
	if create {
		if err = os.MkdirAll(base, 0700); err != nil {
			return "", err
		}
	}
	for _, p := range []string{base, private} {
		if p == private && create {
			if err := os.Mkdir(p, 0700); err != nil && !os.IsExist(err) {
				return "", err
			}
		}
		info, err := os.Lstat(p)
		if err != nil {
			return "", err
		}
		// The parent may be readable, but never writable by another UID.
		if !info.IsDir() || int(info.Sys().(*syscall.Stat_t).Uid) != os.Geteuid() ||
			info.Mode()&0022 != 0 || p == private && info.Mode()&0077 != 0 {
			return "", errors.New("本地控制目录必须归当前用户所有且不可被他人写入")
		}
	}
	return private, nil
}

// Verify the opened directory too, in case its path changed after Lstat.
func openPrivate(private string) (*os.File, error) {
	fd, err := os.Open(private)
	if err != nil {
		return nil, err
	}
	info, err := fd.Stat()
	if err != nil || !info.IsDir() || int(info.Sys().(*syscall.Stat_t).Uid) != os.Geteuid() || info.Mode()&0077 != 0 {
		fd.Close()
		return nil, errors.New("本地控制目录无法验证")
	}
	return fd, nil
}

type lockedListener struct {
	net.Listener
	dir *os.File
}

func (l *lockedListener) Accept() (net.Conn, error) {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		if sameUser(c) {
			return c, nil
		}
		_ = c.Close()
	}
}

func (l *lockedListener) Close() error {
	err := l.Listener.Close()
	_ = l.dir.Close()
	return err
}

func listen(dir string) (net.Listener, error) {
	private, err := checkedDir(dir, true)
	if err != nil {
		return nil, err
	}
	lock, err := openPrivate(private)
	if err != nil {
		return nil, err
	}
	// A directory lock prevents two startup attempts from unlinking an
	// active socket while still allowing crash recovery.
	if err = unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		lock.Close()
		return nil, err
	}
	path := socketPath(lock)
	if f, err := os.Lstat(path); err == nil && f.Mode()&os.ModeSocket != 0 {
		if err = os.Remove(path); err != nil {
			lock.Close()
			return nil, err
		}
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		lock.Close()
		return nil, err
	}
	return &lockedListener{Listener: ln, dir: lock}, nil
}

func dial(ctx context.Context, dir string) (net.Conn, error) {
	private, err := checkedDir(dir, false)
	if err != nil {
		return nil, err
	}
	fd, err := openPrivate(private)
	if err != nil {
		return nil, err
	}
	defer fd.Close()
	c, err := (&net.Dialer{}).DialContext(ctx, "unix", socketPath(fd))
	if err != nil {
		return nil, err
	}
	if !sameUser(c) {
		c.Close()
		return nil, errors.New("本地控制套接字用户校验失败")
	}
	return c, nil
}
