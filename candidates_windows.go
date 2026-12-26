package main

import (
	"math"
	"net/netip"

	"golang.org/x/sys/windows"
	"golang.zx2c4.com/wireguard/windows/tunnel/winipcfg"
)

func (s *candidateSet) discover() {
	// Fetch each table once, independently of the number of adapters.
	ifaces, err := winipcfg.GetAdaptersAddresses(windows.AF_INET, winipcfg.GAAFlagIncludePrefix)
	if err != nil {
		return
	}
	active := make(map[winipcfg.LUID]*winipcfg.IPAdapterAddresses)
	for _, a := range ifaces {
		if a.OperStatus != winipcfg.IfOperStatusUp || a.IfType == winipcfg.IfTypeSoftwareLoopback {
			continue
		}
		active[a.LUID] = a
		for addr := a.FirstUnicastAddress; addr != nil; addr = addr.Next {
			ip, ok := netip.AddrFromSlice(addr.Address.IP())
			if ok && ip.Is4() {
				// Keep the connected subnet even when route enumeration fails.
				s.add(a.FriendlyName(), netip.PrefixFrom(ip, int(addr.OnLinkPrefixLength)).Masked(), netip.Addr{}, math.MaxUint64)
			}
		}
	}
	rows, err := winipcfg.GetIPForwardTable2(windows.AF_INET)
	if err != nil {
		return
	}
	for _, row := range rows {
		a := active[row.InterfaceLUID]
		if a == nil || row.Loopback {
			continue
		}
		p := row.DestinationPrefix.Prefix()
		// Local /32 rows include broadcast and adapter addresses. Keep
		// explicit static host routes, including /32 routes via a gateway.
		if p.Bits() == 32 && row.Protocol == winipcfg.RouteProtocolLocal {
			continue
		}
		s.add(a.FriendlyName(), p, row.NextHop.Addr(), uint64(row.Metric)+uint64(a.Ipv4Metric))
	}
}
