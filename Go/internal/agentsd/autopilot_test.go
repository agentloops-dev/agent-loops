package agentsd

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/citimings"
	"github.com/agentloops-dev/agent-loops/Go/internal/githubmcp"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Autopilot (#5898): absent is off with no rows; the mode is kept; the status keeps the newest 100 rows.
func TestAutopilotSettingAndStatus(t *testing.T) {
	t.Parallel()

	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	dir := folder(t, c, 1)
	url := store.FolderURL(dir)

	var st wire.AutopilotStatus
	mustUnmarshal(t, c.call(t, 2, "autopilot/status", map[string]any{"folder": url}), &st)
	if st.Mode != wire.AutopilotModeOff || len(st.Rows) != 0 {
		t.Fatalf("%+v", st)
	}
	mustUnmarshal(t, c.call(t, 3, "autopilot/set", map[string]any{"folder": url, "mode": "high"}), &st)
	if st.Mode != wire.AutopilotModeHigh {
		t.Fatalf("%+v", st)
	}
	if p, _, _ := d.folderRecord(dir); p.Autopilot == nil || p.Autopilot.Mode != wire.AutopilotModeHigh || p.Autopilot.SetBy == "" {
		t.Fatalf("%+v", p.Autopilot)
	}
	for i := range 120 {
		ref := "#" + string(rune('A'+i%26)) + string(rune('a'+i/26))
		if err := d.autopilotNote(dir, wire.AutopilotRow{Ref: ref, Kind: wire.AutopilotRowKindLane, State: wire.AutopilotRowStateWaiting, Reason: "on hold"}); err != nil {
			t.Fatal(err)
		}
	}
	mustUnmarshal(t, c.call(t, 4, "autopilot/status", map[string]any{"folder": url}), &st)
	if len(st.Rows) != 100 || st.LastRunAt == nil {
		t.Fatalf("%d rows", len(st.Rows))
	}
	// The label filter (#10152): kept trimmed and once each; absent keeps it; empty clears it.
	mustUnmarshal(t, c.call(t, 6, "autopilot/set", map[string]any{"folder": url, "mode": "high", "labels": []string{" bug ", "Bug", "", "ui"}}), &st)
	if strings.Join(st.Labels, ",") != "bug,ui" {
		t.Fatalf("labels %q", st.Labels)
	}
	mustUnmarshal(t, c.call(t, 7, "autopilot/set", map[string]any{"folder": url, "mode": "medium"}), &st)
	if strings.Join(st.Labels, ",") != "bug,ui" || st.Mode != wire.AutopilotModeMedium {
		t.Fatalf("absent labels: %+v", st)
	}
	st = wire.AutopilotStatus{}
	mustUnmarshal(t, c.call(t, 8, "autopilot/set", map[string]any{"folder": url, "mode": "medium", "labels": []string{}}), &st)
	if len(st.Labels) != 0 {
		t.Fatalf("empty labels: %q", st.Labels)
	}
	many := make([]string, 21)
	for i := range many {
		many[i] = "l" + string(rune('a'+i))
	}
	if _, err := autopilotLabelList(many); err == nil {
		t.Fatal("21 labels")
	}
	mustUnmarshal(t, c.call(t, 5, "autopilot/set", map[string]any{"folder": url, "mode": "off"}), &st)
	if st.Mode != wire.AutopilotModeOff || len(st.Rows) != 0 {
		t.Fatalf("%+v", st)
	}
	if p, _, _ := d.folderRecord(dir); p.Autopilot != nil {
		t.Fatalf("%+v", p.Autopilot)
	}
}

func TestAutopilotMinimumPriority(t *testing.T) {
	t.Parallel()

	modes := []wire.AutopilotMode{
		wire.AutopilotModeUrgent, wire.AutopilotModeHigh, wire.AutopilotModeMedium,
		wire.AutopilotModeNone, wire.AutopilotModeLow, wire.AutopilotModeLowest,
	}
	for minimum, mode := range modes {
		for rank, priority := range modes {
			// No priority never starts, whatever the minimum (#10209).
			want := rank <= minimum && priority != wire.AutopilotModeNone
			if got := autopilotAllows(mode, rank); got != want {
				t.Errorf("minimum %s, priority %s: allowed = %v", mode, priority, got)
			}
		}
	}

	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	dir := folder(t, c, 1)
	url := store.FolderURL(dir)
	must(t, d.editRecord(dir, func(p *wire.Folder) {
		p.Autopilot = &wire.FolderAutopilot{Mode: "on"}
	}))
	var st wire.AutopilotStatus
	mustUnmarshal(t, c.call(t, 2, "autopilot/status", map[string]any{"folder": url}), &st)
	if st.Mode != wire.AutopilotModeLowest {
		t.Fatalf("legacy on read as %q", st.Mode)
	}
	mustUnmarshal(t, c.call(t, 3, "autopilot/set", map[string]any{"folder": url, "mode": "medium"}), &st)
	p, _, _ := d.folderRecord(dir)
	if st.Mode != wire.AutopilotModeMedium || p.Autopilot == nil || p.Autopilot.Mode != st.Mode {
		t.Fatalf("setting medium: status mode = %q, stored = %+v", st.Mode, p.Autopilot)
	}
}

func laneRow(ref, priority string, hold bool, labels ...string) wire.ForgeNextRow {
	i := wire.ForgeItem{Node: wire.LineageNode{Ref: ref}}
	if priority != "" {
		i.Priority = &priority
	}
	for _, l := range labels {
		i.Labels = append(i.Labels, wire.ForgeLabel{Name: l})
	}
	return wire.ForgeNextRow{Item: i, OnHold: hold}
}

// Each issue says why it waits: on hold, under the minimum priority, one lane a run, or the
// room's wait; the first that may start says nothing (#10152).
func TestAutopilotLaneWhy(t *testing.T) {
	t.Parallel()
	top, held := laneRow("#1", "high", false), laneRow("#2", "", true)
	for _, c := range []struct {
		row   wire.ForgeNextRow
		mode  wire.AutopilotMode
		rank  int
		tried bool
		wait  string
		want  string
	}{
		{top, wire.AutopilotModeLowest, 1, false, "", ""},
		{held, wire.AutopilotModeLowest, 3, false, "", "on hold"},
		{top, wire.AutopilotModeUrgent, 1, false, "", "mode urgent"},
		{top, wire.AutopilotModeHigh, 1, true, "", "one lane a run"},
		{top, wire.AutopilotModeHigh, 1, false, "limit running", "limit running"},
		{top, wire.AutopilotModeHigh, 1, false, "main red", "main red"},
	} {
		if got := autopilotLaneWhy(&c.row, c.mode, c.rank, c.tried, c.wait); got != c.want {
			t.Errorf("%+v: %q, want %q", c, got, c.want)
		}
	}
}

// The filter takes an issue with any one of its labels, in any case; none takes every issue.
func TestAutopilotLabelled(t *testing.T) {
	t.Parallel()
	r := laneRow("#1", "", false, "Bug", "size:S")
	for _, c := range []struct {
		labels []string
		want   bool
	}{
		{nil, true}, {[]string{"bug"}, true}, {[]string{"ui", "size:s"}, true}, {[]string{"ui"}, false},
	} {
		if got := autopilotLabelled(&r.Item, c.labels); got != c.want {
			t.Errorf("%q: %v", c.labels, got)
		}
	}
}

// A hear wakes the loop once, for the events of autopilotWakes only.
func TestAutopilotHear(t *testing.T) {
	t.Parallel()
	d := &Daemon{autopilotKick: make(chan struct{}, 1)}
	d.autopilotHear(&wire.Event{Name: "agent.started"})
	d.autopilotHear(&wire.Event{Name: "pr.merged"})
	d.autopilotHear(&wire.Event{Name: "agent.ended"})
	if len(d.autopilotKick) != 1 {
		t.Fatal("one wake")
	}
}

func TestAutopilotResume(t *testing.T) {
	t.Parallel()

	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	dir := folder(t, c, 1)
	url := store.FolderURL(dir)
	var st wire.AutopilotStatus
	mustUnmarshal(t, c.call(t, 2, "autopilot/set", map[string]any{"folder": url, "mode": "on"}), &st)
	for ref, state := range map[string]wire.AutopilotRowState{"#1": wire.AutopilotRowStatePaused, "#2": wire.AutopilotRowStateWaiting} {
		if err := d.autopilotNote(dir, wire.AutopilotRow{Ref: ref, Kind: wire.AutopilotRowKindLane, State: state, Reason: "paused: main red"}); err != nil {
			t.Fatal(err)
		}
	}
	// A waiting row is not paused: it stays.
	mustUnmarshal(t, c.call(t, 3, "autopilot/resume", map[string]any{"folder": url, "ref": "#2"}), &st)
	if len(st.Rows) != 2 {
		t.Fatalf("%+v", st.Rows)
	}
	mustUnmarshal(t, c.call(t, 4, "autopilot/resume", map[string]any{"folder": url, "ref": "#1"}), &st)
	if len(st.Rows) != 1 || st.Rows[0].Ref != "#2" {
		t.Fatalf("%+v", st.Rows)
	}
}

func ciRun(ref string, made int64, conclusion string, attempt int) citimings.Run {
	return citimings.Run{Ref: ref, Attempt: attempt, Workflow: "ci.yml", Default: true, Made: made, Ended: 600, Conclusion: conclusion}
}

// Main is red from the end of the first failed run that runs on to the newest (#5902).
func TestMainRedSince(t *testing.T) {
	t.Parallel()
	if _, red := mainRedSince(nil, "ci.yml"); red {
		t.Fatal("no runs")
	}
	green := []citimings.Run{ciRun("a", 100, "failure", 1), ciRun("b", 200, "success", 1)}
	if _, red := mainRedSince(green, "ci.yml"); red {
		t.Fatal("latest is green")
	}
	runs := append(make([]citimings.Run, 0, 7), ciRun("a", 100, "success", 1), ciRun("b", 200, "failure", 1), ciRun("c", 300, "cancelled", 1), ciRun("d", 400, "timed_out", 1))
	runs = append(runs, citimings.Run{Ref: "e", Attempt: 1, Workflow: "ci.yml", Made: 500, Conclusion: "success"}, // a PR run
		citimings.Run{Ref: "f", Attempt: 1, Workflow: "other.yml", Default: true, Made: 600, Conclusion: "success"})
	since, red := mainRedSince(runs, "ci.yml")
	if !red || since.Unix() != 800 {
		t.Fatalf("%v %v", since, red)
	}
	// A re-run that passes makes the run green.
	runs = append(runs, ciRun("d", 400, "success", 2))
	if _, red := mainRedSince(runs, "ci.yml"); red {
		t.Fatal("re-run passed")
	}
}

// A pause of main notes a paused row once, and raises autopilot.paused once (#5902).
func TestAutopilotPauseOnce(t *testing.T) {
	t.Parallel()
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	dir := folder(t, c, 1)
	d.autopilotPause(dir, autopilotMainRef, "main red")
	if d.autopilotRowState(dir, autopilotMainRef) != wire.AutopilotRowStatePaused {
		t.Fatal("paused")
	}
	d.autopilotPause(dir, autopilotMainRef, "main red")
	m, err := d.autopilotFile.Read()
	if err != nil || len(m[dir].Rows) != 1 || m[dir].Rows[0].Kind != wire.AutopilotRowKindLane {
		t.Fatalf("%+v %v", m[dir].Rows, err)
	}
}

// A lane's request (#5900): Auto, the forge's prompt, the labels #<n> and lane, the Software
// lane marker, no worktree; with no forge prompt, the issue's title.
func TestAutopilotLaneRequest(t *testing.T) {
	t.Parallel()
	issue := wire.ForgeItem{Node: wire.LineageNode{Kind: "issue", Ref: "github:o/r#7"}, Title: "Fix it"}
	r := autopilotLaneRequest("/x", &issue, &wire.ForgeStart{Prompt: "Work on this."})
	if r.Worktree != nil || r.RuntimeID != autoRuntimeID || r.Prompt != "Work on this." || r.Persona != nil || r.AutopilotLane == nil || !*r.AutopilotLane {
		t.Fatalf("%+v", r)
	}
	if r = autopilotLaneRequest("/x", &issue, nil); r.Prompt != "#7: Fix it" {
		t.Fatalf("%q", r.Prompt)
	}
}

// Autopilot starts a ready issue in Approve for me before the first turn (#7962).
func TestAutopilotLaneApprovesOnFirstTurn(t *testing.T) {
	t.Parallel()

	fakeRuntimes(t)
	d, c, gh, _ := forgeDaemon(t)
	folder := agentsFolder(t, d)
	d.SettingsDir = t.TempDir()
	var excluded []string
	for _, id := range autoShippedOrder {
		if id != "grok" {
			excluded = append(excluded, id)
		}
	}
	c.call(t, 1, "auto/set", wire.AutoSettings{Order: []string{"grok"}, Excluded: excluded})

	// The fake forge returns 404 for the detail, so the lane uses the issue title
	// as its first prompt. The fake runtime asks for permission when it reads it.
	issue := planIssue(404, "open", "priority:high")
	issue.Title = "Please ask, then write hi.txt"
	gh.mu.Lock()
	gh.open = []githubmcp.Item{issue}
	gh.mu.Unlock()
	d.autopilotLanes(t.Context(), folder, wire.AutopilotModeHigh, nil)

	lanes := d.Store.AgentsIn(folder)
	if len(lanes) != 1 {
		t.Fatalf("started %d lanes, want 1", len(lanes))
	}
	id := lanes[0].ID
	var permission wire.PermissionRequest
	card, finished := aCard(&permission), ended(id, wire.AgentStateFinished)
	c.until(t, "the first turn to finish or ask for permission", func(method string, params json.RawMessage) bool {
		return card(method, params) || finished(method, params)
	})
	if permission.ID != "" {
		t.Fatal("the first turn asked for manual permission")
	}
	a := d.Store.Agent(id)
	if a.Levels == nil || a.Levels.Permission == nil || *a.Levels.Permission != wire.PermissionLevelApproveForMe {
		t.Fatalf("effective levels: %s, want Approve for me", mustJSON(a.Levels))
	}
	if a.Report == nil || a.Report.Message != "I wrote hi.txt." {
		t.Fatalf("first turn report: %+v", a.Report)
	}
}

// The room says why it has no place (#5899, #5900).
func TestAutopilotRoomWait(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		room autopilotRoom
		want string
	}{
		{autopilotRoom{}, ""},
		{autopilotRoom{limit: true}, "limit running"},
		{autopilotRoom{capacity: wire.CapacityLevelNear}, "capacity near"},
		{autopilotRoom{capacity: wire.CapacityLevelFull}, "capacity full"},
	} {
		if got := c.room.wait(); got != c.want {
			t.Fatalf("%+v: %q, want %q", c.room, got, c.want)
		}
	}
}

