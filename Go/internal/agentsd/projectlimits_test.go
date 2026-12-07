package agentsd

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// The helper limits count across the project (#3281): in every folder of it on this
// machine, and on the person's other machines through the control plane; every session not
// archived counts, a lead's and a person's too (#8784), and a machine the control plane does
// not answer counts alone and says so.

func TestHelperLimitsCountAcrossTheProject(t *testing.T) {
	t.Parallel()

	fakeRuntimes(t)
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	mine, clone, other := projectFolder(t, "p-agents"), projectFolder(t, "p-agents"), projectFolder(t, "p-other")
	// Every session counts in the total (#8784): leave room for the ones this test makes.
	nine := int64(9)
	c.call(t, 1, "policy/setYours", wire.SetYourPolicyRequest{Rules: wire.PolicyRules{Helpers: &wire.PolicyHelpers{MostNotArchived: &nine}}, Revision: 1})
	me := seeded(t, d, mine, func(a *wire.Agent) {
		a.State, a.EndedReason, a.Title = wire.AgentStateRunning, nil, new("Plans lead")
		a.Labels = []wire.SessionLabel{{Value: "lead", Owner: wire.SessionLabelOwnerPerson, AddedAt: now()}}
	})
	helper := func(dir, title string, state wire.AgentState, labels ...string) wire.Agent {
		return seeded(t, d, dir, func(a *wire.Agent) {
			a.State, a.EndedReason, a.Title, a.StartedByAgent = state, nil, &title, &me.ID
			for _, l := range labels {
				a.Labels = append(a.Labels, wire.SessionLabel{Value: l, Owner: wire.SessionLabelOwnerAgent, AddedAt: now()})
			}
		})
	}
	helper(clone, "lane in the clone", wire.AgentStateRunning)
	// A lead started by another session counts too; another project's helper does not.
	helper(clone, "a second lead", wire.AgentStateRunning, "lead")
	helper(other, "another project's", wire.AgentStateRunning)

	// No control plane: this machine's folders of the project, and no words about it.
	if p := d.helperPlaces(mine); p != "3 running, 3 of 9 not archived" {
		t.Fatal(p)
	}
	if p := d.helperPlaces(other); p != "1 running, 1 of 9 not archived" {
		t.Fatal(p)
	}

	// On a control plane: the other machines' helpers count too.
	d.SetMember(&controllink.Membership{Host: "h-mac"})
	var mu sync.Mutex
	down, asked := false, 0
	pcLane := wire.Agent{ID: there, Title: new("lane on the pc"), RuntimeID: "claude", State: wire.AgentStateRunning, StartedByAgent: &me.ID,
		Cwd: "file:///home/me/agents"}
	pcQueued := wire.Agent{ID: "22222222-3333-4444-5555-666666666666", Title: new("queued on the pc"), RuntimeID: "claude",
		State: wire.AgentStateQueued, StartedByAgent: &me.ID, Cwd: "file:///home/me/agents"}
	pcLead := wire.Agent{ID: "33333333-4444-5555-6666-777777777777", Title: new("lead on the pc"), RuntimeID: "claude",
		State: wire.AgentStateRunning, StartedByAgent: &me.ID, Cwd: "file:///home/me/agents",
		Labels: []wire.SessionLabel{{Value: "lead", Owner: wire.SessionLabelOwnerAgent, AddedAt: now()}}}
	persons := wire.Agent{ID: "44444444-5555-6666-7777-888888888888", Title: new("the person's own"), RuntimeID: "claude",
		State: wire.AgentStateRunning, Cwd: "file:///home/me/agents"}
	d.SetControlAsk(func(_ context.Context, _ string, params any) (json.RawMessage, error) {
		call, _ := params.(wire.MachineWorkspaceCall)
		if call.Method != "machines/projectSessions" {
			return nil, &controllink.AskError{Code: -32010, Message: "Dragon Rider can’t ask that of the control plane."}
		}
		mu.Lock()
		defer mu.Unlock()
		asked++
		if down {
			return nil, errors.New("the control plane is not connected")
		}
		return json.Marshal(wire.ProjectSessions{
			Sessions: []wire.ProjectSession{{Machine: "h-pc", MachineName: "pc", Session: pcLane},
				{Machine: "h-pc", MachineName: "pc", Session: pcQueued}, {Machine: "h-pc", MachineName: "pc", Session: pcLead},
				{Machine: "h-pc", MachineName: "pc", Session: persons},
				{Machine: "h-mac", MachineName: "mac", Session: *d.Store.Agent(me.ID)}},
			Unreached: []wire.ProjectMachine{{Machine: "h-laptop", MachineName: "laptop"}}})
	})
	d.countProject(mine)
	d.countProject(clone) // the same project: the count is fresh, so not asked again
	if p := d.helperPlaces(mine); p != "6 running, 6 of 9 not archived, 1 queued (laptop did not answer, so its helpers are not in it)" {
		t.Fatal(p)
	}
	if asked != 1 {
		t.Fatalf("asked %d times", asked)
	}
	if p := d.helperPlaces(other); p != "1 running, 1 of 9 not archived" {
		t.Fatal(p)
	}

	// A start past the old running limit starts (#8542), and says the project's places.
	// Keep its fake turn open so the running count stays stable as the control plane goes away.
	helper(mine, "lane here", wire.AgentStateRunning)
	m := appClient(t, d, me.ID)
	m.post("initialize", map[string]any{}, 1)
	text, _ := m.tool(2, "start_session", map[string]any{"prompt": "wait for me"})
	if !strings.HasPrefix(text, "Started “wait for me” (id ") || !strings.Contains(text, "This project now has 8 running, 8 of 9 not archived, 1 queued "+
		"(laptop did not answer, so its helpers are not in it).") {
		t.Fatal(text)
	}
	helper(mine, "lane two", wire.AgentStateRunning)
	// At the total the next is refused, never queued, and the refusal names the
	// limit and the count.
	text, isErr := m.tool(3, "start_session", map[string]any{"prompt": "Too many"})
	if !isErr || !strings.Contains(text, "this project already has 9 of 9 sessions not yet archived (helpers.mostNotArchived)") ||
		!strings.Contains(text, "“lane on the pc (on pc)”") {
		t.Fatal(text)
	}

	// The control plane gone: this machine counts alone, and says so.
	mu.Lock()
	down = true
	mu.Unlock()
	d.projectCounts.mu.Lock()
	delete(d.projectCounts.last, "p-agents")
	d.projectCounts.mu.Unlock()
	d.countProject(mine)
	if p := d.helperPlaces(mine); p != "6 running, 6 of 9 not archived (counted on this machine only: "+
		"the control plane did not answer, so the project's other machines are not in it)" {
		t.Fatal(p)
	}
}

// A folder in no project counts on its own, as before, also on a control plane.
func TestHelperLimitsOfAFolderInNoProject(t *testing.T) {
	t.Parallel()

	d, _ := start(t, t.TempDir())
	defer d.Shutdown()
	dir, near := t.TempDir(), t.TempDir()
	me := seeded(t, d, dir, nil)
	seeded(t, d, near, func(a *wire.Agent) { a.State, a.EndedReason, a.StartedByAgent = wire.AgentStateRunning, nil, &me.ID })
	d.SetMember(&controllink.Membership{Host: "h-mac"})
	d.SetControlAsk(func(_ context.Context, _ string, params any) (json.RawMessage, error) {
		if call, _ := params.(wire.MachineWorkspaceCall); call.Method == "machines/projectSessions" {
			t.Error("a folder in no project asked for its project's sessions")
		}
		return nil, errors.New("no")
	})
	d.countProject(dir)
	if p := d.helperPlaces(dir); p != "0 running, 1 of 5 not archived" {
		t.Fatal(p)
	}
	if w := scopeTitle(dir); w != "This folder" {
		t.Fatal(w)
	}
}
