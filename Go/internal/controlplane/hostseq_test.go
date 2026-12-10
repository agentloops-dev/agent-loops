package controlplane

import (
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/providers"
)

// #9035: each control/hostChanged counts one, and the row as machines/list reads it carries
// the count of the last note, so a client keeps the newest of a list answer and a note.
func TestHostNotesCarryARisingCount(t *testing.T) {
	t.Parallel()
	r := NewRouter(nil, nil)
	r.Know("box")
	seqOf := func() (int64, string) {
		d := r.Described("box")
		n, _ := d["seq"].(int64)
		from, _ := d["seqFrom"].(string)
		return n, from
	}
	first, from := seqOf()
	if from == "" {
		t.Fatal("a row names no run for its count")
	}
	state := "stopped"
	r.SetWorkspace("box", &providers.MachineWorkspace{HostState: &state})
	second, _ := seqOf()
	r.HostChanged("box", map[string]any{"setup": "x"})
	third, sameFrom := seqOf()
	if second <= first || third <= second {
		t.Fatalf("the count did not rise with each note: %d, %d, %d", first, second, third)
	}
	if sameFrom != from {
		t.Fatalf("one run named two runs: %q then %q", from, sameFrom)
	}
	// A workspace that did not change sends no note and counts nothing.
	r.SetWorkspace("box", &providers.MachineWorkspace{HostState: &state})
	if again, _ := seqOf(); again != third {
		t.Fatalf("no note, but the count went from %d to %d", third, again)
	}
	if other := NewRouter(nil, nil); other.seqFrom == from {
		t.Fatal("two runs have the same name, so their counts would be compared")
	}
}
