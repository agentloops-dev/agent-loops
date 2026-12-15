package agentsd

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// start_session on another machine (#2887): it goes to the control plane as
// machines/startSession without asking. list_machines names the person's
// machines; and a session started that way says who started it, from where.

func TestAnAgentStartsASessionOnAnotherMachine(t *testing.T) {
	t.Parallel()

	d, _ := start(t, t.TempDir())
	defer d.Shutdown()
	title := "fix-login"
	a := seeded(t, d, t.TempDir(), func(a *wire.Agent) {
		a.State, a.EndedReason, a.RuntimeID, a.Title = wire.AgentStateRunning, nil, "claude", &title
	})
	m := appClient(t, d, a.ID)
	m.post("initialize", map[string]any{}, 1)
	on := map[string]any{"prompt": "Check the Windows bug", "machine": "pc", "folder": "/home/me/app/"}

	if text, isErr := m.tool(2, "start_session", on); !isErr ||
		text != "Nothing was started: this machine isn’t on a control plane, so it has no other machines." {
		t.Fatal(text)
	}

	var mu sync.Mutex
	var starts []wire.MachineSessionStart
	kept := false
	d.SetControlAsk(func(_ context.Context, method string, params any) (json.RawMessage, error) {
		// Other jobs of the daemon ask too (user/setPolicy, #5793): they get the refusal below.
		call, _ := params.(wire.MachineWorkspaceCall)
		switch call.Method {
		case "machines/forAgent":
			return json.RawMessage(`{"providers":[],"hosts":[{"name":"pc","state":"online"},{"name":"laptop","state":"offline"}]}`), nil
		case "machines/startSession":
			var s wire.MachineSessionStart
			b, _ := json.Marshal(call.Params)
			mustUnmarshal(t, b, &s)
			mu.Lock()
			defer mu.Unlock()
			starts = append(starts, s)
			if kept {
				return nil, &controllink.AskError{Code: wire.FailureKept, Message: "pc is starting. This is sent when it connects."}
			}
			return json.RawMessage(`"11111111-2222-3333-4444-555555555555"`), nil
		}
		return nil, &controllink.AskError{Code: -32010, Message: "Dragon Rider can’t ask that of the control plane."}
	})

	if text, _ := m.tool(3, "list_machines", map[string]any{}); !strings.HasSuffix(text,
		"The person's machines, where start_session with machine starts a session, in this project's folder there or in folder:\n  - pc: online (no figure)\n  - laptop: offline (no figure)") {
		t.Fatal(text)
	}
	if text, isErr := m.tool(4, "start_session", map[string]any{"prompt": "x", "machine": "pc"}); !isErr ||
		text != "Nothing was started: this folder is in no project, so say which folder on pc, as an absolute path." {
		t.Fatal(text)
	}
	if text, isErr := m.tool(5, "start_session", map[string]any{"prompt": "x", "machine": "pc", "folder": "app"}); !isErr ||
		!strings.HasPrefix(text, "Nothing was started: the folder on pc is an absolute path") {
		t.Fatal(text)
	}
	if text, isErr := m.tool(6, "start_session", map[string]any{"prompt": "x", "machine": "pc", "folder": "/a", "permission_mode": "bypassPermissions"}); !isErr ||
		!strings.HasPrefix(text, "Nothing was started: bypassPermissions would let it do more without asking than you may") {
		t.Fatal(text)
	}

	// The start goes straight to the control plane for the machine and folder it named.
	with := map[string]any{"worktree": "new"}
	for k, v := range on {
		with[k] = v
	}
	if text, isErr := m.tool(8, "start_session", with); isErr || text != "Started “Check the Windows bug” on pc, in /home/me/app (id 11111111-2222-3333-4444-555555555555). "+
		"list_sessions, read_session, message_session, wait_for_event on agent.ended, stop_session and archive_session reach it by its id, "+
		"and it counts in this folder's limits until it is archived; the person sees it under pc. This folder now has 2 running, 2 of 5 not archived." {
		t.Fatal(text)
	}
	mu.Lock()
	s := starts[0]
	mu.Unlock()
	if s.Host != "pc" || s.Start.Cwd != "file:///home/me/app" || s.Start.RuntimeID != "claude" || s.Start.Prompt != "Check the Windows bug" ||
		s.Start.StartedFrom == nil || s.Start.StartedFrom.Agent != a.ID || s.Start.Worktree == nil || s.Start.Worktree.New == nil {
		t.Fatalf("%+v", s)
	}

	// A stopped machine is started, and the start is kept for it.
	mu.Lock()
	kept = true
	mu.Unlock()
	if text, isErr := m.tool(9, "start_session", on); isErr || !strings.HasPrefix(text, "pc is starting: the session starts in /home/me/app when it connects.") {
		t.Fatal(text)
	}
}

