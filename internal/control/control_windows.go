package control

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"strings"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
)

func pipe(dir string) (string, *windows.SID, error) {
	path, err := filepath.Abs(dir)
	if err != nil {
		return "", nil, err
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return "", nil, err
	}
	sid := user.User.Sid
	id := sha256.Sum256([]byte(sid.String() + "\x00" + strings.ToLower(path)))
	return fmt.Sprintf(`\\.\pipe\X-Net-%x`, id[:16]), sid, nil
}

func listen(dir string) (net.Listener, error) {
	path, sid, err := pipe(dir)
	if err != nil {
		return nil, err
	}
	// winio sets FILE_PIPE_REJECT_REMOTE_CLIENTS, which keeps other machines
	// out. Do not also deny NETWORK logons: that is what an SSH session is.
	// Restrict access to this SID and local administrators and set an owner.
	sddl := fmt.Sprintf("O:%[1]sD:P(A;;GA;;;%[1]s)(A;;GA;;;BA)", sid.String())
	return winio.ListenPipe(path, &winio.PipeConfig{SecurityDescriptor: sddl, InputBufferSize: 4096, OutputBufferSize: 4096})
}

func dial(ctx context.Context, dir string) (net.Conn, error) {
	path, sid, err := pipe(dir)
	if err != nil {
		return nil, err
	}
	return dialOwned(ctx, path, sid)
}

func dialOwned(ctx context.Context, path string, sid *windows.SID) (net.Conn, error) {
	c, err := winio.DialPipeContext(ctx, path)
	if err != nil {
		return nil, err
	}
	// Check the owner before writing any secrets. Another local account
	// could create a pipe with the same predictable name first.
	if f, ok := c.(interface{ Fd() uintptr }); ok {
		sd, err := windows.GetSecurityInfo(windows.Handle(f.Fd()), windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
		if err == nil && sd != nil {
			owner, _, err := sd.Owner()
			if err == nil && owner != nil && owner.Equals(sid) {
				return c, nil
			}
		}
	}
	_ = c.Close()
	return nil, errors.New("本地控制管道所有者校验失败")
}
