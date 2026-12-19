package controlplane

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// stepIDs is a set-up's steps, by id, in the order it keeps them.
func stepIDs(st *storedSetup) []wire.MachineSetupStepID {
	out := make([]wire.MachineSetupStepID, 0, len(st.Steps))
	for i := range st.Steps {
		s := &st.Steps[i]
		out = append(out, s.ID)
	}
	return out
}

// runSteps makes each step running, then done, and fails the test on a refusal.
func runSteps(t *testing.T, st *storedSetup, now time.Time, ids ...wire.MachineSetupStepID) {
	t.Helper()
	for _, id := range ids {
		for _, state := range []wire.MachineSetupState{wire.MachineSetupStateRunning, wire.MachineSetupStateDone} {
			if _, _, err := st.report(rep(id, state), now); err != nil {
				t.Fatalf("%s %s: %v", id, state, err)
			}
		}
	}
}

// #7167: a set-up kept before root set-up and your set-up, of exactly eight steps, reads as it
// did, and one that this build cannot read is none.
func TestAnEightStepSetUpFromBeforeReadsAsItDid(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	p := startPlane(t, store.NewMemory(), controllink.NewPrivateKey())
	const old = `{"steps":[` +
		`{"id":"create","state":"done","startedAt":"2026-11-01T10:00:00Z","endedAt":"2026-11-01T10:00:30Z","detail":"Made"},` +
		`{"id":"join","state":"done","startedAt":"2026-11-01T10:00:30Z","endedAt":"2026-11-01T10:01:00Z"},` +
		`{"id":"install","state":"done","startedAt":"2026-11-01T10:01:00Z","endedAt":"2026-11-01T10:02:00Z"},` +
		`{"id":"compare","state":"done","startedAt":"2026-11-01T10:02:00Z","endedAt":"2026-11-01T10:02:01Z","detail":"Both show 123456"},` +
		`{"id":"runtimes","state":"done","startedAt":"2026-11-01T10:02:01Z","endedAt":"2026-11-01T10:03:00Z"},` +
		`{"id":"projects","state":"running","startedAt":"2026-11-01T10:02:01Z","detail":"app"},` +
		`{"id":"signIn","state":"waiting"},{"id":"smoke","state":"waiting"}],` +
		`"startedAt":"2026-11-01T10:00:00Z","expectedCode":"123456"}`
	put := func(host, data string) {
		t.Helper()
		if _, err := p.s.cfg.Store.Put(ctx, machineSetupKey(host), []byte(data), store.Absent); err != nil {
			t.Fatal(err)
		}
	}
	put("old", old)
	stored, _, err := p.s.readMachineSetup(ctx, "old")
	if err != nil || stored == nil {
		t.Fatalf("an eight-step set-up from before does not read: %v", err)
	}
	if !slices.Equal(stepIDs(stored), setupSteps) || stored.Expect != "123456" || stored.Steps[5].Detail != "app" {
		t.Fatalf("%+v", stored)
	}
	// It goes on as it did: the projects end, then sign-in and smoke, and it is ready.
	now := time.Now()
	if _, _, err := stored.report(rep(wire.MachineSetupStepIDProjects, wire.MachineSetupStateDone), now); err != nil {
		t.Fatal(err)
	}
	runSteps(t, stored, now, wire.MachineSetupStepIDSignIn, wire.MachineSetupStepIDSmoke)
	if stored.Ready == nil || len(stored.Steps) != 8 {
		t.Fatalf("not ready: %+v", stored)
	}
	// Written again, it is the record it was, with the steps it had.
	data, err := json.Marshal(stored)
	if err != nil {
		t.Fatal(err)
	}
	var again storedSetup
	if err := json.Unmarshal(data, &again); err != nil || !again.readable() || !slices.Equal(stepIDs(&again), setupSteps) {
		t.Fatalf("%v %s", err, data)
	}

	for name, data := range map[string]string{
		"unknown": `{"steps":[{"id":"create","state":"done"},{"id":"later","state":"waiting"}],"startedAt":"2026-11-01T10:00:00Z"}`,
		"twice":   `{"steps":[{"id":"create","state":"done"},{"id":"create","state":"done"}],"startedAt":"2026-11-01T10:00:00Z"}`,
		"short":   `{"steps":[{"id":"create","state":"done"},{"id":"join","state":"done"}],"startedAt":"2026-11-01T10:00:00Z"}`,
		"notJSON": `{"steps":`,
		"noSteps": `{"startedAt":"2026-11-01T10:00:00Z"}`,
	} {
		put(name, data)
		if stored, _, err := p.s.readMachineSetup(ctx, name); err != nil || stored != nil {
			t.Errorf("%s reads: %+v %v", name, stored, err)
		}
	}
}

