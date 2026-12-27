package control

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
)

// LocalSystem. An ordinary account cannot create an object with this owner,
// so a caller can tell the real service from a pipe that took its name.
var serviceOwner = "S-1-5-18"

func servicePipe(dir string) string {
	id := sha256.Sum256([]byte("service\x00" + strings.ToLower(dir)))
	return fmt.Sprintf(`\\.\pipe\X-Net-Service-%x`, id[:16])
}

// ServeService lets the account that installed the boot service control it
// without elevation. Remote clients are always rejected by winio.
func ServeService(dir, user string, handle func([]string) (any, error)) (io.Closer, error) {
	sid, err := windows.StringToSid(user)
	if err != nil || handle == nil || dir == "" {
		return nil, errors.New("无效的服务控制配置")
	}
	sddl := fmt.Sprintf("O:%sD:P(A;;GA;;;SY)(A;;GA;;;BA)(A;;GA;;;%s)", serviceOwner, sid.String())
	ln, err := winio.ListenPipe(servicePipe(dir), &winio.PipeConfig{SecurityDescriptor: sddl, InputBufferSize: 4096, OutputBufferSize: 4096})
	if err != nil {
		return nil, err
	}
	return serve(ln, handle), nil
}

// ErrServiceUnavailable means that no request reached the service.
var ErrServiceUnavailable = errors.New("无法连接开机服务，请确认它正在运行，并使用安装服务的 Windows 账户")

func CallService(dir string, args []string) (json.RawMessage, error) {
	return call(args, func(ctx context.Context) (net.Conn, error) {
		sid, err := windows.StringToSid(serviceOwner)
		if err != nil {
			return nil, err
		}
		c, err := dialOwned(ctx, servicePipe(dir), sid)
		if err != nil {
			return nil, ErrServiceUnavailable
		}
		return c, nil
	})
}
