package controlplane

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Install steps in a batch (#8126). A member's install steps (installing, installed, failed)
// are kept on this copy and written to the group together, at most once in each
// groupInstallBatchEvery, with one control/machineGroupChanged for the write. A step reads
// no group: it is checked against the group as this copy last read or wrote it, read again
// when that is older than the batch. Before, each step read the group three times and
// wrote it once (up to 160 KiB each), so an install was O(members²) in bytes.
//
// A join is not batched: it links the member's new machine, which must not be lost when
// this copy stops. It writes the steps that wait with it.

// groupInstallBatchEvery is how long a step waits for others before the group is written.
const groupInstallBatchEvery = 5 * time.Second

// installStep is one member's last install step that waits to be written.
type installStep struct {
	approval   wire.MachineGroupInstallApproval
	generation int
	install    wire.MachineGroupMemberInstall
}

// pendingSteps is the steps of one group that wait, by member.
type pendingSteps struct {
	steps     map[string]installStep
	scheduled bool
}

// groupView is a group as this copy last read or wrote it.
type groupView struct {
	group records.MachineGroupRecord
	at    time.Time
}

// groupBatches is the steps that wait and the views of the groups with an approval. The
// steps are held under Service.groupSync; the views under mu, as each write sets them.
type groupBatches struct {
	pending map[string]*pendingSteps
	mu      sync.Mutex
	views   map[string]groupView
}

func (s *Service) installBatchEvery() time.Duration {
	if s.groupInstallBatch > 0 {
		return s.groupInstallBatch
	}
	return groupInstallBatchEvery
}

// setGroupView keeps the group as written, for the groups with an approval only, so the
// views are at most the groups (50 of at most 160 KiB). An older revision does not replace
// a newer one.
func (s *Service) setGroupView(group records.MachineGroupRecord) { //nolint:gocritic // hugeParam: it changes its own copy
	b := &s.groupBatches
	b.mu.Lock()
	defer b.mu.Unlock()
	if group.Install == nil || group.Forgotten != nil && *group.Forgotten {
		delete(b.views, group.ID)
		return
	}
	if was, ok := b.views[group.ID]; ok && was.group.Rev > group.Rev {
		return
	}
	if b.views == nil {
		b.views = map[string]groupView{}
	}
	group.Members = slices.Clone(group.Members)
	b.views[group.ID] = groupView{group: group, at: s.now()}
}

// viewOf is the group as this copy last read or wrote it, read again when that is older
// than the batch. The caller holds groupSync.
func (s *Service) viewOf(ctx context.Context, id string) (*records.MachineGroupRecord, error) {
	b := &s.groupBatches
	b.mu.Lock()
	view, ok := b.views[id]
	b.mu.Unlock()
	if ok && s.now().Sub(view.at) < s.installBatchEvery() {
		return &view.group, nil
	}
	group, err := s.machineGroups.Get(ctx, id)
	if err != nil || group == nil {
		return nil, err
	}
	s.setGroupView(*group)
	return group, nil
}

// stepFits says whether the step goes on the member as it is: under the same approval, on a
// member with no machine that is not gone, and after the step before it (installing after
// waiting; installed or failed after installing, or after waiting when the installing
// step did not get written). last is the member's step that waits, if any.
func stepFits(group *records.MachineGroupRecord, approval wire.MachineGroupInstallApproval, member, state, last string) bool {
	if !sameApproval(group.Install, &approval) {
		return false
	}
	index := memberIndex(group, member)
	if index < 0 {
		return false
	}
	at := group.Members[index]
	if at.MissingSince != nil || at.Machine != nil {
		return false
	}
	if last == "" {
		last = installState(&at)
	}
	if state == memberInstallInstalling {
		return last == memberInstallWaiting
	}
	return last == memberInstallInstalling || last == memberInstallWaiting
}

func memberIndex(group *records.MachineGroupRecord, member string) int {
	for i, at := range group.Members {
		if at.ProviderId == member {
			return i
		}
	}
	return -1
}

// addInstallStep keeps a member's install step to write with the next batch, if it fits
// the group as this copy knows it; false when it does not. The caller holds groupSync.
func (s *Service) addInstallStep(ctx context.Context, id string, start *groupInstall, step wire.MachineGroupMemberInstall) bool {
	if s.groupRuns.generation(id) != start.generation {
		return false
	}
	group, err := s.viewOf(ctx, id)
	if err != nil || group == nil {
		return false
	}
	member := start.member.ProviderId
	pending := s.groupBatches.pending[id]
	waiting := ""
	if pending != nil {
		if was, ok := pending.steps[member]; ok {
			waiting = was.install.State
		}
	}
	if !stepFits(group, start.approval, member, step.State, waiting) {
		return false
	}
	if pending == nil {
		if s.groupBatches.pending == nil {
			s.groupBatches.pending = map[string]*pendingSteps{}
		}
		pending = &pendingSteps{steps: map[string]installStep{}}
		s.groupBatches.pending[id] = pending
	}
	pending.steps[member] = installStep{approval: start.approval, generation: start.generation, install: step}
	if !pending.scheduled {
		pending.scheduled = true
		time.AfterFunc(s.installBatchEvery(), func() { s.flushInstallSteps(context.WithoutCancel(ctx), id) })
	}
	return true
}

// applyInstallSteps puts the group's steps that wait on group, each that still fits the
// group as read now, and says whether it changed a member. The caller holds groupSync and
// calls installStepsWritten once group is written.
func (s *Service) applyInstallSteps(group *records.MachineGroupRecord) bool {
	pending := s.groupBatches.pending[group.ID]
	if pending == nil {
		return false
	}
	generation := s.groupRuns.generation(group.ID)
	changed := false
	for member, step := range pending.steps {
		if step.generation != generation || !stepFits(group, step.approval, member, step.install.State, "") {
			continue
		}
		group.Members[memberIndex(group, member)].Install = new(step.install)
		changed = true
	}
	return changed
}

// installStepsWritten forgets the group's steps once a write had them. The caller holds
// groupSync.
func (s *Service) installStepsWritten(id string) {
	if pending := s.groupBatches.pending[id]; pending != nil {
		pending.steps = map[string]installStep{}
	}
}

// flushInstallSteps writes the group's steps that wait, in one write with one notice.
func (s *Service) flushInstallSteps(ctx context.Context, id string) {
	select {
	case <-s.stop:
		// The steps go with the copy: the next list queues the members again.
		return
	default:
	}
	s.groupSync.Lock()
	defer s.groupSync.Unlock()
	pending := s.groupBatches.pending[id]
	if pending == nil {
		return
	}
	pending.scheduled = false
	if len(pending.steps) == 0 {
		delete(s.groupBatches.pending, id)
		return
	}
	for attempt := 0; attempt < 3; attempt++ {
		group, err := s.machineGroups.Get(ctx, id)
		if err != nil {
			break
		}
		if group == nil || group.Forgotten != nil && *group.Forgotten || !s.applyInstallSteps(group) {
			delete(s.groupBatches.pending, id)
			return
		}
		saved, err := s.machineGroups.Put(ctx, *group, group.Rev)
		if errors.Is(err, records.ErrMachineGroupChanged) {
			continue
		}
		var refusal records.MachineGroupRefusal
		if errors.As(err, &refusal) {
			s.log("machine groups: the install steps of " + id + " were refused: " + err.Error())
			delete(s.groupBatches.pending, id)
			return
		}
		if err != nil {
			break
		}
		delete(s.groupBatches.pending, id)
		s.machineGroupChanged(*saved)
		return
	}
	// The store did not take them: the next batch tries again.
	s.log("machine groups: could not keep the install steps of " + id + " yet")
	pending.scheduled = true
	time.AfterFunc(s.installBatchEvery(), func() { s.flushInstallSteps(ctx, id) })
}
