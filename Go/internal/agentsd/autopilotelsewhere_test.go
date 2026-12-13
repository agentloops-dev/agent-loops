package agentsd

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/githubmcp"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// #8572: a lead of an epic on another machine of the project leads it here too. Autopilot
// starts no lead for that epic, also when the lead is the person's own, and starts none at all
// while the control plane cannot say who leads what.
func TestAutopilotSeesALeadOnAnotherMachine(t *testing.T) {
	t.Parallel()

	d, _, gh, _ := forgeDaemon(t)
	folder := agentsFolder(t, d)
	must(t, os.MkdirAll(filepath.Join(folder, ".agents"), 0o750))
	must(t, os.WriteFile(filepath.Join(folder, ".agents", "folder.json"), []byte(`{"project": "p-agents"}`), 0o600))
	epic := planIssue(800, "open", "epic")
	gh.mu.Lock()
	gh.epics = []githubmcp.Item{epic}
	gh.plan = githubmcp.Plan{Epic: epic}
	gh.mu.Unlock()

	d.SetMember(&controllink.Membership{Host: "h-mac"})
	lead := wire.Agent{ID: there, Title: new("#800: Issue"), RuntimeID: "claude", State: wire.AgentStateWaitingOnUser,
		Cwd: "file:///home/me/agents", Labels: []wire.SessionLabel{
			{Value: "#800", Owner: wire.SessionLabelOwnerPerson, AddedAt: now()},
			{Value: "lead", Owner: wire.SessionLabelOwnerPerson, AddedAt: now()}}}
	var mu sync.Mutex
	listed, down := []wire.ProjectSession{{Machine: "h-61", MachineName: "machine-61", Session: lead}}, false
	d.SetControlAsk(func(_ context.Context, _ string, params any) (json.RawMessage, error) {
		call, _ := params.(wire.MachineWorkspaceCall)
		if call.Method != "machines/projectSessions" {
			return nil, &controllink.AskError{Code: -32010, Message: "Dragon Rider can’t ask that of the control plane."}
		}
		mu.Lock()
		defer mu.Unlock()
		if down {
			return nil, errors.New("the control plane is not connected")
		}
		return json.Marshal(wire.ProjectSessions{Sessions: listed})
	})
	run := func() {
		t.Helper()
		d.projectCounts.mu.Lock()
		delete(d.projectCounts.last, "p-agents")
		d.projectCounts.mu.Unlock()
		d.autopilotBegin(folder)
		d.autopilotLeads(t.Context(), folder, wire.AutopilotModeHigh)
	}

	quiet := func() string {
		d.autopilotRunMu.Lock()
		defer d.autopilotRunMu.Unlock()
		return d.autopilotPass[folder].leadQuiet
	}

	// Led on machine-61: no row, no start, and nothing to say.
	run()
	if rows := autopilotRows(t, d, folder); len(rows) != 0 {
		t.Fatalf("rows with a lead on machine-61: %+v", rows)
	}
	if q := quiet(); q != "" {
		t.Fatalf("quiet %q", q)
	}

	// The control plane gone: who leads what is not known, so no row and no start.
	mu.Lock()
	down = true
	mu.Unlock()
	run()
	if q := quiet(); q != "the project's other machines could not be read" {
		t.Fatalf("quiet %q", q)
	}
	if rows := autopilotRows(t, d, folder); len(rows) != 0 {
		t.Fatalf("rows with the control plane gone: %+v", rows)
	}

	// The lead on machine-61 archived: the epic has no lead, and waits for a place as before.
	lead.State = wire.AgentStateArchived
	mu.Lock()
	down, listed = false, []wire.ProjectSession{{Machine: "h-61", MachineName: "machine-61", Session: lead}}
	mu.Unlock()
	run()
	if row := autopilotRowOf(t, d, folder, "#800"); row.State != wire.AutopilotRowStateWaiting || row.Reason != autopilotModeHigh {
		t.Fatalf("row with no lead: %+v", row)
	}
}

// #8572: a lead elsewhere leads an epic when its work refs name the epic, or when it has the
// epic's label beside lead; a lead of another epic does not.
func TestLeadElsewhereOf(t *testing.T) {
	t.Parallel()

	epic := forgeItemOf(new(planIssue(800, "open", "epic")), "")
	other := forgeItemOf(new(planIssue(801, "open", "epic")), "")
	refs := forgeWorkRefs(epic)
	if len(refs) == 0 {
		t.Fatal("the epic has no work ref")
	}
	byRef := wire.Agent{ID: there, Title: new("Lead"), State: wire.AgentStateRunning,
		Labels:  []wire.SessionLabel{{Value: "lead"}},
		WorksOn: []wire.SessionWorkRef{{Ref: refs[0]}}}
	byLabel := wire.Agent{ID: "22222222-3333-4444-5555-666666666666", State: wire.AgentStateWaitingOnUser,
		Labels: []wire.SessionLabel{{Value: "#800"}, {Value: "lead"}}}
	on := func(a wire.Agent) []wire.ProjectSession {
		return []wire.ProjectSession{{Machine: "h-61", MachineName: "machine-61", Session: a}}
	}
	if l := leadElsewhereOf(epic, on(byRef)); l == nil || l.Session != byRef.ID || *l.Title != "Lead (on machine-61)" {
		t.Fatalf("by ref: %+v", l)
	}
	if l := leadElsewhereOf(epic, on(byLabel)); l == nil || l.Session != byLabel.ID || l.State != wire.AgentStateWaitingOnUser {
		t.Fatalf("by label: %+v", l)
	}
	if l := leadElsewhereOf(other, append(on(byRef), on(byLabel)...)); l != nil {
		t.Fatalf("another epic: %+v", l)
	}
}
