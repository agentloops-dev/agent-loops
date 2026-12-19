package hostsetup

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// partialHost is fakeHost with Antigravity's install failing while broken is true (#8307).
func partialHost(t *testing.T, l Layout, started *int, broken *bool, failing ...string) Deps {
	t.Helper()
	// Joined and running already: the steps under test come after the join.
	must(t, os.MkdirAll(l.Root, 0o700))
	must(t, os.WriteFile(filepath.Join(l.Root, "control-host.json"), []byte("{}"), 0o600))
	*started = 1
	d := fakeHost(t, l, started)
	fails := func(id string) bool {
		for _, f := range failing {
			if f == id {
				return *broken
			}
		}
		return false
	}
	status := func(id string) wire.RuntimeStatus {
		if fails(id) {
			return wire.RuntimeStatus{Runtime: wire.Runtime{ID: id}, Availability: wire.RuntimeAvailability{
				InstallFailed: &wire.RuntimeAvailabilityInstallFailed{Reason: "npm said 404"}}}
		}
		v := "1.2." + id
		return wire.RuntimeStatus{Runtime: wire.Runtime{ID: id}, Version: &v,
			Availability: wire.RuntimeAvailability{Available: &wire.RuntimeAvailabilityAvailable{Path: "/x"}}}
	}
	inner := d.Call
	d.Call = func(method string, params any) (json.RawMessage, error) {
		switch method {
		case wire.CallRuntimesInstall.Name:
			return json.Marshal(status(params.(wire.RuntimeRequest).RuntimeID))
		case wire.CallRuntimesList.Name:
			var all []wire.RuntimeStatus
			for _, id := range []string{"claude", "codex", "antigravity"} {
				all = append(all, status(id))
			}
			return json.Marshal(all)
		}
		return inner(method, params)
	}
	return d
}

func TestSomeRuntimesFailingWarnsAndTheSetUpGoesOnAndARetryClearsIt(t *testing.T) {
	o, l := options(t)
	o.Runtimes = []string{"claude", "codex", "antigravity"}
	project := t.TempDir()
	o.Projects = []string{project}
	started, broken := 0, true
	d := partialHost(t, l, &started, &broken, "antigravity")
	if err := Run(context.Background(), &o, &d); err != nil {
		t.Fatalf("a partial install failed the set-up: %v", err)
	}
	rs := reports(t, l)
	r := lastOf(rs, wire.MachineSetupStepIDRuntimes)
	if r.State != wire.MachineSetupStateDone || r.Warning == nil || !*r.Warning {
		t.Fatalf("runtimes = %+v, want done with a warning", r)
	}
	want := "This machine runs fewer runtimes. Not installed: antigravity: npm said 404. Installed: claude 1.2.claude · codex 1.2.codex"
	if *r.Detail != want {
		t.Fatalf("detail = %q", *r.Detail)
	}
	if p := lastOf(rs, wire.MachineSetupStepIDProjects); p.State != wire.MachineSetupStateDone {
		t.Fatalf("projects = %+v: the steps after runtimes did not go on", p)
	}

	broken = false
	if err := RetryStep(context.Background(), &o, &d, l.Root, wire.MachineSetupStepIDRuntimes); err != nil {
		t.Fatal(err)
	}
	r = lastOf(reports(t, l), wire.MachineSetupStepIDRuntimes)
	if r.State != wire.MachineSetupStateDone || r.Warning == nil || *r.Warning {
		t.Fatalf("after a retry = %+v, want done with no warning", r)
	}
	if *r.Detail != "claude 1.2.claude · codex 1.2.codex · antigravity 1.2.antigravity" {
		t.Fatalf("detail after a retry = %q", *r.Detail)
	}
}

func TestNoRuntimeInstalledFailsTheSetUp(t *testing.T) {
	o, l := options(t)
	o.Runtimes = []string{"claude", "antigravity"}
	started, broken := 0, true
	err := Run(context.Background(), &o, new(partialHost(t, l, &started, &broken, "claude", "antigravity")))
	if err == nil || !strings.Contains(err.Error(), "claude: npm said 404; antigravity: npm said 404") {
		t.Fatalf("err = %v", err)
	}
	if r := lastOf(reports(t, l), wire.MachineSetupStepIDRuntimes); r.State != wire.MachineSetupStateFailed {
		t.Fatalf("runtimes = %+v", r)
	}
}

func TestSignInLeavesOutARuntimeThatDidNotInstall(t *testing.T) {
	o, l := options(t)
	o.Runtimes = []string{"claude", "antigravity"}
	started, broken := 0, true
	d := partialHost(t, l, &started, &broken, "antigravity")
	rep, err := NewReporter(l.Root)
	must(t, err)
	if err := SignIn(t.Context(), &o, &d, rep, func(string, ...any) {}); err != nil {
		t.Fatal(err)
	}
	r := lastOf(reports(t, l), wire.MachineSetupStepIDSignIn)
	if r.State != wire.MachineSetupStateDone || *r.Detail != "claude signed in" {
		t.Fatalf("sign-in = %+v", r)
	}
}

func TestInstalledOfKeepsTheListWhenNoneIsInstalled(t *testing.T) {
	failed := wire.RuntimeStatus{Runtime: wire.Runtime{ID: "claude"},
		Availability: wire.RuntimeAvailability{InstallFailed: &wire.RuntimeAvailabilityInstallFailed{Reason: "no"}}}
	if got := installedOf([]wire.RuntimeStatus{failed}, []string{"claude"}); strings.Join(got, ",") != "claude" {
		t.Fatalf("installedOf = %v", got)
	}
}
