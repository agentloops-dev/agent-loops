package controlplane

import (
	"encoding/json"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// What the control plane tells its person when no client asked for it: the control plane's
// capacity (#6590, #7361).

// noticeAdmins tells the person's sessions here, and at every copy, what no click caused
// (#10657: the one person, once its admins).
func (s *Service) noticeAdmins(n wire.ControlNotice) {
	s.noticeAdminsHere(n)
	if s.mesh != nil {
		data, _ := json.Marshal(n)
		s.announce("notice", string(data), "")
	}
}

func (s *Service) noticeAdminsHere(n wire.ControlNotice) {
	s.router.TellPerson(s.localOwner(), wire.NotifyControlNotice.Name, n)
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
	s.router.TellPerson(s.localOwner(), wire.NotifyControlCapacityChanged.Name, *snapshot)
}
