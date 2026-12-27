// Package control links a local CLI to the running X-Net process.
// One length-prefixed JSON request and response are exchanged per connection.
package control

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"time"
)

const (
	requestLimit  = 64 << 10
	responseLimit = 1 << 20
	dialTimeout   = 2 * time.Second
	callTimeout   = 30 * time.Second
)

type response struct {
	Result json.RawMessage `json:"result,omitempty"`
	Error  string          `json:"error,omitempty"`
}

var errSize = errors.New("本地控制消息长度超出范围")

func writeFrame(w io.Writer, data []byte, limit int) error {
	if len(data) == 0 || len(data) > limit {
		return errSize
	}
	var header [4]byte
	binary.BigEndian.PutUint32(header[:], uint32(len(data)))
	if _, err := w.Write(header[:]); err != nil {
		return err
	}
	_, err := w.Write(data)
	return err
}

func readFrame(r io.Reader, limit int) ([]byte, error) {
	var header [4]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return nil, err
	}
	n := binary.BigEndian.Uint32(header[:])
	if n == 0 || n > uint32(limit) {
		return nil, errSize
	}
	body := make([]byte, n)
	_, err := io.ReadFull(r, body)
	return body, err
}

// Serve accepts up to 16 concurrent requests. Closing the returned listener
// stops new requests; handlers already executing may finish.
func Serve(dir string, handle func([]string) (any, error)) (io.Closer, error) {
	if handle == nil || dir == "" {
		return nil, errors.New("无效的本地控制配置")
	}
	ln, err := listen(dir)
	if err != nil {
		return nil, err
	}
	return serve(ln, handle), nil
}

func serve(ln net.Listener, handle func([]string) (any, error)) io.Closer {
	go func() {
		slots := make(chan struct{}, 16)
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			select {
			case slots <- struct{}{}:
				go func() {
					defer func() { <-slots }()
					defer c.Close()
					if c.SetDeadline(time.Now().Add(callTimeout)) != nil {
						return
					}
					args, err := readFrame(c, requestLimit)
					var argv []string
					if err != nil || json.Unmarshal(args, &argv) != nil || argv == nil {
						return
					}
					body := reply(handle(argv))
					_ = writeFrame(c, body, responseLimit)
				}()
			default:
				_ = c.Close()
			}
		}
	}()
	return ln
}

func reply(value any, err error) []byte {
	var resp response
	if err != nil {
		resp.Error = err.Error()
	} else {
		resp.Result, err = json.Marshal(value)
		if err != nil {
			resp.Error = "本地操作结果无法编码"
		}
	}
	b, _ := json.Marshal(resp)
	if len(b) > responseLimit {
		b, _ = json.Marshal(response{Error: errSize.Error()})
	}
	return b
}

// Call returns the handler result, without the transport envelope. Arguments
// can include pairing codes, so malformed messages are never echoed or logged.
func Call(dir string, args []string) (json.RawMessage, error) {
	if dir == "" {
		return nil, errors.New("无效的配置目录")
	}
	return call(args, func(ctx context.Context) (net.Conn, error) { return dial(ctx, dir) })
}

func call(args []string, dial func(context.Context) (net.Conn, error)) (json.RawMessage, error) {
	if args == nil {
		args = []string{}
	}
	body, err := json.Marshal(args)
	if err != nil {
		return nil, err
	}
	if len(body) > requestLimit {
		return nil, errSize
	}
	ctx, cancel := context.WithTimeout(context.Background(), dialTimeout)
	defer cancel()
	c, err := dial(ctx)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	if err = c.SetDeadline(time.Now().Add(callTimeout)); err != nil {
		return nil, err
	}
	if err = writeFrame(c, body, requestLimit); err != nil {
		return nil, err
	}
	data, err := readFrame(c, responseLimit)
	if err != nil {
		return nil, err
	}
	var resp response
	if json.Unmarshal(data, &resp) != nil {
		return nil, errors.New("本地控制响应无效")
	}
	if resp.Error != "" {
		return nil, errors.New(resp.Error)
	}
	if len(resp.Result) == 0 {
		return nil, errors.New("本地控制响应为空")
	}
	return resp.Result, nil
}
