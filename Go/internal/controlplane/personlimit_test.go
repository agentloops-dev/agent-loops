package controlplane

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// #7019: at the people's limit an invite and an invite's code are refused, each with words,
// and the code is not spent.
func TestNewPeopleAreRefusedAtTheLimit(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	p := startPlane(t, store.NewMemory(), controllink.NewPrivateKey())
	_, owner := p.client("Alex's Mac")
	var invited wire.PersonInvited
	must(t, json.Unmarshal(call(t, owner, "", "people/invite", wire.PersonInvite{Name: "Sam", Role: wire.UserRoleMember}), &invited))

	// To a few bytes of the limit, so nobody fits.
	var filler []string
	for size := 15 << 10; size > 8; {
		id := records.NewPersonID()
		err := p.s.records.SavePerson(ctx, records.Person{ID: id, Name: strings.Repeat("n", size)})
		var full *records.PersonLimitError
		switch {
		case err == nil:
			filler = append(filler, id)
		case errors.As(err, &full):
			size /= 2
		default:
			t.Fatal(err)
		}
	}

	const words = "keeps as many people as it can"
	if e := callError(t, owner, "", "people/invite", wire.PersonInvite{Name: "Eve", Role: wire.UserRoleMember}); !strings.Contains(e, words) {
		t.Fatal(e)
	}
	code, err := controllink.ParseCode(invited.Text)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := controllink.PairClient(ctx, code, "Sam's Mac"); err == nil || !strings.Contains(err.Error(), words) {
		t.Fatalf("the invite: %v", err)
	}
	// Once there is room, the same code works.
	call(t, owner, "", "people/remove", wire.PersonRequest{User: filler[0]})
	if _, err := controllink.PairClient(ctx, code, "Sam's Mac"); err != nil {
		t.Fatal(err)
	}
	p.waitFor(func() bool { return storeHolds(t, p.store, "people/refusedFull") }, "the audit says the people are at their limit")
}
