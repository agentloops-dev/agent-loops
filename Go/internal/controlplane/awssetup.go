package controlplane

import (
	"context"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/providers"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// changeAWSSetup keeps progress, code rotation and cancellation on the making row.
func (s *Service) changeAWSSetup(host, person string, update *providers.AWSSetupUpdate) (string, error) {
	ctx := context.Background()
	var text string
	var intent *pendingJoin
	if update.JoinCode {
		shown, id, err := s.issueSetupCode(ctx, person, host, false, 12*time.Minute)
		if err != nil {
			return "", err
		}
		expires := shown.Expires.Time()
		text = shown.Text
		intent = &pendingJoin{Owner: person, CodeID: id, CodeExpiry: expires, Deadline: expires, Attempt: 1}
	}
	stored, err := s.changeMachineSetup(ctx, host, update.Setup != nil, func(st *storedSetup) error {
		return st.applyAWSSetup(person, update, intent, s.records.Host(host) != nil)
	})
	if err != nil {
		return "", err
	}
	if stored == nil {
		return "", fail(noSuchHost, "There is no pending EC2 set-up.")
	}
	s.setupChanged(ctx, host)
	return text, nil
}

func (st *storedSetup) applyAWSSetup(person string, update *providers.AWSSetupUpdate, intent *pendingJoin, enrolled bool) error {
	now := time.Now()
	if st.AWS == nil && update.Setup != nil {
		st.beginAWSSetup(person, update.Setup, now)
	}
	if st.AWS == nil || st.AWSOwner != person {
		return fail(noSuchHost, "There is no pending EC2 set-up.")
	}
	if deref(st.AWS.Cancelled) {
		if update.Cancel {
			return nil
		}
		return fail(invalidParams, "Set-up was cancelled.")
	}
	claimed := st.PendingJoin != nil && len(st.PendingJoin.ClaimedKey) != 0
	joined := claimed || enrolled
	if joined && (update.Cancel || intent != nil) {
		return fail(invalidParams, "The machine is finishing its join. Refresh set-up.")
	}
	switch {
	case update.Cancel:
		st.cancelAWSSetup(now)
	case intent != nil:
		st.rotateAWSJoin(intent)
	case update.Start:
		st.AWS.Start = &wire.MachineAWSSetupStart{State: update.State, Reason: optional(update.Reason), Error: optional(cutWords(update.Problem))}
	case update.Step != "":
		step := st.step(update.Step)
		if step != nil && (step.ID != wire.MachineSetupStepIDJoin || !joined) {
			st.reportAWSSetup(step, update, claimed, now)
		}
	}
	return nil
}

// rotateAWSJoin fences the former code as soon as this write commits.
func (st *storedSetup) rotateAWSJoin(intent *pendingJoin) {
	st.PendingJoin = intent
	join := st.step(wire.MachineSetupStepIDJoin)
	if join.State == wire.MachineSetupStateFailed {
		*join = storedSetupStep{ID: join.ID, State: wire.MachineSetupStateWaiting}
	}
}

func (st *storedSetup) beginAWSSetup(person string, setup *wire.MachineAWSSetup, now time.Time) {
	st.AWS, st.AWSOwner = setup, person
	st.Provider, st.Workspace = string(setup.Provider), setup.InstanceId
	st.installFirst()
	create := st.step(wire.MachineSetupStepIDCreate)
	create.transition(wire.MachineSetupStateDone, "Use the existing EC2 instance", "", now)
	create.Skipped = true
}

func (st *storedSetup) cancelAWSSetup(now time.Time) {
	st.AWS.Cancelled, st.AWS.NeedsTrust, st.PendingJoin = new(true), nil, nil
	for i := range st.Steps {
		step := &st.Steps[i]
		if step.State == wire.MachineSetupStateRunning || step.State == wire.MachineSetupStateNeedsYou {
			step.transition(wire.MachineSetupStateFailed, "", "Set-up was cancelled. The instance is kept.", now)
			step.Reason = "cancelled"
		}
	}
	if row := st.AWS.Start; row != nil && row.State == wire.MachineSetupStateRunning {
		st.AWS.Start = &wire.MachineAWSSetupStart{State: wire.MachineSetupStateFailed,
			Reason: new("cancelled"), Error: new("Set-up was cancelled. The instance is kept.")}
	}
}

func (st *storedSetup) reportAWSSetup(step *storedSetupStep, update *providers.AWSSetupUpdate, claimed bool, now time.Time) {
	if step.ID == wire.MachineSetupStepIDInstall && update.State == wire.MachineSetupStateFailed && !claimed {
		st.PendingJoin = nil
	}
	st.AWS.NeedsTrust = optional(update.NeedsTrust)
	step.transition(update.State, update.Detail, update.Problem, now)
	step.Reason = update.Reason
}

func (s *Service) isAWSSetup(ctx context.Context, host string) bool {
	st, _, err := s.readMachineSetup(ctx, host)
	return err == nil && st != nil && st.AWS != nil
}
