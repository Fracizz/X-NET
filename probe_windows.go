package main

func (p *Panel) Probe(address, port string, scope ...string) (ProbeResult, error) {
	result, err := p.profile.dispatch(append([]string{"probe", address, port}, scope...))
	if err != nil {
		return ProbeResult{}, err
	}
	return result.(ProbeResult), nil
}

func (p *Panel) CheckPeer(address string, fingerprint ...string) (PeerCheck, error) {
	return p.profile.checkPeer(append([]string{address}, fingerprint...))
}