// #7167: root set-up and your set-up come when the host says them, each in its place, and each
// waits for its steps: root for compare, yours for root, the projects for yours, and sign-in
// and smoke for both. Runtimes do not wait for either.
func TestRootAndYourSetUpWaitForTheirSteps(t *testing.T) {
	t.Parallel()
	now := time.Now()
	st := newStoredSetup(now)
	runSteps(t, st, now, setupSteps[:4]...)
	hash := "ab12"
	root := rep(wire.MachineSetupStepIDRoot, wire.MachineSetupStateRunning)
	root.Hash = &hash
	if _, _, err := st.report(root, now); err != nil {
		t.Fatal(err)
	}
	runSteps(t, st, now, wire.MachineSetupStepIDRuntimes)
	if _, _, err := st.report(rep(wire.MachineSetupStepIDUser, wire.MachineSetupStateRunning), now); err == nil {
		t.Fatal("your set-up began before root set-up was done")
	}
	if _, _, err := st.report(rep(wire.MachineSetupStepIDRoot, wire.MachineSetupStateDone), now); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.report(rep(wire.MachineSetupStepIDUser, wire.MachineSetupStateRunning), now); err != nil {
		t.Fatal(err)
	}
	// #7416: projects wait for your set-up, so that a project's script can use what it installed.
	if _, _, err := st.report(rep(wire.MachineSetupStepIDProjects, wire.MachineSetupStateRunning), now); err == nil {
		t.Fatal("projects began while your set-up ran")
	}
	if !st.waitUser(now) {
		t.Fatal("the host is not told to wait for your set-up")
	}
	runSteps(t, st, now, wire.MachineSetupStepIDUser)
	if st.waitUser(now) {
		t.Fatal("the host is told to wait after your set-up is done")
	}
	runSteps(t, st, now, wire.MachineSetupStepIDProjects)
	want := []wire.MachineSetupStepID{wire.MachineSetupStepIDCreate, wire.MachineSetupStepIDJoin, wire.MachineSetupStepIDInstall,
		wire.MachineSetupStepIDCompare, wire.MachineSetupStepIDRoot, wire.MachineSetupStepIDRuntimes, wire.MachineSetupStepIDUser,
		wire.MachineSetupStepIDProjects, wire.MachineSetupStepIDSignIn, wire.MachineSetupStepIDSmoke}
	if !slices.Equal(stepIDs(st), want) || st.Ready != nil {
		t.Fatalf("%v %v", stepIDs(st), st.Ready)
	}
	runSteps(t, st, now, wire.MachineSetupStepIDSignIn, wire.MachineSetupStepIDSmoke)
	if st.Ready == nil {
		t.Fatal("not ready when every step is done")
	}
	row := st.wire(now, nil).Steps[4]
	if row.ID != wire.MachineSetupStepIDRoot || row.Hash == nil || *row.Hash != hash {
		t.Fatalf("root's row: %+v", row)
	}

	// A step said after one that waits for it began came too late to run first.
	late := newStoredSetup(now)
	runSteps(t, late, now, setupSteps[:4]...)
	runSteps(t, late, now, wire.MachineSetupStepIDRuntimes)
	runSteps(t, late, now, wire.MachineSetupStepIDRoot, wire.MachineSetupStepIDProjects, wire.MachineSetupStepIDSignIn)
	if _, _, err := late.report(rep(wire.MachineSetupStepIDUser, wire.MachineSetupStateRunning), now); err != nil {
		t.Fatalf("your set-up was refused after sign-in: %v", err)
	}
	// Send Set-up on a machine that was set up: its projects did not wait for it, and it goes after them.
	if !late.UserLate || late.index(wire.MachineSetupStepIDUser) != late.index(wire.MachineSetupStepIDProjects)+1 || late.waitUser(now) {
		t.Fatalf("a late set-up: %v %v", stepIDs(late), late.UserLate)
	}
	tooLate := newStoredSetup(now)
	runSteps(t, tooLate, now, setupSteps[:4]...)
	runSteps(t, tooLate, now, wire.MachineSetupStepIDRuntimes, wire.MachineSetupStepIDProjects, wire.MachineSetupStepIDSignIn)
	if _, _, err := tooLate.report(rep(wire.MachineSetupStepIDSmoke, wire.MachineSetupStateRunning), now); err != nil {
		t.Fatal(err)
	}
	if _, _, err := tooLate.report(rep(wire.MachineSetupStepIDRoot, wire.MachineSetupStateRunning), now); err == nil {
		t.Fatal("root set-up was taken after smoke began")
	}
	if len(tooLate.Steps) != 8 {
		t.Fatalf("a refused step was kept: %v", stepIDs(tooLate))
	}
	warning := true
	if _, _, err := late.report(wire.MachineSetupReport{Step: wire.MachineSetupStepIDRoot, State: wire.MachineSetupStateDone, Warning: &warning}, now); err != nil {
		t.Fatal(err)
	}
	if row := late.wire(now, nil).Steps[4]; row.Warning == nil || !*row.Warning {
		t.Fatalf("no warning: %+v", row)
	}
}

// #7167: a step that runs beside one that failed still says that it ended; one that had not
// begun waits for Try Again.
func TestAStepBesideAFailedOneStillEnds(t *testing.T) {
	t.Parallel()
	now := time.Now()
	st := newStoredSetup(now)
	runSteps(t, st, now, setupSteps[:4]...)
	for _, id := range []wire.MachineSetupStepID{wire.MachineSetupStepIDRoot, wire.MachineSetupStepIDRuntimes} {
		if _, _, err := st.report(rep(id, wire.MachineSetupStateRunning), now); err != nil {
			t.Fatal(err)
		}
	}
	why := "root.sh exited 1"
	if _, _, err := st.report(wire.MachineSetupReport{Step: wire.MachineSetupStepIDRoot, State: wire.MachineSetupStateFailed, Error: &why}, now); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.report(rep(wire.MachineSetupStepIDRuntimes, wire.MachineSetupStateDone), now); err != nil {
		t.Fatalf("the runtimes could not end after root set-up failed: %v", err)
	}
	if _, _, err := st.report(rep(wire.MachineSetupStepIDProjects, wire.MachineSetupStateRunning), now); err == nil {
		t.Fatal("a step began after one failed")
	}
	if _, _, err := st.report(rep(wire.MachineSetupStepIDProjects, wire.MachineSetupStateDone), now); err == nil {
		t.Fatal("a step that had not begun ended after one failed")
	}
	if !st.retry() || st.step(wire.MachineSetupStepIDRoot).State != wire.MachineSetupStateWaiting {
		t.Fatalf("Try Again: %+v", st.Steps)
	}
}

