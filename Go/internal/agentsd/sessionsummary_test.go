package agentsd

import (
	"encoding/json"
	"strings"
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
	must(t, update(second, strings.Repeat("é", 900)))
	if got := read(); len([]rune(got.Text)) != summaryTextLimit || *got.ThroughTurn != second {
		t.Fatalf("new turn: %+v", got)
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
