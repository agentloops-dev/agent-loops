package agentsd

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// #8555: an archived session never shows as Running in Autopilot's room or rows, whichever
// source reports it.

// Autopilot's started rows leave out a session that is archived, asked to be archived, or no
// longer kept: a row stays started in the file until the next run looks at its epic.
func TestAutopilotStatusLeavesOutArchivedSessions(t *testing.T) {
	t.Parallel()
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	dir := folder(t, c, 1)
	url := store.FolderURL(dir)
	var st wire.AutopilotStatus
	mustUnmarshal(t, c.call(t, 2, "autopilot/set", map[string]any{"folder": url, "mode": "on"}), &st)

	state := func(s wire.AgentState, edit ...func(a *wire.Agent)) wire.UUID {
		return seeded(t, d, dir, func(a *wire.Agent) {
			a.State, a.EndedReason = s, nil
			for _, e := range edit {
				e(a)
			}
		}).ID
	}
	running := state(wire.AgentStateRunning)
	byAgent := wire.AgentArchivedReasonByAgent
	archived := state(wire.AgentStateArchived, func(a *wire.Agent) { a.ArchivedReason = &byAgent })
	asked := state(wire.AgentStateRunning, func(a *wire.Agent) {
		a.ArchiveRequest = &wire.ArchiveRequest{Requested: &wire.ArchiveRequestRequested{At: now()}}
	})
	gone := store.NewUUID()
	note := func(ref string, kind wire.AutopilotRowKind, rowState wire.AutopilotRowState, id *wire.UUID) {
		t.Helper()
		must(t, d.autopilotNote(dir, wire.AutopilotRow{Ref: ref, Kind: kind, State: rowState, Session: id}))
	}
	note("github:issue:o/r#1", wire.AutopilotRowKindLead, wire.AutopilotRowStateStarted, &running)
	note("github:issue:o/r#2", wire.AutopilotRowKindLead, wire.AutopilotRowStateStarted, &archived)
	note("github:issue:o/r#3", wire.AutopilotRowKindLane, wire.AutopilotRowStateStarted, &asked)
	note("github:issue:o/r#4", wire.AutopilotRowKindLead, wire.AutopilotRowStateStarted, &gone)
	// A paused row keeps its last lead, archived or not: Next opens it beside Resume.
	note("github:issue:o/r#5", wire.AutopilotRowKindLead, wire.AutopilotRowStatePaused, &archived)

	mustUnmarshal(t, c.call(t, 3, "autopilot/status", map[string]any{"folder": url}), &st)
	refs := map[string]bool{}
	for _, r := range st.Rows {
		refs[r.Ref] = true
	}
	if len(refs) != 2 || !refs["github:issue:o/r#1"] || !refs["github:issue:o/r#5"] {
		t.Fatalf("rows %v", refs)
	}
}

// The other machines' count can be up to projectCountFresh old: a session heard archived since,
// on its machine or here, is not running in the room.
func TestHelpersLeaveOutSessionsArchivedSinceTheCount(t *testing.T) {
	t.Parallel()
	fakeRuntimes(t)
	d, _ := start(t, t.TempDir())
	defer d.Shutdown()
	mine := projectFolder(t, "p-agents")
	me := seededLead(t, d, mine, "Plans lead")
	// A session the count says runs on the pc, and that this machine keeps as archived.
	moved := seeded(t, d, mine, func(a *wire.Agent) {
		byAgent := wire.AgentArchivedReasonByAgent
		a.State, a.EndedReason, a.StartedByAgent, a.ArchivedReason = wire.AgentStateArchived, nil, &me.ID, &byAgent
	})

	d.SetMember(&controllink.Membership{Host: "h-mac"})
	pcLane := wire.Agent{ID: there, Title: new("lane on the pc"), RuntimeID: "claude", State: wire.AgentStateRunning,
		StartedByAgent: &me.ID, Cwd: "file:///home/me/agents"}
	stale := moved
	stale.State = wire.AgentStateRunning
	d.SetControlAsk(func(_ context.Context, _ string, params any) (json.RawMessage, error) {
		call, _ := params.(wire.MachineWorkspaceCall)
		if call.Method != "machines/projectSessions" {
			return nil, &controllink.AskError{Code: -32010, Message: "Dragon Rider can’t ask that of the control plane."}
		}
		return json.Marshal(wire.ProjectSessions{Sessions: []wire.ProjectSession{
			{Machine: "h-pc", MachineName: "pc", Session: pcLane}, {Machine: "h-pc", MachineName: "pc", Session: stale}}})
	})
	d.countProject(mine)
	if r := d.runningHelpers(mine); len(r) != 1 || r[0].ID != there {
		t.Fatalf("running %+v", r)
	}

	// The lane is heard archived on the pc while the count is still fresh: it holds no place.
	d.noteStartedThere(startedThere{Machine: "pc", Session: there, Starter: me.ID, Folder: mine, There: "/home/me/agents",
		Title: "lane on the pc", At: now()})
	d.heardThere(there, "pc", "", &wire.WaitEndingHow{Archived: &struct{}{}})
	// Only the lead is left in the total (#8784).
	if h := d.helpersIn(mine); len(h) != 1 || h[0].ID != me.ID {
		t.Fatalf("helpers %+v", h)
	}
	room := d.autopilotRoomOf(t.Context(), mine)
	if room.Working != 0 || len(room.Places) != 0 {
		t.Fatalf("room %+v", room)
	}
}