// #7167: a warm pool's machine is ready only once root set-up is done, its claim keeps root set-up
// as the pool's, and Your set-up runs before the claim pulls projects again.
func TestAPoolMachineNeedsRootSetUpAndItsClaimKeepsIt(t *testing.T) {
	t.Parallel()
	p, _, made, pool := poolPlane(t)
	ctx := context.Background()
	b := poolsBackend{p.s}
	stage := func() poolStage { return b.Stage("do-1", "ws-1", pool.Machines[0].MadeAt, time.Now()) }
	must(t, p.s.setupStep(ctx, made, rep(wire.MachineSetupStepIDRoot, wire.MachineSetupStateRunning)))
	for _, state := range []wire.MachineSetupState{wire.MachineSetupStateRunning, wire.MachineSetupStateDone} {
		must(t, p.s.setupStep(ctx, made, rep(wire.MachineSetupStepIDProjects, state)))
	}
	if stage() != stageSettingUp {
		t.Fatal("ready before root set-up was done")
	}
	must(t, p.s.setupStep(ctx, made, rep(wire.MachineSetupStepIDRoot, wire.MachineSetupStateDone)))
	if stage() != stageReady {
		t.Fatal("not ready with root set-up and its projects")
	}
	if _, err := b.Bind(p.s.localOwner(), "do-1", "ws-1", nil, []string{"prj-app"}); err != nil {
		t.Fatal(err)
	}
	stored, _, err := p.s.readMachineSetup(ctx, made)
	if err != nil || stored == nil {
		t.Fatal(err)
	}
	if root := stored.step(wire.MachineSetupStepIDRoot); root.State != wire.MachineSetupStateDone || !root.FromPool {
		t.Fatalf("the claim did not keep root set-up: %+v", root)
	}
	if next := stored.next(); next == nil || *next != wire.MachineSetupStepIDProjects {
		t.Fatalf("next: %v", next)
	}
	for _, id := range []wire.MachineSetupStepID{wire.MachineSetupStepIDUser, wire.MachineSetupStepIDProjects,
		wire.MachineSetupStepIDSignIn, wire.MachineSetupStepIDSmoke} {
		for _, state := range []wire.MachineSetupState{wire.MachineSetupStateRunning, wire.MachineSetupStateDone} {
			must(t, p.s.setupStep(ctx, made, rep(id, state)))
		}
	}
	stored, _, _ = p.s.readMachineSetup(ctx, made)
	ids := stepIDs(stored)
	if stored.Ready == nil || slices.Index(ids, wire.MachineSetupStepIDUser)+1 != slices.Index(ids, wire.MachineSetupStepIDProjects) {
		t.Fatalf("%v %v", ids, stored.Ready)
	}
}

// #7155: Run Again, Send Set-up and Try Again run your set-up again after it ended, and a ready
// set-up stays ready while it runs. Its failure stops none of the installer's steps.
func TestYourSetUpRunsAgainAndItsFailureHoldsOnlyTheProjects(t *testing.T) {
	t.Parallel()
	now := time.Now()
	st := newStoredSetup(now)
	runSteps(t, st, now, setupSteps[:4]...)
	if _, _, err := st.report(rep(wire.MachineSetupStepIDUser, wire.MachineSetupStateRunning), now); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.report(rep(wire.MachineSetupStepIDUser, wire.MachineSetupStateFailed), now); err != nil {
		t.Fatal(err)
	}
	// Runtimes do not wait for it; projects, and the steps after them, do (#7416).
	runSteps(t, st, now, wire.MachineSetupStepIDRuntimes)
	if _, _, err := st.report(rep(wire.MachineSetupStepIDProjects, wire.MachineSetupStateRunning), now); err == nil {
		t.Fatalf("projects began after your set-up failed: %v", err)
	}
	// #7546: the failure ends the wait, and the later steps say that they did not start.
	if st.waitUser(now) || !st.userFailed() {
		t.Fatalf("waitUser %v, userFailed %v", st.waitUser(now), st.userFailed())
	}
	notStarted := func() []wire.MachineSetupStepID {
		var out []wire.MachineSetupStepID
		for _, s := range st.Steps {
			if s.Detail == notStartedWords {
				out = append(out, s.ID)
			}
		}
		return out
	}
	later := []wire.MachineSetupStepID{wire.MachineSetupStepIDProjects, wire.MachineSetupStepIDSignIn, wire.MachineSetupStepIDSmoke}
	if got := notStarted(); !slices.Equal(got, later) {
		t.Fatalf("not started: %v", got)
	}
	if st.Ready != nil || !st.failed() {
		t.Fatalf("a failed set-up is ready, or not failed: %v %v", st.Ready, st.failed())
	}
	// Try Again: it runs again from failed, the projects go on, and the set-up is ready when it ends well.
	if _, _, err := st.report(rep(wire.MachineSetupStepIDUser, wire.MachineSetupStateRunning), now); err != nil {
		t.Fatal(err)
	}
	if !st.waitUser(now) || st.userFailed() || len(notStarted()) != 0 {
		t.Fatalf("Run Again: waitUser %v, userFailed %v, not started %v", st.waitUser(now), st.userFailed(), notStarted())
	}
	runSteps(t, st, now, wire.MachineSetupStepIDUser)
	runSteps(t, st, now, wire.MachineSetupStepIDProjects, wire.MachineSetupStepIDSignIn, wire.MachineSetupStepIDSmoke)
	if st.Ready == nil || st.failed() {
		t.Fatal("not ready once your set-up ran well")
	}
	ready := *st.Ready
	again := now.Add(time.Hour)
	if _, _, err := st.report(rep(wire.MachineSetupStepIDUser, wire.MachineSetupStateRunning), again); err != nil {
		t.Fatalf("Run Again was refused: %v", err)
	}
	step := st.step(wire.MachineSetupStepIDUser)
	if step.State != wire.MachineSetupStateRunning || !step.Started.Equal(again) || step.Ended != nil || st.Ready == nil || !st.Ready.Equal(ready) {
		t.Fatalf("Run Again: %+v ready %v", step, st.Ready)
	}
	if _, _, err := st.report(rep(wire.MachineSetupStepIDUser, wire.MachineSetupStateDone), again); err != nil {
		t.Fatal(err)
	}
	// Another step that is done does not run again.
	if _, _, err := st.report(rep(wire.MachineSetupStepIDSmoke, wire.MachineSetupStateRunning), again); err == nil {
		t.Fatal("smoke ran again")
	}
}