// A session started from another machine names who in its chat, and keeps that starter
// on its record with no parent, so a sidebar that lists both nests it under the starter
// (#8965). A parent with no id would put it at the top on the Mac.
func TestASessionStartedFromAnotherMachineSaysWho(t *testing.T) {
	t.Parallel()

	fakeRuntimes(t)
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	dir := folder(t, c, 1)
	starter := wire.UUID("AAAAAAAA-BBBB-CCCC-DDDD-EEEEEEEEEEEE")
	var id wire.UUID
	mustUnmarshal(t, c.call(t, 2, "agents/start", map[string]any{"runtimeID": "claude", "cwd": "file://" + dir, "prompt": "Check the Windows bug",
		"labels": []string{"windows"}, "startedFrom": map[string]any{"machine": "Alex's Mac", "agent": string(starter),
			"who": "Claude (fix-login)"}}), &id)
	a := d.Store.Agent(id)
	if a == nil || a.StartedByAgent == nil || *a.StartedByAgent != starter || a.Parent != nil ||
		len(a.Labels) != 1 || a.Labels[0].Owner != wire.SessionLabelOwnerAgent {
		t.Fatalf("%+v", a)
	}
	// The list the control plane forwards is this record, lean: the starter stays on it.
	var listed []wire.Agent
	mustUnmarshal(t, c.call(t, 3, "agents/list", map[string]any{"agentID": string(id), "lean": true}), &listed)
	if len(listed) != 1 || listed[0].StartedByAgent == nil || *listed[0].StartedByAgent != starter || listed[0].Parent != nil {
		t.Fatalf("%+v", listed)
	}
	if n := notes(d, id); len(n) == 0 || n[0] != "Claude (fix-login) on Alex's Mac started this session with start_session." {
		t.Fatalf("%q", n)
	}
}

// The answers the other machine sent stay as they were (#8965). The starter is not
// here, so looking it up on Auto would force Request cards over Always Approve. A
// starter that is simply gone, and was not sent from another machine, still does that.
func TestASessionStartedFromAnotherMachineKeepsTheAnswersItWasSent(t *testing.T) {
	t.Parallel()

	fakeRuntimes(t)
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	dir := folder(t, c, 1)
	c.call(t, 2, "auto/set", map[string]any{"order": []string{"opencode"},
		"excluded": []string{"claude", "codex", "cursor", "copilot", "grok", "antigravity"}, "overrides": []any{}})
	starter := wire.UUID("AAAAAAAA-BBBB-CCCC-DDDD-EEEEEEEEEEEE")
	var id wire.UUID
	mustUnmarshal(t, c.call(t, 3, "agents/start", map[string]any{"runtimeID": "auto", "cwd": "file://" + dir, "prompt": "Check the Windows bug",
		"levels":      map[string]any{"permissionRequests": "alwaysApprove"},
		"startedFrom": map[string]any{"machine": "Alex's Mac", "agent": string(starter), "who": "Claude"}}), &id)
	a := d.Store.Agent(id)
	if a == nil || a.RuntimeID != "opencode" || a.ClientPermission == nil || *a.ClientPermission != wire.ClientPermissionModeAlwaysApprove ||
		a.StartedByAgent == nil || *a.StartedByAgent != starter || a.Parent != nil {
		t.Fatalf("%+v", a)
	}

	gone := wire.UUID("BBBBBBBB-BBBB-CCCC-DDDD-EEEEEEEEEEEE")
	r := helperRequest(autoRuntimeID, dir, "local", "", nil, nil, nil)
	r.Levels = &wire.Levels{PermissionRequests: yesToAll}
	local, err := d.startFor(r, startedBy{agent: &gone, owner: wire.SessionLabelOwnerAgent})
	if err != nil {
		t.Fatal(err)
	}
	b := d.Store.Agent(local)
	if b == nil || b.ClientPermission == nil || *b.ClientPermission != wire.ClientPermissionModeDefault || b.Parent == nil {
		t.Fatalf("%+v", b)
	}
}

func TestASessionAutoPickedSaysSoFirst(t *testing.T) {
	t.Parallel()

	fakeRuntimes(t)
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	dir := folder(t, c, 1)
	var id wire.UUID
	mustUnmarshal(t, c.call(t, 2, "agents/start", map[string]any{"runtimeID": "claude", "cwd": "file://" + dir, "prompt": "Check it",
		"labels": []string{}, "autoChose": "Auto chose Mac mini: you last started here."}), &id)
	if n := notes(d, id); len(n) == 0 || n[0] != "Auto chose Mac mini: you last started here." {
		t.Fatalf("%q", n)
	}
}

