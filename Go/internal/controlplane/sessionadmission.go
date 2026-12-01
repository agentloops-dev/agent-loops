package controlplane

import (
	"context"
	"crypto/sha256"
	"encoding/hex"

	"github.com/agentloops-dev/agent-loops/Go/internal/sessionadmission"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// store-bounds: kind=document; count=500 projects a person; size=2MiB a record; age=until-deleted; applied=on write; live claims remain until released
const projectAdmissionPrefix = "v1/projectAdmission/"

func (s *Service) projectAdmission(ctx context.Context, host string, request sessionadmission.Request) (sessionadmission.Answer, error) {
	if !wire.ValidProjectID(request.Project) {
		return sessionadmission.Answer{}, fail(wire.FailureNotAllowed, "The project ID is invalid.")
	}
	person := s.ownerOf(host)
	if person == "" || s.suspended(person) && request.Operation != sessionadmission.ReleasePlaces && request.Operation != sessionadmission.Cancel {
		return sessionadmission.Answer{}, fail(wire.FailureNotAllowed, "This machine cannot use project admission.")
	}
	joined, err := s.joinedFolders(ctx)
	if err != nil {
		return sessionadmission.Answer{}, err
	}
	member := false
	var owners []string
	for machine, folders := range joined {
		if s.ownerOf(machine) != person {
			continue
		}
		for _, folder := range folders {
			if folder.Project == request.Project {
				owners = append(owners, machine)
				member = member || machine == host
				break
			}
		}
	}
	if !member {
		return sessionadmission.Answer{}, fail(wire.FailureNotAllowed, "This machine has no folder in the project.")
	}
	scope := sha256.Sum256([]byte(person + "\x00" + request.Project))
	ledger := sessionadmission.Ledger{Store: s.cfg.Store, Key: projectAdmissionPrefix + hex.EncodeToString(scope[:]) + ".json"}
	return ledger.Apply(ctx, host, owners, request)
}
