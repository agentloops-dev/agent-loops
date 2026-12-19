package controlplane

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"

	"github.com/agentloops-dev/agent-loops/Go/internal/sessionadmission"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// store-bounds: kind=document; count=500 projects a person; size=2MiB a record; age=until-deleted; applied=on write
const projectAdmissionPrefix = "v1/projectAdmission/"

func (s *Service) projectAdmission(ctx context.Context, host string, request *sessionadmission.Request) (sessionadmission.Answer, error) {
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
	owners = s.onlineOwners(host, owners)
	scope := sha256.Sum256([]byte(person + "\x00" + request.Project))
	ledger := sessionadmission.Ledger{Store: s.cfg.Store, Key: projectAdmissionPrefix + hex.EncodeToString(scope[:]) + ".json"}
	answer, err := ledger.Apply(ctx, host, owners, *request)
	var cause *sessionadmission.Cause
	if errors.As(err, &cause) {
		// The machine reads the cause from these words (#8225), not "internal error".
		return answer, fail(storeUnavailable, "%s", cause.Words)
	}
	if err != nil {
		return answer, err
	}
	switch request.Operation {
	case sessionadmission.Configure, sessionadmission.ReleasePlaces:
		for _, other := range owners {
			if other != host {
				s.router.Tell(other, wire.NotifyMachineProjectAdmissionChanged.Name, wire.ProjectRequest{ID: request.Project})
			}
		}
	case sessionadmission.Snapshot, sessionadmission.Enroll:
		for id, start := range answer.Starts {
			if state, ok := s.router.State(start.Host); !ok || !state.online() {
				start.Wait = "host offline"
				answer.Starts[id] = start
			}
		}
	}
	return answer, nil
}

// onlineOwners drops the machines that are offline: they cannot enroll, and must not
// hold the project (#8224). The asking machine stays.
func (s *Service) onlineOwners(host string, owners []string) []string {
	online := owners[:0:0]
	for _, machine := range owners {
		if state, ok := s.router.State(machine); machine == host || ok && state.online() {
			online = append(online, machine)
		}
	}
	return online
}
