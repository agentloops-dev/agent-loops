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

func TestAutopilotLeadPlacement(t *testing.T) {
	for _, tt := range []struct {
		name       string
		local      wire.CapacityLevel
		picks      []wire.AutoMachinePick
		remote     wire.CapacityLevel
		capped     bool
		wantWait   string
		wantStarts int
		wantProbes int
	}{
		{name: "dispatch near", local: wire.CapacityLevelNear, picks: []wire.AutoMachinePick{leadMachinePick("remote", wire.CapacityLevelOk)}, wantStarts: 1, wantProbes: 1},
		{name: "dispatch full", local: wire.CapacityLevelFull, picks: []wire.AutoMachinePick{leadMachinePick("remote", wire.CapacityLevelOk)}, wantStarts: 1, wantProbes: 1},
		{name: "both busy", local: wire.CapacityLevelFull, picks: []wire.AutoMachinePick{leadMachinePick("remote", wire.CapacityLevelNear)}, wantWait: "capacity near", wantProbes: 1},
		{name: "try again after capacity changes", local: wire.CapacityLevelFull, picks: []wire.AutoMachinePick{
			leadMachinePick("dispatch", wire.CapacityLevelOk), leadMachinePick("remote", wire.CapacityLevelOk),
		}, wantStarts: 1, wantProbes: 2},
		{name: "destination rechecks", local: wire.CapacityLevelFull, remote: wire.CapacityLevelNear, picks: []wire.AutoMachinePick{
			leadMachinePick("remote", wire.CapacityLevelOk), leadMachinePick("dispatch", wire.CapacityLevelFull),
		}, wantWait: "capacity full", wantProbes: 2},
		{name: "project at cap", local: wire.CapacityLevelFull, capped: true, wantWait: autopilotLimitRunning},
	} {
		t.Run(tt.name, func(t *testing.T) {
			fakeRuntimes(t)
			dispatch, _, gh, _ := forgeDaemon(t)
			here := agentsFolder(t, dispatch)
			remote, conn := start(t, t.TempDir())
			t.Cleanup(remote.Shutdown)
			there := folder(t, conn, 1)
			const project = "p-leads"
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
			probes := 0
			for host, d := range map[string]*Daemon{"dispatch": dispatch, "remote": remote} {
				d.SetMember(&controllink.Membership{Host: host})
				d.joinedControl.Store(true)
				d.SetControlCapabilities(func() []string { return []string{wire.CapAutopilotLeadPlacement1} })
				d.SetControlAsk(func(ctx context.Context, method string, params any) (json.RawMessage, error) {
					if method == wire.CallMachineLeadTargets.Name {
						result, err := ledger.Apply(ctx, host, params.(leadtargets.Request))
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
						return json.Marshal(wire.ProjectSessions{})
					case previewStartMethod:
						var req wire.AutoMachineRequest
						if err := json.Unmarshal(call.Params, &req); err != nil {
							return nil, err
						}
						if req.Project != project || req.RuntimeID != autoRuntimeID || probes >= len(tt.picks) {
							return nil, fmt.Errorf("unexpected Auto request: %+v", req)
						}
						pick := tt.picks[probes]
						probes++
						if probes == 2 && !slices.Equal(req.ExcludeMachines, []wire.MachineRef{*tt.picks[0].Machine}) {
							t.Errorf("second pick excludes %v", req.ExcludeMachines)
						}
						return json.Marshal(pick)
					case wire.CallMachinesStartAutopilotLead.Name:
						var req wire.MachineAutopilotLeadStart
						if err := json.Unmarshal(call.Params, &req); err != nil {
							return nil, err
						}
						result, err := remote.receiveAutopilotLead(req)
						if err != nil {
							code, message := errMessage(err)
							return nil, &controllink.AskError{Code: code, Message: message}
						}
						return json.Marshal(result)
					default:
						return nil, fmt.Errorf("unexpected workspace method %s", call.Method)
					}
				})
			}
			dispatch.capMu.Lock()
			dispatch.capLevel = tt.local
			dispatch.capMu.Unlock()
			remote.capMu.Lock()
			remote.capLevel = tt.remote
			remote.capMu.Unlock()

			dispatch.autopilotBegin(here)
			dispatch.autopilotLeads(t.Context(), here, wire.AutopilotModeHigh)
			row := autopilotRowOf(t, dispatch, here, "#800")
			if probes != tt.wantProbes || len(remote.Store.AgentsIn(there)) != tt.wantStarts {
				t.Fatalf("probes %d, remote sessions %d, row %+v", probes, len(remote.Store.AgentsIn(there)), row)
			}
			if tt.wantWait != "" {
				if row.State != wire.AutopilotRowStateWaiting || !strings.HasPrefix(row.Reason, tt.wantWait) {
					t.Fatalf("want wait %q, got %+v", tt.wantWait, row)
				}
				return
			}
			if row.State != wire.AutopilotRowStateStarted || row.Session == nil {
				t.Fatalf("want a started lead, got %+v", row)
			}
			lead := remote.Store.Agent(*row.Session)
			if lead == nil || lead.LeadTarget == nil || store.FolderPath(lead.Cwd) != there {
				t.Fatalf("lead missing its target or project folder: %+v", lead)
			}
			// A second start uses the same reservation and returns the existing lead.
			req := autopilotLeadRequest(here, forgeItemOf(epic, ""), "")
			again, err := remote.receiveAutopilotLead(wire.MachineAutopilotLeadStart{Host: "remote", Project: project, Start: req})
			must(t, err)
			if again.Lead == nil || again.Lead.Session != *row.Session || again.Started != nil {
				t.Fatalf("second start: %+v", again)
			}
		})
	}
}

func leadMachinePick(machine string, tier wire.CapacityLevel) wire.AutoMachinePick {
	return wire.AutoMachinePick{Machine: new(wire.MachineRef(machine)), MachineName: &machine, Tier: &tier}
}
