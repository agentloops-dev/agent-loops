package controlplane

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/providers"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/verified/machinestate"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// A machine's set-up (#5355, epic #5353, "The steps" of the machine set-up spec): the steps
// the control plane keeps for each machine, in order, with each one's start and end. Every
// set-up has the eight of setupSteps; root set-up and your set-up (#7167) are added when the
// host first says them, as each runs only when its script was sent. A step is read by its id,
// and setupWaits says what each one waits for. The
// installer on the machine (agents-host install --join) says each step as machine/setupStep;
// the control plane makes step 1 itself and calls BeginSetup. A failed machine is kept, not
// deleted, and machines/retrySetup can run a step again.
//
// One object a machine, v1/machine-setup/<host>.json. The durations of finished steps, for
// "Slower than usual", are in machinesetuptimes.go.

const (
	// store-bounds: kind=document; count=1 a machine; size=512KiB a record; age=until-deleted; applied=on write, the hourly sweep deletes one 90 days after it ended, or whose machine is gone
	machineSetupPrefix = "v1/machine-setup/"
	// machineSetupMost is the largest record (#6968): the pool's projects (its record is 256 KiB
	// at most) and each step's words, cut at setupWordsMost.
	machineSetupMost = 512 << 10
	setupWordsMost   = 2 << 10
	// endedSetupKept is how long a set-up that ended, ready or failed, is kept. One that has not
	// ended has no age: a warm pool's machine waits for its claim that way.
	endedSetupKept = 90 * 24 * time.Hour
	// unjoinedSetupKept is how long the set-up of a machine with no record is kept after its
	// last change: a machine being made has no record until it joins.
	unjoinedSetupKept = 7 * 24 * time.Hour
	// slowFactor and slowFloor: a running step is slower than usual after 3 times its median,
	// and at least 2 minutes.
	slowFactor = 3
	slowFloor  = 2 * time.Minute
	// stuckPatience is how long a running step may say nothing while its machine is online
	// before it is stuck (#9034, tla/MachineStartupStuck.cfg): longer than any wait the host
	// keeps in a step (hostsetup.RootWait, 12 minutes; a script's or a runtime's, 10).
	stuckPatience = 30 * time.Minute
)

// setupSteps are the eight steps that every set-up has, in order.
var setupSteps = []wire.MachineSetupStepID{
	wire.MachineSetupStepIDCreate, wire.MachineSetupStepIDJoin, wire.MachineSetupStepIDInstall,
	wire.MachineSetupStepIDCompare, wire.MachineSetupStepIDRuntimes, wire.MachineSetupStepIDProjects,
	wire.MachineSetupStepIDSignIn, wire.MachineSetupStepIDSmoke,
}

// setupOrder is every step a set-up can have, in the order that a record keeps them: root set-up
// and your set-up (#7167, gate 1 of #7151, section 1) only when the host says them.
var setupOrder = []wire.MachineSetupStepID{
	wire.MachineSetupStepIDCreate, wire.MachineSetupStepIDJoin, wire.MachineSetupStepIDInstall,
	wire.MachineSetupStepIDCompare, wire.MachineSetupStepIDRoot, wire.MachineSetupStepIDRuntimes,
	wire.MachineSetupStepIDUser, wire.MachineSetupStepIDProjects, wire.MachineSetupStepIDSignIn,
	wire.MachineSetupStepIDSmoke,
}

// setupWaits is what each step waits for: each of these that the set-up has must be done before
// it begins or ends. Runtimes and projects run together. Projects wait for your set-up, so that a
// project's script can use what it installed (#7416): the sender says, when it is asked for
// setup.sh, whether it sends one, and the control plane adds the step then (setupAsked), before
// the host pulls its projects (machine/setupWork's waitUser). A script sent after a pull
// began runs after it (waitsFor). Smoke is last.
var setupWaits = map[wire.MachineSetupStepID][]wire.MachineSetupStepID{
	wire.MachineSetupStepIDJoin:     {wire.MachineSetupStepIDCreate},
	wire.MachineSetupStepIDInstall:  {wire.MachineSetupStepIDJoin},
	wire.MachineSetupStepIDCompare:  {wire.MachineSetupStepIDInstall},
	wire.MachineSetupStepIDRoot:     {wire.MachineSetupStepIDCompare},
	wire.MachineSetupStepIDRuntimes: {wire.MachineSetupStepIDCompare},
	wire.MachineSetupStepIDUser:     {wire.MachineSetupStepIDRoot, wire.MachineSetupStepIDCompare},
	wire.MachineSetupStepIDProjects: {wire.MachineSetupStepIDCompare, wire.MachineSetupStepIDUser},
	wire.MachineSetupStepIDSignIn:   {wire.MachineSetupStepIDRuntimes, wire.MachineSetupStepIDProjects},
	wire.MachineSetupStepIDSmoke: {wire.MachineSetupStepIDRoot, wire.MachineSetupStepIDRuntimes,
		wire.MachineSetupStepIDProjects, wire.MachineSetupStepIDSignIn},
}

// claimSteps are the steps that a claim from a warm pool runs again, or for the first time: the
// pool did the others.
var claimSteps = map[wire.MachineSetupStepID]bool{
	wire.MachineSetupStepIDProjects: true, wire.MachineSetupStepIDUser: true,
	wire.MachineSetupStepIDSignIn: true, wire.MachineSetupStepIDSmoke: true,
}

// installFirst makes the set-up install before it joins (#9831): Install Agents moves ahead of
// Join machine, the order a client draws them in.
func (st *storedSetup) installFirst() {
	st.InstallFirst = true
	install, join := st.index(wire.MachineSetupStepIDInstall), st.index(wire.MachineSetupStepIDJoin)
	if install > join && join >= 0 {
		step := st.Steps[install]
		st.Steps = slices.Insert(slices.Delete(st.Steps, install, install+1), join, step)
	}
}

// knownStep says that id is a step of this build.
func knownStep(id wire.MachineSetupStepID) bool { return slices.Contains(setupOrder, id) }

// storedSetupStep is a step as kept: times as times.
type storedSetupStep struct {
	RetryNow      bool                    `json:"retryNow,omitempty"`
	Retry         bool                    `json:"retry,omitempty"`
	RetryKept     bool                    `json:"retryKept,omitempty"` // asked while this attempt ran (#9027): its failure keeps Retry (#9083)
	Attempt       int64                   `json:"attempt,omitempty"`
	ID            wire.MachineSetupStepID `json:"id"`
	State         wire.MachineSetupState  `json:"state"`
	Started       *time.Time              `json:"startedAt,omitempty"`
	Ended         *time.Time              `json:"endedAt,omitempty"`
	NextAttemptAt *time.Time              `json:"nextAttemptAt,omitempty"`
	Detail        string                  `json:"detail,omitempty"`
	Error         string                  `json:"error,omitempty"`
	Reason        string                  `json:"reason,omitempty"`
	Skipped       bool                    `json:"skipped,omitempty"`
	FromPool      bool                    `json:"fromPool,omitempty"`
	// Hash is the script that the root or user step ran (#7167); Warning, a step done with a
	// warning in its words.
	Hash    string `json:"hash,omitempty"`
	Warning bool   `json:"warning,omitempty"`
	// Heard is when the host last reported this step (#9034): a progress line, too. A record
	// from before it has none, and the step's start is used.
	Heard *time.Time `json:"heardAt,omitempty"`
}

