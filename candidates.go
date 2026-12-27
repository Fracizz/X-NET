package main

import (
	"cmp"
	"net/netip"
	"slices"
	"strings"

	"x-net/internal/adapter"
)

// A candidate is only a local suggestion. Discovering a route never advertises
// it to the peer and does not imply that any particular service responds.
type Candidate struct {
	CIDR               Prefix
	Interface, Gateway string
}

type candidateRoute struct {
	Candidate
	metric uint64
}

type candidateSet struct {
	overlay Prefix
	best    map[Prefix]candidateRoute
}

func (s *candidateSet) add(name string, p Prefix, via netip.Addr, metric uint64) {
	if name == "" || adapter.IsTunnelName(name) || !valid(p, s.overlay) {
		return
	}
	c := Candidate{CIDR: p, Interface: name}
	if via.IsValid() && !via.IsUnspecified() {
		if !via.Is4() || via.IsLoopback() || via.IsMulticast() || s.overlay.Contains(via) {
			return
		}
		c.Gateway = via.String()
	}
	if old, found := s.best[p]; found {
		// Prefer the lower metric, then an on-link path, with stable ties.
		if cmp.Or(cmp.Compare(metric, old.metric), strings.Compare(c.Gateway, old.Gateway), strings.Compare(name, old.Interface)) >= 0 {
			return
		}
	}
	s.best[p] = candidateRoute{c, metric}
}

func (s *candidateSet) list() []Candidate {
	entries := make([]Candidate, 0, len(s.best))
	for _, r := range s.best {
		entries = append(entries, r.Candidate)
	}
	slices.SortFunc(entries, func(a, b Candidate) int {
		if (a.Gateway == "") != (b.Gateway == "") {
			if a.Gateway == "" {
				return -1
			}
			return 1
		}
		return cmp.Or(a.CIDR.Addr().Compare(b.CIDR.Addr()), cmp.Compare(a.CIDR.Bits(), b.CIDR.Bits()))
	})
	// Bound IPC and UI work on large routing tables. Manual CIDR input
	// remains available even when there are more suggestions.
	return entries[:min(len(entries), 256)]
}

func candidates(overlay Prefix) []Candidate {
	s := candidateSet{overlay: overlay, best: make(map[Prefix]candidateRoute)}
	s.discover()
	return s.list()
}