// #7155: a machine that no installer set up (a server joined by hand) is sent setup.sh: its
// set-up is Your set-up alone, which reads back and is ready when it ran well.
func TestAMachineWithNoInstallerHasYourSetUpAlone(t *testing.T) {
	t.Parallel()
	now := time.Now()
	st := &storedSetup{Started: now, ScriptOnly: true}
	runSteps(t, st, now, wire.MachineSetupStepIDUser)
	if !st.readable() || st.Ready == nil || len(st.Steps) != 1 {
		t.Fatalf("%v %v %v", stepIDs(st), st.readable(), st.Ready)
	}
	b, err := json.Marshal(st)
	must(t, err)
	var back storedSetup
	must(t, json.Unmarshal(b, &back))
	if !back.readable() {
		t.Fatal("a set-up of Your set-up alone does not read back")
	}
	if (&storedSetup{ScriptOnly: true}).readable() {
		t.Fatal("an empty set-up reads")
	}
}

// #7154: a Root set-up that the make says with a warning (a provider that can't run root.sh, or
// no lock) is done once Compare digits is, with its words; one the provider runs waits for the
// machine to say it.
func TestAWarnedRootSetUpIsDoneOnceCompareDigitsIs(t *testing.T) {
	t.Parallel()
	now := time.Now()
	for _, warned := range []bool{true, false} {
		st := newStoredSetup(now)
		runSteps(t, st, now, wire.MachineSetupStepIDCreate)
		words := "Codespaces can’t run root set-up. Put it in the image."
		root := wire.MachineSetupReport{Step: wire.MachineSetupStepIDRoot, State: wire.MachineSetupStateWaiting, Detail: &words}
		if warned {
			root.Warning = &warned
		}
		if _, _, err := st.report(root, now); err != nil {
			t.Fatal(err)
		}
		runSteps(t, st, now, wire.MachineSetupStepIDJoin, wire.MachineSetupStepIDInstall)
		if got := st.step(wire.MachineSetupStepIDRoot).State; got != wire.MachineSetupStateWaiting {
			t.Fatalf("warned %v: root set-up is %s before Compare digits", warned, got)
		}
		runSteps(t, st, now, wire.MachineSetupStepIDCompare)
		got := st.step(wire.MachineSetupStepIDRoot)
		if warned && (got.State != wire.MachineSetupStateDone || got.Detail != words || !got.Warning) ||
			!warned && got.State != wire.MachineSetupStateWaiting {
			t.Errorf("warned %v: %+v", warned, got)
		}
	}
}

// #7416: a made machine's projects wait for the sender's answer to setup/wanted, and for Your set-up
// when it sends one; a machine with no script waits for nothing once the answer is in.
func TestAMadeMachinesProjectsWaitForTheSendersAnswer(t *testing.T) {
	t.Parallel()
	now := time.Now()
	// made is a machine the control plane made whose digits are compared: the test's reports
	// carry none, so the digits it expects are kept after.
	made := func() *storedSetup {
		st := newStoredSetup(now)
		runSteps(t, st, now, setupSteps[:4]...)
		st.Expect = "123456"
		return st
	}
	early := newStoredSetup(now)
	early.Expect = "123456"
	runSteps(t, early, now, setupSteps[:3]...)
	if !early.waitUser(now) {
		t.Fatal("the projects did not wait for the digits to be compared")
	}
	st := made()
	if !st.waitUser(now) {
		t.Fatal("the projects did not wait for the sender's answer")
	}
	if st.waitUser(now.Add(userAskPatience)) {
		t.Fatal("the projects wait for an answer that never came")
	}
	st.UserAsked = true
	if st.waitUser(now) {
		t.Fatal("a machine with no setup.sh waits")
	}

	sent := made()
	sent.UserAsked = true
	must(t, sent.add(wire.MachineSetupStepIDUser))
	if !sent.waitUser(now) || sent.UserLate {
		t.Fatal("the projects do not wait for a setup.sh on its way")
	}
	runSteps(t, sent, now, wire.MachineSetupStepIDUser, wire.MachineSetupStepIDProjects)

	failed := made()
	failed.step(wire.MachineSetupStepIDCompare).State = wire.MachineSetupStateFailed
	if failed.waitUser(now) {
		t.Fatal("a machine whose digits differ waits for its set-up")
	}

	// A machine that a person pasted the installer on has no sender to wait for.
	pasted := newStoredSetup(now)
	runSteps(t, pasted, now, setupSteps[:4]...)
	if pasted.waitUser(now) {
		t.Fatal("a pasted machine waits")
	}
}

func TestSetupRetryTimeSurvivesStorageUntilTheStepMovesOn(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 29, 9, 0, 0, 0, time.UTC)
	step := wire.MachineSetupStepIDCreate
	for _, state := range []wire.MachineSetupState{
		wire.MachineSetupStateWaiting, wire.MachineSetupStateRunning, wire.MachineSetupStateNeedsYou,
		wire.MachineSetupStateDone, wire.MachineSetupStateFailed,
	} {
		t.Run(string(state), func(t *testing.T) {
			var old storedSetupStep
			must(t, json.Unmarshal([]byte(`{"id":"create","state":"waiting"}`), &old))
			st := newStoredSetup(now)
			*st.step(step) = old
			if st.wire(now, nil).Steps[0].NextAttemptAt != nil {
				t.Fatal("old record has a retry time")
			}

			due := wire.DateOf(now.Add(time.Second))
			_, _, err := st.report(wire.MachineSetupReport{Step: step, State: wire.MachineSetupStateWaiting,
				Attempt: new(int64(1)), NextAttemptAt: &due}, now)
			must(t, err)
			data, err := json.Marshal(st)
			must(t, err)
			var kept storedSetup
			must(t, json.Unmarshal(data, &kept))
			if got := kept.wire(now, nil).Steps[0].NextAttemptAt; got == nil || *got != due {
				t.Fatalf("retry date = %v, want %v", got, due)
			}
			_, _, err = kept.report(rep(step, state), now.Add(time.Second))
			must(t, err)
			if kept.step(step).NextAttemptAt != nil || kept.wire(now, nil).Steps[0].NextAttemptAt != nil {
				t.Fatal("retry time was kept after the report cleared it")
			}
		})
	}
}

