//go:build !linux && (!windows || !amd64)

package adapter

import (
	"errors"
	"net/netip"
)

func open(netip.Addr, []netip.Prefix, bool) (*Adapter, error) {
	return nil, errors.New("接入远端网段需要 Windows x64 或 Linux 客户端")
}
