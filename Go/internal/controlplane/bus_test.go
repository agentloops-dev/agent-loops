package controlplane

import (
	"bytes"
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func prMerged(n int) wire.BusEvent {
	subject := wire.Ref{Provider: "github", Type: "pr", Topic: "alexec/agents", ID: strconv.Itoa(n)}
	return wire.BusEvent{Specversion: "1.0", ID: subject.String() + "@pr.merged", Type: "pr.merged", Provider: "github",
		Topic: "alexec/agents", Subject: &subject, Source: "github:alexec/agents", Time: "2026-11-11T17:02:11Z",
		Producer: "agents:machine:#mac-mini"}
}

func busSay[T any](t *testing.T, p *plane, host, method string, params any) T {
	t.Helper()
	raw, _ := json.Marshal(params)
	answer, err := p.s.methods.HostSaid(host, method, raw)
	if err != nil {
		t.Fatalf("%s: %v", method, err)
	}
	var out T
	b, _ := json.Marshal(answer)
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func str(s string) *string { return &s }

func TestBusMatches(t *testing.T) {
	t.Parallel()
	e := prMerged(7)
	for _, c := range []struct {
		match eventMatch
		want  bool
	}{
		{eventMatch{}, true},
		{eventMatch{Provider: str("github")}, true},
		{eventMatch{Provider: str("gitlab")}, false},
		{eventMatch{Type: str("pr.merged")}, true},
		{eventMatch{Type: str("pr.*")}, true},
		{eventMatch{Type: str("issue.*")}, false},
		{eventMatch{Type: str("pr.closed")}, false},
		{eventMatch{Topics: []string{"o/r", "alexec/agents"}}, true},
		{eventMatch{Topics: []string{"o/r"}}, false},
	} {
		if got := busMatches(c.match, &e); got != c.want {
			t.Errorf("%+v: %v", c.match, got)
		}
	}
}

// #4729: the sweep keeps the newest of each bus, and deletes the rest with their ids, so an
// id that went can come again.
func TestSweepBusKeepsTheNewest(t *testing.T) {
	t.Parallel()
	mem := store.NewMemory()
	ctx := context.Background()
	p := startPlane(t, mem, controllink.NewPrivateKey())
	host := p.host("MAC-A").member.Host
	events := []wire.BusEvent{prMerged(1), prMerged(2), prMerged(3), prMerged(4)}
	for _, e := range events {
		if _, err := p.s.busPublish(context.Background(), host, busTestPublish{Events: []wire.BusEvent{e}}, time.Now()); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Millisecond)
	}
	n, err := sweepBus(ctx, mem, 2, 1)
	if err != nil || n != 1 {
		t.Fatal(n, err)
	}
	n, err = sweepBus(ctx, mem, 2, 10)
	if err != nil || n != 1 {
		t.Fatal(n, err)
	}
	keys, _ := mem.List(ctx, busPrefix)
	if len(keys) != 4 {
		t.Fatalf("%v", keys)
	}
	got, err := p.s.busPublish(ctx, host, busTestPublish{Events: events}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if got != (busTestPublished{Kept: 2, Dropped: 2}) {
		t.Fatalf("%+v", got)
	}
}

// sealedCopy is a copy the control plane cannot open: bytes of the right size only.
func sealedCopy(machine string, fill byte) wire.BusSealedData {
	return wire.BusSealedData{Machine: machine, Sealed: wire.SealedEnvelope{
		Encapsulated: bytes.Repeat([]byte{4}, busEncapsulatedBytes), Ciphertext: bytes.Repeat([]byte{fill}, 200)}}
}

// #4732: bus/log is the caller's bus, newest first, narrowed by provider, type and topic,
// a page at a time.
func TestBusLogPagesNewestFirstAndNarrows(t *testing.T) {
	t.Parallel()
	p := startPlane(t, store.NewMemory(), controllink.NewPrivateKey())
	a := p.host("MAC-A").member.Host
	ctx := context.Background()
	at := time.Date(2026, 11, 11, 17, 0, 0, 0, time.UTC)
	jira := wire.BusEvent{Specversion: "1.0", ID: "jira:issue:abc#ABC-9@issue.created", Type: "issue.created", Provider: "jira",
		Topic: "abc", Source: "jira:abc", Time: "2026-11-11T17:00:00Z", Producer: "agents:machine:#linux-b"}
	sealed := prMerged(1)
	sealed.Sealed = []wire.BusSealedData{sealedCopy(a, 'a')}
	for i, e := range []wire.BusEvent{sealed, jira, prMerged(2), prMerged(3)} {
		if _, err := p.s.busPublish(ctx, a, busTestPublish{Events: []wire.BusEvent{e}}, at.Add(time.Duration(i)*time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	person := p.s.ownerOf(a)
	ids := func(page wire.BusLogPage) string {
		out := make([]string, 0, len(page.Events))
		for _, e := range page.Events {
			out = append(out, e.ID[strings.LastIndexByte(e.ID, '#')+1:])
		}
		return strings.Join(out, " ")
	}
	two := int64(2)
	first, err := p.s.busLog(ctx, person, wire.BusLogQuery{Limit: &two})
	if err != nil || ids(first) != "3@pr.merged 2@pr.merged" || !first.HasMore || first.Next == nil {
		t.Fatalf("%v %+v", err, first)
	}
	rest, _ := p.s.busLog(ctx, person, wire.BusLogQuery{Before: first.Next, Limit: &two})
	if ids(rest) != "ABC-9@issue.created 1@pr.merged" || rest.HasMore || rest.Next != nil {
		t.Fatalf("%+v", rest)
	}
	if rest.Events[1].Sealed != nil {
		t.Fatalf("bus/log gave the sealed data: %+v", rest.Events[1])
	}
	for _, c := range []struct {
		q    wire.BusLogQuery
		want string
	}{
		{wire.BusLogQuery{Provider: str("jira")}, "ABC-9@issue.created"},
		{wire.BusLogQuery{Type: str("pr.*")}, "3@pr.merged 2@pr.merged 1@pr.merged"},
		{wire.BusLogQuery{Topic: str("Alexec/Agents"), Type: str("pr.merged")}, "3@pr.merged 2@pr.merged 1@pr.merged"},
		{wire.BusLogQuery{Topic: str("abc"), Provider: str("github")}, ""},
	} {
		got, err := p.s.busLog(ctx, person, c.q)
		if err != nil || ids(got) != c.want {
			t.Errorf("%+v: %v %q, want %q", c.q, err, ids(got), c.want)
		}
	}
	// Another person's bus is empty.
	if other, _ := p.s.busLog(ctx, "someone-else", wire.BusLogQuery{}); len(other.Events) != 0 {
		t.Fatalf("someone else reads %+v", other)
	}
}

// busTestPublish and busPublish seed the bus log: the old bus/publish is gone (#10420), but
// stored v1/bus/ records stay readable through bus/log until the sweep ages them out.
type busTestPublished struct{ Kept, Dropped int }

type busTestPublish struct{ Events []wire.BusEvent }

func (s *Service) busPublish(ctx context.Context, host string, p busTestPublish, now time.Time) (busTestPublished, error) {
	bus := busOf(s.ownerOf(host))
	out := busTestPublished{}
	for i := range p.Events {
		e := &p.Events[i]
		hash := busIDHash(e.ID)
		logKey := busLogKey(bus, now, hash)
		mark, err := records.Encode(map[string]any{"id": e.ID, "log": logKey, "at": records.At(now)})
		if err != nil {
			return out, err
		}
		if _, err := s.cfg.Store.Put(ctx, busIDKey(bus, hash), mark, store.Absent); err != nil {
			if store.IsConflict(err) {
				out.Dropped++
				continue
			}
			return out, err
		}
		body, _ := json.Marshal(*e)
		if _, err := s.cfg.Store.Put(ctx, logKey, body, store.Always); err != nil {
			return out, err
		}
		out.Kept++
	}
	return out, nil
}
