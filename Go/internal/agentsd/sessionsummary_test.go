package agentsd

import (
	"encoding/json"
	"strings"
	"sync"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func TestSessionSummaryFollowsTheWorkingTurn(t *testing.T) {
	d, _ := start(t, t.TempDir())
	t.Cleanup(d.Shutdown)
	a := seeded(t, d, t.TempDir(), func(a *wire.Agent) { a.State = wire.AgentStateRunning })
	read := func() wire.SessionSummary {
		t.Helper()
		got, err := d.summarise(wire.AgentRequest{AgentID: a.ID})
		must(t, err)
		return got
	}
	if got := read(); got.Text != "" || got.At != nil {
		t.Fatalf("empty session: %+v", got)
	}
	update := func(turn wire.UUID, text string) error {
		args := map[string]json.RawMessage{"text": asJSON(text), "turn": asJSON(turn)}
		_, err := d.updateSessionSummary(a.ID, args)
		return err
	}
	flag := func(on bool) {
		_, err := d.setPreferences(map[string]wire.JSONValue{summaryFlag: asJSON(on)})
		must(t, err)
	}
	l := d.live(a.ID)
	first, second := store.NewUUID(), store.NewUUID()
	before, _, err := d.Store.Transcript(a.ID, 0)
	must(t, err)
	l.beginSummaryTurn(first)
	if update(first, "off") == nil {
		t.Fatal("accepted while off")
	}
	flag(true)
	must(t, update(first, "Index built."))
	if got := read(); got.Text != "Index built." || got.At == nil {
		t.Fatalf("milestone: %+v", got)
	}
	must(t, update(first, "Waiting for approval."))
	saved := read()
	l.beginSummaryTurn(second)
	if update(first, "late") == nil {
		t.Fatal("accepted an older turn")
	}
	flag(false)
	if update(second, "off again") == nil {
		t.Fatal("accepted after disable")
	}
	if got := read(); got.Text != saved.Text || *got.At != *saved.At {
		t.Fatalf("lost blocker: %+v", got)
	}
	flag(true)
	// An exact fit of multibyte text is kept whole.
	exact := strings.Repeat("é", summaryTextLimit/2)
	must(t, update(second, exact))
	if got := read(); got.Text != exact || *got.ThroughTurn != second {
		t.Fatalf("new turn: %+v", got)
	}
	// Over the limit: the longest prefix ending in a complete sentence stays.
	long := "Built it. " + strings.Repeat("é", 300) + ". " + strings.Repeat("é", 300) + "."
	must(t, update(second, long))
	if got := read(); got.Text != "Built it. "+strings.Repeat("é", 300)+"." || len(got.Text) > summaryTextLimit {
		t.Fatalf("cropped: %d bytes %q", len(got.Text), got.Text[:9])
	}
	// No complete sentence fits: the previous SITREP is kept.
	kept := read()
	if update(second, strings.Repeat("é", 700)) == nil {
		t.Fatal("accepted text with no sentence in the limit")
	}
	if got := read(); got.Text != kept.Text {
		t.Fatal("lost the previous SITREP")
	}
	after, _, err := d.Store.Transcript(a.ID, 0)
	must(t, err)
	if len(after) != len(before) {
		t.Fatal("recap added transcript entries")
	}
}

func TestSessionSummaryBriefOnNewAndResumedTurns(t *testing.T) {
	for _, rt := range catalog {
		t.Run(rt.ID, func(t *testing.T) {
			fakeRuntimes(t)
			d, c := start(t, t.TempDir())
			defer d.Shutdown()
			var id wire.UUID
			for i, enabled := range []bool{true, false, true} {
				_, err := d.setPreferences(map[string]wire.JSONValue{summaryFlag: asJSON(enabled)})
				must(t, err)
				if i == 0 {
					mustUnmarshal(t, c.call(t, 1, "agents/start", map[string]any{"runtimeID": rt.ID, "cwd": "file://" + t.TempDir(), "prompt": "say your brief"}), &id)
				} else {
					c.call(t, i+1, "agents/prompt", map[string]any{"agentID": id, "text": "say your brief", "from": "person"})
				}
				waitFor(t, "the next answer", func() bool { return strings.Count(agentMessages(d, id), "System: ") == i+1 })
				answers := strings.Split(agentMessages(d, id), "System: ")
				if got := strings.Contains(answers[len(answers)-1], "Call update_session_summary with turn "); got != enabled {
					t.Fatalf("turn %d: recap instruction present = %v", i, got)
				}
			}
			if d.Store.Agent(id).Summary != nil {
				t.Fatal("a turn without a recap created one")
			}
		})
	}
}

func TestSessionSummaryOptInFollowsTheOwner(t *testing.T) {
	source, _ := start(t, t.TempDir())
	defer source.Shutdown()
	host, _ := start(t, t.TempDir())
	defer host.Shutdown()
	for _, enabled := range []bool{true, false} {
		_, err := source.setPreferences(map[string]wire.JSONValue{summaryFlag: asJSON(enabled)})
		must(t, err)
		part, err := source.userPartHere(wire.UserSettingsPartNameRuntimes)
		must(t, err)
		must(t, host.writeRuntimeChoices(part.Value))
		if host.flagOn(summaryFlag) != enabled {
			t.Fatalf("host did not apply %v", enabled)
		}
	}
}

func TestSitrepRequestIsSingleAndSkippedWhenAnswered(t *testing.T) {
	d, _ := start(t, t.TempDir())
	t.Cleanup(d.Shutdown)
	a := seeded(t, d, t.TempDir(), func(a *wire.Agent) { a.State = wire.AgentStateRunning })
	queued := func() int { return len(d.Store.Agent(a.ID).QueuedPrompts) }
	if _, err := d.summarise(wire.AgentRequest{AgentID: a.ID}); err != nil || queued() != 0 {
		t.Fatalf("asked with the feature off: %v %d", err, queued())
	}
	_, err := d.setPreferences(map[string]wire.JSONValue{summaryFlag: asJSON(true)})
	must(t, err)
	var wg sync.WaitGroup
	for range 5 {
		wg.Go(func() { _, _ = d.summarise(wire.AgentRequest{AgentID: a.ID}) })
	}
	wg.Wait()
	if queued() != 1 {
		t.Fatalf("%d requests queued, want 1", queued())
	}
	if got, _ := d.summarise(wire.AgentRequest{AgentID: a.ID}); got.State != wire.SessionSummaryStateWriting || got.Text != "" {
		t.Fatalf("pending: %+v", got)
	}
	// A spontaneous update satisfies the queued request.
	l := d.live(a.ID)
	turn := store.NewUUID()
	l.beginSummaryTurn(turn)
	_, err = d.updateSessionSummary(a.ID, map[string]json.RawMessage{"text": asJSON("Working."), "turn": asJSON(turn)})
	must(t, err)
	if queued() != 0 {
		t.Fatal("the answered request still waits")
	}
	// A saved SITREP is only read.
	if _, err := d.summarise(wire.AgentRequest{AgentID: a.ID}); err != nil || queued() != 0 {
		t.Fatalf("asked again: %v", err)
	}
}

func TestSitrepRequestFailureAllowsRetry(t *testing.T) {
	d, _ := start(t, t.TempDir())
	t.Cleanup(d.Shutdown)
	a := seeded(t, d, t.TempDir(), func(a *wire.Agent) { a.State = wire.AgentStateRunning })
	_, err := d.setPreferences(map[string]wire.JSONValue{summaryFlag: asJSON(true)})
	must(t, err)
	_, _ = d.summarise(wire.AgentRequest{AgentID: a.ID})
	q := d.Store.Agent(a.ID).QueuedPrompts[0]
	d.live(a.ID).endSitrepRequest(q.ID)
	if got := d.savedSummary(a.ID); got.State != wire.SessionSummaryStateFailed {
		t.Fatalf("after a turn with no SITREP: %+v", got)
	}
	_, _ = d.summarise(wire.AgentRequest{AgentID: a.ID})
	if got := d.savedSummary(a.ID); got.State != wire.SessionSummaryStateWriting {
		t.Fatalf("no retry: %+v", got)
	}
}

// A Codex session sends its SITREP after its prompt's answer, with the turn ID that prompt
// gave (#8099): it is saved, and a stale ID is told the newest one.
func TestSessionSummaryAcceptsTheNewestTurnAfterItEnds(t *testing.T) {
	fakeRuntimes(t)
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	_, err := d.setPreferences(map[string]wire.JSONValue{summaryFlag: asJSON(true)})
	must(t, err)
	var id wire.UUID
	mustUnmarshal(t, c.call(t, 1, "agents/start", map[string]any{"runtimeID": "codex", "cwd": "file://" + t.TempDir(), "prompt": "say your brief"}), &id)
	briefTurn := func(n int) wire.UUID {
		t.Helper()
		waitFor(t, "the answer", func() bool {
			a := d.Store.Agent(id)
			return strings.Count(agentMessages(d, id), "System: ") == n && a.State != wire.AgentStateRunning
		})
		answers := strings.Split(agentMessages(d, id), "System: ")
		_, rest, ok := strings.Cut(answers[len(answers)-1], "Call update_session_summary with turn ")
		if !ok {
			t.Fatalf("turn %d: no brief", n)
		}
		return wire.UUID(strings.Fields(rest)[0])
	}
	update := func(turn wire.UUID) error {
		_, err := d.updateSessionSummary(id, map[string]json.RawMessage{"text": asJSON("Tests pass."), "turn": asJSON(turn)})
		return err
	}
	first := briefTurn(1)
	must(t, update(first))
	c.call(t, 2, "agents/prompt", map[string]any{"agentID": id, "text": "say your brief", "from": "person"})
	second := briefTurn(2)
	err = update(first)
	if err == nil || !strings.Contains(err.Error(), "with turn "+string(second)) {
		t.Fatalf("stale turn: %v", err)
	}
	must(t, update(second))
	if got := d.savedSummary(id); got.ThroughTurn == nil || *got.ThroughTurn != second {
		t.Fatalf("saved: %+v", got)
	}
}