type storedSetup struct {
	Steps         []storedSetupStep `json:"steps"`
	Started       time.Time         `json:"startedAt"`
	Ready         *time.Time        `json:"readyAt,omitempty"`
	TargetedRetry bool              `json:"targetedRetry,omitempty"`
	// Expect is the digits the control plane made from the join token of a machine it made
	// (#5359). The compare step is done only when the host shows the same; "" for a machine
	// that came by a code a person pasted, or asked to join, where a person compares.
	Expect string `json:"expectedCode,omitempty"`
	// Provider and Workspace are the workspace a provider made this machine as (#6075): the
	// host that joins as this id is linked to it, also after the control plane restarted.
	Provider     string       `json:"provider,omitempty"`
	Workspace    string       `json:"workspace,omitempty"`
	JoinName     string       `json:"joinName,omitempty"`
	JoinDeadline *time.Time   `json:"joinDeadline,omitempty"`
	PendingJoin  *pendingJoin `json:"pendingJoin,omitempty"`
	// ProjectIDs and Clones are the repositories assigned when a machine is made.
	ProjectIDs []string `json:"projectIds,omitempty"`
	Clones     []string `json:"clones,omitempty"`
	// ScriptOnly is the set-up of a machine that no installer set up (#7155): a server that
	// joined by hand, or a Mac, sent setup.sh. It has only the steps its host said.
	ScriptOnly bool `json:"scriptOnly,omitempty"`
	// UserAsked says that the sender of a made machine's setup.sh was asked whether it sends one
	// (#7416), and UserLate that Your set-up came after the projects began (Send Set-up on a
	// machine that was set up): they do not wait for it.
	UserAsked bool `json:"userAsked,omitempty"`
	UserLate  bool `json:"userLate,omitempty"`
	// UserAskedAt is when the sender was asked last (#7544): the clock of userSendPatience. A
	// record from before it has none, and the compare step's end, when it was asked, is used.
	UserAskedAt *time.Time `json:"userAskedAt,omitempty"`
	UserPull    bool       `json:"userPull,omitempty"`
	// InstallFirst is a set-up whose carrier installs over coder ssh (#9831, epic #7791): Install
	// Agents, its SSH check first, comes before Join machine. Install waits for create only,
	// join beside it, and compare for both. A record from before it has none.
	InstallFirst bool                  `json:"installFirst,omitempty"`
	AWS          *wire.MachineAWSSetup `json:"aws,omitempty"`
	AWSOwner     string                `json:"awsOwner,omitempty"`
}

// claimed says that a person claimed the machine from a warm pool: the claim marks the steps
// that the pool did.
func (st *storedSetup) claimed() bool {
	create := st.step(wire.MachineSetupStepIDCreate)
	return create != nil && create.FromPool
}

// next is the first of the claim's steps that waits for the host to run it, or nil. A failed
// step waits for Try Again.
func (st *storedSetup) next() *wire.MachineSetupStepID {
	if st.failed() {
		return nil
	}
	for i := range st.Steps {
		step := &st.Steps[i]
		// The host runs your set-up when its script comes (#7155), not as a step of the claim's.
		if claimSteps[step.ID] && step.ID != wire.MachineSetupStepIDUser && step.State != wire.MachineSetupStateDone {
			id := step.ID
			return &id
		}
	}
	return nil
}

// index is the place of a step in this set-up, or -1 when it has none.
func (st *storedSetup) index(id wire.MachineSetupStepID) int {
	return slices.IndexFunc(st.Steps, func(s storedSetupStep) bool { return s.ID == id })
}

// step is the step id of this set-up, or nil.
func (st *storedSetup) step(id wire.MachineSetupStepID) *storedSetupStep {
	if i := st.index(id); i >= 0 {
		return &st.Steps[i]
	}
	return nil
}

// waitsFor is what step id waits for in this set-up when it has them: setupWaits, but projects do
// not wait for a late set-up that starts after they began.
func (st *storedSetup) waitsFor(id wire.MachineSetupStepID) []wire.MachineSetupStepID {
	if st.InstallFirst && id == wire.MachineSetupStepIDInstall {
		return []wire.MachineSetupStepID{wire.MachineSetupStepIDCreate}
	}
	if st.InstallFirst && id == wire.MachineSetupStepIDCompare {
		return []wire.MachineSetupStepID{wire.MachineSetupStepIDInstall, wire.MachineSetupStepIDJoin}
	}
	return slices.DeleteFunc(slices.Clone(setupWaits[id]), func(w wire.MachineSetupStepID) bool {
		return w == wire.MachineSetupStepIDUser && st.userAfterProjects()
	})
}

// userAfterProjects says that Your set-up comes after this set-up's projects.
func (st *storedSetup) userAfterProjects() bool { return st.UserLate }

// userAskPatience is how long after a made machine's digits were compared its projects wait for
// the sender's answer to setup/wanted (#7416). The control plane writes it within rootAgain's
// patience; this is for one that went away before it did.
const userAskPatience = time.Minute

// waitUser is machine/setupWork's waitUser (#7416): the host waits to get its projects. Your
// set-up is in this set-up and not done, or this is a made machine whose sender has not answered
// yet whether it sends one.
func (st *storedSetup) waitUser(now time.Time) bool {
	if st.userAfterProjects() {
		return false
	}
	if user := st.step(wire.MachineSetupStepIDUser); user != nil {
		// A failed one ends the wait (#7546): the projects do not start (userFailed).
		return user.State != wire.MachineSetupStateDone && user.State != wire.MachineSetupStateFailed
	}
	if st.claimed() && !st.UserAsked {
		return true
	}
	if st.Expect == "" || st.UserAsked {
		return false
	}
	compare := st.step(wire.MachineSetupStepIDCompare)
	if compare == nil || compare.State == wire.MachineSetupStateFailed {
		return false
	}
	return compare.Ended == nil || now.Sub(*compare.Ended) < userAskPatience
}

// userSendPatience is how long a made machine's Your set-up may wait to begin after its sender
// said that it sends setup.sh (#7544). The sender tries 12 times, 10 s apart, each for up to a
// minute (setupDeliverTries in agentsd), so a send that is still on its way began before this.
const userSendPatience = 15 * time.Minute

// userNeverBegan says that the sender said it sends setup.sh userSendPatience ago and Your set-up
// never began on the machine (#7544): the sender stopped, could not sign, has no control plane, or
// lost its link after it said so, and said nothing more. Each report from the machine has the
// script's hash, so a step with none never began there.
func (st *storedSetup) userNeverBegan(now time.Time) bool {
	if !st.UserAsked || st.UserPull || st.userAfterProjects() {
		return false
	}
	user := st.step(wire.MachineSetupStepIDUser)
	if user == nil || user.Hash != "" || user.State != wire.MachineSetupStateWaiting && user.State != wire.MachineSetupStateNeedsYou {
		return false
	}
	asked := st.UserAskedAt
	if asked == nil {
		if compare := st.step(wire.MachineSetupStepIDCompare); compare != nil {
			asked = compare.Ended
		}
	}
	return asked != nil && now.Sub(*asked) >= userSendPatience
}

// userFailed is machine/setupWork's userFailed (#7546, gate 1 of #7151, section 1, "Failure"):
// Your set-up came before the projects and failed, so they, sign-in and smoke do not start. Run
// Again, Send Set-up or Try Again runs it again, and the host asks again then.
func (st *storedSetup) userFailed() bool {
	if st.userAfterProjects() {
		return false
	}
	user := st.step(wire.MachineSetupStepIDUser)
	return user != nil && user.State == wire.MachineSetupStateFailed
}

// madeNext is machine/setupWork's from for a machine that no pool made (#7559): Your set-up is
// done, after a failure or not, and the projects step it held has not begun. The installer that
// waited for it may be gone (a reboot during a long failure of Your set-up), so the host runs
// steps 6 to 8 itself when it can take the installer lock. A failed step waits for Try Again.
func (st *storedSetup) madeNext() *wire.MachineSetupStepID {
	if st.claimed() || st.ScriptOnly || st.UserLate || st.failed() {
		return nil
	}
	user, projects := st.step(wire.MachineSetupStepIDUser), st.step(wire.MachineSetupStepIDProjects)
	if user == nil || user.State != wire.MachineSetupStateDone || projects == nil || projects.State != wire.MachineSetupStateWaiting {
		return nil
	}
	id := wire.MachineSetupStepIDProjects
	return &id
}

