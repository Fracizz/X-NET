package main

import (
	"context"
	"errors"
	"sync/atomic"
	"time"
)

// A zero TunnelMS means this check received no matching tunnel reply.
// PingOK refers only to the operating system's ICMP echo request.
type PeerCheck struct {
	Address   string
	TunnelMS  int64
	PingOK    bool
	PingError string `json:",omitempty"`
}

type tunnelCheck struct {
	ctx     context.Context
	send    func(int64)
	pending atomic.Pointer[checkRequest]
}

type checkRequest struct {
	start time.Time
	reply chan int64
}

// Both protocols already echo the opaque timestamp. Negative values keep
// manual tests separate from periodic heartbeats, including on older peers.
func (q *checkRequest) id() int64 { return -q.start.UnixNano() }

func (c *tunnelCheck) receive(id int64) {
	if q := c.pending.Load(); q != nil && q.id() == id {
		select {
		case q.reply <- max(1, time.Since(q.start).Milliseconds()):
		default:
		}
	}
}

func (c *tunnelCheck) run(ip string, ready bool) (PeerCheck, error) {
	q := &checkRequest{start: time.Now(), reply: make(chan int64, 1)}
	if !c.pending.CompareAndSwap(nil, q) {
		return PeerCheck{}, errors.New("正在测试该设备的连接")
	}
	defer c.pending.Store(nil)
	c.send(q.id())
	done := make(chan PeerCheck, 1)
	go func() {
		r := PeerCheck{Address: ip}
		if !ready {
			r.PingError = "本机虚拟网卡未就绪"
		} else {
			ok, err := runSystemPing(c.ctx, ip)
			r.PingOK = ok
			if err != nil {
				r.PingError = err.Error()
			}
		}
		done <- r
	}()
	var ms int64
	select {
	case ms = <-q.reply:
	case <-time.After(3 * time.Second):
	case <-c.ctx.Done():
	}
	r := <-done
	if c.ctx.Err() != nil {
		return PeerCheck{}, errors.New("连接已变更，请重新测试")
	}
	r.TunnelMS = ms
	return r, nil
}

// Resolve one online peer under the membership lock. Waiting for ICMP must
// not block membership changes. Removal cancels the selected link's context.
func (p *profile) checkTarget(args []string) (*tunnelCheck, bool, error) {
	m := &p.mesh
	m.mu.Lock()
	defer m.mu.Unlock()
	if n := m.net; n != nil {
		v := m.view()
		for i, peer := range v.Peers {
			if peer.Online && peer.Address == args[0] {
				if len(args) == 2 && args[1] != peer.Fingerprint {
					return nil, false, errors.New("设备身份已变更，请重新选择设备")
				}
				return &n.peers[i].check, v.VirtualReady, nil
			}
		}
	} else if len(args) == 1 {
		d := p.d
		d.mu.Lock()
		defer d.mu.Unlock()
		if d.check != nil && d.state.PeerAddress == args[0] {
			if _, err := readyPeer(d.state, args[0]); err != nil {
				return nil, false, err
			}
			return d.check, true, nil
		}
	}
	return nil, false, errors.New("请指定在线设备的虚拟 IP")
}

func (p *profile) checkPeer(args []string) (PeerCheck, error) {
	if len(args) != 1 && len(args) != 2 {
		return PeerCheck{}, errors.New("用法：x-net check 虚拟IP [设备指纹]")
	}
	c, ready, err := p.checkTarget(args)
	if err != nil {
		return PeerCheck{}, err
	}
	return c.run(args[0], ready)
}
