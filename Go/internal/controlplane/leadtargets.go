package controlplane

import (
	"context"
	"crypto/sha256"
	"encoding/hex"

	"github.com/agentloops-dev/agent-loops/Go/internal/leadtargets"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// store-bounds: kind=document; count=2000 lead targets a project; size=4MiB a record; age=until-deleted; applied=refused
const leadTargetsPrefix = "v1/leadTargets/"

// projectLeadTargets is the authority for a project's lane and issue leads (#8105): every
// folder of the project, on any of the person's machines, reserves its targets here, so two
// starts of one target give one lead. The scope is the person and the project, as project
// admission's is.
func (s *Service) projectLeadTargets(ctx context.Context, host string, request leadtargets.Request) (leadtargets.Answer, error) {
	if !wire.ValidProjectID(request.Project) {
		return leadtargets.Answer{}, fail(wire.FailureNotAllowed, "The project ID is invalid.")
	}
	person := s.ownerOf(host)
	if person == "" || s.suspended(person) && request.Operation != leadtargets.OpLookup && request.Operation != leadtargets.OpLookupMany &&
		request.Operation != leadtargets.OpSnapshot {
		return leadtargets.Answer{}, fail(wire.FailureNotAllowed, "This machine cannot lead targets in the project.")
	}
	joined, err := s.joinedFolders(ctx)
	if err != nil {
		return leadtargets.Answer{}, err
	}
	member := false
	for _, folder := range joined[host] {
		member = member || folder.Project == request.Project
	}
	if !member {
		return leadtargets.Answer{}, fail(wire.FailureNotAllowed, "This machine has no folder in the project.")
	}
	scope := sha256.Sum256([]byte(person + "\x00" + request.Project))
	ledger := leadtargets.Ledger{Store: s.cfg.Store, Key: leadTargetsPrefix + hex.EncodeToString(scope[:]) + ".json"}
	return ledger.Apply(ctx, host, request)
}