// notStartedWords are what a step that waits for a failed Your set-up says (#7546).
const notStartedWords = "Not started: Your set-up failed. It starts when Run Again or Send Set-up runs setup.sh well."

// waitsOn says that step id waits for step on, itself or by a step it waits for.
func (st *storedSetup) waitsOn(id, on wire.MachineSetupStepID) bool {
	for _, w := range st.waits(id) {
		if w == on || st.waitsOn(w, on) {
			return true
		}
	}
	return false
}

// sayNotStarted gives each waiting step that waits for Your set-up notStartedWords while it has
// failed, and takes them away when it runs again (#7546).
func (st *storedSetup) sayNotStarted() {
	failed := st.userFailed()
	for i := range st.Steps {
		s := &st.Steps[i]
		if s.State != wire.MachineSetupStateWaiting || !st.waitsOn(s.ID, wire.MachineSetupStepIDUser) {
			continue
		}
		switch {
		case failed:
			s.Detail = notStartedWords
		case s.Detail == notStartedWords:
			s.Detail = ""
		}
	}
}

// waits is what step id waits for in this set-up: the steps of waitsFor that it has.
func (st *storedSetup) waits(id wire.MachineSetupStepID) []wire.MachineSetupStepID {
	return slices.DeleteFunc(st.waitsFor(id), func(w wire.MachineSetupStepID) bool { return st.index(w) < 0 })
}

// add puts a step that this set-up does not have yet in its place, waiting. It refuses one that
// a step already begun waits for: it came too late to run first. Your set-up can come at any time
// (Send Set-up): one that comes after the projects began goes after them.
func (st *storedSetup) add(id wire.MachineSetupStepID) error {
	if id == wire.MachineSetupStepIDUser {
		if projects := st.step(wire.MachineSetupStepIDProjects); projects != nil && projects.State != wire.MachineSetupStateWaiting {
			st.UserLate = true
		}
	}
	for j := range st.Steps {
		s := &st.Steps[j]
		if s.State != wire.MachineSetupStateWaiting && slices.Contains(st.waitsFor(s.ID), id) {
			return fail(invalidParams, "Step %s cannot begin after step %s has.", id, s.ID)
		}
	}
	at := slices.Index(setupOrder, id)
	if id == wire.MachineSetupStepIDUser && st.userAfterProjects() {
		// A late script runs after the projects that already began.
		at = slices.Index(setupOrder, wire.MachineSetupStepIDProjects)
	}
	i := slices.IndexFunc(st.Steps, func(s storedSetupStep) bool { return slices.Index(setupOrder, s.ID) > at })
	if i < 0 {
		i = len(st.Steps)
	}
	st.Steps = slices.Insert(st.Steps, i, storedSetupStep{ID: id, State: wire.MachineSetupStateWaiting})
	st.Ready = nil
	return nil
}

// readable says that a kept set-up is one this build reads: each step once and known, and the
// eight that every set-up has (#7167). A record from before it, of the eight, is one.
func (st *storedSetup) readable() bool {
	seen := map[wire.MachineSetupStepID]bool{}
	for i := range st.Steps {
		s := &st.Steps[i]
		if !knownStep(s.ID) || seen[s.ID] {
			return false
		}
		seen[s.ID] = true
	}
	if st.ScriptOnly {
		return len(st.Steps) > 0
	}
	for _, id := range setupSteps {
		if !seen[id] {
			return false
		}
	}
	return true
}

func machineSetupKey(host string) string {
	return machineSetupPrefix + strings.ToLower(host) + ".json"
}

func newStoredSetup(now time.Time) *storedSetup {
	out := &storedSetup{Started: now}
	for _, id := range setupSteps {
		out.Steps = append(out.Steps, storedSetupStep{ID: id, State: wire.MachineSetupStateWaiting})
	}
	return out
}

// canStart says whether step id may begin or end now: every step it waits for is done.
func (st *storedSetup) canStart(id wire.MachineSetupStepID) bool {
	for _, w := range st.waits(id) {
		if st.step(w).State != wire.MachineSetupStateDone {
			return false
		}
	}
	return true
}

// allDone says that every step is done.
func (st *storedSetup) allDone() bool {
	done := true
	for i := range st.Steps {
		step := &st.Steps[i]
		done = machinestate.ReadyAfterStep(done, string(step.State))
		if !done {
			break
		}
	}
	return done
}

// failedStep is the first step that failed, or nil.
func (st *storedSetup) failedStep() *storedSetupStep {
	for i := range st.Steps {
		if st.Steps[i].State == wire.MachineSetupStateFailed {
			return &st.Steps[i]
		}
	}
	return nil
}

// failedBesides says that a step other than id failed.
func (st *storedSetup) failedBesides(id wire.MachineSetupStepID) bool {
	return slices.ContainsFunc(st.Steps, func(s storedSetupStep) bool { return s.ID != id && s.State == wire.MachineSetupStateFailed })
}

func (st *storedSetup) failed() bool {
	for i := range st.Steps {
		s := &st.Steps[i]
		if s.State == wire.MachineSetupStateFailed {
			return true
		}
	}
	return false
}

// report applies one step's report at now and returns the duration of a step that is done.
func (st *storedSetup) report(r wire.MachineSetupReport, now time.Time) (time.Duration, bool, error) { //nolint:gocritic // hugeParam: it changes its own copy
	if !knownStep(r.Step) {
		return 0, false, fail(invalidParams, "There is no set-up step %q.", r.Step)
	}
	if st.index(r.Step) < 0 {
		if err := st.add(r.Step); err != nil {
			return 0, false, err
		}
	}
	i := st.index(r.Step)
	if r.Step == wire.MachineSetupStepIDCompare && r.State == wire.MachineSetupStateDone && st.Expect != "" {
		r = st.compared(r)
	}
	step := &st.Steps[i]
	if step.Retry && !st.canStart(r.Step) {
		// A report from the earlier run must not block the host's queue while
		// this step waits for a prerequisite to run again.
		return 0, false, nil
	}
	if !st.acceptAttempt(step, &r) {
		return 0, false, nil
	}
	// A report that changes nothing (a refused one is not written) is still word from the host.
	step.Heard = new(now)
	detail, problem := deref(r.Detail), deref(r.Error)
	if step.State == r.State {
		step.mark(&r)
		// Said again, as a progress line. One with no words (the host says steps 1 and 2 are
		// done when it has joined) keeps the words the step has.
		if r.Detail != nil || r.Error != nil {
			step.Detail = detail
			step.Error = problem
		}
		return 0, false, nil
	}
	if step.runsAgain(&r, now, detail, problem) {
		step.mark(&r)
		st.sayNotStarted()
		return 0, false, nil
	}
	if step.State == wire.MachineSetupStateDone {
		return 0, false, fail(invalidParams, "Step %s is done already.", r.Step)
	}
	switch r.State {
	case wire.MachineSetupStateWaiting:
		if r.Attempt == nil {
			return 0, false, fail(invalidParams, "A step is made to wait again by Try Again.")
		}
	case wire.MachineSetupStateFailed:
		// It stops the run: a step that never began has its start at the failure.
	case wire.MachineSetupStateRunning, wire.MachineSetupStateNeedsYou, wire.MachineSetupStateDone:
		fallthrough
	default:
		// A step that runs beside one that failed still says that it ended (#7167): it is the
		// steps that had not begun that wait for Try Again.
		// Your set-up runs on the host (#7155): its failure stops only the steps that wait for it.
		ended := r.State == wire.MachineSetupStateDone && step.State != wire.MachineSetupStateWaiting
		if r.Attempt == nil && st.failedBesides(wire.MachineSetupStepIDUser) && !ended || !st.canStart(r.Step) {
			return 0, false, fail(invalidParams, "Step %s cannot be %s before the steps ahead of it are done.", r.Step, r.State)
		}
	}
	step.mark(&r)
	took, finished, ended := step.transition(r.State, detail, problem, now)
	if ended {
		// A retry asked while this attempt ran is still to run when the attempt fails (#9083).
		step.Retry = step.Retry && r.State == wire.MachineSetupStateFailed && step.RetryKept
		step.RetryKept = false
	}
	if r.State == wire.MachineSetupStateDone {
		st.endWarned(now)
	}
	if r.Step == wire.MachineSetupStepIDUser {
		st.sayNotStarted()
	}
	if st.allDone() {
		t := now
		st.Ready = &t
	}
	return took, finished, nil
}

