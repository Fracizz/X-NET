package discovery

import (
	"errors"
	"flag"
	"github.com/pion/stun/v4"
	"golang.org/x/time/rate"
	"net"
	"time"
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
	conn, e := Listen(*listen)
	if e != nil {
		return e
	}
	defer conn.Close()
	return Serve(conn)
}

// Listen opens the UDP port of the discovery service.
func Listen(listen string) (*net.UDPConn, error) {
	addr, e := net.ResolveUDPAddr("udp4", listen)
	if e != nil {
		return nil, e
	}
	return net.ListenUDP("udp4", addr)
}

// Serve answers binding requests until conn is closed.
func Serve(conn *net.UDPConn) error {
	var buf [513]byte
	limiter := rate.NewLimiter(100, 200)
	for {
		n, addr, e := conn.ReadFromUDP(buf[:])
		if e != nil {
			if errors.Is(e, net.ErrClosed) {
				return e
			}
			// Windows reports oversized datagrams and unreachable clients
			// here. Neither may end the service for everybody else.
			time.Sleep(10 * time.Millisecond)
			continue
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
