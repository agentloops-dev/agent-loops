package leadtargets

import (
	"context"
	"errors"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
)

func revision(t *testing.T, l Ledger) uint64 {
	t.Helper()
	r, err := l.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return r.Revision
}

// The old leads come in once: a running, a queued and an archived lead each become their
// target's lead, and the same import again changes nothing (#8108).
func TestImportIsRepeatable(t *testing.T) {
	ctx := context.Background()
	l := Ledger{Store: store.NewMemory(), Key: "scope.json"}
	imports := []struct {
		target  Target
		session string
		state   string
	}{{issue(1), uuid(1), Active}, {issue(2), uuid(2), Queued}, {issue(3), uuid(3), Ended}}
	for range 2 {
		for _, i := range imports {
			lead, err := l.Import(ctx, "mac", i.target, i.session, i.state)
			if err != nil || lead.Session != i.session || lead.State != i.state || lead.Machine != "mac" {
				t.Fatalf("import %s: %+v %v", i.target.Ref, lead, err)
			}
		}
		if cut, _, err := l.MarkImported(ctx, "mac"); err != nil || !cut {
			t.Fatalf("cutover: %v %v", cut, err)
		}
	}
	before := revision(t, l)
	for _, i := range imports {
		if _, err := l.Import(ctx, "mac", i.target, i.session, i.state); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := l.MarkImported(ctx, "mac"); err != nil {
		t.Fatal(err)
	}
	if after := revision(t, l); after != before {
		t.Fatalf("a second run changed the record: revision %d, then %d", before, after)
	}
	// An archived lead does not take the place of a newer ended one, and holds nothing.
	if lead, _ := l.Import(ctx, "mac", issue(3), uuid(4), Ended); lead.Session != uuid(3) {
		t.Fatalf("an older archived lead: %+v", lead)
	}
	if lead, made, err := l.Reserve(ctx, "mac", issue(3), uuid(5), ""); err != nil || !made || lead.Session != uuid(5) {
		t.Fatalf("an ended lead's target can be led again: %+v %v %v", lead, made, err)
	}
}

// Two sessions that claim one target are both kept; no new start until a person confirms one,
// and the claim not confirmed does not come back with the next import (#8108).
func TestAConflictDefersStartsUntilConfirmed(t *testing.T) {
	ctx := context.Background()
	l := ledger(nil)
	if _, err := l.Import(ctx, "mac", issue(1), uuid(1), Active); err != nil {
		t.Fatal(err)
	}
	lead, err := l.Import(ctx, "linux", issue(1), uuid(2), Active)
	if err != nil || lead.Session != uuid(1) || len(lead.Conflicts) != 1 || lead.Conflicts[0].Session != uuid(2) {
		t.Fatalf("the second claim: %+v %v", lead, err)
	}
	before := revision(t, l)
	if _, err := l.Import(ctx, "linux", issue(1), uuid(2), Active); err != nil || revision(t, l) != before {
		t.Fatalf("the same claim again changed the record: %v", err)
	}
	if got, made, err := l.Reserve(ctx, "mac", issue(1), uuid(3), ""); !errors.Is(err, ErrConflict) || made || got.Session != uuid(1) {
		t.Fatalf("a start while two claim it: %+v %v %v", got, made, err)
	}
	if _, err := l.Confirm(ctx, issue(1), uuid(9)); !errors.Is(err, ErrNotHolder) {
		t.Fatalf("a session that claims nothing was confirmed: %v", err)
	}
	lead, err = l.Confirm(ctx, issue(1), uuid(2))
	if err != nil || lead.Session != uuid(2) || lead.Machine != "linux" || len(lead.Conflicts) != 0 {
		t.Fatalf("confirm the claim: %+v %v", lead, err)
	}
	if lead, _ := l.Import(ctx, "mac", issue(1), uuid(1), Active); lead.Session != uuid(2) || len(lead.Conflicts) != 0 {
		t.Fatalf("the claim not confirmed came back: %+v", lead)
	}
	if got, made, err := l.Reserve(ctx, "mac", issue(1), uuid(3), ""); err != nil || made || got.Session != uuid(2) {
		t.Fatalf("a start after the confirm gets the confirmed lead: %+v %v %v", got, made, err)
	}
}

// A machine of the scope that has not brought its leads in (it is offline) holds the cutover:
// every start is deferred, with nothing reserved (#8108).
func TestAnOfflineMachineDefersTheCutover(t *testing.T) {
	ctx := context.Background()
	l := Ledger{Store: store.NewMemory(), Key: "scope.json", Machines: []string{"linux", "mac"}}
	cut, waiting, err := l.MarkImported(ctx, "mac")
	if err != nil || cut || len(waiting) != 1 || waiting[0] != "linux" {
		t.Fatalf("one machine of two: %v %v %v", cut, waiting, err)
	}
	if _, _, err := l.Reserve(ctx, "mac", issue(1), uuid(1), ""); !errors.Is(err, ErrDeferred) {
		t.Fatalf("a start before the cutover: %v", err)
	}
	if r, _ := l.Snapshot(ctx); len(r.Leads) != 0 {
		t.Fatalf("a deferred start reserved: %+v", r.Leads)
	}
	if cut, _, err := l.MarkImported(ctx, "linux"); err != nil || !cut {
		t.Fatalf("both machines: %v %v", cut, err)
	}
	if _, made, err := l.Reserve(ctx, "mac", issue(1), uuid(1), ""); err != nil || !made {
		t.Fatalf("a start after the cutover: %v %v", made, err)
	}
}

// Autopilot's choice is on the issue: the import of the old scheduler's work turns it on, a
// person's choice stays over a later import, and a lead's start keeps it (#8108).
func TestEnrollKeepsAPersonsChoice(t *testing.T) {
	ctx := context.Background()
	l := ledger(nil)
	if lead, err := l.Enroll(ctx, issue(1), true, true); err != nil || !lead.Autopilot || lead.AutopilotSet || lead.Session != "" {
		t.Fatalf("the import: %+v %v", lead, err)
	}
	if answer, err := l.Apply(ctx, "host", &Request{Operation: OpLookup, Target: issue(1)}); err != nil || answer.Lead == nil || !answer.Lead.Autopilot {
		t.Fatalf("an enrolled issue with no lead: %+v %v", answer, err)
	}
	if lead, err := l.Enroll(ctx, issue(2), false, false); err != nil || lead.Autopilot {
		t.Fatalf("off on an issue with no record: %+v %v", lead, err)
	}
	if lead, err := l.Enroll(ctx, issue(1), false, false); err != nil || lead.Autopilot || !lead.AutopilotSet {
		t.Fatalf("the person's off: %+v %v", lead, err)
	}
	if answer, err := l.Apply(ctx, "host", &Request{Operation: OpLookup, Target: issue(1)}); err != nil || answer.Lead != nil {
		t.Fatal("a record with no lead and no Autopilot is kept")
	}
	if _, err := l.Enroll(ctx, issue(3), true, false); err != nil {
		t.Fatal(err)
	}
	if lead, err := l.Enroll(ctx, issue(3), false, true); err != nil || !lead.Autopilot {
		t.Fatalf("an import over the person's choice: %+v %v", lead, err)
	}
	if lead, _, err := l.Reserve(ctx, "mac", issue(3), uuid(1), ""); err != nil || !lead.Autopilot || !lead.AutopilotSet {
		t.Fatalf("a start dropped the choice: %+v %v", lead, err)
	}
	if _, err := l.Enroll(ctx, Target{Kind: KindLane, Ref: "github:lane:acme/app#x"}, true, false); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a lane enrolled: %v", err)
	}
}
