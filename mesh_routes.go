package main

import "slices"

// Keep explicit choices from older profiles visible even while offline.
// Automatic routes exist only for the duration of the authenticated offer.
func (p MeshPeer) acceptedRoutes(offered []Prefix) []Prefix {
	routes := slices.Clone(p.Accepted)
	for _, r := range offered {
		if !slices.Contains(p.Dropped, r) && !slices.Contains(p.Accepted, r) {
			routes = append(routes, r)
		}
	}
	return routes
}

type meshRoutePlan struct {
	routes  []Prefix
	skipped map[string]string
}

func (plan *meshRoutePlan) skip(r Prefix, reason string) {
	if plan.skipped == nil {
		plan.skipped = make(map[string]string)
	}
	plan.skipped[r.String()] = reason
}

// A saved acceptance reserves its owner, even during a reconnect. For new
// offers, keep existing connections ahead of competing routes from other peers.
func (m *meshNetwork) planRoutes() map[*meshLink]*meshRoutePlan {
	plans := make(map[*meshLink]*meshRoutePlan, len(m.peers))
	var reserved, shared []Prefix
	for _, p := range m.peers {
		plans[p] = &meshRoutePlan{}
		shared = append(shared, p.spec.Shared...)
		reserved = append(reserved, p.spec.Accepted...)
	}
	for _, existing := range []bool{true, false} {
		for _, p := range m.peers {
			if !p.live() {
				continue
			}
			plan := plans[p]
			for _, r := range p.offered {
				if slices.Contains(p.spec.Dropped, r) || slices.Contains(p.active, r) != existing {
					continue
				}
				if !slices.Contains(p.spec.Accepted, r) {
					switch {
					case slices.ContainsFunc(shared, r.Overlaps):
						plan.skip(r, "与本机共享网段重叠")
						continue
					case slices.ContainsFunc(m.transports, r.Contains):
						plan.skip(r, "与本机直连或中继地址冲突")
						continue
					case slices.ContainsFunc(reserved, r.Overlaps):
						plan.skip(r, "与其他接入网段重叠")
						continue
					}
					reserved = append(reserved, r)
				}
				plan.routes = append(plan.routes, r)
			}
		}
	}
	return plans
}
