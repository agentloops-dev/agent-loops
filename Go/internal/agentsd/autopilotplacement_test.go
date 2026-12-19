package agentsd

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	controlstore "github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/githubmcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/leadtargets"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

type leadPlacementCase struct {
	name       string
	local      wire.CapacityLevel
	picks      []wire.AutoMachinePick
	remote     wire.CapacityLevel
	capped     bool
	recover    bool
	wantWait   string
	wantStarts int
	wantProbes int
}

func TestAutopilotLeadPlacement(t *testing.T) {
	for _, tt := range []leadPlacementCase{
		{name: "dispatch near", local: wire.CapacityLevelNear, picks: []wire.AutoMachinePick{leadMachinePick("remote", wire.CapacityLevelOk)}, wantStarts: 1, wantProbes: 1},
		{name: "dispatch full", local: wire.CapacityLevelFull, picks: []wire.AutoMachinePick{leadMachinePick("remote", wire.CapacityLevelOk)}, wantStarts: 1, wantProbes: 1},
		{name: "both busy", local: wire.CapacityLevelFull, picks: []wire.AutoMachinePick{leadMachinePick("remote", wire.CapacityLevelNear)}, wantWait: "capacity near", wantProbes: 1},
		{name: "capacity clears on the destination", local: wire.CapacityLevelFull, remote: wire.CapacityLevelFull,
			picks: []wire.AutoMachinePick{leadMachinePick("remote", wire.CapacityLevelFull)}, wantWait: "capacity full", wantProbes: 1, recover: true},
		{name: "try again after capacity changes", local: wire.CapacityLevelFull, picks: []wire.AutoMachinePick{
			leadMachinePick("dispatch", wire.CapacityLevelOk), leadMachinePick("remote", wire.CapacityLevelOk),
		}, wantStarts: 1, wantProbes: 2},
		{name: "destination rechecks", local: wire.CapacityLevelFull, remote: wire.CapacityLevelNear, picks: []wire.AutoMachinePick{
			leadMachinePick("remote", wire.CapacityLevelOk), leadMachinePick("dispatch", wire.CapacityLevelFull),
		}, wantWait: "capacity full", wantProbes: 2},
		{name: "project at cap", local: wire.CapacityLevelFull, capped: true, wantWait: autopilotLimitRunning},
	} {
		t.Run(tt.name, func(t *testing.T) {
			testAutopilotLeadPlacement(t, &tt)
		})
	}
}

const leadPlacementProject = "p-leads"

func testAutopilotLeadPlacement(t *testing.T, tt *leadPlacementCase) {
	t.Helper()
	fakeRuntimes(t)
	dispatch, client, gh, _ := forgeDaemon(t)
	dispatch.stopLoops()
	here := agentsFolder(t, dispatch)
	remote, conn := start(t, t.TempDir())
	t.Cleanup(remote.Shutdown)
	there := folder(t, conn, 1)
	epic := planIssue(800, "open", "epic", "priority:high")
	gh.mu.Lock()
	gh.epics = []githubmcp.Item{epic}
	gh.plan = githubmcp.Plan{Epic: epic}
	gh.mu.Unlock()

	for _, folder := range []string{here, there} {
		must(t, os.MkdirAll(filepath.Join(folder, ".agents"), 0o750))
		must(t, os.WriteFile(filepath.Join(folder, ".agents", "folder.json"), []byte(`{"project":"p-leads"}`), 0o600))
	}
	if tt.capped {
		for range dispatch.helperTotalIn(here) {
			seededLead(t, dispatch, here, "another lead")
		}
	}
	ledger := leadtargets.Ledger{Store: controlstore.NewMemory(), Key: "scope.json", Machines: []string{"dispatch", "remote"}}
	for _, host := range ledger.Machines {
		_, _, err := ledger.MarkImported(t.Context(), host)
		must(t, err)
	}
	probes := &leadPlacementPicker{t: t, picks: tt.picks}
	for host, d := range map[string]*Daemon{"dispatch": dispatch, "remote": remote} {
		d.SetMember(&controllink.Membership{Host: host})
		d.joinedControl.Store(true)
		d.SetControlCapabilities(func() []string { return []string{wire.CapAutopilotLeadPlacement1} })
		d.SetControlAsk(leadPlacementControl(host, ledger, remote, probes))
	}
	dispatch.capMu.Lock()
	dispatch.capLevel = tt.local
	dispatch.capMu.Unlock()
	remote.capMu.Lock()
	remote.capLevel = tt.remote
	remote.capMu.Unlock()

	must(t, dispatch.editRecord(here, func(p *wire.Folder) {
		p.Autopilot = &wire.FolderAutopilot{Mode: wire.AutopilotModeHigh, SetAt: now()}
	}))
	status := func() []wire.AutopilotRow {
		t.Helper()
		var st wire.AutopilotStatus
		mustUnmarshal(t, client.call(t, 200, "autopilot/status", map[string]any{"folder": store.FolderURL(here)}), &st)
		return st.Rows
	}
	dispatch.autopilotBegin(here)
	dispatch.autopilotLeads(t.Context(), here, wire.AutopilotModeHigh)
	row := autopilotRowOf(t, dispatch, here, "#800")
	if probes.count != tt.wantProbes || len(remote.Store.AgentsIn(there)) != tt.wantStarts {
		t.Fatalf("probes %d, remote sessions %d, row %+v", probes.count, len(remote.Store.AgentsIn(there)), row)
	}
	if tt.wantWait != "" {
		if row.State != wire.AutopilotRowStateWaiting || !strings.HasPrefix(row.Reason, tt.wantWait) {
			t.Fatalf("want wait %q, got %+v", tt.wantWait, row)
		}
		if rows := status(); len(rows) != 1 || rows[0].State != row.State || rows[0].Reason != row.Reason {
			t.Fatalf("status should show the dispatch wait: %+v", rows)
		}
		if !tt.recover {
			return
		}
		remote.capMu.Lock()
		remote.capLevel = wire.CapacityLevelOk
		remote.capMu.Unlock()
		probes.picks = []wire.AutoMachinePick{leadMachinePick("remote", wire.CapacityLevelOk)}
		probes.count = 0
		dispatch.autopilotLeads(t.Context(), here, wire.AutopilotModeHigh)
		row = autopilotRowOf(t, dispatch, here, "#800")
	}
	if row.State != wire.AutopilotRowStateStarted || row.Session == nil {
		t.Fatalf("want a started lead, got %+v", row)
	}
	lead := remote.Store.Agent(*row.Session)
	if lead == nil || lead.LeadTarget == nil || store.FolderPath(lead.Cwd) != there {
		t.Fatalf("lead missing its target or project folder: %+v", lead)
	}
	if rows := status(); len(rows) != 1 || rows[0].State != wire.AutopilotRowStateStarted ||
		rows[0].Reason != "" || rows[0].Session == nil || *rows[0].Session != lead.ID {
		t.Fatalf("status should show the remote start: %+v", rows)
	}
	// A second start uses the same reservation and returns the existing lead.
	req := autopilotLeadRequest(here, forgeItemOf(&epic, ""), "")
	again, err := remote.receiveAutopilotLead(wire.MachineAutopilotLeadStart{Host: "remote", Project: leadPlacementProject, Start: req})
	must(t, err)
	if again.Lead == nil || again.Lead.Session != *row.Session || again.Started != nil {
		t.Fatalf("second start: %+v", again)
	}
	if tt.recover {
		must(t, remote.archiveBy(lead.ID, wire.AgentArchivedReasonByAgent))
		dispatch.invalidateProjectCount(leadPlacementProject)
		if rows := status(); len(rows) != 0 {
			t.Fatalf("status retained the archived remote lead: %+v", rows)
		}
	}
}

