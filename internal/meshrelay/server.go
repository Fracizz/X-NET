package meshrelay

import (
	"context"
	"crypto/hmac"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"
)

type destination struct {
	conn   *tls.Conn
	q      queue
	budget bandwidth
}

type server struct {
	tls    *tls.Config
	secret []byte
	mu     sync.RWMutex
	peers  map[key]*destination
}

func (s *server) handle(ctx context.Context, raw net.Conn) {
	defer raw.Close()
	stop := context.AfterFunc(ctx, func() { raw.Close() })
	defer stop()
	if raw.SetDeadline(time.Now().Add(handshakeTimeout)) != nil {
		return
	}
	conn := tls.Server(raw, s.tls)
	if conn.HandshakeContext(ctx) != nil || conn.ConnectionState().NegotiatedProtocol != protocol {
		return
	}
	s.route(ctx, conn, func(_ key, secret []byte) bool { return hmac.Equal(secret, s.secret) })
}

// Attach multiplexes the existing encrypted packet relay with the Hub's HTTPS
// service. Each member has its own credential bound to its WireGuard public key.
func Attach(h *http.Server, allow func([32]byte, []byte) bool) func([32]byte) {
	s := server{peers: make(map[key]*destination)}
	h.TLSConfig = h.TLSConfig.Clone()
	h.TLSConfig.NextProtos = []string{"http/1.1", protocol}
	h.TLSNextProto = map[string]func(*http.Server, *tls.Conn, http.Handler){
		protocol: func(_ *http.Server, c *tls.Conn, _ http.Handler) {
			defer c.Close()
			if c.SetDeadline(time.Now().Add(handshakeTimeout)) == nil {
				s.route(context.Background(), c, allow)
			}
		},
	}
	return func(k [32]byte) {
		s.mu.Lock()
		dst := s.peers[k]
		delete(s.peers, k)
		s.mu.Unlock()
		if dst != nil {
			dst.conn.NetConn().Close()
		}
	}
}

func (s *server) route(ctx context.Context, conn *tls.Conn, allow func(key, []byte) bool) {
	var hello [64]byte
	if _, err := io.ReadFull(conn, hello[:]); err != nil || !allow(key(hello[32:]), hello[:32]) {
		return
	}
	self := key(hello[32:])
	if self == (key{}) {
		return
	}
	dest := &destination{conn, make(queue, queueDepth), newBandwidth()}
	s.mu.Lock()
	if s.peers[self] != nil {
		s.mu.Unlock()
		return
	}
	s.peers[self] = dest
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		if s.peers[self] == dest {
			delete(s.peers, self)
		}
		s.mu.Unlock()
	}()
	// Close the race between initial authentication and registration.
	if !allow(self, hello[:32]) || !writeFrame(conn, []byte{1}) {
		return
	}
	exchange(ctx, conn, dest.q, func(to key, data []byte) {
		if to == self {
			return
		}
		s.mu.RLock()
		dst := s.peers[to]
		if s.peers[self] != dest {
			dst = nil
		}
		s.mu.RUnlock()
		if dst != nil && dst.budget.allow(len(data)) {
			dst.q.push(packet{self, data})
		}
	}, heartbeat)
}

func serve(parent context.Context, ln net.Listener, id identity) error {
	s := server{tls: id.serverTLS(), secret: id.Secret, peers: make(map[key]*destination)}
	ctx, cancel := context.WithCancel(parent)
	stop := context.AfterFunc(ctx, func() { ln.Close() })
	var workers sync.WaitGroup
	defer func() {
		cancel()
		stop()
		ln.Close()
		workers.Wait()
	}()
	slots := make(chan struct{}, 128)
	for {
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		select {
		case slots <- struct{}{}:
			workers.Go(func() {
				defer func() { <-slots }()
				s.handle(ctx, conn)
			})
		default:
			conn.Close()
		}
	}
}

// Run starts the optional standalone relay. -code is the only mode that
// prints a credential. Ordinary server logs never contain it.
func Run(args []string) error {
	f := flag.NewFlagSet("x-net-relay", flag.ContinueOnError)
	host := f.String("host", "", "客户端访问地址，例如 relay.example.com:16006")
	listen := f.String("listen", ":16006", "TLS 中继监听地址")
	path := f.String("data", "relay.json", "私有身份文件路径")
	code := f.Bool("code", false, "仅在私有终端生成或显示中继码")
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() != 0 || !validHost(*host) {
		return errors.New("请指定 -host 主机:端口")
	}
	id, err := loadIdentity(*path)
	if err != nil {
		return err
	}
	if *code {
		_, err := fmt.Println(id.code(*host))
		return err
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	ln, err := net.Listen("tcp", *listen)
	if err != nil {
		return err
	}
	fmt.Fprintln(os.Stderr, "X-Net Relay", ln.Addr(), "· 在私有终端使用相同参数追加 -code 获取中继码")
	return serve(ctx, ln, id)
}