// A run gives one row to each issue with one of the labels, none to the others, and drops the
// waiting row of an issue it no longer sees and an older daemon's lead row (#10152). Main red
// holds every start.
func TestAutopilotLanesRowsFollowTheLabels(t *testing.T) {
	t.Parallel()

	d, _, gh, _ := forgeDaemon(t)
	folder := agentsFolder(t, d)
	gh.mu.Lock()
	gh.open = []githubmcp.Item{planIssue(1, "open", "priority:high"), planIssue(2, "open", "bug", "priority:low"), planIssue(3, "open", "BUG", "size:S", "priority:medium")}
	gh.mu.Unlock()
	for _, row := range []wire.AutopilotRow{
		{Ref: "github:issue:alexec/agents#9", Kind: wire.AutopilotRowKindLane, State: wire.AutopilotRowStateWaiting, Reason: "on hold"},
		{Ref: "github:issue:alexec/agents#8", Kind: wire.AutopilotRowKindLead, State: wire.AutopilotRowStatePaused, Reason: "over budget"},
	} {
		must(t, d.autopilotNote(folder, row))
	}
	d.autopilotPause(folder, autopilotMainRef, "main red")
	d.autopilotLanes(t.Context(), folder, wire.AutopilotModeLowest, []string{"bug"})
	m, err := d.autopilotFile.Read()
	must(t, err)
	var got []string
	for _, r := range m[folder].Rows {
		if i := strings.Index(r.Ref, "#"); i >= 0 {
			got = append(got, r.Ref[i:]+" "+string(r.State)+" "+r.Reason)
		} else {
			got = append(got, r.Ref+" "+string(r.State))
		}
	}
	slices.Sort(got)
	if want := []string{"#2 waiting main red", "#3 waiting main red", "main paused"}; !slices.Equal(got, want) {
		t.Fatalf("rows %q, want %q", got, want)
	}
	if n := len(d.Store.AgentsIn(folder)); n != 0 {
		t.Fatalf("started %d lanes while main is red", n)
	}
}
