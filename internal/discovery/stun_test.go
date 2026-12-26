package discovery

import (
	"net"
	"testing"
	"time"

	"github.com/pion/stun/v4"
)

func TestBinding(t *testing.T) {
	srv, e := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if e != nil {
		t.Fatal(e)
	}
	defer srv.Close()
	go serveSTUN(srv)
	c, e := net.DialUDP("udp4", nil, srv.LocalAddr().(*net.UDPAddr))
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(2 * time.Second))
	req := stun.MustBuild(stun.TransactionID, stun.BindingRequest)
	if _, e = c.Write([]byte("ignore")); e != nil {
		t.Fatal(e)
	}
	if _, e = c.Write(req.Raw); e != nil {
		t.Fatal(e)
	}
	var b [512]byte
	n, e := c.Read(b[:])
	if e != nil {
		t.Fatal(e)
	}
	var m stun.Message
	var mapped stun.XORMappedAddress
	if stun.Decode(b[:n], &m) != nil || m.Type != stun.BindingSuccess || m.TransactionID != req.TransactionID || mapped.GetFrom(&m) != nil {
		t.Fatal("invalid binding")
	}
	src := c.LocalAddr().(*net.UDPAddr)
	if !mapped.IP.Equal(src.IP) || mapped.Port != src.Port {
		t.Fatal("invalid source address")
	}
}
