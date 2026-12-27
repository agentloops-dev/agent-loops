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

// tellAdmins sends a notice to the one person (#10657).
func (s *Service) tellAdmins(method string, params any) {
	s.router.TellPerson(s.localOwner(), method, params)
}
