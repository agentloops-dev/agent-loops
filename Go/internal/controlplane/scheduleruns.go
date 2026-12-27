package controlplane

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

type scheduledRun struct {
	Machine   string         `json:"machine,omitempty"`
	Workflow  string         `json:"workflow"`
	Trigger   string         `json:"trigger"`
	ClaimedAt *records.Stamp `json:"claimedAt,omitempty"`
	Reserved  bool           `json:"reserved,omitempty"`
	Dispatch  string         `json:"dispatch,omitempty"`
}

func scheduleDue(trigger string) (time.Time, error) {
	due, err := time.Parse(time.RFC3339, strings.TrimPrefix(trigger, "schedule:"))
	if err != nil || trigger != wire.ScheduleTriggerID(due) {
		return time.Time{}, fail(invalidParams, "Say when the schedule is due.")
	}
	return due, nil
}

// Schedule keys use the due day, so attempts across midnight contend for the same key.
func scheduledRunKey(owner, workflow string, due time.Time) string {
	claim := wire.WorkflowClaim{Workflow: workflow, Trigger: wire.ScheduleTriggerID(due)}
	return runsPrefix + due.UTC().Format(usageDayLayout) + "/" + claimName(owner, claim)
}

// Older control planes stored a claim under the day it arrived. Honor those claims
// during an upgrade when they landed on a different day from the occurrence.
func (s *Service) hasEarlierScheduleClaim(ctx context.Context, owner string, claim wire.WorkflowClaim, due, now time.Time) (bool, error) {
	dueDay := due.UTC().Format(usageDayLayout)
	for _, at := range []time.Time{now, now.Add(-24 * time.Hour)} {
		if day := at.UTC().Format(usageDayLayout); day != dueDay {
			object, err := s.cfg.Store.Get(ctx, runsPrefix+day+"/"+claimName(owner, claim))
			if err != nil || object != nil {
				return object != nil, err
			}
		}
	}
	return false, nil
}

func (s *Service) readScheduledRun(ctx context.Context, key string) (scheduledRun, store.Condition, error) {
	var run scheduledRun
	object, err := s.cfg.Store.Get(ctx, key)
	if err != nil || object == nil {
		return run, store.Absent, err
	}
	err = json.Unmarshal(object.Data, &run)
	return run, store.Matching(object.ETag), err
}

func (s *Service) writeScheduledRun(ctx context.Context, key string, run *scheduledRun, when store.Condition) error {
	data, err := records.Encode(*run)
	if err != nil {
		return err
	}
	if err := within("The claim of this run", data, runClaimBytes); err != nil {
		return err
	}
	_, err = s.cfg.Store.Put(ctx, key, data, when)
	return err
}

// claimScheduledRun accepts a direct claim or the host's acceptance of a dispatch.
// A reservation always excludes other hosts, even after the owner uses it.
func (s *Service) claimScheduledRun(ctx context.Context, host string, claim wire.WorkflowClaim, now time.Time) (wire.WorkflowClaimed, error) {
	out := wire.WorkflowClaimed{}
	due, err := scheduleDue(claim.Trigger)
	if err != nil {
		return out, err
	}
	if strings.TrimSpace(claim.Workflow) == "" || due.Before(now.Add(-scheduleBehind)) || due.After(now.Add(scheduleAhead)) {
		return out, fail(invalidParams, "Say the workflow and a schedule that is due now.")
	}
	owner := s.ownerOf(host)
	key := scheduledRunKey(owner, claim.Workflow, due)
	run, when, err := s.readScheduledRun(ctx, key)
	if err != nil || run.ClaimedAt != nil {
		return out, err
	}
	if when.IsAbsent() {
		if claimed, err := s.hasEarlierScheduleClaim(ctx, owner, claim, due, now); err != nil || claimed {
			return out, err
		}
	}
	info := claim.Schedule
	switch {
	case run.Reserved:
		if run.Machine != host || info == nil || info.UsingLease == nil || !*info.UsingLease {
			return out, nil
		}
	case run.Dispatch != "":
		if run.Machine != host || info == nil || info.Dispatch == nil || *info.Dispatch != run.Dispatch {
			return out, nil
		}
	default:
		if info != nil && (info.Dispatch != nil || info.UsingLease != nil && *info.UsingLease) {
			return out, nil
		}
	}
	stamp := records.At(now)
	run.Machine, run.Workflow, run.Trigger, run.ClaimedAt = host, claim.Workflow, claim.Trigger, &stamp
	if err := s.writeScheduledRun(ctx, key, &run, when); err != nil {
		if store.IsConflict(err) {
			return out, nil
		}
		return out, err
	}
	out.Won = true
	s.log(host + " runs " + claim.Workflow + " for " + claim.Trigger)
	if info != nil && info.NextDue != nil {
		out.Reserved = s.reserveNextSchedule(ctx, owner, host, claim.Workflow, due, info.NextDue.Time())
	}
	return out, nil
}

func (s *Service) reserveNextSchedule(ctx context.Context, owner, host, workflow string, due, next time.Time) *bool {
	// nextDue searches at most eight days. A reservation starts at its exact due time.
	if !next.After(due) || next.After(due.Add(8*24*time.Hour)) || next.Nanosecond() != 0 {
		return nil
	}
	key := scheduledRunKey(owner, workflow, next)
	run := scheduledRun{Machine: host, Workflow: workflow, Trigger: wire.ScheduleTriggerID(next), Reserved: true}
	if err := s.writeScheduledRun(ctx, key, &run, store.Absent); err != nil {
		return nil
	}
	return new(true)
}

// A shared schedule is due at most scheduleAhead from now, and at most scheduleBehind ago
// (a machine started for it, a missed one run late).
const (
	scheduleAhead  = 5 * time.Minute
	scheduleBehind = 24 * time.Hour
)
