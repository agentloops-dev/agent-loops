package controlplane

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/providers"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Run claims (FR-034): a shared schedule runs once across a person's machines, so the first
// machine to claim a trigger runs it (workflows/claimRun). machine/user tells a machine its
// user and labels.

const (
	// runsPrefix keeps a claim per trigger, by the UTC day it was claimed, swept after a week.
	// store-bounds: kind=log; count=100_000; size=4KiB a record; age=7d; applied=on write (a claim over it is refused), the hourly sweep deletes the oldest past the count and those of 7 days
	runsPrefix = "v1/runs/"
	runsKept   = 7 * 24 * time.Hour
)

// MARK: machine/user

// sendHostUser tells a machine its user and labels.
func (s *Service) sendHostUser(host string) {
	defer s.userTelling.lock(host)()
	h := s.records.Host(host)
	if h == nil {
		return
	}
	user := s.ownerOf(host)
	u := wire.MachineUser{User: user, Kind: records.KindPerson, Name: s.personName(user), Labels: []string{}}
	if u.Name == "" && user == s.localOwner() {
		u.Name = localOwnerName
	}
	// The Stop budgets reached (#5522), on the same road.
	u.BudgetStops = s.budgetStopsFor(user, time.Now())
	// The budgets at a warning or reached (#5523): the machine posts each once as a notice.
	u.BudgetNotices = s.budgetNoticesFor(user, time.Now())
	if link := providers.LinkOf(h); link != nil {
		u.Labels = append(u.Labels, link.Provider)
	}
	s.router.Tell(host, wire.NotifyMachineUser.Name, u)
}

// tellUsersMachines sends machine/user again to each machine of a user held here.
func (s *Service) tellUsersMachines(user string) {
	for _, host := range s.router.HostsHeldHere() {
		if s.ownerOf(host) == user {
			s.sendHostUser(host)
		}
	}
}

// MARK: workflows/claimRun

// claimRun is workflows/claimRun (FR-034): the first machine of a user to claim a trigger
// runs it. A claim is kept by the UTC day it was made; yesterday's counts too, so a trigger
// heard either side of midnight is run once.
func (s *Service) claimRun(ctx context.Context, host string, claim wire.WorkflowClaim, now time.Time) (wire.WorkflowClaimed, error) {
	if strings.HasPrefix(claim.Trigger, "schedule:") {
		ready, err := s.readyForSchedule(ctx, host)
		if err != nil || !ready {
			return wire.WorkflowClaimed{}, err
		}
		return s.claimScheduledRun(ctx, host, claim, now)
	}
	return s.claimAs(ctx, s.ownerOf(host), host, claim, now)
}

// readyForSchedule allows machines without a set-up record as well as ready machines. A
// machine still in a warm pool is ready for no one's schedule: it is not a person's until a
// claim, and then its set-up runs again (#7109).
func (s *Service) readyForSchedule(ctx context.Context, host string) (bool, error) {
	setup, tag, err := s.readMachineSetup(ctx, host)
	if err != nil {
		return false, err
	}
	if setup == nil {
		return tag == "", nil
	}
	if setup.Ready == nil {
		return false, nil
	}
	if setup.claimed() || s.pools == nil {
		return true, nil
	}
	pool, err := s.pools.poolOf(ctx, s.records.Host(host), nil)
	return err == nil && pool == nil, err
}

// claimAs claims a trigger of a user's workflow for host: a machine of theirs, or, for a
// trigger sent to the control plane (workflows/trigger), the machine that sent it. The key
// is the same either way, so a machine that still claims and one that sends run it once.
func (s *Service) claimAs(ctx context.Context, owner, host string, claim wire.WorkflowClaim, now time.Time) (wire.WorkflowClaimed, error) {
	if strings.TrimSpace(claim.Workflow) == "" || strings.TrimSpace(claim.Trigger) == "" {
		return wire.WorkflowClaimed{}, fail(invalidParams, "Say the workflow and the trigger.")
	}
	name := claimName(owner, claim)
	today, yesterday := now.UTC().Format(usageDayLayout), now.UTC().Add(-24*time.Hour).Format(usageDayLayout)
	if before, err := s.cfg.Store.Get(ctx, runsPrefix+yesterday+"/"+name); err != nil {
		return wire.WorkflowClaimed{}, err
	} else if before != nil {
		return wire.WorkflowClaimed{Won: false}, nil
	}
	data, err := records.Encode(map[string]any{"machine": host, "workflow": claim.Workflow, "trigger": claim.Trigger,
		"claimedAt": records.At(now)})
	if err != nil {
		return wire.WorkflowClaimed{}, err
	}
	if err := within("The claim of this run", data, runClaimBytes); err != nil {
		return wire.WorkflowClaimed{}, err
	}
	if _, err := s.cfg.Store.Put(ctx, runsPrefix+today+"/"+name, data, store.Absent); err != nil {
		if store.IsConflict(err) {
			return wire.WorkflowClaimed{Won: false}, nil
		}
		return wire.WorkflowClaimed{}, err
	}
	s.log(fmt.Sprintf("%s runs %s for %s", host, claim.Workflow, claim.Trigger))
	return wire.WorkflowClaimed{Won: true}, nil
}

// unclaimAs takes back a claim claimAs made: a trigger sent to the control plane that no
// machine took and none waits for. Yesterday's is taken back too, for a claim made either
// side of midnight.
func (s *Service) unclaimAs(ctx context.Context, owner string, claim wire.WorkflowClaim, now time.Time) {
	name := claimName(owner, claim)
	for _, day := range []time.Time{now, now.Add(-24 * time.Hour)} {
		if err := s.cfg.Store.Delete(ctx, runsPrefix+day.UTC().Format(usageDayLayout)+"/"+name); err != nil {
			s.log(fmt.Sprintf("the claim of %s for %s could not be taken back: %v", claim.Workflow, claim.Trigger, err))
		}
	}
}

// claimName is a claim's file: the same for the same owner, workflow and trigger.
func claimName(owner string, claim wire.WorkflowClaim) string {
	sum := sha256.Sum256([]byte(owner + "\x00" + claim.Workflow + "\x00" + claim.Trigger))
	return hex.EncodeToString(sum[:16]) + ".json"
}

// sweepRuns deletes claims of days older than a week, at most most.
func sweepRuns(ctx context.Context, st store.Store, now time.Time, most int) (int, error) {
	return sweepRunsTo(ctx, st, now, most, runsMost)
}

// sweepRunsTo is sweepRuns with at most kept claims left.
func sweepRunsTo(ctx context.Context, st store.Store, now time.Time, most, kept int) (int, error) {
	oldest := now.Add(-runsKept).UTC().Format(usageDayLayout)
	activeSchedule := now.Add(-scheduleBehind).UTC().Format(usageDayLayout)
	keys, err := st.List(ctx, runsPrefix)
	if err != nil {
		return 0, err
	}
	n := 0
	// Keys sort by day: past runsMost the oldest go whatever their day (#7248).
	over := len(keys) - kept
	for i, k := range keys {
		if n >= most {
			break
		}
		day, _, _ := strings.Cut(strings.TrimPrefix(k.Key, runsPrefix), "/")
		if day >= oldest && i >= over {
			continue
		}
		if day >= activeSchedule {
			object, err := st.Get(ctx, k.Key)
			if err != nil {
				return n, err
			}
			var run scheduledRun
			if object != nil && json.Unmarshal(object.Data, &run) == nil && strings.HasPrefix(run.Trigger, "schedule:") {
				// An offline host can still run this occurrence. Keep its claim or reservation.
				continue
			}
		}
		if err := st.Delete(ctx, k.Key); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}
