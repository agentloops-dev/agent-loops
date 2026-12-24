package controlplane

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// The old producer leases (#4731, spec 4724-event-bus). Nothing takes one any more: the
// machine lifecycle watcher moved to machines/watch (#10451, machinewatch.go), and the poll
// standby, the wanted polls and the bus's events are gone (#10420). What is left is what
// stays readable: a lease file is v1/bus/<bus>/leases/<poll>.json, read once by the first
// take of the new watch, and aged out by sweepBusLeases until #10421 deletes the prefix.

const (
	// busLeaseFor is how long a lease lasts from its last renewal; a project's polling
	// lease and the machine watch last as long.
	busLeaseFor = 5 * time.Minute
	// busLeaseKept is how long a lease file stays after it ended, for the sweep.
	busLeaseKept = 24 * time.Hour
)

// busLease is a lease file.
type busLease struct {
	Holder string    `json:"holder"`
	Until  time.Time `json:"until"`
	// What its holders kept with it (#9032), such as the lifecycle watcher's last look.
	Kept string `json:"kept,omitempty"`
}

func busLeaseKey(bus, poll string) string { return busPrefix + bus + "/leases/" + poll + ".json" }

// sweepBusLeases (the old leases, then the machine watches of #10451) deletes at most most lease files that ended more than busLeaseKept ago.
// It lists each bus's leases only (#6569), not its log and ids.
func sweepBusLeases(ctx context.Context, st store.Store, now time.Time, most int) (int, error) {
	n, err := sweepOldBusLeases(ctx, st, now, most)
	if err != nil {
		return n, err
	}
	w, err := sweepMachineWatches(ctx, st, now, most-n)
	return n + w, err
}

func sweepOldBusLeases(ctx context.Context, st store.Store, now time.Time, most int) (int, error) {
	if most <= 0 {
		return 0, nil
	}
	buses, err := store.Folders(ctx, st, busPrefix)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, bus := range buses {
		keys, err := st.List(ctx, busPrefix+bus+"/leases/")
		if err != nil {
			return n, err
		}
		for _, k := range keys {
			if n >= most {
				return n, nil
			}
			obj, err := st.Get(ctx, k.Key)
			if err != nil {
				return n, err
			}
			var l busLease
			if obj == nil || (json.Unmarshal(obj.Data, &l) == nil && now.Sub(l.Until) < busLeaseKept) {
				continue
			}
			if err := st.Delete(ctx, k.Key); err != nil {
				return n, err
			}
			n++
		}
	}
	return n, nil
}

// projectEventLease keeps the generation in the same record as event commits.
// Acquiring after expiry, including reacquisition by the same folder, fences a
// poll that is still running with the previous generation.
func (s *Service) projectEventLease(ctx context.Context, machine string, request wire.ProjectEventLeaseRequest) (wire.ProjectEventLeaseResult, error) {
	var grant wire.ProjectEventLeaseResult
	scope := request.Scope
	if scope.OrganisationId == "" || !wire.ValidProjectID(scope.ProjectId) || request.FolderId == "" || len(request.FolderId) > 4096 {
		return grant, fail(invalidParams, "Give the organisation, project and registered polling folder.")
	}
	if !s.cfg.ProjectEvents {
		return grant, fail(storeUnavailable, "Project events are unavailable.")
	}
	err := store.RetryConflicts(5, errors.New("project changed during the polling lease update"), func() error {
		grant = wire.ProjectEventLeaseResult{}
		_, err := s.records.ChangeProject(ctx, scope.ProjectId, func(project *records.Project) (*records.Project, error) {
			return s.changeProjectEventLease(ctx, project, machine, &request, &grant)
		})
		return err
	})
	if err != nil {
		return wire.ProjectEventLeaseResult{}, err
	}
	return grant, nil
}

func (s *Service) changeProjectEventLease(ctx context.Context, project *records.Project, machine string, request *wire.ProjectEventLeaseRequest, grant *wire.ProjectEventLeaseResult) (*records.Project, error) {
	if !s.canHearProjectEvents(machine, project, request.Scope.OrganisationId) {
		return nil, fail(notPermitted, "This machine cannot poll the project.")
	}
	state := *project.Events
	now := s.now()
	var previous records.ProjectEventLease
	if state.Lease != nil {
		previous = *state.Lease
	}
	holder := previous.Machine == machine && previous.Folder == request.FolderId
	current := request.Generation != nil && int64(*request.Generation) == previous.Generation
	active := now.Before(previous.ExpiresAt)
	if deref(request.Release) {
		if !holder || !current {
			return nil, nil
		}
		previous.Machine, previous.Folder, previous.ExpiresAt = "", "", time.Time{}
		state.Lease = &previous
	} else {
		eligible, err := s.eventFolderIsOnHost(ctx, machine, request.Scope.ProjectId, request.FolderId)
		if err != nil {
			return nil, err
		}
		if !eligible || (active && !holder) || (request.Generation != nil && (!active || !current)) {
			return nil, nil
		}
		if active && request.Generation == nil {
			*grant = projectLeaseGrant(previous)
			return nil, nil
		}
		generation := previous.Generation
		if !active {
			if generation >= 1<<53-1 {
				return nil, fail(storeUnavailable, "The project has no polling lease generations left.")
			}
			generation++
		}
		lease := records.ProjectEventLease{
			Machine: machine, Folder: request.FolderId, Generation: generation, ExpiresAt: now.Add(busLeaseFor),
		}
		*grant, state.Lease = projectLeaseGrant(lease), &lease
	}
	next := *project
	next.Events = &state
	return &next, nil
}

func projectLeaseGrant(lease records.ProjectEventLease) wire.ProjectEventLeaseResult {
	return wire.ProjectEventLeaseResult{Granted: true, Generation: new(wire.ProjectEventLeaseGeneration(lease.Generation)),
		ExpiresAt: new(lease.ExpiresAt.UTC().Format(time.RFC3339Nano))}
}
