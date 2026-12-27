package controlplane

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// #5272: a machine's machine/hello at a new version keeps a change, newest first;
// machines/versions answers the version now to the machine's person only.
func TestMachineVersionsKeepEachChange(t *testing.T) {
	t.Parallel()
	p := startPlane(t, store.NewMemory(), controllink.NewPrivateKey())
	box := p.host("OWNERS-MAC")
	host := box.member.Host
	_, owner := p.client("Owner's window")
	bea := p.invite(owner, "Bea", wire.UserRoleMember)
	hello := func(version string) {
		t.Helper()
		params, _ := json.Marshal(wire.MachineHello{Version: version, Platform: "macOS", MachineID: "OWNERS-MAC"})
		if _, err := p.s.methods.HostSaid(host, "machine/hello", params); err != nil {
			t.Fatal(err)
		}
	}
	versions := func() wire.MachineVersions {
		t.Helper()
		var v wire.MachineVersions
		if err := json.Unmarshal(call(t, owner, "", "machines/versions", wire.MachineRequest{Host: wire.MachineRef(host)}), &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	changes := func() []versionChange {
		t.Helper()
		_, c, err := p.s.machineVersions(context.Background(), host)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}

	// The fake host said its own hello at connect; the same version again is no change.
	hello("0.18.0")
	base := len(changes())
	hello("0.18.0")
	before := versions()
	if before.Version != "0.18.0" || before.FirstSeen == nil || before.Seen == nil || len(changes()) != base {
		t.Fatalf("the same version, no new change: %+v", before)
	}
	p.s.uplinkEnded(host)
	ended := versions().Seen
	if ended == nil || *ended < *before.Seen {
		t.Fatalf("the uplink's end is when it was last seen: %v, before %v", ended, before.Seen)
	}

	hello("0.18.1-dev.544+g8162a5a06")
	after := versions()
	all := changes()
	if after.Version != "0.18.1-dev.544+g8162a5a06" || deref(after.Previous) != "0.18.0" || len(all) != base+1 ||
		all[0].Version != after.Version || wire.DateOf(all[0].At) != *after.FirstSeen {
		t.Fatalf("one change: %+v %+v", after, all)
	}

	// Someone else's machine is no machine of theirs.
	if e := callError(t, bea.window, "", "machines/versions", wire.MachineRequest{Host: wire.MachineRef(host)}); e == "" {
		t.Fatal("Bea read the owner's machine")
	}
	// A removed machine's versions go with it.
	if gone, err := p.s.methods.removeHost(context.Background(), host, Caller{}); err != nil || !gone {
		t.Fatal(gone, err)
	}
	if object, _ := p.s.cfg.Store.Get(context.Background(), machineVersionsKey(host)); object != nil {
		t.Fatal("kept after the machine went")
	}
}

// #5272: at most 20 changes a machine, the oldest go first.
func TestMachineVersionsAreBounded(t *testing.T) {
	t.Parallel()
	p := startPlane(t, store.NewMemory(), controllink.NewPrivateKey())
	ctx, at := context.Background(), time.Date(2026, 11, 13, 15, 0, 0, 0, time.UTC)
	for i := range mostMachineVersions + 5 {
		if err := p.s.noteVersion(ctx, "BOX", fmt.Sprintf("0.%d.0", i), at.Add(time.Duration(i)*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	_, changes, err := p.s.machineVersions(ctx, "BOX")
	if err != nil || len(changes) != mostMachineVersions {
		t.Fatalf("%d changes, %v", len(changes), err)
	}
	if newest, oldest := changes[0], changes[len(changes)-1]; newest.Version != "0.24.0" || oldest.Version != "0.5.0" {
		t.Fatalf("newest %s, oldest %s", newest.Version, oldest.Version)
	}
}

// A version's commit: the tag for X.Y.Z, the sha after +g, none for another form.
func TestAgentsCommit(t *testing.T) {
	t.Parallel()
	for version, want := range map[string]string{"0.24.0": "v0.24.0", "0.18.1-dev.544+g8162a5a06": "8162a5a06", "local": ""} {
		if got := agentsCommit(version); got != want {
			t.Errorf("%s: %q, want %q", version, got, want)
		}
	}
}