func TestRetrySelectedSetupStep(t *testing.T) {
	t.Parallel()
	now := time.Now()
	st := newStoredSetup(now)
	runSteps(t, st, now, setupSteps...)
	id := wire.MachineSetupStepIDRuntimes
	st.step(id).Attempt = 1
	if !st.retry(id) || st.Ready != nil || deref(st.retryNext()) != id {
		t.Fatalf("the completed step was not queued: %+v", st)
	}
	for _, step := range st.Steps {
		want := step.ID == id || step.ID == wire.MachineSetupStepIDSignIn || step.ID == wire.MachineSetupStepIDSmoke
		if step.Retry != want {
			t.Fatalf("%s: queued = %v, want %v", step.ID, step.Retry, want)
		}
	}
	old := wire.MachineSetupReport{Step: id, State: wire.MachineSetupStateDone, Attempt: new(int64(1))}
	_, _, err := st.report(old, now)
	must(t, err)
	if deref(st.retryNext()) != id {
		t.Fatal("a replay of the previous attempt removed the retry")
	}
	due := wire.DateOf(now.Add(30 * time.Second))
	waiting := wire.MachineSetupReport{Step: id, State: wire.MachineSetupStateWaiting, Attempt: new(int64(2)), NextAttemptAt: &due}
	_, _, err = st.report(waiting, now)
	must(t, err)
	if st.retryNext() != nil {
		t.Fatal("automatic backoff should wait for its deadline")
	}
	if !st.retry(id) || deref(st.retryNext()) != id || !st.step(id).RetryNow {
		t.Fatal("Retry did not bring forward the scheduled attempt")
	}
	running := wire.MachineSetupReport{Step: id, State: wire.MachineSetupStateRunning, Attempt: new(int64(2))}
	_, _, err = st.report(running, now)
	must(t, err)
	if step := st.step(id); step.RetryNow || step.NextAttemptAt != nil || step.State != wire.MachineSetupStateRunning {
		t.Fatalf("the resumed attempt did not clear the backoff: %+v", step)
	}
}

// #9083: a retry of sign-in asked while the installer waits for the person is still queued when
// that wait fails, and the host runs it at a new attempt. A failure of the attempt that the
// retry started ends it.
func TestRetryOfSignInWhileItWaitsRunsAfterTheWaitFails(t *testing.T) {
	t.Parallel()
	now := time.Now()
	id := wire.MachineSetupStepIDSignIn
	st := newStoredSetup(now)
	runSteps(t, st, now, setupSteps[:slices.Index(setupSteps, id)]...)
	say := func(state wire.MachineSetupState, attempt int64) {
		t.Helper()
		_, _, err := st.report(wire.MachineSetupReport{Step: id, State: state, Attempt: &attempt}, now)
		must(t, err)
	}
	say(wire.MachineSetupStateRunning, 1)
	say(wire.MachineSetupStateNeedsYou, 1)
	if !st.retry(id) || deref(st.retryNext()) != id {
		t.Fatalf("the retry was not queued: %+v", st.step(id))
	}

	say(wire.MachineSetupStateFailed, 1) // the person did not come in 24 h
	if step := st.step(id); step.State != wire.MachineSetupStateFailed || !step.Retry || deref(st.retryNext()) != id {
		t.Fatalf("the failed wait dropped the retry: %+v", step)
	}

	say(wire.MachineSetupStateRunning, 2) // the host takes the queued retry
	say(wire.MachineSetupStateFailed, 2)
	if step := st.step(id); step.State != wire.MachineSetupStateFailed || step.Retry || step.RetryKept || st.retryNext() != nil {
		t.Fatalf("the retry's own failure did not end it: %+v", step)
	}
}

// #9077: a retried step resumes from the host's backoff without another Retry request.
func TestRetriedSetupStepEndsAfterBackoff(t *testing.T) {
	t.Parallel()
	for _, end := range []wire.MachineSetupState{wire.MachineSetupStateDone, wire.MachineSetupStateFailed} {
		t.Run(string(end), func(t *testing.T) {
			t.Parallel()
			now := time.Now()
			st := newStoredSetup(now)
			id := wire.MachineSetupStepIDRuntimes
			runSteps(t, st, now, setupSteps[:slices.Index(setupSteps, id)]...)
			report := func(state wire.MachineSetupState, attempt int64, due *wire.Date) {
				t.Helper()
				_, _, err := st.report(wire.MachineSetupReport{
					Step: id, State: state, Attempt: &attempt, NextAttemptAt: due,
				}, now)
				must(t, err)
			}
			report(wire.MachineSetupStateRunning, 1, nil)
			report(wire.MachineSetupStateFailed, 1, nil)
			if !st.retry() || deref(st.retryNext()) != id {
				t.Fatal("Try Again did not queue runtimes")
			}
			report(wire.MachineSetupStateRunning, 2, nil)
			due := wire.DateOf(now.Add(time.Minute))
			report(wire.MachineSetupStateWaiting, 2, &due)
			report(wire.MachineSetupStateFailed, 1, nil)
			if step := st.step(id); step.State != wire.MachineSetupStateWaiting || step.NextAttemptAt == nil || deref(st.retryNext()) == id {
				t.Fatalf("expected runtimes to wait for its retry time: %+v", step)
			}

			now = due.Time()
			if end == wire.MachineSetupStateDone {
				report(wire.MachineSetupStateRunning, 2, nil)
				if step := st.step(id); step.State != wire.MachineSetupStateRunning || step.NextAttemptAt != nil {
					t.Errorf("runtimes did not resume after backoff: %+v", step)
				}
			}
			report(end, 2, nil)
			if step := st.step(id); step.State != end || step.Attempt != 2 || step.Retry || step.NextAttemptAt != nil {
				t.Fatalf("runtimes did not end as %s: %+v", end, step)
			}
		})
	}
}