func leadPlacementControl(host string, ledger leadtargets.Ledger, remote *Daemon, picker *leadPlacementPicker) askControl {
	return func(ctx context.Context, method string, params any) (json.RawMessage, error) {
		if method == wire.CallMachineLeadTargets.Name {
			request := params.(leadtargets.Request)
			result, err := ledger.Apply(ctx, host, &request)
			if err != nil {
				return nil, err
			}
			return json.Marshal(result)
		}
		call, ok := params.(wire.MachineWorkspaceCall)
		if !ok {
			return nil, fmt.Errorf("unexpected method %s", method)
		}
		switch call.Method {
		case projectSessionsMethod:
			var sessions []wire.ProjectSession
			agents := remote.Store.Agents()
			for i := range agents {
				if !sessionEnded(&agents[i]) {
					sessions = append(sessions, wire.ProjectSession{Machine: "remote", MachineName: "remote", Session: agents[i]})
				}
			}
			return json.Marshal(wire.ProjectSessions{Sessions: sessions})
		case previewStartMethod:
			return picker.preview(call.Params)
		case wire.CallMachinesStartAutopilotLead.Name:
			return relayTestAutopilotLead(remote, call.Params)
		default:
			return nil, fmt.Errorf("unexpected workspace method %s", call.Method)
		}
	}
}

type leadPlacementPicker struct {
	t     *testing.T
	picks []wire.AutoMachinePick
	count int
}

func (p *leadPlacementPicker) preview(params json.RawMessage) (json.RawMessage, error) {
	var req wire.AutoMachineRequest
	if err := json.Unmarshal(params, &req); err != nil {
		return nil, err
	}
	if req.Project != leadPlacementProject || req.RuntimeID != autoRuntimeID || p.count >= len(p.picks) {
		return nil, fmt.Errorf("unexpected Auto request: %+v", req)
	}
	var excluded []wire.MachineRef
	for _, pick := range p.picks[:p.count] {
		excluded = append(excluded, *pick.Machine)
	}
	if !slices.Equal(req.ExcludeMachines, excluded) {
		p.t.Errorf("Auto excludes %v, want %v", req.ExcludeMachines, excluded)
	}
	pick := p.picks[p.count]
	p.count++
	return json.Marshal(pick)
}

func relayTestAutopilotLead(remote *Daemon, params json.RawMessage) (json.RawMessage, error) {
	var req wire.MachineAutopilotLeadStart
	if err := json.Unmarshal(params, &req); err != nil {
		return nil, err
	}
	result, err := remote.receiveAutopilotLead(req)
	if err != nil {
		code, message := errMessage(err)
		return nil, &controllink.AskError{Code: code, Message: message}
	}
	return json.Marshal(result)
}

func leadMachinePick(machine string, tier wire.CapacityLevel) wire.AutoMachinePick {
	return wire.AutoMachinePick{Machine: new(wire.MachineRef(machine)), MachineName: &machine, Tier: &tier}
}