func (step *storedSetupStep) transition(state wire.MachineSetupState, detail, problem string, now time.Time) (time.Duration, bool, bool) {
	next, ended, done := machinestate.Transition(string(state))
	if step.Started == nil {
		t := now
		step.Started = &t
	}
	step.State, step.Detail, step.Error = wire.MachineSetupState(next), detail, problem
	var took time.Duration
	finished := false
	if ended {
		t := now
		step.Ended = &t
		if done {
			took, finished = now.Sub(*step.Started), true
		}
	} else {
		step.Ended = nil
	}
	return took, finished, ended
}

// acceptAttempt keeps a replay from moving a finished step backwards.
func (st *storedSetup) acceptAttempt(step *storedSetupStep, r *wire.MachineSetupReport) bool {
	// A retry time comes from the host during an active attempt. Let numbered
	// reports resume that attempt, and still reject reports from older attempts.
	queuedRetry := step.Retry && (step.NextAttemptAt == nil || r.Attempt == nil)
	accept, reset, attempt := machinestate.AcceptAttempt(step.Attempt, deref(r.Attempt), r.Attempt != nil,
		string(step.State), queuedRetry, step.RetryNow)
	if !accept {
		return false
	}
	if reset {
		*step = storedSetupStep{ID: step.ID, Retry: step.Retry, FromPool: step.FromPool, Attempt: attempt, State: wire.MachineSetupStateWaiting}
		if r.Step != wire.MachineSetupStepIDUser {
			st.Ready = nil
		}
	}
	step.Attempt = attempt
	return true
}

// mark takes what a report says of the step beside its state: from a pool, the script's hash and
// a warning, or the time of a scheduled retry.
func (step *storedSetupStep) mark(r *wire.MachineSetupReport) {
	if r.State != wire.MachineSetupStateWaiting || r.NextAttemptAt == nil ||
		step.NextAttemptAt == nil || wire.DateOf(*step.NextAttemptAt) != *r.NextAttemptAt {
		step.RetryNow = false
	}
	step.NextAttemptAt = nil
	if r.State == wire.MachineSetupStateWaiting && r.NextAttemptAt != nil {
		step.NextAttemptAt = new(r.NextAttemptAt.Time())
	}
	if r.FromPool != nil && *r.FromPool {
		step.FromPool = true
	}
	if r.Hash != nil {
		step.Hash = *r.Hash
	}
	if r.Warning != nil {
		step.Warning = *r.Warning
	}
}

// runsAgain starts your set-up again when its host says it runs after it ended (#7155): Run
// Again, Send Set-up or Try Again. A set-up that was ready stays ready while it runs.
func (step *storedSetupStep) runsAgain(r *wire.MachineSetupReport, now time.Time, detail, problem string) bool {
	if r.Step != wire.MachineSetupStepIDUser || r.State != wire.MachineSetupStateRunning ||
		step.State != wire.MachineSetupStateDone && step.State != wire.MachineSetupStateFailed {
		return false
	}
	t := now
	step.State, step.Started, step.Ended, step.Detail, step.Error = r.State, &t, nil, detail, problem
	return true
}

// endWarned ends each waiting step that the control plane said with a warning, as soon as the
// steps it waits for are done: a Root set-up that the provider cannot run, or with no lock
// (#7154). Nothing on the machine says it, because root.sh never runs there.
func (st *storedSetup) endWarned(now time.Time) {
	for i := range st.Steps {
		s := &st.Steps[i]
		if s.State == wire.MachineSetupStateWaiting && s.Warning && st.canStart(s.ID) && !st.failed() {
			t := now
			s.State, s.Started, s.Ended, s.NextAttemptAt = wire.MachineSetupStateDone, &t, &t, nil
		}
	}
}

// compared is a done compare step as the control plane judges it (#5359): the digits the
// host shows against the ones it made. They differ, or the host showed none: the machine is
// not the one that was made, so the step fails, and the machine is kept for the person to see.
func (st *storedSetup) compared(r wire.MachineSetupReport) wire.MachineSetupReport { //nolint:gocritic // hugeParam: it changes its own copy
	shown := deref(r.Code)
	if shown == st.Expect {
		detail := "Both show " + shown
		r.Detail = &detail
		return r
	}
	problem := "The machine that joined shows the digits " + shown + ", not " + st.Expect + ", so it is not the one that was made. It is stopped and kept: look at it, then delete it."
	if shown == "" {
		problem = "The machine that joined showed no digits to compare with " + st.Expect + ", so it is not known to be the one that was made. It is stopped and kept: look at it, then delete it."
	}
	r.State, r.Error = wire.MachineSetupStateFailed, &problem
	return r
}

// madeMachineJoined is a machine the control plane made, as it enrols: steps 1 and 2 are done
// (step 1 is, by now, when the control plane that made it went away before it said so), and
// the digits it must show at step 4 are kept. It makes the set-up when there is none.
func (s *Service) madeMachineJoined(ctx context.Context, host, digits string) {
	var took time.Duration
	var finished bool
	_, err := s.changeMachineSetup(ctx, host, true, func(st *storedSetup) error {
		st.Expect = digits
		now := time.Now()
		for _, id := range []wire.MachineSetupStepID{wire.MachineSetupStepIDCreate, wire.MachineSetupStepIDJoin} {
			step := st.step(id)
			if step.State == wire.MachineSetupStateDone {
				continue
			}
			detail := "Joined the control plane"
			if id == wire.MachineSetupStepIDCreate {
				detail = "Made"
			}
			// A failed step (the wait for it ran out) is done after all: it joined.
			if step.State == wire.MachineSetupStateFailed {
				step.State, step.Error = wire.MachineSetupStateRunning, ""
			}
			d, done, err := st.report(wire.MachineSetupReport{Step: id, State: wire.MachineSetupStateDone, Detail: &detail}, now)
			if err != nil {
				return err
			}
			if id == wire.MachineSetupStepIDJoin {
				took, finished = d, done
			}
		}
		return nil
	})
	if err != nil {
		s.log("machine " + host + ": its set-up could not be kept as it joined: " + err.Error())
		return
	}
	if finished {
		s.noteSetupTime(ctx, wire.MachineSetupStepIDJoin, took)
	}
	s.setupChanged(ctx, host)
}

// madeStep is the providers' SetupStep hook (#5765): a step of a machine the control plane is
// making (1, create machine, and 2 until it joins), before the machine is a host.
func (s *Service) madeStep(host string, report wire.MachineSetupReport) { //nolint:gocritic // hugeParam: used as a func value, whose type fixes the signature
	if err := s.setupStep(context.Background(), host, report); err != nil {
		s.log("machine " + host + ": set-up step " + string(report.Step) + " could not be kept: " + err.Error())
	}
}

// validateMachineProjects checks a provider request before it creates a machine or a join code.
func (s *Service) validateMachineProjects(person string, projects []string) error {
	if len(projects) == 0 {
		return &providers.Failure{Code: providers.CodeInvalidParams, Message: "Choose at least one project to pull."}
	}
	if len(projects) > 100 {
		return &providers.Failure{Code: providers.CodeInvalidParams, Message: "Choose at most 100 projects to pull."}
	}
	for _, id := range projects {
		if repository := s.setupRepository(person, id); repository.Problem != nil {
			return fmt.Errorf("%s", *repository.Problem)
		}
	}
	return nil
}

