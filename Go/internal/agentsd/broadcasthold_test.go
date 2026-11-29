package agentsd

import (
	"strings"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

const holdWorkflow = "---\nname: Pause\nagent: labelled\nto:\n  labels: lane\nhold-starts: true\nfor: 1h\n---\nPause starts.\n"

func TestBroadcastHoldFile(t *testing.T) {
	t.Parallel()
	w := parseWorkflow(holdWorkflow, "pause", "/tmp/f")
	if w.Problem != nil || w.HoldStarts == nil || !*w.HoldStarts || len(w.UnknownFields) != 0 {
		t.Fatalf("%+v", w)
	}
	for _, tc := range []struct{ old, new, want string }{
		{"for: 1h\n", "", "needs `for:`"},
		{"for: 1h", "for: 0m", "at least a minute"},
		{"for: 1h", "for: 8d", "at most 7 days"},
		{"hold-starts: true", "hold-starts: \"true\"", "must be true or false"},
		{"agent: labelled\nto:\n  labels: lane", "agent: new", "only for `agent: labelled`"},
	} {
		w := parseWorkflow(strings.Replace(holdWorkflow, tc.old, tc.new, 1), "pause", "/tmp/f")
		if w.Problem == nil || w.Problem.Unreadable == nil || !strings.Contains(w.Problem.Unreadable.Value, tc.want) {
			t.Errorf("change %q to %q: %+v", tc.old, tc.new, w.Problem)
		}
	}
	w = parseWorkflow(strings.Replace(holdWorkflow, "true\nfor: 1h", "false", 1), "pause", "/tmp/f")
	if w.Problem != nil || w.HoldStarts == nil || *w.HoldStarts {
		t.Fatalf("%+v", w)
	}
}

func TestBroadcastHoldQueuesAgentStartsUntilEnd(t *testing.T) {
	fakeRuntimes(t)
	fakeCapacity(t)
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	dir := folder(t, c, 1)
	url := store.FolderURL(dir)
	writeLabelledWorkflow(t, dir, "pause", holdWorkflow)
	approveAll(t, c, url)
	c.call(t, 2, "preferences/set", map[string]any{labelledWorkflowsFlag: true})
	var summary wire.WorkflowSummary
	mustUnmarshal(t, c.call(t, 3, "workflows/run", map[string]any{"folder": url, "workflowID": "pause"}), &summary)
	if len(summary.Broadcasts) != 1 {
		t.Fatalf("%+v", summary)
	}

	lead := seeded(t, d, dir, nil)
	m := appClient(t, d, lead.ID)
	m.post("initialize", map[string]any{}, 1)
	reply := m.mustTool(t, 2, "start_session", map[string]any{"prompt": "Write it", "priority": "high"})
	why := "the workflow “Pause” is holding agent starts"
	if !strings.HasPrefix(reply, "Queued ") || !strings.Contains(reply, upperFirst(why)) {
		t.Fatal(reply)
	}
	id := helperID(reply)
	if notes := runtimeNotes(d, id); len(notes) != 1 || !strings.Contains(notes[0], why) {
		t.Fatalf("%q", notes)
	}
	d.startFromQueue(dir)
	if got := d.Store.Agent(id).State; got != wire.AgentStateQueued {
		t.Fatalf("high-priority start during hold: %s", got)
	}

	person := startAgent(t, c, 4, dir, "mine")
	if got := d.Store.Agent(person).State; got == wire.AgentStateQueued {
		t.Fatal("person's start was queued")
	}
	c.call(t, 5, "workflows/endBroadcast", map[string]any{"folder": url, "workflowID": "pause", "broadcastID": summary.Broadcasts[0].ID})
	waitFor(t, "the helper to finish", func() bool { return d.Store.Agent(id).State == wire.AgentStateFinished })
}
