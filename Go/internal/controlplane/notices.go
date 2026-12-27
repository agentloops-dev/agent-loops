package controlplane

import (
	"encoding/json"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/audit"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// What the control plane tells its admins, and audits, when no client asked for it: a
// person refused at the people's limit, the control plane's capacity (#6590, #7361).

// auditAs keeps an entry for something no client asked for.
func (s *Service) auditAs(actor wire.AuditActor, method, target string) {
	action, ok := audit.Action(method, false)
	if !ok {
		return
	}
	if len(target) > 300 {
		target = target[:300] + "…"
	}
	s.auditTo(actor, method, action, target)
}

// noticeAdmins tells every admin's sessions here, and at every copy, what no click caused.
func (s *Service) noticeAdmins(n wire.ControlNotice) {
	s.noticeAdminsHere(n)
	if s.mesh != nil {
		data, _ := json.Marshal(n)
		s.announce("notice", string(data), "")
	}
}

func (s *Service) noticeAdminsHere(n wire.ControlNotice) {
	told := map[string]bool{}
	people := s.records.People()
	for i := range people {
		p := &people[i]
		if p.IsAdmin() && !p.IsRemoved() {
			s.router.TellPerson(p.ID, wire.NotifyControlNotice.Name, n)
			told[p.ID] = true
		}
	}
	if !told[s.localOwner()] {
		s.router.TellPerson(s.localOwner(), wire.NotifyControlNotice.Name, n)
	}
}

// capacityChangedAdmins tells this copy's admins a copy's new level, and the other copies,
// whose admins it tells too (#7361): an admin connected to any copy sees each copy's level.
func (s *Service) capacityChangedAdmins(snapshot *wire.ControlCapacityCopy) {
	s.capacityChangedAdminsHere(snapshot)
	if s.mesh != nil {
		data, _ := json.Marshal(*snapshot)
		s.announce("capacityChanged", string(data), "")
	}
}

func (s *Service) capacityChangedAdminsHere(snapshot *wire.ControlCapacityCopy) {
	told := map[string]bool{}
	people := s.records.People()
	for i := range people {
		p := &people[i]
		if p.IsAdmin() && !p.IsRemoved() {
			s.router.TellPerson(p.ID, wire.NotifyControlCapacityChanged.Name, *snapshot)
			told[p.ID] = true
		}
	}
	if s.localOwner() != "" && s.isAdmin(s.localOwner()) && !told[s.localOwner()] {
		s.router.TellPerson(s.localOwner(), wire.NotifyControlCapacityChanged.Name, *snapshot)
	}
}