// keepProjectPulls records the work before the provider can start the new host.
func (s *Service) keepProjectPulls(host, person string, projects, clones []string) error {
	for _, id := range projects {
		p := s.records.Project(id)
		if p == nil || p.Owner != person || p.IsRemoved() {
			return fmt.Errorf("%s is not a project of yours", id)
		}
	}
	_, err := s.changeMachineSetup(context.Background(), host, true, func(st *storedSetup) error {
		st.ProjectIDs, st.Clones = projects, clones
		return nil
	})
	return err
}

// keepJoinWait stores the workspace and the join deadline on the machine's set-up.
func (s *Service) keepJoinWait(wait providers.JoinWait) { //nolint:gocritic // hugeParam: a closure or goroutine keeps its copy
	_, err := s.changeMachineSetup(context.Background(), wait.Host, true, func(st *storedSetup) error {
		if st.PendingJoin != nil && st.Workspace != "" && (st.Provider != wait.Provider || st.Workspace != wait.Workspace) {
			return fail(invalidParams, "The pending setup already belongs to a different workspace.")
		}
		st.Provider, st.Workspace = wait.Provider, wait.Workspace
		st.JoinName = wait.Name
		if wait.InstallFirst && !st.InstallFirst {
			st.installFirst()
		}
		if !wait.Deadline.IsZero() {
			st.JoinDeadline = &wait.Deadline
		}
		return nil
	})
	if err != nil {
		s.log("machine " + wait.Host + ": the workspace it was made as could not be kept: " + err.Error())
	}
}

func (s *Service) joinWaits() []providers.JoinWait {
	ctx := context.Background()
	keys, err := s.cfg.Store.List(ctx, machineSetupPrefix)
	if err != nil {
		s.log("machine set-up: join deadlines could not be read: " + err.Error())
		return nil
	}
	var waits []providers.JoinWait
	for _, key := range keys {
		host := strings.TrimSuffix(strings.TrimPrefix(key.Key, machineSetupPrefix), ".json")
		st, _, err := s.readMachineSetup(ctx, host)
		if err != nil || st == nil || st.JoinDeadline == nil || st.JoinName == "" {
			continue
		}
		join := st.step(wire.MachineSetupStepIDJoin)
		if join != nil && (join.State == wire.MachineSetupStateWaiting || join.State == wire.MachineSetupStateRunning) {
			deadline := *st.JoinDeadline
			if p := st.PendingJoin; p != nil && p.Attempt > 1 && !p.DeliveryDeadline.IsZero() {
				// The marker worker owns later deadlines.
				waits = append(waits, providers.JoinWait{Host: host, Name: st.JoinName,
					Provider: st.Provider, Workspace: st.Workspace, Failure: "Waiting for the new join code"})
				continue
			}
			waits = append(waits, providers.JoinWait{Host: host, Name: st.JoinName,
				Provider: st.Provider, Workspace: st.Workspace, Deadline: deadline, Tracked: st.PendingJoin != nil,
				InstallFirst: st.InstallFirst})
		} else if join != nil && join.State == wire.MachineSetupStateFailed {
			waits = append(waits, providers.JoinWait{Host: host, Name: st.JoinName,
				Provider: st.Provider, Workspace: st.Workspace, Failure: join.Error})
		}
	}
	return waits
}

// madeWorkspace is the workspace a made machine was made as (madeFor), or nil.
func (s *Service) madeWorkspace(ctx context.Context, host string) *codeWorkspace {
	stored, _, err := s.readMachineSetup(ctx, host)
	if err != nil || stored == nil || stored.Provider == "" || stored.Workspace == "" {
		return nil
	}
	return &codeWorkspace{Provider: stored.Provider, Workspace: stored.Workspace}
}

// retry queues the selected step and its dependents. With no selection, preserve Try Again.
func (st *storedSetup) retry(selected ...wire.MachineSetupStepID) bool {
	chosen := st.failedStep()
	if len(selected) != 0 {
		chosen = st.step(selected[0])
	}
	if chosen == nil {
		return false
	}
	st.TargetedRetry = len(selected) != 0
	id := chosen.ID
	chosenIndex := st.index(id)
	for i := range st.Steps {
		step := &st.Steps[i]
		chosen := step.ID == id
		targeted := st.TargetedRetry
		waitsOnChosen := !chosen && targeted && st.waitsOn(step.ID, id)
		if !machinestate.RetryTouches(chosen, targeted, waitsOnChosen, i >= chosenIndex,
			step.Warning && step.State == wire.MachineSetupStateDone) {
			continue
		}
		if waitsOnChosen && signInWaits(step) {
			// Keep the cards until the host runs sign-in again after the earlier retry.
			step.Retry, step.RetryKept = true, true
			continue
		}
		reset, retry, wake := machinestate.RetryStep(chosen, step.NextAttemptAt != nil, signInWaits(step),
			step.ID != wire.MachineSetupStepIDUser || step.Hash != "")
		if !reset {
			// Wake an attempt that is waiting to run. Keep a sign-in wait's reports and cards
			// until the installer leaves the wait (#9006).
			step.Retry, step.RetryKept = retry, signInWaits(step)
			step.RetryNow = step.RetryNow || wake
			continue
		}
		*step = storedSetupStep{ID: step.ID, State: wire.MachineSetupStateWaiting,
			Attempt: step.Attempt, FromPool: step.FromPool, Hash: step.Hash, Retry: retry}
	}
	st.Ready = nil
	return true
}

// signInWaits says the sign-in step is in its wait for keys or for the person.
func signInWaits(step *storedSetupStep) bool {
	return step.ID == wire.MachineSetupStepIDSignIn &&
		(step.State == wire.MachineSetupStateRunning || step.State == wire.MachineSetupStateNeedsYou)
}

// retryNext returns the next step the host must run. Leave the request in the store until
// the host reports how it ended, so it can pick it up after a disconnect or restart.
func (st *storedSetup) retryNext() *wire.MachineSetupStepID {
	if st == nil || !machinestate.RetryAllowed(st.TargetedRetry, st.failed()) {
		return nil
	}
	for i := range st.Steps {
		step := &st.Steps[i]
		if !machinestate.RetryCandidate(step.Retry, string(step.State), step.NextAttemptAt != nil, step.RetryNow) {
			continue
		}
		if st.canStart(step.ID) {
			return new(step.ID)
		}
	}
	return nil
}

// medianOf is the middle of ds, or zero for none.
func medianOf(ds []float64) time.Duration {
	if len(ds) == 0 {
		return 0
	}
	sorted := append([]float64(nil), ds...)
	sort.Float64s(sorted)
	return time.Duration(sorted[len(sorted)/2] * float64(time.Second))
}

// wire is the set-up as clients see it at now, with a running step marked slower when it is
// past 3 times its median (at least 2 minutes).
func (st *storedSetup) wire(now time.Time, times map[wire.MachineSetupStepID][]float64) *wire.MachineSetup {
	out := &wire.MachineSetup{StartedAt: wire.DateOf(st.Started), Steps: []wire.MachineSetupStep{}, Aws: st.AWS}
	if st.Ready != nil {
		out.ReadyAt = optional(wire.DateOf(*st.Ready))
	}
	retry := st.retryNext()
	for i := range st.Steps {
		s := &st.Steps[i]
		row := wire.MachineSetupStep{ID: s.ID, State: s.State, Detail: optional(s.Detail), Error: optional(s.Error), FromPool: optional(s.FromPool),
			Hash: optional(s.Hash), Warning: optional(s.Warning), Reason: optional(s.Reason), Skipped: optional(s.Skipped)}
		if s.Started != nil {
			row.StartedAt = optional(wire.DateOf(*s.Started))
		}
		if s.State == wire.MachineSetupStateWaiting && s.NextAttemptAt != nil {
			row.NextAttemptAt = new(wire.DateOf(*s.NextAttemptAt))
		}
		if s.State == wire.MachineSetupStateWaiting && retry != nil && *retry == s.ID {
			row.RetryQueued = new(true)
		}
		if s.Ended != nil {
			row.EndedAt = optional(wire.DateOf(*s.Ended))
		}
		if s.State == wire.MachineSetupStateRunning && s.Started != nil {
			limit := slowFactor * medianOf(times[s.ID])
			if limit < slowFloor {
				limit = slowFloor
			}
			// With no past runs there is no median to be slower than.
			if len(times[s.ID]) > 0 && now.Sub(*s.Started) > limit {
				row.Slower = optional(true)
			}
		}
		out.Steps = append(out.Steps, row)
	}
	return out
}

