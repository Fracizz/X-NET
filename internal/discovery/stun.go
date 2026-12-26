package discovery

import (
	"errors"
	"flag"
	"github.com/pion/stun/v4"
	"golang.org/x/time/rate"
	"net"
)

// Stateless UDP address discovery only. No TURN allocations or forwarding.
func Run(args []string) error {
	f := flag.NewFlagSet("stun", flag.ContinueOnError)
	listen := f.String("listen", ":16005", "UDP 地址发现端口")
	if e := f.Parse(args); e != nil {
		return e
	}
	if f.NArg() != 0 {
		return errors.New("用法：x-net stun -listen :16005")
	}
	addr, e := net.ResolveUDPAddr("udp4", *listen)
	if e != nil {
		return e
	}
	conn, e := net.ListenUDP("udp4", addr)
	if e != nil {
		return e
	}
	defer conn.Close()
	return serveSTUN(conn)
}
func serveSTUN(conn *net.UDPConn) error {
	var buf [513]byte
	limiter := rate.NewLimiter(100, 200)
	for {
		n, addr, e := conn.ReadFromUDP(buf[:])
		if e != nil {
			if errors.Is(e, net.ErrClosed) {
				return e
			}
			if netErr, ok := e.(net.Error); ok && netErr.Temporary() {
				continue
			}
			return e
		}
		if n > 512 || !stun.IsMessage(buf[:n]) || !limiter.Allow() {
			continue
		}
		var request stun.Message
		if stun.Decode(buf[:n], &request) != nil || request.Type != stun.BindingRequest {
			continue
		}
		response, err := stun.Build(stun.NewTransactionIDSetter(request.TransactionID), stun.BindingSuccess,
			&stun.XORMappedAddress{IP: addr.IP, Port: addr.Port})
		if err == nil {
			_, _ = conn.WriteToUDP(response.Raw, addr)
		}
	}
}
