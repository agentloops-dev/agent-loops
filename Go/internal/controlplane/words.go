package controlplane

import "strings"

// cut is s in at most most bytes: whole characters, and "…" at the end when some went.
func cut(s string, most int) string {
	s = strings.TrimSpace(s)
	if len(s) <= most {
		return s
	}
	if most < len("…") {
		return ""
	}
	return strings.ToValidUTF8(s[:most-len("…")], "") + "…"
}

// tellAdmins sends a notice to every admin, and to the local owner with no record yet.
func (s *Service) tellAdmins(method string, params any) {
	people := s.records.People()
	for i := range people {
		p := &people[i]
		if p.IsAdmin() && !p.IsRemoved() {
			s.router.TellPerson(p.ID, method, params)
		}
	}
	if s.records.Person(s.localOwner()) == nil {
		s.router.TellPerson(s.localOwner(), method, params)
	}
}