func (s *Service) readMachineSetup(ctx context.Context, host string) (*storedSetup, string, error) {
	object, err := s.cfg.Store.Get(ctx, machineSetupKey(host))
	if err != nil || object == nil {
		return nil, "", err
	}
	var stored storedSetup
	decoded := json.Unmarshal(object.Data, &stored) == nil
	if !decoded || !stored.readable() {
		return nil, object.ETag, nil
	}
	return &stored, object.ETag, nil
}

// changeMachineSetup reads a machine's set-up (made now when it has none and create is true),
// changes it and writes it, again once when another write came between.
func (s *Service) changeMachineSetup(ctx context.Context, host string, create bool, change func(*storedSetup) error) (*storedSetup, error) {
	for try := 0; ; try++ {
		stored, tag, err := s.readMachineSetup(ctx, host)
		if err != nil {
			return nil, err
		}
		when := store.Absent
		if tag != "" {
			when = store.Matching(tag)
		}
		if stored == nil {
			if !create {
				return nil, nil
			}
			stored = newStoredSetup(time.Now())
			if scriptOnly, _ := ctx.Value(scriptOnlyKey{}).(bool); scriptOnly {
				stored.Steps, stored.ScriptOnly = nil, true
			}
		}
		if err := change(stored); err != nil {
			return nil, err
		}
		for i := range stored.Steps {
			step := &stored.Steps[i]
			step.Detail, step.Error = cutWords(step.Detail), cutWords(step.Error)
		}
		data, err := json.Marshal(stored)
		if err != nil {
			return nil, err
		}
		if len(data) > machineSetupMost {
			return nil, fail(invalidParams, "A machine's set-up is %d KiB at most.", machineSetupMost>>10)
		}
		if _, err = s.cfg.Store.Put(ctx, machineSetupKey(host), data, when); err == nil {
			return stored, nil
		}
		if !isConflict(err) || try > 0 {
			return nil, err
		}
	}
}

// cutWords is a step's words, at most setupWordsMost of them.
func cutWords(words string) string {
	if len(words) <= setupWordsMost {
		return words
	}
	return strings.ToValidUTF8(words[:setupWordsMost-len("…")], "") + "…"
}

// stuckSince is when step last said something, while it is stuck (#9034): it runs, its machine
// has been online for stuckPatience, and it said nothing in that time. online and up say whether
// the machine is online now and since when; known is false when this replica has no state for
// it (another holds it), and the silence counts from the last report alone. Create and join
// have their own deadline (JoinDeadline), and sign-in waits for keys or the person.
func (step *storedSetupStep) stuckSince(now time.Time, known, online bool, up time.Time) *time.Time {
	if step.State != wire.MachineSetupStateRunning || step.Started == nil || known && !online {
		return nil
	}
	switch step.ID {
	case wire.MachineSetupStepIDCreate, wire.MachineSetupStepIDJoin, wire.MachineSetupStepIDSignIn:
		return nil
	case wire.MachineSetupStepIDInstall, wire.MachineSetupStepIDCompare, wire.MachineSetupStepIDRuntimes,
		wire.MachineSetupStepIDProjects, wire.MachineSetupStepIDSmoke, wire.MachineSetupStepIDRoot, wire.MachineSetupStepIDUser:
	}
	heard := *step.Started
	if step.Heard != nil && step.Heard.After(heard) {
		heard = *step.Heard
	}
	quiet := heard
	if known && up.After(quiet) {
		// A restart: the host had no chance to say anything while it was away.
		quiet = up
	}
	if now.Sub(quiet) < stuckPatience {
		return nil
	}
	return &heard
}

// stuckStep is the first step of this set-up that is stuck at now, or nil.
func (st *storedSetup) stuckStep(now time.Time, known, online bool, up time.Time) *storedSetupStep {
	for i := range st.Steps {
		if st.Steps[i].stuckSince(now, known, online, up) != nil {
			return &st.Steps[i]
		}
	}
	return nil
}

// markStuck marks each stuck step of out, the wire of this set-up (#9034).
func (st *storedSetup) markStuck(out *wire.MachineSetup, now time.Time, known, online bool, up time.Time) {
	for i := range st.Steps {
		step := &st.Steps[i]
		if since := step.stuckSince(now, known, online, up); since != nil && i < len(out.Steps) && out.Steps[i].ID == step.ID {
			out.Steps[i].StuckSince = new(wire.DateOf(*since))
		}
	}
}

// hostUp is whether this replica knows host's state, whether it is online, and since when.
func (s *Service) hostUp(host string) (known, online bool, up time.Time) {
	if s.router == nil {
		return false, false, time.Time{}
	}
	state, ok := s.router.State(host)
	return ok, ok && state.online(), state.Since
}

// ended says the set-up is ready or failed, so nothing runs it until Try Again or a claim.
func (st *storedSetup) ended() bool { return st.Ready != nil || st.failed() }

// changed is the last time that the set-up says: a step began or ended, or it was ready.
func (st *storedSetup) changed() time.Time {
	last := st.Started
	for i := range st.Steps {
		step := &st.Steps[i]
		for _, at := range []*time.Time{step.Started, step.Ended} {
			if at != nil && at.After(last) {
				last = *at
			}
		}
	}
	if st.Ready != nil && st.Ready.After(last) {
		last = *st.Ready
	}
	return last
}

// sweepMachineSetups deletes, at most most, the set-ups that ended endedSetupKept ago, and
// those of machines that are gone (#6968). full says it stopped at most.
func sweepMachineSetups(ctx context.Context, rs *records.Records, now time.Time, most int) (int, bool, error) {
	return sweepMachineObjects(ctx, rs, machineSetupPrefix, most, func(object *store.Object, gone bool) ([]byte, bool) {
		var stored storedSetup
		if json.Unmarshal(object.Data, &stored) != nil || len(stored.Steps) == 0 {
			return nil, gone
		}
		quiet := now.Sub(stored.changed())
		return nil, gone && quiet >= unjoinedSetupKept || stored.ended() && quiet >= endedSetupKept
	})
}

// sweepMachineObjects goes over the objects of one a machine under prefix. sweep says of each,
// with whether its machine has no record in the store, to delete it or what to write in its
// place (nil for neither). full says it stopped at most.
func sweepMachineObjects(ctx context.Context, rs *records.Records, prefix string, most int,
	sweep func(object *store.Object, gone bool) (write []byte, remove bool)) (swept int, full bool, err error) {
	s := rs.Store
	keys, err := s.List(ctx, prefix)
	if err != nil || len(keys) == 0 {
		return 0, false, err
	}
	// From the store and not only from these records, as a machine can have joined at another
	// copy. A removed one's tombstone counts until it goes. An object's name is in lower case.
	machines, err := s.List(ctx, records.MachinesPrefix)
	if err != nil {
		return 0, false, err
	}
	known := map[string]bool{}
	for _, k := range machines {
		known[strings.ToLower(strings.TrimPrefix(k.Key, records.MachinesPrefix))] = true
	}
	hosts := rs.Hosts()
	for i := range hosts {
		h := &hosts[i]
		known[strings.ToLower(h.ID)+".json"] = true
	}
	for _, k := range keys {
		if swept >= most {
			return swept, true, nil
		}
		object, err := s.Get(ctx, k.Key)
		if err != nil {
			return swept, false, err
		}
		if object == nil {
			continue
		}
		write, remove := sweep(object, !known[strings.TrimPrefix(k.Key, prefix)])
		switch {
		case remove:
			err = s.Delete(ctx, k.Key)
		case write != nil:
			_, err = s.Put(ctx, k.Key, write, store.Matching(object.ETag))
		default:
			continue
		}
		// Another write came between: it is looked at again in the next hour.
		if err != nil && !isConflict(err) {
			return swept, false, err
		}
		swept++
	}
	return swept, false, nil
}