// #9006: a retry of the sign-in step while the installer waits for the person keeps the step
// as it is, so the clients go on showing the sign-in cards, and the wait's next words are taken.
// A host whose installer stopped takes the queued retry and runs the step with a new attempt.
func TestRetryOfSignInWhileItWaitsKeepsTheCards(t *testing.T) {
	t.Parallel()
	now := time.Now()
	id := wire.MachineSetupStepIDSignIn
	for _, state := range []wire.MachineSetupState{wire.MachineSetupStateRunning, wire.MachineSetupStateNeedsYou} {
		t.Run(string(state), func(t *testing.T) {
			t.Parallel()
			st := newStoredSetup(now)
			runSteps(t, st, now, setupSteps[:slices.Index(setupSteps, id)]...)
			say := func(state wire.MachineSetupState, detail string, attempt int64) error {
				_, _, err := st.report(wire.MachineSetupReport{Step: id, State: state, Detail: &detail, Attempt: &attempt}, now)
				return err
			}
			must(t, say(wire.MachineSetupStateRunning, "Looking for keys in Secrets: Claude", 1))
			must(t, say(state, "Waiting for you: Claude", 1))

			if !st.retry(id) || deref(st.retryNext()) != id {
				t.Fatalf("the retry was not queued: %+v", st.step(id))
			}
			rows := st.wire(now, nil).Steps
			row := rows[slices.IndexFunc(rows, func(r wire.MachineSetupStep) bool { return r.ID == id })]
			if row.State != state || deref(row.Detail) != "Waiting for you: Claude" || deref(row.RetryQueued) {
				t.Fatalf("the retry changed what the clients show: %+v", row)
			}

			// The wait goes on in the installer, at its own attempt.
			must(t, say(wire.MachineSetupStateNeedsYou, "Waiting for you: Claude, Codex", 1))
			if step := st.step(id); step.State != wire.MachineSetupStateNeedsYou || step.Detail != "Waiting for you: Claude, Codex" {
				t.Fatalf("the wait's report was refused: %+v", step)
			}

			// An installer that stopped: the host runs the step again, as RetryStep does.
			must(t, say(wire.MachineSetupStateRunning, "Trying again", 2))
			must(t, say(wire.MachineSetupStateDone, "Claude signed in", 2))
			if step := st.step(id); step.State != wire.MachineSetupStateDone || step.Retry || deref(st.retryNext()) == id {
				t.Fatalf("the retry did not end: %+v", step)
			}
		})
	}
}

func TestEarlierRetryKeepsSignInCardsAndRunsInOrder(t *testing.T) {
	t.Parallel()
	for _, earlier := range []wire.MachineSetupStepID{wire.MachineSetupStepIDRuntimes, wire.MachineSetupStepIDProjects} {
		t.Run(string(earlier), func(t *testing.T) {
			t.Parallel()
			now := time.Now()
			st := newStoredSetup(now)
			id := wire.MachineSetupStepIDSignIn
			runSteps(t, st, now, setupSteps[:slices.Index(setupSteps, id)]...)
			say := func(step wire.MachineSetupStepID, state wire.MachineSetupState, detail string, attempt int64) {
				t.Helper()
				_, _, err := st.report(wire.MachineSetupReport{Step: step, State: state, Detail: &detail, Attempt: &attempt}, now)
				must(t, err)
			}
			say(id, wire.MachineSetupStateRunning, "Looking for keys in Secrets: Claude", 1)
			say(id, wire.MachineSetupStateNeedsYou, "Waiting for you: Claude", 1)
			if !st.retry(earlier) || deref(st.retryNext()) != earlier {
				t.Fatalf("expected %s to run first, got %v", earlier, st.retryNext())
			}
			say(id, wire.MachineSetupStateDone, "Old sign-in ended", 1)
			for _, row := range st.wire(now, nil).Steps {
				if row.ID == id && (row.State != wire.MachineSetupStateNeedsYou || deref(row.Detail) != "Waiting for you: Claude") {
					t.Fatalf("sign-in cards disappeared during the earlier retry: %+v", row)
				}
			}
			say(earlier, wire.MachineSetupStateRunning, "Trying again", 2)
			say(earlier, wire.MachineSetupStateDone, "Finished", 2)
			if deref(st.retryNext()) != id {
				t.Fatalf("expected sign-in after %s, got %v", earlier, st.retryNext())
			}
			say(id, wire.MachineSetupStateRunning, "Looking for keys in Secrets: Codex", 2)
			say(id, wire.MachineSetupStateNeedsYou, "Waiting for you: Codex", 2)
			if step := st.step(id); step.Attempt != 2 || step.State != wire.MachineSetupStateNeedsYou || step.Detail != "Waiting for you: Codex" {
				t.Fatalf("the new sign-in did not ask: %+v", step)
			}
		})
	}
}