// start_session with machine "auto" (#5876): the control plane picks, as the New Session
// form's Auto does, and the answer says why; when Auto finds none, its own words refuse.
func TestStartSessionOnAutoStartsWhereTheControlPlanePicks(t *testing.T) {
	t.Parallel()

	d, _ := start(t, t.TempDir())
	defer d.Shutdown()
	dir := projectFolder(t, "p-app")
	a := seeded(t, d, dir, func(a *wire.Agent) { a.State, a.EndedReason, a.RuntimeID = wire.AgentStateRunning, nil, "claude" })
	var mu sync.Mutex
	var pick wire.AutoMachinePick
	var asked []wire.AutoMachineRequest
	var starts []wire.MachineSessionStart
	d.SetControlAsk(func(_ context.Context, method string, params any) (json.RawMessage, error) {
		call, _ := params.(wire.MachineWorkspaceCall)
		b, _ := json.Marshal(call.Params)
		mu.Lock()
		defer mu.Unlock()
		switch call.Method {
		case "machines/previewStart":
			var r wire.AutoMachineRequest
			mustUnmarshal(t, b, &r)
			asked = append(asked, r)
			return json.Marshal(pick)
		case "machines/projectFolders":
			return json.Marshal(wire.ProjectFolders{Machines: []wire.ProjectMachineFolders{
				{Machine: "h-mini", MachineName: "Mac mini", Folders: []string{"/home/me/app"}}}})
		case "machines/startSession":
			var s wire.MachineSessionStart
			mustUnmarshal(t, b, &s)
			starts = append(starts, s)
			return json.RawMessage(`"11111111-2222-3333-4444-555555555555"`), nil
		}
		return nil, &controllink.AskError{Code: -32010, Message: "Dragon Rider can’t ask that of the control plane."}
	})
	m := appClient(t, d, a.ID)
	m.post("initialize", map[string]any{}, 1)

	picked := func(text string, tier wire.CapacityLevel) wire.AutoMachinePick {
		ref, name := wire.MachineRef("h-mini"), "Mac mini"
		return wire.AutoMachinePick{Machine: &ref, MachineName: &name, Tier: &tier, Text: &text}
	}
	none := func(why wire.AutoMachineNone, text string) wire.AutoMachinePick {
		return wire.AutoMachinePick{None: &why, Text: &text}
	}
	for i, tc := range []struct {
		pick wire.AutoMachinePick
		want string
	}{
		{picked("Auto chose Mac mini: least busy, load 0.4 per core.", wire.CapacityLevelOk), "Auto chose Mac mini: least busy, load 0.4 per core. Started "},
		{picked("Auto chose Mac mini: the least busy, though near capacity (load 2.1 per core).", wire.CapacityLevelNear),
			"Auto chose Mac mini: the least busy, though near capacity (load 2.1 per core). Started "},
		{none(wire.AutoMachineNoneNoFolder, "No machine has this project. Add a folder on one."), "Nothing was started: No machine has this project. Add a folder on one."},
		{none(wire.AutoMachineNoneOffline, "Every machine with this project is offline: Mac mini."), "Nothing was started: Every machine with this project is offline: Mac mini."},
		{none(wire.AutoMachineNoneNoRuntime, "No machine with this project has claude installed and signed in."),
			"Nothing was started: No machine with this project has claude installed and signed in."},
	} {
		mu.Lock()
		pick = tc.pick
		mu.Unlock()
		text, isErr := m.tool(10+i, "start_session", map[string]any{"prompt": "Check it", "machine": "Auto"})
		if !strings.HasPrefix(text, tc.want) || isErr != (tc.pick.None != nil) {
			t.Fatalf("%d: %v %q", i, isErr, text)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if len(asked) != 5 || asked[0].Project != "p-app" || asked[0].RuntimeID != "claude" {
		t.Fatalf("%+v", asked)
	}
	if len(starts) != 2 || starts[0].Host != "Mac mini" || starts[0].Start.Cwd != "file:///home/me/app" {
		t.Fatalf("%+v", starts)
	}
}

// start_session with machine "auto" and os (#8196): the os goes to the control plane in its
// one form (macos is darwin), a pick whose os does not match (an older control plane) is
// refused, and a named machine must match the requested OS.
func TestStartSessionOnAutoWithOS(t *testing.T) {
	t.Parallel()

	d, _ := start(t, t.TempDir())
	defer d.Shutdown()
	dir := projectFolder(t, "p-app")
	a := seeded(t, d, dir, func(a *wire.Agent) { a.State, a.EndedReason, a.RuntimeID = wire.AgentStateRunning, nil, "claude" })
	var mu sync.Mutex
	var pick wire.AutoMachinePick
	var asked []wire.AutoMachineRequest
	starts := 0
	d.SetControlAsk(func(_ context.Context, method string, params any) (json.RawMessage, error) {
		call, _ := params.(wire.MachineWorkspaceCall)
		b, _ := json.Marshal(call.Params)
		mu.Lock()
		defer mu.Unlock()
		switch call.Method {
		case machinesForAgent:
			return json.Marshal(wire.AgentMachines{Hosts: []wire.AgentMachinesHost{
				{Name: "Mac mini", Platform: new("macOS arm64"), State: "online"},
			}})
		case "machines/previewStart":
			var r wire.AutoMachineRequest
			mustUnmarshal(t, b, &r)
			asked = append(asked, r)
			return json.Marshal(pick)
		case "machines/projectFolders":
			return json.Marshal(wire.ProjectFolders{Machines: []wire.ProjectMachineFolders{
				{Machine: "h-mini", MachineName: "Mac mini", Folders: []string{"/home/me/app"}},
				{Machine: "h-pc", MachineName: "Windows PC", Folders: []string{"/home/me/app"}},
			}})
		case "machines/startSession":
			starts++
			return json.RawMessage(`"11111111-2222-3333-4444-555555555555"`), nil
		}
		return nil, &controllink.AskError{Code: -32010, Message: "Dragon Rider can’t ask that of the control plane."}
	})
	m := appClient(t, d, a.ID)
	m.post("initialize", map[string]any{}, 1)

	picked := func(os *wire.MachineOS) wire.AutoMachinePick {
		ref, name, text, tier := wire.MachineRef("h-mini"), "Mac mini", "Auto chose Mac mini: least busy.", wire.CapacityLevelOk
		return wire.AutoMachinePick{Machine: &ref, MachineName: &name, Tier: &tier, Text: &text, Os: os}
	}
	darwin := wire.MachineOS(wire.OSDarwin)
	full := picked(&darwin)
	full.Tier = new(wire.CapacityLevelFull)
	noOS, noOSText := wire.AutoMachineNoneNoOS, "No Windows machine has this project. The machines that have it run macOS only."
	for i, tc := range []struct {
		pick    wire.AutoMachinePick
		machine string
		os      string
		want    string
		fails   bool
	}{
		{picked(&darwin), "auto", "macos", "Auto chose Mac mini: least busy. Started ", false},
		{picked(nil), "auto", "linux", "Nothing was started: this control plane cannot pick a machine by OS yet.", true},
		{wire.AutoMachinePick{None: &noOS, Text: &noOSText}, "auto", "windows", "Nothing was started: " + noOSText, true},
		{picked(&darwin), "Mac mini", "darwin", "Started ", false},
		{picked(&darwin), "Mac mini", "linux", "Nothing was started: Mac mini does not report linux as its OS.", true},
		{picked(&darwin), "", "darwin", "Auto chose Mac mini: least busy. Started ", false},
		{full, "", "macos", "Nothing was started: capacity full", true},
		{picked(&darwin), "auto", "beos", "Nothing was started: \"beos\" is not an OS Auto knows.", true},
	} {
		mu.Lock()
		pick = tc.pick
		mu.Unlock()
		args := map[string]any{"prompt": "Check it", "os": tc.os}
		if tc.machine != "" {
			args["machine"] = tc.machine
		}
		text, isErr := m.tool(10+i, "start_session", args)
		if !strings.HasPrefix(text, tc.want) || isErr != tc.fails {
			t.Fatalf("%d: %v %q", i, isErr, text)
		}
	}
	mu.Lock()
	if len(asked) != 5 || asked[0].Os == nil || *asked[0].Os != wire.OSDarwin || *asked[1].Os != wire.OSLinux {
		t.Fatalf("%+v", asked)
	}
	if starts != 3 {
		t.Fatalf("started %d", starts)
	}
	pick = wire.AutoMachinePick{None: &noOS, Text: &noOSText}
	mu.Unlock()

	issue := wire.ForgeItem{Title: "Requires Windows", Labels: []wire.ForgeLabel{{Name: "os:windows"}, {Name: "linux-ok"}}}
	if id, _, err := d.autopilotStartLane(t.Context(), dir, issue); id != nil || err == nil || !strings.Contains(err.Error(), noOSText) {
		t.Fatalf("required OS unavailable: id %v, error %v", id, err)
	}

	mu.Lock()
	pick = picked(new(wire.MachineOS(wire.OSWindows)))
	pick.Machine = new(wire.MachineRef("h-pc"))
	pick.MachineName = new("Windows PC")
	mu.Unlock()
	if id, machine, err := d.autopilotStartLane(t.Context(), dir, issue); id == nil || machine != "Windows PC" || err != nil {
		t.Fatalf("required OS available: id %v, machine %q, error %v", id, machine, err)
	}

	mu.Lock()
	defer mu.Unlock()
	for _, request := range asked[5:] {
		if request.Os == nil || *request.Os != wire.OSWindows {
			t.Fatalf("Autopilot picked without requiring Windows: %+v", request)
		}
	}
	if len(asked) != 7 || starts != 4 {
		t.Fatalf("asked %d times and started %d times", len(asked), starts)
	}
}
