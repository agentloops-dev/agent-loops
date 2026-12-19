package agentsd

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/hostsetup"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

const (
	scheduleLeasesMost  = 200
	scheduleLeasesBytes = scheduleLeasesMost*256 + 2
	scheduleLeaseGrace  = 24 * time.Hour
	scheduleClaimWait   = 10 * time.Second
)

func (d *Daemon) scheduleLeasePath() string {
	return filepath.Join(d.Store.Loc.Root, "schedule-leases.json")
}

func (d *Daemon) scheduleLeaseKey(workflow string) string {
	user := d.user()
	if user == nil {
		return ""
	}
	hash := sha256.Sum256([]byte(user.User + "\x00" + d.machineID() + "\x00" + workflow))
	return hex.EncodeToString(hash[:])
}

func (d *Daemon) readScheduleLeases(at time.Time) (map[string]time.Time, error) {
	file, err := os.Open(d.scheduleLeasePath())
	leases := make(map[string]time.Time)
	if errors.Is(err, os.ErrNotExist) {
		return leases, nil
	}
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, scheduleLeasesBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > scheduleLeasesBytes || json.Unmarshal(data, &leases) != nil || leases == nil || len(leases) > scheduleLeasesMost {
		return nil, errors.New("cannot read the schedule leases")
	}
	for key, due := range leases {
		if at.After(due.Add(scheduleLeaseGrace)) {
			delete(leases, key)
		}
	}
	return leases, nil
}

func (d *Daemon) hasScheduleLease(key string, due time.Time) bool {
	if key == "" {
		return false
	}
	d.scheduleLeaseMu.Lock()
	defer d.scheduleLeaseMu.Unlock()
	leases, err := d.readScheduleLeases(time.Now())
	return err == nil && leases[key].Equal(due)
}

// changeScheduleLease writes the new lease and, when used is true, first checks and
// removes the old one. An offline run must remove its lease before it starts.
func (d *Daemon) changeScheduleLease(key string, due time.Time, used bool, next *wire.Date) bool {
	if key == "" {
		return !used
	}
	d.scheduleLeaseMu.Lock()
	defer d.scheduleLeaseMu.Unlock()
	leases, err := d.readScheduleLeases(time.Now())
	if err != nil {
		log.Printf("schedule leases: %v", err)
		return !used
	}
	if used {
		if !leases[key].Equal(due) {
			return false
		}
		delete(leases, key)
	}
	if next != nil && len(leases) < scheduleLeasesMost {
		leases[key] = next.Time()
	} else if !used {
		return true
	}
	data, err := json.Marshal(leases)
	if err == nil {
		// The host discards a lease 24 hours after its due time.
		// store-bounds: kind=document; count=200; size=51_202B; age=10d; applied=on access
		err = store.WriteAtomically(d.scheduleLeasePath(), data, 0o600)
	}
	if err != nil {
		log.Printf("schedule leases: %v", err)
	}
	return err == nil || !used
}

// nextSchedule is the first occurrence after due, including workflows with several schedules.
func nextSchedule(w *wire.Workflow, due time.Time) *wire.Date {
	var first time.Time
	for _, t := range w.Triggers {
		if t.Schedule != nil {
			if at, ok := nextDue(&t.Schedule.Value, due); ok && (first.IsZero() || at.Before(first)) {
				first = at
			}
		}
	}
	if first.IsZero() {
		return nil
	}
	return new(wire.DateOf(first))
}

func (d *Daemon) claimSchedule(folder string, fr *fireRequest, w wire.Workflow, dispatch *string) bool { //nolint:gocritic // hugeParam: the body takes the address of its own copy
	due := *fr.dueAt
	root := d.Store.Loc.Root
	if d.ctx.Err() != nil || !hostsetup.ReadyForSchedule(root) {
		return false
	}
	workflow := workflowName(folder, fr.id)
	key := d.scheduleLeaseKey(workflow)
	usingLease := dispatch == nil && d.hasScheduleLease(key, due)
	info := wire.ScheduleClaim{NextDue: nextSchedule(&w, due), UsingLease: &usingLease, Dispatch: dispatch}
	claim := wire.WorkflowClaim{Workflow: workflow, Trigger: wire.ScheduleTriggerID(due), Schedule: &info}
	if claimed, answered := d.askScheduleClaim(claim); answered {
		if !claimed.Won {
			if usingLease {
				d.changeScheduleLease(key, due, true, nil)
			}
			return false
		}
		var next *wire.Date
		if claimed.Reserved != nil && *claimed.Reserved {
			next = info.NextDue
		}
		return d.changeScheduleLease(key, due, usingLease, next)
	}
	if d.ctx.Err() != nil {
		return false
	}
	if usingLease && !time.Now().Before(due) && hostsetup.ReadyForSchedule(root) &&
		d.changeScheduleLease(key, due, true, nil) {
		return true
	}
	if dispatch == nil {
		d.waitForScheduleClaim(fr)
	}
	return false
}

func (d *Daemon) askScheduleClaim(claim wire.WorkflowClaim) (wire.WorkflowClaimed, bool) {
	ask := d.askControl.Load()
	if ask == nil {
		return wire.WorkflowClaimed{}, false
	}
	ctx, cancel := context.WithTimeout(d.ctx, scheduleClaimWait)
	defer cancel()
	out, err := (*ask)(ctx, wire.CallWorkflowsClaimRun.Name, claim)
	if err != nil {
		var refusal *controllink.AskError
		return wire.WorkflowClaimed{}, errors.As(err, &refusal)
	}
	var reply struct {
		Won      *bool `json:"won"`
		Reserved *bool `json:"reserved"`
	}
	if json.Unmarshal(out, &reply) != nil || reply.Won == nil {
		return wire.WorkflowClaimed{}, false
	}
	return wire.WorkflowClaimed{Won: *reply.Won, Reserved: reply.Reserved}, true
}

type pendingSchedule struct {
	fire  fireRequest
	retry time.Time
}

// waitForScheduleClaim keeps the newest occurrence of each workflow for a retry.
// Only lack of an answer can reach here. An explicit loss ends the local attempt.
func (d *Daemon) waitForScheduleClaim(fr *fireRequest) {
	d.workflowMu.Lock()
	defer d.workflowMu.Unlock()
	key := workflowKey(fr.folder, fr.id)
	pending, exists := d.schedulePending[key]
	if exists && pending.fire.dueAt.After(*fr.dueAt) || !exists && len(d.schedulePending) >= scheduleLeasesMost {
		return
	}
	if d.schedulePending == nil {
		d.schedulePending = make(map[string]pendingSchedule)
	}
	d.schedulePending[key] = pendingSchedule{fire: *fr, retry: time.Now().Add(time.Minute)}
}

func (d *Daemon) retryScheduleClaimsLocked(due *workflowTickDue, at time.Time) {
	for key, pending := range d.schedulePending { //nolint:gocritic // rangeValCopy: a map value cannot be read by pointer
		fr := pending.fire
		if at.After(fr.dueAt.Add(scheduleLeaseGrace)) {
			delete(d.schedulePending, key)
			continue
		}
		if pending.retry.After(at) || d.askControl.Load() == nil {
			continue
		}
		delete(d.schedulePending, key)
		if f := d.fileLocked(fr.folder, fr.id); f != nil && !isOff(&f.wf) && !isArchived(&f.wf) {
			since := fr.dueAt.Add(-time.Second)
			if retry, ok := scheduleDueOf(fr.folder, fr.id, &f.wf, since, *fr.dueAt, d.windowLocked(&f.wf)); ok {
				due.fires = append(due.fires, retry)
			}
		}
	}
}
