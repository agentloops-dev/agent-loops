package controlplane

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Producer leases (#4731, spec 4724-event-bus, "The bus", step 6). Before each poll of a
// server's events a machine asks for the poll's lease (bus/lease), or renews it. One machine
// of the person holds each lease and polls; the others stand by, and an event the holder's
// poll makes (BusEvent.poll) is delivered to them. A lease not renewed for busLeaseFor goes
// to the next machine that asks, which polls from now (no backfill, #4726). The holder lets
// it go when its Mac sleeps or the subscription ends, so the next takes over at its next
// poll.
//
// A lease is v1/bus/<bus>/leases/<poll>.json, written with If-None-Match or If-Match, so
// several copies of the control plane give it to one machine. Which machines stand by is
// kept by the copy that holds them, as their subscriptions are.

const (
	// busLeaseFor is how long a lease lasts from its last renewal.
	busLeaseFor = 5 * time.Minute
	// busLeasesMost bounds one call; busPollMost each key.
	busLeasesMost = 100
	busPollMost   = 128
	// busStandbyFor is how long a machine that asked stands by without asking again: past
	// its slowest pace (5 minutes) with room.
	busStandbyFor = 10 * time.Minute
	// busLeaseKept is how long a lease file stays after it ended, for the sweep.
	busLeaseKept = 24 * time.Hour
	// busKeepMost bounds what a holder keeps with a lease (#9032).
	busKeepMost = 16 << 10
)

// busLease is a lease file.
type busLease struct {
	Holder string    `json:"holder"`
	Until  time.Time `json:"until"`
	// What its holders keep with it (#9032), such as the lifecycle watcher's last look: it
	// stays when the lease moves, so the next holder goes on from it.
	Kept string `json:"kept,omitempty"`
}

func busLeaseKey(bus, poll string) string { return busPrefix + bus + "/leases/" + poll + ".json" }

func checkBusPoll(poll string) error {
	if poll == "" || len(poll) > busPollMost || strings.ContainsAny(poll, "/\\ ") {
		return fmt.Errorf("a poll is 1 to %d bytes with no / or space", busPollMost)
	}
	return nil
}

// busLeaseCall is bus/lease: each poll's lease taken, renewed or said to be another's, and
// the ones let go.
func (s *Service) busLeaseCall(ctx context.Context, host string, p wire.BusLease, now time.Time) (wire.BusLeased, error) {
	if s.records.Host(host) == nil {
		return wire.BusLeased{}, fail(noSuchHost, "No machine is called %s.", host)
	}
	if len(p.Polls) > busLeasesMost || len(p.Release) > busLeasesMost {
		return wire.BusLeased{}, fail(invalidParams, "Send at most %d polls and %d to let go.", busLeasesMost, busLeasesMost)
	}
	for _, poll := range append(append([]string(nil), p.Polls...), p.Release...) {
		if err := checkBusPoll(poll); err != nil {
			return wire.BusLeased{}, fail(invalidParams, "A poll: %v.", err)
		}
	}
	for poll, kept := range p.Keep {
		if len(kept) > busKeepMost {
			return wire.BusLeased{}, fail(invalidParams, "Keep at most %d bytes with the lease of %s.", busKeepMost, poll)
		}
	}
	bus := busOf(s.ownerOf(host))
	for _, poll := range p.Release {
		if err := s.busLetGo(ctx, bus, host, poll, now); err != nil {
			return wire.BusLeased{}, fail(storeUnavailable, "The lease could not be written: %v", err)
		}
	}
	out := wire.BusLeased{Leases: []wire.BusProducerLease{}}
	var standing []string
	for _, poll := range p.Polls {
		keep, keeps := p.Keep[poll]
		var kept *string
		if keeps {
			kept = &keep
		}
		l, err := s.busTake(ctx, bus, host, poll, kept, now)
		if err != nil {
			return wire.BusLeased{}, fail(storeUnavailable, "The lease could not be written: %v", err)
		}
		mine := l.Holder == host
		if !mine {
			standing = append(standing, poll)
		}
		lease := wire.BusProducerLease{Poll: poll, Holder: l.Holder, Mine: mine,
			Until: l.Until.UTC().Format(time.RFC3339)}
		if l.Kept != "" {
			lease.Kept = &l.Kept
		}
		out.Leases = append(out.Leases, lease)
	}
	s.busStandBy(host, p.Polls, standing, p.Release, now)
	return out, nil
}

// busTake gives host the lease when nobody holds it, it is host's, or it ended; otherwise
// it says who holds it. A race lost to another copy reads it again, once. keep, when given,
// is what host keeps with it now; otherwise what was kept stays, also when the lease moves.
func (s *Service) busTake(ctx context.Context, bus, host, poll string, keep *string, now time.Time) (busLease, error) {
	key := busLeaseKey(bus, poll)
	for attempt := 0; ; attempt++ {
		obj, err := s.cfg.Store.Get(ctx, key)
		if err != nil {
			return busLease{}, err
		}
		when := store.Absent
		var was busLease
		if obj != nil {
			if json.Unmarshal(obj.Data, &was) == nil && was.Holder != host && now.Before(was.Until) {
				return was, nil
			}
			when = store.Matching(obj.ETag)
		}
		l := busLease{Holder: host, Until: now.Add(busLeaseFor), Kept: was.Kept}
		if keep != nil {
			l.Kept = *keep
		}
		body, _ := json.Marshal(l)
		if _, err := s.cfg.Store.Put(ctx, key, body, when); err == nil {
			return l, nil
		} else if !store.IsConflict(err) || attempt > 0 {
			return busLease{}, err
		}
	}
}

// busLetGo ends host's lease on poll now; one another machine holds is left.
func (s *Service) busLetGo(ctx context.Context, bus, host, poll string, now time.Time) error {
	key := busLeaseKey(bus, poll)
	obj, err := s.cfg.Store.Get(ctx, key)
	if err != nil || obj == nil {
		return err
	}
	var l busLease
	if json.Unmarshal(obj.Data, &l) != nil || l.Holder != host || !now.Before(l.Until) {
		return nil
	}
	body, _ := json.Marshal(busLease{Holder: host, Until: now, Kept: l.Kept})
	if _, err := s.cfg.Store.Put(ctx, key, body, store.Matching(obj.ETag)); err != nil && !store.IsConflict(err) {
		return err
	}
	return nil
}

// busStandBy keeps which polls host stands by on: those another machine holds. A poll it
// holds, or lets go, it no longer stands by on.
func (s *Service) busStandBy(host string, asked, standing, released []string, now time.Time) {
	s.bus.mu.Lock()
	defer s.bus.mu.Unlock()
	if s.bus.standby == nil {
		s.bus.standby = map[string]map[string]time.Time{}
	}
	mine := s.bus.standby[host]
	if mine == nil {
		mine = map[string]time.Time{}
	}
	for _, poll := range append(append([]string(nil), asked...), released...) {
		delete(mine, poll)
	}
	for _, poll := range standing {
		mine[poll] = now
	}
	for poll, at := range mine {
		if now.Sub(at) > busStandbyFor {
			delete(mine, poll)
		}
	}
	if len(mine) == 0 {
		delete(s.bus.standby, host)
	} else {
		s.bus.standby[host] = mine
	}
}

// standsBy is whether host stands by on poll now. With s.bus.mu held.
func (b *eventBus) standsBy(host, poll string, now time.Time) bool {
	at, ok := b.standby[host][poll]
	return ok && now.Sub(at) <= busStandbyFor
}

// sweepBusLeases deletes at most most lease files that ended more than busLeaseKept ago.
// It lists each bus's leases only (#6569), not its log and ids.
func sweepBusLeases(ctx context.Context, st store.Store, now time.Time, most int) (int, error) {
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
	if s.cfg.ProjectEventKafka == nil {
		return grant, fail(storeUnavailable, "The project event broker is unavailable.")
	}
	release := deref(request.Release)
	err := store.RetryConflicts(5, errors.New("project changed during the polling lease update"), func() error {
		grant = wire.ProjectEventLeaseResult{}
		_, err := s.records.ChangeProject(ctx, scope.ProjectId, func(project *records.Project) (*records.Project, error) {
			if !s.canHearProjectEvents(machine, project, scope.OrganisationId) {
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
			if release {
				if !holder || !current {
					return nil, nil
				}
				previous.Machine, previous.Folder, previous.ExpiresAt = "", "", time.Time{}
				state.Lease = &previous
			} else {
				eligible, err := s.projectLeaseFolder(ctx, machine, scope.ProjectId, request.FolderId)
				if err != nil {
					return nil, err
				}
				if !eligible || (active && !holder) || (request.Generation != nil && (!active || !current)) {
					return nil, nil
				}
				if active && request.Generation == nil {
					grant = projectLeaseGrant(previous)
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
				grant, state.Lease = projectLeaseGrant(lease), &lease
			}
			next := *project
			next.Events = &state
			return &next, nil
		})
		return err
	})
	if err != nil {
		return wire.ProjectEventLeaseResult{}, err
	}
	return grant, nil
}

func projectLeaseGrant(lease records.ProjectEventLease) wire.ProjectEventLeaseResult {
	return wire.ProjectEventLeaseResult{Granted: true, Generation: new(wire.ProjectEventLeaseGeneration(lease.Generation)),
		ExpiresAt: new(lease.ExpiresAt.UTC().Format(time.RFC3339Nano))}
}

func (s *Service) projectLeaseFolder(ctx context.Context, machine, project, id string) (bool, error) {
	folders, err := s.joinedEventFolders(ctx, machine)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(folders, func(folder wire.JoinedFolder) bool {
		return folder.Project == project && string(folder.Folder) == id
	}), nil
}
