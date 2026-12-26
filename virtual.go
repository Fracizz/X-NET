package main

import (
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"sync/atomic"

	"x-net/internal/adapter"
	"x-net/internal/relay"
	"x-net/internal/wire"
)

// Keep the host route to the peer distinct from the optional LAN grants.
// Only the session goroutine reconfigures devices. Packet callbacks may run concurrently.
type virtualPort interface {
	Write([]byte)
	Closed() bool
	Close()
}
type openPort func(netip.Addr, []Prefix, func([]byte)) (virtualPort, error)

func openSystemPort(local netip.Addr, routes []Prefix, write func([]byte)) (virtualPort, error) {
	a, err := adapter.Open(local, routes, write)
	if err != nil {
		return nil, err
	}
	return a, nil
}

type nicBinding struct {
	port   virtualPort
	active []Prefix
}
type virtualNetwork struct {
	mappings []Mapping
	hub      netip.Addr
	invite   relay.Invite
	open     openPort
	nic      atomic.Pointer[nicBinding]
	link     atomic.Pointer[wire.Link]
	problem  string
}

func (v *virtualNetwork) ready() bool {
	n := v.nic.Load()
	return n != nil && !n.port.Closed()
}
func (v *virtualNetwork) close() {
	if n := v.nic.Swap(nil); n != nil {
		n.port.Close()
	}
}
func (v *virtualNetwork) send(b []byte) {
	if link := v.link.Load(); link != nil {
		link.Write(translate(b, v.mappings, false))
	}
}
func (v *virtualNetwork) receive(b []byte) {
	if n := v.nic.Load(); n != nil {
		n.port.Write(translate(b, v.mappings, true))
	}
}
func (v *virtualNetwork) configure(lans []Prefix) {
	v.problem = ""
	if v.open == nil {
		return
	}
	if n := v.nic.Load(); n != nil && slices.Equal(lans, n.active) && !n.port.Closed() {
		return
	}
	v.close()
	peer := netip.PrefixFrom(v.invite.PeerAddress(), 32)
	install := func(ps []Prefix) error {
		routes := append([]Prefix{peer}, localRoutes(ps, v.mappings)...)
		if v.invite.Overlay.Contains(v.hub) || slices.ContainsFunc(routes, func(p Prefix) bool { return p.Contains(v.hub) }) {
			return errors.New("目标范围覆盖 Hub 连接地址，请更换网段")
		}
		a, err := v.open(v.invite.Address(), routes, v.send)
		if err != nil {
			return err
		}
		v.nic.Store(&nicBinding{port: a, active: slices.Clone(ps)})
		return nil
	}
	if err := install(lans); err != nil {
		v.problem = err.Error()
		// A conflicting optional prefix must never disable peer communication.
		if len(lans) > 0 {
			if retry := install(nil); retry != nil {
				v.problem = errors.Join(err, retry).Error()
			} else {
				v.problem = fmt.Sprintf("虚拟 IP 仍可用，未接入远端子网。%v", err)
			}
		}
	}
}
func (v *virtualNetwork) publish(s *State) {
	s.VirtualReady = v.ready()
	s.Active = nil
	if n := v.nic.Load(); s.VirtualReady && n != nil {
		s.Active = n.active
	}
	s.Problem = v.problem
}
