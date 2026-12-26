package main

func (p *Panel) Probe(address, port string) (ProbeResult, error) {
	p.d.ops.Lock()
	defer p.d.ops.Unlock()
	return p.d.testService([]string{"probe", address, port})
}