// BeginSetup starts a machine's set-up, its eight steps waiting. It does nothing when the
// machine has one already.
func (s *Service) BeginSetup(ctx context.Context, host string) error {
	_, err := s.changeMachineSetup(ctx, host, true, func(*storedSetup) error { return nil })
	if err == nil {
		s.setupChanged(ctx, host)
	}
	return err
}

// scriptOnlyKey marks a change of a set-up that, made now, has only the steps its host says.
type scriptOnlyKey struct{}

// setupStep is machine/setupStep: a step the installer on the machine says. A machine whose
// person pasted the installer has no set-up yet: its first report makes one. Your set-up or root
// set-up said first, by a machine that no installer set up, makes one of those steps alone (#7155).
func (s *Service) setupStep(ctx context.Context, host string, report wire.MachineSetupReport) error { //nolint:gocritic // hugeParam: a closure or goroutine keeps its copy
	if report.Step == wire.MachineSetupStepIDUser || report.Step == wire.MachineSetupStepIDRoot {
		ctx = context.WithValue(ctx, scriptOnlyKey{}, true)
	}
	var took time.Duration
	var finished bool
	_, err := s.changeMachineSetup(ctx, host, true, func(st *storedSetup) (err error) {
		if report.Step == wire.MachineSetupStepIDJoin && st.PendingJoin != nil && st.PendingJoin.Attempt > 1 &&
			s.records.Host(host) == nil {
			return nil
		}
		took, finished, err = st.report(report, time.Now())
		return err
	})
	if err != nil {
		if _, ok := err.(*RPCError); ok {
			return err
		}
		return fail(storeUnavailable, "The machine's set-up could not be kept: %v", err)
	}
	if report.Step == wire.MachineSetupStepIDCompare && !finished {
		// A made machine that did not show its digits (the step failed, also for a report of
		// done with other digits): its request is told to the person now (#8345).
		s.lockJoins.compared(ctx, host)
	}
	if finished {
		s.noteSetupTime(ctx, report.Step, took)
		if report.Step == wire.MachineSetupStepIDCompare && s.madeAndCompared(ctx, host) {
			s.lockJoins.compared(ctx, host)
			// Before the host's projects (#7416): they wait for the answer.
			stored, _, err := s.readMachineSetup(ctx, host)
			if err == nil && stored != nil && !stored.UserAsked && !s.pullsSetupScript(host) {
				s.setupAsked(ctx, host, s.setupWanted(ctx, host))
			}
		}
	}
	s.setupChanged(ctx, host)
	return nil
}

// madeCompare is the compare step of a machine the control plane made (#5359): made is false
// for a machine that came by a code a person pasted, or asked to join, where a person compares.
func (s *Service) madeCompare(ctx context.Context, host string) (made bool, state wire.MachineSetupState) {
	stored, _, err := s.readMachineSetup(ctx, host)
	if err != nil || stored == nil || stored.Expect == "" {
		return false, ""
	}
	if step := stored.step(wire.MachineSetupStepIDCompare); step != nil {
		state = step.State
	}
	return true, state
}

// madeAndCompared says whether host is a machine the control plane made whose compare step
// is done (#5776): it showed the digits made from its join token, so it is the one that was
// made (#5359). A signer adds it to the lock with no person to compare digits again.
func (s *Service) madeAndCompared(ctx context.Context, host string) bool {
	made, state := s.madeCompare(ctx, host)
	return machinestate.MadeAndCompared(made, string(state))
}

// approvedWithoutPerson is the one rule that says a machine joins the lock with no Approve
// from its person (#8345): the control plane made it, and its compare step has not failed. Its
// lock join request is not shown to the person's clients while that step runs, so no client
// shows an "Approve the new machine" card for it. Once the step is done, the request is
// shown marked compared and a signer approves it by itself (#5776); when the step failed, the
// machine is not the one that was made and the person's card shows. Model: tla/MachineLock.tla,
// config MachineLockFixed.
func (s *Service) approvedWithoutPerson(ctx context.Context, host string) bool {
	made, state := s.madeCompare(ctx, host)
	return machinestate.ApprovedWithoutPerson(made, string(state))
}

// retryChoice is the step that Try Again runs and the selection it passes to retry: the step
// selected, else the failed one, else a stuck one (#9034), which runs again as a failed one does.
func (st *storedSetup) retryChoice(selected []wire.MachineSetupStepID, now time.Time, known, online bool, up time.Time) (*storedSetupStep, []wire.MachineSetupStepID, error) {
	if len(selected) != 0 {
		step := st.step(selected[0])
		if step == nil {
			return nil, nil, fail(invalidParams, "This machine has no set-up step %q.", selected[0])
		}
		return step, selected, nil
	}
	if step := st.failedStep(); step != nil {
		return step, nil, nil
	}
	if stuck := st.stuckStep(now, known, online, up); stuck != nil {
		return stuck, []wire.MachineSetupStepID{stuck.ID}, nil
	}
	return nil, nil, fail(invalidParams, "No step of this machine's set-up has failed or is stuck.")
}

// retrySetup is machines/retrySetup.
func (s *Service) retrySetup(ctx context.Context, host string, selected ...wire.MachineSetupStepID) error {
	askAgain := false
	runtimesAgain := false
	known, online, up := s.hostUp(host)
	stored, err := s.changeMachineSetup(ctx, host, false, func(st *storedSetup) error {
		step, chosen, err := st.retryChoice(selected, time.Now(), known, online, up)
		if err != nil {
			return err
		}
		runtimesAgain = step.ID == wire.MachineSetupStepIDRuntimes || slices.Contains(chosen, wire.MachineSetupStepIDRuntimes)
		if (step.ID == wire.MachineSetupStepIDCreate || step.ID == wire.MachineSetupStepIDJoin) &&
			(step.State != wire.MachineSetupStateDone && !step.Retry || s.records.Host(host) == nil) {
			return fail(invalidParams, "This machine must join the control plane before it can run its set-up again.")
		}
		userNeedsScript := step.ID == wire.MachineSetupStepIDUser && step.Hash == ""
		askAgain = userNeedsScript && !st.UserPull
		st.retry(chosen...)
		if userNeedsScript {
			st.UserAskedAt = new(time.Now())
		}
		return nil
	})
	if err != nil {
		if _, ok := err.(*RPCError); ok {
			return err
		}
		return fail(storeUnavailable, "The machine's set-up could not be kept: %v", err)
	}
	if stored == nil {
		return fail(noSuchHost, "This machine has no set-up.")
	}
	// Try Again asks the Macs again, rather than reuse the answer that failed (#9560).
	if runtimesAgain {
		s.setupRuntimesCache.drop(s.ownerOf(host))
	}
	if askAgain {
		s.setupChanged(ctx, host)
		if !s.setupWanted(ctx, host) {
			s.userNotSentAgain(ctx, host)
		}
	}
	s.setupChanged(ctx, host)
	if !s.router.Tell(host, wire.NotifyMachineSetupChanged.Name, wire.Empty{}) && s.mesh != nil {
		// The write is durable. A peer that holds the host can wake it without waiting for its poll.
		notify, cancel := context.WithTimeout(ctx, time.Second)
		defer cancel()
		s.mesh.askHolder(notify, host, wire.NotifyMachineSetupChanged.Name, wire.Empty{})
	}
	return nil
}

