package main

func (p *Panel) Probe(address, port string, scope ...string) (ProbeResult, error) {
	return panelCall[ProbeResult](p, append([]string{"probe", address, port}, scope...)...)
}

func (p *Panel) CheckPeer(address string, fingerprint ...string) (PeerCheck, error) {
	return panelCall[PeerCheck](p, append([]string{"check", address}, fingerprint...)...)
}