func TestRetrySetupRequestKeepsOfflineWork(t *testing.T) {
	t.Parallel()
	p := startPlane(t, store.NewMemory(), controllink.NewPrivateKey())
	p.host("MACHINE-1")
	machine := p.host("MACHINE-2")
	_, window := p.client("Window")
	ctx := t.Context()
	host := machine.member.Host
	id := wire.MachineSetupStepIDProjects
	for _, earlier := range setupSteps[:slices.Index(setupSteps, id)] {
		must(t, p.s.setupStep(ctx, host, rep(earlier, wire.MachineSetupStateDone)))
	}
	due := wire.DateOf(time.Now().Truncate(time.Second).Add(time.Minute))
	attempt := new(int64(1))
	must(t, p.s.setupStep(ctx, host, wire.MachineSetupReport{
		Step: id, State: wire.MachineSetupStateWaiting, Attempt: attempt, NextAttemptAt: &due,
	}))

	machine.stop()
	p.waitFor(func() bool { state, _ := p.s.router.State(host); return !state.online() }, "machine offline")
	readStep := func() wire.MachineSetupStep {
		var rows []wire.ControlMachine
		must(t, json.Unmarshal(call(t, window, "", "machines/list", wire.Empty{}), &rows))
		for _, row := range rows {
			if string(row.ID) == host && row.Setup != nil {
				for _, step := range row.Setup.Steps {
					if step.ID == id {
						return step
					}
				}
			}
		}
		t.Fatal("machine list has no projects step")
		return wire.MachineSetupStep{}
	}
	if step := readStep(); deref(step.RetryQueued) || deref(step.NextAttemptAt) != due {
		t.Fatalf("expected automatic backoff before Retry: %+v", step)
	}
	request := wire.MachineSetupRetryRequest{Host: new(wire.MachineRef(host)), Step: &id}
	call(t, window, "", wire.CallMachinesRetrySetup.Name, request)
	if step := readStep(); !deref(step.RetryQueued) || step.State != wire.MachineSetupStateWaiting {
		t.Fatalf("machine list did not show the queued retry: %+v", step)
	}
	for range 2 {
		work, err := p.s.setupWork(ctx, host)
		must(t, err)
		if work.Done || deref(work.Retry) != id {
			t.Fatalf("the selected step did not stay queued: %+v", work)
		}
	}
	p.serveHost(machine.root, machine.member, machine.private, fakeHello("MACHINE-2"), nil)
	must(t, p.s.setupStep(ctx, host, wire.MachineSetupReport{
		Step: id, State: wire.MachineSetupStateRunning, Attempt: attempt,
	}))
	if step := readStep(); deref(step.RetryQueued) || step.NextAttemptAt != nil || step.State != wire.MachineSetupStateRunning {
		t.Fatalf("machine list did not show the new attempt: %+v", step)
	}
}

// #8307: a runtimes step that installed some runtimes ends with a warning, the steps after it go
// on, and a retry that installs them all clears the warning.
func TestAPartialRuntimesStepWarnsAndASelectedRetryClearsIt(t *testing.T) {
	t.Parallel()
	now := time.Now()
	st := newStoredSetup(now)
	runSteps(t, st, now, setupSteps[:4]...)
	if _, _, err := st.report(rep(wire.MachineSetupStepIDRuntimes, wire.MachineSetupStateRunning), now); err != nil {
		t.Fatal(err)
	}
	warned, words := true, "This machine runs fewer runtimes. Not installed: antigravity: npm said 404. Installed: claude 1"
	if _, _, err := st.report(wire.MachineSetupReport{Step: wire.MachineSetupStepIDRuntimes, State: wire.MachineSetupStateDone, Detail: &words, Warning: &warned}, now); err != nil {
		t.Fatal(err)
	}
	runSteps(t, st, now, wire.MachineSetupStepIDProjects, wire.MachineSetupStepIDSignIn)
	if st.failed() {
		t.Fatal("a partial runtimes step failed the set-up")
	}
	row := st.step(wire.MachineSetupStepIDRuntimes)
	if row.State != wire.MachineSetupStateDone || !row.Warning || row.Detail != words {
		t.Fatalf("runtimes = %+v", row)
	}
	if !st.retry(wire.MachineSetupStepIDRuntimes) {
		t.Fatal("the warned runtimes step could not be retried")
	}
	if _, _, err := st.report(rep(wire.MachineSetupStepIDRuntimes, wire.MachineSetupStateRunning), now); err != nil {
		t.Fatal(err)
	}
	clear := false
	if _, _, err := st.report(wire.MachineSetupReport{Step: wire.MachineSetupStepIDRuntimes, State: wire.MachineSetupStateDone, Warning: &clear}, now); err != nil {
		t.Fatal(err)
	}
	if st.step(wire.MachineSetupStepIDRuntimes).Warning {
		t.Fatal("a retry that installed every runtime kept the warning")
	}
}

