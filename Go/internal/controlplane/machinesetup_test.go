package controlplane

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/providers"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func rep(step wire.MachineSetupStepID, state wire.MachineSetupState) wire.MachineSetupReport {
	return wire.MachineSetupReport{Step: step, State: state}
}

// #5355: the eight steps run in order, 5 and 6 together; a failure stops the run, keeps what
// is done, and Try Again runs the failed step and the ones after it.
func TestMachineSetupStepsRunInOrderAndRetry(t *testing.T) {
	t.Parallel()
	now := time.Now()
	st := newStoredSetup(now)
	if len(st.Steps) != 8 {
		t.Fatalf("eight steps: %d", len(st.Steps))
	}
	if _, _, err := st.report(rep(wire.MachineSetupStepIDJoin, wire.MachineSetupStateRunning), now); err == nil {
		t.Fatal("step 2 cannot begin before step 1 is done")
	}
	for i, id := range setupSteps[:4] {
		at := now.Add(time.Duration(i) * time.Second)
		if _, _, err := st.report(rep(id, wire.MachineSetupStateRunning), at); err != nil {
			t.Fatal(err)
		}
		took, finished, err := st.report(rep(id, wire.MachineSetupStateDone), at.Add(time.Second))
		if err != nil || !finished || took != time.Second {
			t.Fatalf("%s: %v %v %v", id, took, finished, err)
		}
	}
	// Runtimes and projects together; signing in waits for both.
	for _, id := range []wire.MachineSetupStepID{wire.MachineSetupStepIDRuntimes, wire.MachineSetupStepIDProjects} {
		if _, _, err := st.report(rep(id, wire.MachineSetupStateRunning), now); err != nil {
			t.Fatalf("%s together: %v", id, err)
		}
	}
	if _, _, err := st.report(rep(wire.MachineSetupStepIDRuntimes, wire.MachineSetupStateDone), now); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.report(rep(wire.MachineSetupStepIDSignIn, wire.MachineSetupStateRunning), now); err == nil {
		t.Fatal("signing in waits for projects")
	}
	msg := "script exited 1"
	if _, _, err := st.report(wire.MachineSetupReport{Step: wire.MachineSetupStepIDProjects, State: wire.MachineSetupStateFailed, Error: &msg}, now); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.report(rep(wire.MachineSetupStepIDSignIn, wire.MachineSetupStateRunning), now); err == nil {
		t.Fatal("a failed run stops")
	}
	if !st.retry() {
		t.Fatal("a failed step is retried")
	}
	if st.Steps[4].State != wire.MachineSetupStateDone || st.Steps[5].State != wire.MachineSetupStateWaiting || st.Steps[5].Error != "" {
		t.Fatalf("steps before the failed one stay done; it and the rest wait: %+v", st.Steps)
	}
	if st.retry() {
		t.Fatal("nothing failed")
	}
	for _, id := range setupSteps[5:] {
		for _, state := range []wire.MachineSetupState{wire.MachineSetupStateRunning, wire.MachineSetupStateDone} {
			if _, _, err := st.report(rep(id, state), now.Add(time.Minute)); err != nil {
				t.Fatalf("%s %s: %v", id, state, err)
			}
		}
	}
	if st.Ready == nil {
		t.Fatal("ready when step 8 is done")
	}
}

func TestMachineSetupSaysSlowerThanUsual(t *testing.T) {
	t.Parallel()
	now := time.Now()
	st := newStoredSetup(now)
	if _, _, err := st.report(rep(wire.MachineSetupStepIDCreate, wire.MachineSetupStateRunning), now); err != nil {
		t.Fatal(err)
	}
	times := map[wire.MachineSetupStepID][]float64{wire.MachineSetupStepIDCreate: {10, 20, 30}}
	if s := st.wire(now.Add(90*time.Second), times).Steps[0].Slower; s != nil {
		t.Fatal("90 s is within the 2 minute floor")
	}
	if s := st.wire(now.Add(3*time.Minute), times).Steps[0].Slower; s == nil || !*s {
		t.Fatal("3 minutes is past 3 times a 20 s median and the floor")
	}
	if s := st.wire(now.Add(time.Hour), nil).Steps[0].Slower; s != nil {
		t.Fatal("no past runs, no median")
	}
}