// machineSetup is a machine's set-up for its row, or none.
func (s *Service) machineSetup(ctx context.Context, host string) *wire.MachineSetup {
	stored, _, err := s.readMachineSetup(ctx, host)
	if err != nil || stored == nil {
		return nil
	}
	now := time.Now()
	out := stored.wire(now, s.readSetupTimes(ctx, stored))
	known, online, up := s.hostUp(host)
	stored.markStuck(out, now, known, online, up)
	return out
}

// setupChanged tells the clients, as any change of a machine is told.
func (s *Service) setupChanged(ctx context.Context, host string) {
	if s.records.Host(host) == nil {
		// A machine being made has not joined yet (#5765): its row comes with its join.
		return
	}
	var extra map[string]any
	if setup := s.machineSetup(ctx, host); setup != nil {
		extra = map[string]any{"setup": setup}
	}
	s.router.HostChanged(host, extra)
}

// setupWantedPatience is how long the control plane waits for the sender's answer to
// setup/wanted: it answers at once, and sends after.
const setupWantedPatience = 10 * time.Second

// setupWanted asks the machine that carries the provider that made host whether it sends that
// machine the person's setup.sh (#7155, setup/wanted, #7416). It carries no text: the sender
// sends one only with an approval of scope made, which the target takes once.
func (s *Service) setupWanted(ctx context.Context, host string) bool {
	if s.providers == nil {
		return false
	}
	made := s.madeWorkspace(ctx, host)
	if made == nil {
		return false
	}
	sender := s.providers.CarrierOf(made.Provider)
	if sender == "" || sender == host {
		return false
	}
	if h := s.records.Host(sender); h == nil || !wire.Has(hostCapabilities(h), wire.CapHostMachineSetup2) {
		return false
	}
	answer := s.router.Ask(sender, wire.CallSetupWanted.Name, wire.SetupWanted{Host: host}, setupWantedPatience)
	var got wire.SetupWantedAnswer
	switch {
	case answer == nil:
		s.log("machine " + host + ": the machine with its person's scripts is offline, so setup.sh is not sent")
	case len(answer.Error) > 0 || json.Unmarshal(answer.Result, &got) != nil:
		s.log("machine " + host + ": the machine with its person's scripts did not say whether it sends setup.sh")
	}
	return got.Sending
}

// setupAsked keeps the sender's answer (#7416): when it sends setup.sh, Your set-up is in host's
// set-up, waiting, and its projects wait for it.
func (s *Service) setupAsked(ctx context.Context, host string, sending bool) {
	_, err := s.changeMachineSetup(ctx, host, false, func(st *storedSetup) error {
		now := time.Now()
		st.UserAsked, st.UserAskedAt = true, &now
		if sending && st.index(wire.MachineSetupStepIDUser) < 0 {
			return st.add(wire.MachineSetupStepIDUser)
		}
		return nil
	})
	if err != nil {
		s.log("machine " + host + ": its set-up could not say that setup.sh is on its way: " + err.Error())
		return
	}
	s.setupChanged(ctx, host)
}

// errSetupBegun says that Your set-up began on its machine: a send that failed after it does not
// change it.
var errSetupBegun = errors.New("your set-up began")

// setupNotSent is the providers' SetupNotSent hook (#7528): the sender's machines/setupDeliver
// to host failed. Your set-up, when it is in host's set-up and has not begun there, says why: it
// needs you while the sender tries again (host is not in the lock yet, section 3 of #7151), and
// it fails when the sender does not try again, so the person knows to use Send Set-up. A step
// that began on the machine says what the machine says.
func (s *Service) setupNotSent(host, sender string, refusal *providers.Failure, last bool) {
	report := wire.MachineSetupReport{Step: wire.MachineSetupStepIDUser}
	if refusal.Code == wire.FailureNotInLock && !last {
		report.State = wire.MachineSetupStateNeedsYou
		report.Detail = new("Waiting for this machine to be in your lock. A device that can sign must be online.")
	} else {
		report.State = wire.MachineSetupStateFailed
		reason := strings.TrimSuffix(strings.TrimSpace(refusal.Message), ".")
		report.Error = new(sender + " could not send setup.sh: " + reason + ". Use Send Set-up to send it again.")
	}
	ctx := context.Background()
	_, err := s.changeMachineSetup(ctx, host, false, func(st *storedSetup) error {
		user := st.step(wire.MachineSetupStepIDUser)
		if user == nil || user.Hash != "" ||
			user.State != wire.MachineSetupStateWaiting && user.State != wire.MachineSetupStateNeedsYou {
			return errSetupBegun
		}
		_, _, err := st.report(report, time.Now())
		return err
	})
	if errors.Is(err, errSetupBegun) {
		return
	}
	if err != nil {
		s.log("machine " + host + ": its set-up could not say that setup.sh did not come: " + err.Error())
		return
	}
	s.setupChanged(ctx, host)
}

// errUserBegan says that Your set-up is not one that never began: nothing is changed.
var errUserBegan = errors.New("your set-up began or was not asked for")

// endUserNeverBegan fails a Your set-up that never began in userSendPatience (#7544), with words,
// so that the projects and the person do not wait for ever. A setup.sh that comes after still
// runs: its first report starts the step again.
func (s *Service) endUserNeverBegan(ctx context.Context, host string) {
	report := wire.MachineSetupReport{Step: wire.MachineSetupStepIDUser, State: wire.MachineSetupStateFailed,
		Error: new(userNeverBeganWords(s.setupSender(ctx, host)))}
	_, err := s.changeMachineSetup(ctx, host, false, func(st *storedSetup) error {
		now := time.Now()
		if !st.userNeverBegan(now) {
			return errUserBegan
		}
		_, _, err := st.report(report, now)
		return err
	})
	if errors.Is(err, errUserBegan) {
		return
	}
	if err != nil {
		s.log("machine " + host + ": its set-up could not say that setup.sh did not come: " + err.Error())
		return
	}
	s.setupChanged(ctx, host)
}

// userNeverBeganWords are what a Your set-up that never began says, by its sender's name when it
// is known.
func userNeverBeganWords(sender string) string {
	if sender == "" {
		return "setup.sh did not come in 15 minutes. The machine that sends it may be offline, or it could not sign. Use Send Set-up to send it again."
	}
	return "setup.sh did not come from " + sender + " in 15 minutes. " + sender + " may be offline, or it could not sign. Use Send Set-up to send it again."
}

// setupSender is the name of the machine that sends host its setup.sh (setupWanted), or "".
func (s *Service) setupSender(ctx context.Context, host string) string {
	if s.providers == nil {
		return ""
	}
	made := s.madeWorkspace(ctx, host)
	if made == nil {
		return ""
	}
	sender := s.records.Host(s.providers.CarrierOf(made.Provider))
	if sender == nil {
		return ""
	}
	return sender.Name
}

// userNotSentAgain fails Your set-up again when Try Again asked its sender for setup.sh and the
// sender does not send it (#7545): it is offline, has no setup.sh approved for machines as they
// are made, or there is none. A setup.sh that came in the meantime is left as it is.
func (s *Service) userNotSentAgain(ctx context.Context, host string) {
	words := "setup.sh was not sent again. The machine that sends it may be offline, or it has no setup.sh approved for new machines. Use Send Set-up to send it."
	if sender := s.setupSender(ctx, host); sender != "" {
		words = "setup.sh was not sent again: " + sender + " may be offline, or it has no setup.sh approved for new machines. Use Send Set-up to send it."
	}
	report := wire.MachineSetupReport{Step: wire.MachineSetupStepIDUser, State: wire.MachineSetupStateFailed, Error: new(words)}
	_, err := s.changeMachineSetup(ctx, host, false, func(st *storedSetup) error {
		user := st.step(wire.MachineSetupStepIDUser)
		if user == nil || user.Hash != "" || user.State != wire.MachineSetupStateWaiting {
			return errSetupBegun
		}
		_, _, err := st.report(report, time.Now())
		return err
	})
	if err != nil && !errors.Is(err, errSetupBegun) {
		s.log("machine " + host + ": its set-up could not say that setup.sh was not sent again: " + err.Error())
	}
}
