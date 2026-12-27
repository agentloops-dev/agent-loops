package records

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
)

// #7019: a record over its largest is refused; one that is larger already, from before the
// limit, opens, and what the control plane notes on it still changes. It refuses only a
// change that says more of the person.
func TestAPersonRecordHasALargestSize(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := store.NewMemory()
	r := New(s)
	p := Person{ID: "big", Name: strings.Repeat("n", PersonMostBytes)}
	var limit *PersonLimitError
	if err := r.SavePerson(ctx, p); !errors.As(err, &limit) {
		t.Fatalf("a record over the largest: %v", err)
	}
	data, err := Encode(p)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Put(ctx, PersonKey(p.ID), data, store.Absent); err != nil {
		t.Fatal(err)
	}
	if err := r.Load(ctx); err != nil {
		t.Fatal(err)
	}
	p.Kind = KindPerson
	if err := r.SavePerson(ctx, p); err != nil {
		t.Fatalf("a kind: %v", err)
	}
	p.SignIns = append(p.SignIns, SignIn{Provider: "google", Account: "b"})
	if err := r.SavePerson(ctx, p); !errors.As(err, &limit) {
		t.Fatalf("grew: %v", err)
	}
}