// Compare digits (#5359): a machine the control plane made must show the digits the control
// plane made from its token; another machine's stops the run, and it is kept.
func TestCompareDigitsOfAMadeMachine(t *testing.T) {
	now := time.Now()
	token := controllink.TokenCode([]byte("the secret of the join token....."))
	run := func(shown *string) *storedSetup {
		st := newStoredSetup(now)
		st.Expect = token
		for _, id := range []wire.MachineSetupStepID{wire.MachineSetupStepIDCreate, wire.MachineSetupStepIDJoin, wire.MachineSetupStepIDInstall} {
			if _, _, err := st.report(rep(id, wire.MachineSetupStateRunning), now); err != nil {
				t.Fatal(err)
			}
			if _, _, err := st.report(rep(id, wire.MachineSetupStateDone), now); err != nil {
				t.Fatal(err)
			}
		}
		if _, _, err := st.report(rep(wire.MachineSetupStepIDCompare, wire.MachineSetupStateRunning), now); err != nil {
			t.Fatal(err)
		}
		if _, _, err := st.report(wire.MachineSetupReport{Step: wire.MachineSetupStepIDCompare, State: wire.MachineSetupStateDone, Code: shown}, now); err != nil {
			t.Fatal(err)
		}
		return st
	}
	if st := run(&token); st.Steps[3].State != wire.MachineSetupStateDone || st.Steps[3].Detail != "Both show "+token {
		t.Fatalf("the same digits: %+v", st.Steps[3])
	}
	other := controllink.TokenCode([]byte("another token's secret.........."))
	for name, shown := range map[string]*string{"other": &other, "none": nil} {
		st := run(shown)
		if st.Steps[3].State != wire.MachineSetupStateFailed || st.Steps[3].Error == "" || !st.failed() {
			t.Fatalf("%s digits: %+v", name, st.Steps[3])
		}
		if _, _, err := st.report(rep(wire.MachineSetupStepIDRuntimes, wire.MachineSetupStateRunning), now); err == nil {
			t.Fatalf("%s digits: the run went on", name)
		}
	}
	// A machine that no digits were made for (a pasted code) is not compared here.
	st := newStoredSetup(now)
	for _, id := range setupSteps[:3] {
		if _, _, err := st.report(rep(id, wire.MachineSetupStateRunning), now); err != nil {
			t.Fatal(err)
		}
		if _, _, err := st.report(rep(id, wire.MachineSetupStateDone), now); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := st.report(rep(wire.MachineSetupStepIDCompare, wire.MachineSetupStateRunning), now); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.report(rep(wire.MachineSetupStepIDCompare, wire.MachineSetupStateDone), now); err != nil {
		t.Fatal(err)
	}
	if st.Steps[3].State != wire.MachineSetupStateDone {
		t.Fatalf("no digits made: %+v", st.Steps[3])
	}
}

// #5765: a machine the control plane makes has its set-up from the press of Make, under the
// host id its code joins it as: step 1 while the provider makes it, step 2 until it joins.
// Its join makes step 2 done and keeps the digits, and the host's own "steps 1 and 2 are
// done" keeps the provider's words. Steps 3 on come from the installer.
func TestAMadeMachinesSetUpBeginsAtMakeAndJoinsUnderItsID(t *testing.T) {
	t.Parallel()
	p := startPlane(t, store.NewMemory(), controllink.NewPrivateKey())
	ctx := context.Background()
	const made = "madehost"
	shown, err := p.s.Codes().Issue(withMadeMachine(ctx, made), true, testCodeLife)
	if err != nil {
		t.Fatal(err)
	}
	code, err := controllink.ParseCode(shown.Text)
	if err != nil {
		t.Fatal(err)
	}
	words := "Made at Stand-in in 3s"
	p.s.madeStep(made, rep(wire.MachineSetupStepIDCreate, wire.MachineSetupStateRunning))
	p.s.madeStep(made, wire.MachineSetupReport{Step: wire.MachineSetupStepIDCreate, State: wire.MachineSetupStateDone, Detail: &words})
	p.s.madeStep(made, rep(wire.MachineSetupStepIDJoin, wire.MachineSetupStateRunning))
	if setup := p.s.machineSetup(ctx, made); setup == nil || setup.Steps[0].State != wire.MachineSetupStateDone ||
		setup.Steps[1].State != wire.MachineSetupStateRunning {
		t.Fatalf("before the join: %+v", setup)
	}

	host, _, _ := p.rawHostWith("made-1", code)
	if host != made {
		t.Fatalf("joined as %q, not the id its set-up is kept under", host)
	}
	stored, _, err := p.s.readMachineSetup(ctx, made)
	if err != nil || stored == nil {
		t.Fatalf("%v %+v", err, stored)
	}
	if stored.Steps[1].State != wire.MachineSetupStateDone || stored.Expect != code.Digits() {
		t.Fatalf("after the join: %+v", stored)
	}
	// The host says steps 1 and 2 are done as it forwards the installer's first report.
	for _, id := range []wire.MachineSetupStepID{wire.MachineSetupStepIDCreate, wire.MachineSetupStepIDJoin} {
		if err := p.s.setupStep(ctx, made, rep(id, wire.MachineSetupStateDone)); err != nil {
			t.Fatal(err)
		}
	}
	// The installer's compare, with the digits its code shows.
	digits := code.Digits()
	for _, r := range []wire.MachineSetupReport{rep(wire.MachineSetupStepIDInstall, wire.MachineSetupStateRunning),
		rep(wire.MachineSetupStepIDInstall, wire.MachineSetupStateDone),
		{Step: wire.MachineSetupStepIDCompare, State: wire.MachineSetupStateDone, Code: &digits}} {
		if err := p.s.setupStep(ctx, made, r); err != nil {
			t.Fatal(err)
		}
	}
	setup := p.s.machineSetup(ctx, made)
	if deref(setup.Steps[0].Detail) != words {
		t.Errorf("the provider's words went: %+v", setup.Steps[0])
	}
	if setup.Steps[3].State != wire.MachineSetupStateDone {
		t.Errorf("compare: %+v", setup.Steps[3])
	}
}

// A made machine whose join wait ran out (step 2 failed) that joins after all has step 2 done.
func TestALateJoinMakesAFailedJoinStepDone(t *testing.T) {
	t.Parallel()
	p := startPlane(t, store.NewMemory(), controllink.NewPrivateKey())
	ctx := context.Background()
	const made = "latehost"
	shown, err := p.s.Codes().Issue(withMadeMachine(ctx, made), true, testCodeLife)
	if err != nil {
		t.Fatal(err)
	}
	code, _ := controllink.ParseCode(shown.Text)
	problem := "It didn't join in 10 minutes."
	p.s.madeStep(made, rep(wire.MachineSetupStepIDCreate, wire.MachineSetupStateRunning))
	p.s.madeStep(made, rep(wire.MachineSetupStepIDCreate, wire.MachineSetupStateDone))
	p.s.madeStep(made, rep(wire.MachineSetupStepIDJoin, wire.MachineSetupStateRunning))
	p.s.madeStep(made, wire.MachineSetupReport{Step: wire.MachineSetupStepIDJoin, State: wire.MachineSetupStateFailed, Error: &problem})
	if host, _, _ := p.rawHostWith("late-1", code); host != made {
		t.Fatalf("joined as %q", host)
	}
	setup := p.s.machineSetup(ctx, made)
	if setup.Steps[1].State != wire.MachineSetupStateDone || setup.Steps[1].Error != nil {
		t.Fatalf("join: %+v", setup.Steps[1])
	}
}

// #6075: a machine a provider made is linked to its workspace as it joins, by the set-up its
// host id keeps, also when the control plane restarted between the make and the join and so
// lost the wait it kept in memory.
func TestAMadeMachineIsLinkedAsItJoinsAfterARestart(t *testing.T) {
	t.Parallel()
	st := store.NewMemory()
	ctx := context.Background()
	record := `{"id":"do-1","name":"DigitalOcean","kind":"commands","commands":{"preset":"doctl"},"secretNames":[],` +
		`"capabilities":["create"],"contract":1,"rev":1}`
	if _, err := st.Put(ctx, providers.ProviderKey("do-1"), []byte(record), store.Absent); err != nil {
		t.Fatal(err)
	}
	private := controllink.NewPrivateKey()
	withProviders := func(c *Config) { c.ProviderHome = t.TempDir() }
	before := startPlaneWith(t, st, private, withProviders)
	const made = "madehost6075"
	shown, err := before.s.Codes().Issue(withMadeMachine(ctx, made), true, testCodeLife)
	if err != nil {
		t.Fatal(err)
	}
	code, err := controllink.ParseCode(shown.Text)
	if err != nil {
		t.Fatal(err)
	}
	// What providers/create does once the provider has made it.
	before.s.madeStep(made, rep(wire.MachineSetupStepIDCreate, wire.MachineSetupStateRunning))
	before.s.keepJoinWait(providers.JoinWait{Host: made, Provider: "do-1", Workspace: "ws-6075"})
	before.s.Stop()

	after := startPlaneWith(t, st, private, withProviders)
	code.URL = after.url
	if host, _, _ := after.rawHostWith("pool-2-6924c0", code); host != made {
		t.Fatalf("joined as %q", host)
	}
	waitFor(t, func() bool {
		link := providers.LinkOf(after.s.Records().Host(made))
		return link != nil && link.Provider == "do-1" && link.Workspace == "ws-6075"
	})
}

// #6760: the set-up times go at 90 days, on write and in the sweep, at most 50 a step, and a
// step with none left is never slower than usual.
func TestMachineSetupTimesAgeOut(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	mem := store.NewMemory()
	times := setupTimeSeries{mem}
	now := time.Now()
	step := wire.MachineSetupStepIDCreate
	count := func(id wire.MachineSetupStepID) int {
		t.Helper()
		points, _, err := times.Range(ctx, string(id), now.Add(-10*setupTimesKept), now.Add(10*setupTimesKept), "hour", "", 1000)
		if err != nil {
			t.Fatal(err)
		}
		return len(points)
	}
	add := func(id wire.MachineSetupStepID, at time.Time) {
		t.Helper()
		if err := times.Append(ctx, store.Point{Series: string(id), ID: "p", At: at, Value: 20}); err != nil {
			t.Fatal(err)
		}
	}
	// From before #6760, with no times: the sweep drops them.
	if _, err := mem.Put(ctx, machineSetupTimes, []byte(`{"create":[10,20]}`), store.Absent); err != nil {
		t.Fatal(err)
	}
	if n := count(step); n != 0 {
		t.Fatalf("undated times were read: %d", n)
	}
	if _, err := sweep(ctx, records.New(mem), now, mostPerSweep, nil); err != nil {
		t.Fatal(err)
	}
	if o, err := mem.Get(ctx, machineSetupTimes); err != nil || o == nil || string(o.Data) != "{}" {
		t.Fatalf("undated times stayed: %v %v", o, err)
	}
	// On write: too old goes, the same twice is one, and 50 are kept.
	add(step, now.Add(-setupTimesKept-time.Minute))
	if n := count(step); n != 0 {
		t.Fatalf("an old time was kept: %d", n)
	}
	add(step, now)
	add(step, now)
	if n := count(step); n != 1 {
		t.Fatalf("a point twice: %d", n)
	}
	for i := range setupSteps {
		for j := range mostSetupTimes + 5 {
			add(setupSteps[i], now.Add(time.Duration(-j)*time.Second-time.Nanosecond))
		}
	}
	if n := count(step); n != mostSetupTimes {
		t.Fatalf("%d kept of one step", n)
	}
	if o, err := mem.Get(ctx, machineSetupTimes); err != nil || len(o.Data) > 32<<10 {
		t.Fatalf("over 32 KiB: %v", err)
	}
	// What a running step is compared with, then nothing once the sweep has been.
	s := &Service{cfg: Config{Store: mem}}
	st := newStoredSetup(now)
	if _, _, err := st.report(rep(step, wire.MachineSetupStateRunning), now); err != nil {
		t.Fatal(err)
	}
	later := now.Add(3 * time.Minute)
	if got := st.wire(later, s.readSetupTimes(ctx, st)).Steps[0].Slower; got == nil || !*got {
		t.Fatal("slower than its median")
	}
	if _, err := sweep(ctx, records.New(mem), now.Add(setupTimesKept+time.Minute), mostPerSweep, nil); err != nil {
		t.Fatal(err)
	}
	if n := count(step); n != 0 {
		t.Fatalf("%d left after 90 days", n)
	}
	if got := st.wire(later, s.readSetupTimes(ctx, st)).Steps[0].Slower; got != nil {
		t.Fatal("slower with no times left")
	}
}

// #7528: a made machine's Your set-up, sent by itself, says why while the sender tries again,
// and fails with the reason when it gives up, so its projects do not wait with no words. A step
// that began on the machine keeps what the machine says.
func TestYourSetUpSaysWhyItsAutomaticSendFailed(t *testing.T) {
	t.Parallel()
	p := startPlane(t, store.NewMemory(), controllink.NewPrivateKey())
	ctx := context.Background()
	const made = "notsent"
	for _, id := range setupSteps[:4] {
		p.s.madeStep(made, rep(id, wire.MachineSetupStateRunning))
		p.s.madeStep(made, rep(id, wire.MachineSetupStateDone))
	}
	notInLock := &providers.Failure{Code: wire.FailureNotInLock, Message: "This machine is not in your lock."}
	// No Your set-up in the set-up: nothing changes.
	p.s.setupNotSent(made, "mac", notInLock, true)
	if stored, _, _ := p.s.readMachineSetup(ctx, made); stored.index(wire.MachineSetupStepIDUser) >= 0 {
		t.Fatalf("a set-up with no Your set-up got one: %+v", stored.Steps)
	}
	p.s.setupAsked(ctx, made, true)
	user := func() storedSetupStep {
		t.Helper()
		stored, _, err := p.s.readMachineSetup(ctx, made)
		if err != nil || stored == nil {
			t.Fatal(err)
		}
		return *stored.step(wire.MachineSetupStepIDUser)
	}
	p.s.setupNotSent(made, "mac", notInLock, false)
	if u := user(); u.State != wire.MachineSetupStateNeedsYou || !strings.Contains(u.Detail, "lock") {
		t.Fatalf("while the sender tries again: %+v", u)
	}
	p.s.setupNotSent(made, "mac", notInLock, true)
	u := user()
	if u.State != wire.MachineSetupStateFailed || !strings.Contains(u.Error, "mac could not send setup.sh: This machine is not in your lock. Use Send Set-up") {
		t.Fatalf("after the last try: %+v", u)
	}
	// Send Set-up then reaches it, and it runs: a send that fails after does not change it.
	hash := strings.Repeat("a", 64)
	if err := p.s.setupStep(ctx, made, wire.MachineSetupReport{Step: wire.MachineSetupStepIDUser, State: wire.MachineSetupStateRunning, Hash: &hash}); err != nil {
		t.Fatal(err)
	}
	p.s.setupNotSent(made, "mac", &providers.Failure{Code: providers.CodeHostOffline, Message: "notsent is offline."}, false)
	if u := user(); u.State != wire.MachineSetupStateRunning || u.Error != "" {
		t.Fatalf("a failed send changed a running Your set-up: %+v", u)
	}

	// Any other refusal fails the step at once: the sender does not try it again.
	const other = "refused"
	for _, id := range setupSteps[:4] {
		p.s.madeStep(other, rep(id, wire.MachineSetupStateRunning))
		p.s.madeStep(other, rep(id, wire.MachineSetupStateDone))
	}
	p.s.setupAsked(ctx, other, true)
	p.s.setupNotSent(other, "mac", &providers.Failure{Code: providers.CodeHostOffline, Message: "refused did not answer"}, false)
	stored, _, _ := p.s.readMachineSetup(ctx, other)
	if u := stored.step(wire.MachineSetupStepIDUser); u.State != wire.MachineSetupStateFailed || !strings.Contains(u.Error, "refused did not answer. Use") {
		t.Fatalf("an offline target: %+v", u)
	}
}

// #7544: the sender said it sends a made machine's setup.sh, then said nothing more (it stopped,
// could not sign, or lost its link). After userSendPatience, machine/setupWork fails Your set-up
// with words and ends the host's wait. A step that began, or one still in time, waits on. A
// setup.sh that comes after still runs.
func TestYourSetUpThatNeverBeganFailsWithWords(t *testing.T) {
	t.Parallel()
	p := startPlane(t, store.NewMemory(), controllink.NewPrivateKey())
	ctx := context.Background()
	made := func(host string) {
		t.Helper()
		for _, id := range setupSteps[:4] {
			p.s.madeStep(host, rep(id, wire.MachineSetupStateRunning))
			p.s.madeStep(host, rep(id, wire.MachineSetupStateDone))
		}
		p.s.setupAsked(ctx, host, true)
	}
	askedAgo := func(host string, ago time.Duration) {
		t.Helper()
		_, err := p.s.changeMachineSetup(ctx, host, false, func(st *storedSetup) error {
			at := time.Now().Add(-ago)
			st.UserAskedAt = &at
			return nil
		})
		must(t, err)
	}
	user := func(host string) storedSetupStep {
		t.Helper()
		stored, _, err := p.s.readMachineSetup(ctx, host)
		if err != nil || stored == nil {
			t.Fatal(err)
		}
		return *stored.step(wire.MachineSetupStepIDUser)
	}
	work := func(host string) wire.MachineSetupWork {
		t.Helper()
		got, err := p.s.setupWork(ctx, host)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}

	const silent = "silent"
	made(silent)
	if got := work(silent); got.WaitUser == nil || !*got.WaitUser {
		t.Fatalf("in time, the host does not wait: %+v", got)
	}
	askedAgo(silent, userSendPatience)
	got := work(silent)
	if got.UserFailed == nil || !*got.UserFailed || got.WaitUser != nil {
		t.Fatalf("after the limit, the host still waits: %+v", got)
	}
	if u := user(silent); u.State != wire.MachineSetupStateFailed || !strings.Contains(u.Error, "setup.sh did not come in 15 minutes") || !strings.Contains(u.Error, "Use Send Set-up") {
		t.Fatalf("no words: %+v", u)
	}
	stored, _, _ := p.s.readMachineSetup(ctx, silent)
	if projects := stored.step(wire.MachineSetupStepIDProjects); projects.Detail != notStartedWords {
		t.Fatalf("the projects do not say why: %+v", projects)
	}
	// setup.sh comes after all: it runs, and the host waits for it again.
	hash := strings.Repeat("a", 64)
	must(t, p.s.setupStep(ctx, silent, wire.MachineSetupReport{Step: wire.MachineSetupStepIDUser, State: wire.MachineSetupStateRunning, Hash: &hash}))
	if got := work(silent); got.WaitUser == nil || !*got.WaitUser || user(silent).State != wire.MachineSetupStateRunning {
		t.Fatalf("a late setup.sh: %+v %+v", got, user(silent))
	}

	// One that waits for the lock, as the sender said (#7528), and then hears no more, fails too.
	const locked = "locked"
	made(locked)
	p.s.setupNotSent(locked, "mac", &providers.Failure{Code: wire.FailureNotInLock, Message: "This machine is not in your lock."}, false)
	askedAgo(locked, userSendPatience+time.Minute)
	if got := work(locked); got.UserFailed == nil || user(locked).State != wire.MachineSetupStateFailed {
		t.Fatalf("a Your set-up that waits for the lock for ever: %+v %+v", got, user(locked))
	}

	// One that began on the machine is never failed by the limit: it has its own.
	const began = "began"
	made(began)
	must(t, p.s.setupStep(ctx, began, wire.MachineSetupReport{Step: wire.MachineSetupStepIDUser, State: wire.MachineSetupStateNeedsYou, Hash: &hash}))
	askedAgo(began, time.Hour)
	if got := work(began); got.WaitUser == nil || user(began).State != wire.MachineSetupStateNeedsYou {
		t.Fatalf("a Your set-up that began was failed: %+v %+v", got, user(began))
	}
}

// #7544: a record from before userAskedAt counts from the compare step's end.
func TestYourSetUpWithNoAskTimeCountsFromTheCompare(t *testing.T) {
	t.Parallel()
	now := time.Now()
	st := newStoredSetup(now.Add(-time.Hour))
	runSteps(t, st, now.Add(-time.Hour), setupSteps[:4]...)
	st.Expect, st.UserAsked = "123456", true
	must(t, st.add(wire.MachineSetupStepIDUser))
	if !st.userNeverBegan(now) {
		t.Fatal("an old record never ends its wait")
	}
	if st.userNeverBegan(now.Add(-time.Hour)) {
		t.Fatal("it ended in time")
	}
	st.UserLate = true
	if st.userNeverBegan(now) {
		t.Fatal("a late Your set-up, which the projects do not wait for, was failed")
	}
}

// #7545: Try Again on a Your set-up that never got a script asks its sender again, as the
// automatic send does. A sender that does not send it fails the step again, with words.
// A step that ran a script waits for the host to run its copy.
func TestTryAgainOnAYourSetUpWithNoScriptAsksTheSenderAgain(t *testing.T) {
	t.Parallel()
	p := startPlane(t, store.NewMemory(), controllink.NewPrivateKey())
	ctx := context.Background()
	made := func(host string) {
		t.Helper()
		for _, id := range setupSteps[:4] {
			p.s.madeStep(host, rep(id, wire.MachineSetupStateRunning))
			p.s.madeStep(host, rep(id, wire.MachineSetupStateDone))
		}
		p.s.setupAsked(ctx, host, true)
	}
	stored := func(host string) *storedSetup {
		t.Helper()
		st, _, err := p.s.readMachineSetup(ctx, host)
		if err != nil || st == nil {
			t.Fatal(err)
		}
		return st
	}

	const silent = "silent"
	made(silent)
	_, err := p.s.changeMachineSetup(ctx, silent, false, func(st *storedSetup) error {
		at := time.Now().Add(-userSendPatience - time.Minute)
		st.UserAskedAt = &at
		return nil
	})
	must(t, err)
	p.s.endUserNeverBegan(ctx, silent)
	if u := stored(silent).step(wire.MachineSetupStepIDUser); u.State != wire.MachineSetupStateFailed {
		t.Fatalf("not failed after 15 minutes: %+v", u)
	}
	before := time.Now()
	if err := p.s.retrySetup(ctx, silent); err != nil {
		t.Fatalf("Try Again refused: %v", err)
	}
	st := stored(silent)
	if st.UserAskedAt == nil || st.UserAskedAt.Before(before) {
		t.Fatalf("the sender was not asked again: %v", st.UserAskedAt)
	}
	// This plane has no sender for the machine, so nothing is sent: the step says so.
	if u := st.step(wire.MachineSetupStepIDUser); u.State != wire.MachineSetupStateFailed ||
		!strings.Contains(u.Error, "setup.sh was not sent again") || !strings.Contains(u.Error, "Use Send Set-up") {
		t.Fatalf("a sender that does not send: %+v", u)
	}
	// The other steps are as they were.
	for _, id := range setupSteps[:4] {
		if s := st.step(id); s.State != wire.MachineSetupStateDone {
			t.Fatalf("Try Again changed %s: %+v", id, s)
		}
	}

	// A Your set-up that ran a script and failed runs again on the machine.
	const ran = "ran"
	made(ran)
	hash := strings.Repeat("b", 64)
	for _, state := range []wire.MachineSetupState{wire.MachineSetupStateRunning, wire.MachineSetupStateFailed} {
		must(t, p.s.setupStep(ctx, ran, wire.MachineSetupReport{Step: wire.MachineSetupStepIDUser, State: state, Hash: &hash}))
	}
	must(t, p.s.retrySetup(ctx, ran))
	work, err := p.s.setupWork(ctx, ran)
	must(t, err)
	if work.Retry == nil || *work.Retry != wire.MachineSetupStepIDUser || work.WaitUser == nil || !*work.WaitUser {
		t.Fatalf("the host must run the saved script before projects: %+v", work)
	}
}

func TestMachineSetupAcknowledgesReportsFromEarlierAttempts(t *testing.T) {
	t.Parallel()
	now := time.Now()
	st := newStoredSetup(now)
	step := wire.MachineSetupStepIDCreate
	for _, report := range []wire.MachineSetupReport{
		{Step: step, State: wire.MachineSetupStateDone, Attempt: new(int64(1))},
		{Step: step, State: wire.MachineSetupStateRunning, Attempt: new(int64(2))},
		{Step: step, State: wire.MachineSetupStateDone, Attempt: new(int64(1))},
	} {
		if _, _, err := st.report(report, now); err != nil {
			t.Fatal(err)
		}
	}
	if got := st.step(step); got.State != wire.MachineSetupStateRunning || got.Attempt != 2 {
		t.Fatalf("stale report changed the current attempt: %+v", got)
	}
}

func TestMachineSetupJoinDeadlineSurvivesControlPlaneRestart(t *testing.T) {
	t.Parallel()
	mem := store.NewMemory()
	private := controllink.NewPrivateKey()
	withProviders := func(c *Config) { c.ProviderHome = t.TempDir() }
	before := startPlaneWith(t, mem, private, withProviders)
	const host = "join-deadline-test"
	before.s.madeStep(host, rep(wire.MachineSetupStepIDCreate, wire.MachineSetupStateDone))
	before.s.keepJoinWait(providers.JoinWait{Host: host, Name: "joining-machine", Provider: "do-1",
		Workspace: "waiting-workspace", Deadline: time.Now().Add(-time.Second)})
	before.s.Stop()
	after := startPlaneWith(t, mem, private, withProviders)
	waitFor(t, func() bool {
		st, _, err := after.s.readMachineSetup(t.Context(), host)
		return err == nil && st != nil && st.step(wire.MachineSetupStepIDJoin).State == wire.MachineSetupStateFailed
	})
}

// A guided Coder set-up's join wait keeps InstallFirst through a restart (#10584): the
// listing of its workspace running never says Join machine runs ahead of Create machine.
func TestACoderJoinWaitKeepsInstallFirst(t *testing.T) {
	t.Parallel()
	p := startPlane(t, store.NewMemory(), controllink.NewPrivateKey())
	const host = "coder-join-wait"
	p.s.madeStep(host, rep(wire.MachineSetupStepIDCreate, wire.MachineSetupStateRunning))
	p.s.keepJoinWait(providers.JoinWait{Host: host, Name: "dev-box", Provider: "coder-1",
		Workspace: "w1", Deadline: time.Now().Add(time.Hour), InstallFirst: true})
	var found *providers.JoinWait
	for _, wait := range p.s.joinWaits() {
		if wait.Host == host {
			found = &wait
		}
	}
	if found == nil || !found.InstallFirst {
		t.Fatalf("wait: %+v", found)
	}
}

func TestNewMachineRequiresPullableProjects(t *testing.T) {
	t.Parallel()
	p := startPlane(t, store.NewMemory(), controllink.NewPrivateKey())
	mac := p.host("MAC")
	_, owner := p.client("Alex's Mac")
	person := p.s.ownerOf(mac.member.Host)
	joinFolders(t, p, mac.member.Host,
		wire.JoinedFolder{Folder: "file:///work/one", Name: "One", Project: "p-one",
			Origin: new("https://github.com/example/one.git")},
		wire.JoinedFolder{Folder: "file:///work/two", Name: "Two", Project: "p-two",
			Origin: new("https://github.com/example/two.git")},
		wire.JoinedFolder{Folder: "file:///work/local", Name: "Local", Project: "p-local"})
	for _, ids := range [][]string{nil, {"p-local"}, {"p-one", "p-missing"}} {
		if err := p.s.validateMachineProjects(person, ids); err == nil {
			t.Fatalf("accepted %v", ids)
		}
	}
	if got := len(listedProjects(t, owner)); got != 3 {
		t.Fatalf("listed %d projects, want 3", got)
	}
	ids := []string{"p-one", "p-two"}
	if err := p.s.validateMachineProjects(person, ids); err != nil {
		t.Fatal(err)
	}
	if err := p.s.keepProjectPulls("new-machine", person, ids, nil); err != nil {
		t.Fatal(err)
	}
	kept, _, err := p.s.readMachineSetup(context.Background(), "new-machine")
	if err != nil || kept == nil || strings.Join(kept.ProjectIDs, ",") != "p-one,p-two" {
		t.Fatalf("kept %+v, %v", kept, err)
	}
}

// #9831: a Coder set-up installs over coder ssh before its machine joins. Install Agents comes
// ahead of Join machine, begins when Create machine is done, and the host's own reports after
// it joins (steps 1 and 2 done, then install's lines and its end) are all taken, so its queue
// never stalls. Compare waits for both.
func TestACoderSetUpInstallsBeforeItJoins(t *testing.T) {
	t.Parallel()
	now := time.Now()
	st := newStoredSetup(now)
	st.installFirst()
	if st.Steps[1].ID != wire.MachineSetupStepIDInstall || st.Steps[2].ID != wire.MachineSetupStepIDJoin {
		t.Fatalf("install before join: %+v", st.Steps[:3])
	}
	if !st.readable() {
		t.Fatal("an install-first set-up reads")
	}
	if _, _, err := st.report(rep(wire.MachineSetupStepIDInstall, wire.MachineSetupStateRunning), now); err == nil {
		t.Fatal("install waits for create")
	}
	// The control plane: Coder's build, then the SSH check and the install line.
	for _, r := range []wire.MachineSetupReport{rep(wire.MachineSetupStepIDCreate, wire.MachineSetupStateRunning),
		rep(wire.MachineSetupStepIDCreate, wire.MachineSetupStateDone), rep(wire.MachineSetupStepIDInstall, wire.MachineSetupStateRunning),
		rep(wire.MachineSetupStepIDJoin, wire.MachineSetupStateRunning)} {
		if _, _, err := st.report(r, now); err != nil {
			t.Fatalf("%s %s: %v", r.Step, r.State, err)
		}
	}
	// The host, once it joined: its prelude, then its install's own lines and end.
	for _, r := range []wire.MachineSetupReport{rep(wire.MachineSetupStepIDCreate, wire.MachineSetupStateDone),
		rep(wire.MachineSetupStepIDJoin, wire.MachineSetupStateDone)} {
		if _, _, err := st.report(r, now); err != nil {
			t.Fatalf("prelude %s: %v", r.Step, err)
		}
	}
	if _, _, err := st.report(rep(wire.MachineSetupStepIDCompare, wire.MachineSetupStateRunning), now); err == nil {
		t.Fatal("compare waits for install")
	}
	for _, r := range []wire.MachineSetupReport{rep(wire.MachineSetupStepIDInstall, wire.MachineSetupStateRunning),
		rep(wire.MachineSetupStepIDInstall, wire.MachineSetupStateDone), rep(wire.MachineSetupStepIDCompare, wire.MachineSetupStateRunning)} {
		if _, _, err := st.report(r, now); err != nil {
			t.Fatalf("host %s %s: %v", r.Step, r.State, err)
		}
	}
	// A failed SSH check fails install before the machine joined; join never ran.
	failed := newStoredSetup(now)
	failed.installFirst()
	msg := "SSH check failed: the workspace agent is not connected. Install did not start."
	for _, r := range []wire.MachineSetupReport{rep(wire.MachineSetupStepIDCreate, wire.MachineSetupStateDone),
		{Step: wire.MachineSetupStepIDInstall, State: wire.MachineSetupStateFailed, Error: &msg}} {
		if _, _, err := failed.report(r, now); err != nil {
			t.Fatal(err)
		}
	}
	if s := failed.failedStep(); s == nil || s.ID != wire.MachineSetupStepIDInstall || failed.step(wire.MachineSetupStepIDJoin).State != wire.MachineSetupStateWaiting {
		t.Fatalf("failed: %+v", failed.Steps)
	}
}