// #9034 (tla/MachineStartup.tla, MachineStartupStuck.cfg): a running step that says nothing for
// stuckPatience while its machine is online is stuck, since its last report. Both of the model's
// counterexamples end stuck: an installer that hangs (MachineStartupBugSilent) and a restart that
// does not resume (MachineStartupBugSilentRestart). It is not an end: a progress line or a late
// report moves the step on, and a stopped machine is not stuck (machine.stopped says it).
func TestASilentStepIsStuckUntilItSaysSomething(t *testing.T) {
	t.Parallel()
	t0 := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	st := newStoredSetup(t0)
	runSteps(t, st, t0, setupSteps[:4]...)
	id := wire.MachineSetupStepIDRuntimes
	must2 := func(r wire.MachineSetupReport, at time.Time) {
		t.Helper()
		if _, _, err := st.report(r, at); err != nil {
			t.Fatal(err)
		}
	}
	must2(rep(id, wire.MachineSetupStateRunning), t0)
	up := t0.Add(-time.Hour)
	stuck := func(at time.Time, known, online bool, up time.Time) *time.Time {
		t.Helper()
		out := st.wire(at, nil)
		st.markStuck(out, at, known, online, up)
		row := out.Steps[st.index(id)]
		since := st.step(id).stuckSince(at, known, online, up)
		if (row.StuckSince == nil) != (since == nil) || since != nil && row.StuckSince.Time() != *since {
			t.Fatalf("the wire says %v, the step %v", row.StuckSince, since)
		}
		return since
	}

	// The installer hangs.
	if since := stuck(t0.Add(29*time.Minute), true, true, up); since != nil {
		t.Fatalf("stuck before its patience: %v", since)
	}
	if since := stuck(t0.Add(31*time.Minute), true, true, up); since == nil || !since.Equal(t0) {
		t.Fatalf("a silent step is not stuck since its last report: %v", since)
	}
	// Another replica that does not hold the host counts from the last report alone.
	if since := stuck(t0.Add(31*time.Minute), false, false, time.Time{}); since == nil {
		t.Fatal("a replica with no state for the host does not see the silence")
	}
	// A stopped machine is not stuck.
	if since := stuck(t0.Add(2*time.Hour), true, false, t0.Add(time.Minute)); since != nil {
		t.Fatalf("a stopped machine is stuck: %v", since)
	}
	// A restart that does not resume: stuck a patience after the machine came back.
	back := t0.Add(40 * time.Minute)
	if since := stuck(back.Add(29*time.Minute), true, true, back); since != nil {
		t.Fatalf("stuck before a patience after the restart: %v", since)
	}
	if since := stuck(back.Add(31*time.Minute), true, true, back); since == nil || !since.Equal(t0) {
		t.Fatalf("a restart that does not resume is not stuck: %v", since)
	}
	if st.stuckStep(back.Add(31*time.Minute), true, true, back) != st.step(id) {
		t.Fatal("Try Again finds no stuck step")
	}

	// A progress line is word from the host: the silence starts again from it.
	line := "Installing Claude"
	heard := t0.Add(80 * time.Minute)
	must2(wire.MachineSetupReport{Step: id, State: wire.MachineSetupStateRunning, Detail: &line}, heard)
	if since := stuck(heard.Add(10*time.Minute), true, true, up); since != nil {
		t.Fatalf("still stuck after a progress line: %v", since)
	}
	if since := stuck(heard.Add(31*time.Minute), true, true, up); since == nil || !since.Equal(heard) {
		t.Fatalf("a new silence is not stuck since the progress line: %v", since)
	}
	// A late report moves the set-up on: done, not failed.
	must2(rep(id, wire.MachineSetupStateDone), heard.Add(40*time.Minute))
	if since := stuck(heard.Add(2*time.Hour), true, true, up); since != nil || st.failed() {
		t.Fatalf("a step done after it was stuck: %v, failed %v", since, st.failed())
	}

	// Create, join and sign-in have their own waits: never stuck.
	for _, other := range []wire.MachineSetupStepID{wire.MachineSetupStepIDCreate, wire.MachineSetupStepIDJoin, wire.MachineSetupStepIDSignIn} {
		step := storedSetupStep{ID: other, State: wire.MachineSetupStateRunning, Started: &t0}
		if since := step.stuckSince(t0.Add(time.Hour), true, true, up); since != nil {
			t.Fatalf("%s is stuck: %v", other, since)
		}
	}
}

// #9034: machines/list says a stuck step and since when, and Try Again with no step runs the
// stuck step again, as it runs a failed one.
func TestTryAgainRunsAStuckStep(t *testing.T) {
	t.Parallel()
	p := startPlane(t, store.NewMemory(), controllink.NewPrivateKey())
	machine := p.host("MACHINE-1")
	_, window := p.client("Window")
	ctx := t.Context()
	host := machine.member.Host
	id := wire.MachineSetupStepIDRuntimes
	for _, earlier := range setupSteps[:slices.Index(setupSteps, id)] {
		must(t, p.s.setupStep(ctx, host, rep(earlier, wire.MachineSetupStateDone)))
	}
	must(t, p.s.setupStep(ctx, host, rep(id, wire.MachineSetupStateRunning)))
	readStep := func() wire.MachineSetupStep {
		t.Helper()
		var rows []wire.ControlMachine
		must(t, json.Unmarshal(call(t, window, "", "machines/list", wire.Empty{}), &rows))
		for _, row := range rows {
			if string(row.ID) == host && row.Setup != nil {
				for _, step := range row.Setup.Steps {
					if step.ID == id {
						return step
					}
				}
			}
		}
		t.Fatal("machine list has no runtimes step")
		return wire.MachineSetupStep{}
	}
	if step := readStep(); step.StuckSince != nil {
		t.Fatalf("a step that just began is stuck: %+v", step)
	}
	// Nothing has failed or is stuck yet: Try Again is refused.
	if err := p.s.retrySetup(ctx, host); err == nil {
		t.Fatal("Try Again ran with no failed or stuck step")
	}

	// An hour of silence while the machine has been online.
	hourAgo := time.Now().Add(-time.Hour)
	_, err := p.s.changeMachineSetup(ctx, host, false, func(st *storedSetup) error {
		step := st.step(id)
		step.Started, step.Heard = &hourAgo, &hourAgo
		return nil
	})
	must(t, err)
	p.s.router.mu.Lock()
	state := p.s.router.states[host]
	state.Since = hourAgo
	p.s.router.states[host] = state
	p.s.router.mu.Unlock()
	if step := readStep(); step.StuckSince == nil || step.State != wire.MachineSetupStateRunning ||
		step.StuckSince.Time().Unix() != hourAgo.Unix() {
		t.Fatalf("machine list does not say the step is stuck since its last report: %+v", step)
	}

	call(t, window, "", wire.CallMachinesRetrySetup.Name, wire.MachineSetupRetryRequest{Host: new(wire.MachineRef(host))})
	if step := readStep(); step.State != wire.MachineSetupStateWaiting || step.StuckSince != nil || !deref(step.RetryQueued) {
		t.Fatalf("Try Again did not queue the stuck step: %+v", step)
	}
	work, err := p.s.setupWork(ctx, host)
	must(t, err)
	if deref(work.Retry) != id {
		t.Fatalf("the host is not given the stuck step to run again: %+v", work)
	}
}
