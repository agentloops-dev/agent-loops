package controlplane

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/audit"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// The Console (#1804): the control plane's app for its admins, on the web page beside the
// Workspace and Reports. Its pages read what the control plane keeps already: people,
// machines, and the numbers and events the machines send. Never a conversation.

// consoleMethods are the Console's: an admin's each, naming no machine, so another
// person's machine is never named by one (#994).
var consoleMethods = map[string]bool{"console/fleet": true, "console/live": true, "console/stopAgent": true, "control/capacity": true}

// consoleMethod answers the Console's own calls. Each is an admin's.
func (m *Methods) consoleMethod(ctx context.Context, method string, params json.RawMessage, from Caller) (any, error) {
	if !m.s.isAdmin(m.callerPerson(from)) {
		return nil, fail(notPermitted, "Only an admin can open the Console.")
	}
	switch method {
	case "control/capacity":
		return m.controlCapacity(ctx)
	case "console/fleet":
		return m.fleet(ctx), nil
	case "console/live":
		m.refreshLive(ctx, from)
		return m.live(ctx), nil
	case "console/stopAgent":
		request, err := require[wire.ConsoleStopAgent](params, "ConsoleStopAgent")
		if err != nil {
			return nil, err
		}
		if m.records.Host(string(request.Host)) == nil {
			return nil, fail(noSuchHost, "No machine is called %s.", request.Host)
		}
		if err := m.stopAgentOn(string(request.Host), request.Agent, from); err != nil {
			return nil, err
		}
		m.s.log("an admin stopped " + string(request.Agent) + " on " + string(request.Host) + " (Console ▸ Live Now)")
		// So the board that asks next shows it stopped.
		m.listAgain(string(request.Host), from)
		return wire.Empty{}, nil
	}
	return nil, fail(methodNotFound, "No method %s.", method)
}

func (m *Methods) controlCapacity(ctx context.Context) (wire.ControlCapacityBoard, error) {
	board := wire.ControlCapacityBoard{Copies: []wire.ControlCapacityCopy{}}
	// The samples, not v1/copies/, which also holds each host's kept list (#7360): the cost
	// grows with the copies (at most controlCapacityMost samples), not with the hosts' lists.
	keys, err := m.s.cfg.Store.List(ctx, controlCapacityPrefix)
	if err != nil {
		return board, err
	}
	for _, key := range keys {
		capacity, err := m.s.cfg.Store.Get(ctx, key.Key)
		if err != nil {
			return board, err
		}
		if capacity == nil {
			continue
		}
		var snapshot wire.ControlCapacityCopy
		if json.Unmarshal(capacity.Data, &snapshot) != nil || snapshot.Copy == "" || controlCapacityKey(snapshot.Copy) != key.Key {
			continue
		}
		// A single copy keeps no copy record (no mesh), so its own look needs none (#6591).
		if snapshot.Copy == m.s.copyID {
			if snapshot.Machine == nil {
				snapshot.Machine = optional(m.s.controlMachineID())
			}
			board.Copies = append(board.Copies, snapshot)
			continue
		}
		// Another copy's only while it is live: one that crashed leaves its sample until the
		// hourly sweep.
		object, err := m.s.cfg.Store.Get(ctx, copyRecordKey(snapshot.Copy))
		if err != nil {
			return board, err
		}
		if object == nil {
			continue
		}
		var copy copyRecord
		if json.Unmarshal(object.Data, &copy) != nil || copy.ID != snapshot.Copy {
			continue
		}
		// A sample kept before its copy knew its machine takes the copy record's (#6591).
		if snapshot.Machine == nil {
			snapshot.Machine = optional(copy.Machine)
		}
		board.Copies = append(board.Copies, snapshot)
	}
	sort.Slice(board.Copies, func(i, j int) bool { return board.Copies[i].Copy < board.Copies[j].Copy })
	return board, nil
}

// liveStates are the agent states a machine's list counts as running.
var liveStates = map[string]bool{"starting": true, "running": true, "waitingOnUser": true}

// runningInList is how many agents of a host's cached list (hostCopy.Agents) are in a
// live state, for the fleet board and the plan's agentsRunningGate alike (#2243).
func runningInList(data json.RawMessage) int64 {
	var agents []struct {
		State string `json:"state"`
	}
	if json.Unmarshal(data, &agents) != nil {
		return 0
	}
	var n int64
	for _, a := range agents {
		if liveStates[a.State] {
			n++
		}
	}
	return n
}

// fleet is console/fleet (M1): every machine, its owner, and how many of its agents were
// running when it last listed them. Offline first, then by owner and name.
func (m *Methods) fleet(ctx context.Context) wire.FleetBoard {
	hosts := m.records.Hosts()
	out := make([]wire.FleetMachine, 0, len(hosts))
	for k := range hosts {
		h := &hosts[k]
		owner := m.s.ownerOf(h.ID)
		machine := wire.FleetMachine{Host: m.hostRow(h), OwnerName: m.s.personName(owner)}
		// As the audit names them (actorFor).
		if owner == m.s.localOwner() {
			machine.OwnerName = audit.LocalOwnerName
		}
		if copy := m.s.copies.current(ctx, h.ID); copy != nil && copy.Agents != nil {
			running := runningInList(copy.Agents)
			machine.Running = &running
			heard := dateOf(copy.HeardAt.Time)
			machine.HeardAt = &heard
		}
		out = append(out, machine)
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if (a.Host.State == "offline") != (b.Host.State == "offline") {
			return a.Host.State == "offline"
		}
		if a.OwnerName != b.OwnerName {
			return strings.ToLower(a.OwnerName) < strings.ToLower(b.OwnerName)
		}
		return strings.ToLower(a.Host.Name) < strings.ToLower(b.Host.Name)
	})
	return wire.FleetBoard{Machines: out}
}

const (
	// liveStale is how old a machine's list may be before console/live asks it again: more
	// than the page's 15 s poll (#2432), so one open tab asks each machine at most every
	// other poll, not at each.
	liveStale = 20 * time.Second
	// mostLiveAsks bounds the machines one console/live asks again, each for at most
	// liveAskPatience, at once.
	mostLiveAsks    = 50
	liveAskPatience = 3 * time.Second
)

// liveCandidate is an online machine and when its list was last heard; zero for never.
type liveCandidate struct {
	host  string
	heard time.Time
}

// liveAsks is which machines console/live asks again (#2432): those whose list is older
// than liveStale, the stalest first, at most mostLiveAsks. Stalest first is a round: the
// machines past the first 50 are asked on the next call, not never.
func liveAsks(candidates []liveCandidate, now time.Time) []string {
	stale := []liveCandidate{}
	for _, c := range candidates {
		if c.heard.IsZero() || now.Sub(c.heard) >= liveStale {
			stale = append(stale, c)
		}
	}
	sort.SliceStable(stale, func(i, j int) bool { return stale[i].heard.Before(stale[j].heard) })
	if len(stale) > mostLiveAsks {
		stale = stale[:mostLiveAsks]
	}
	asks := make([]string, len(stale))
	for i, c := range stale {
		asks[i] = c.host
	}
	return asks
}

// refreshLive asks the online machines liveAsks names for their lists again (agents/list,
// lean): a machine's list is kept only when a window asks for it, and Live Now is about now.
func (m *Methods) refreshLive(ctx context.Context, from Caller) {
	var candidates []liveCandidate
	hosts := m.records.Hosts()
	for i := range hosts {
		h := &hosts[i]
		if state, _ := m.router.Described(h.ID)["state"].(string); state != "online" && state != "needsUpdate" {
			continue
		}
		c := liveCandidate{host: h.ID}
		if copy := m.s.copies.current(ctx, h.ID); copy != nil {
			c.heard = copy.HeardAt.Time
		}
		candidates = append(candidates, c)
	}
	stale := liveAsks(candidates, time.Now())
	var wg sync.WaitGroup
	for _, host := range stale {
		wg.Go(func() { m.listAgain(host, from) })
	}
	wg.Wait()
}

// listAgain asks a machine for its whole agents list, as a window does, and keeps the answer.
func (m *Methods) listAgain(host string, from Caller) {
	answer := m.router.DeliverKept(wire.CallAgentsList.Name, map[string]any{"lean": true}, from.Client, from.Kind, host, liveAskPatience)
	if answer == nil || len(answer.Error) > 0 || len(answer.Result) == 0 {
		return
	}
	reply, err := json.Marshal(map[string]json.RawMessage{"result": answer.Result})
	if err == nil {
		m.s.copies.take(host, wire.CallAgentsList.Name, string(reply))
	}
}

// live is console/live (#2019, M9): every agent running now on every machine, as each
// machine last listed it, with whose machine it is, its runtime, state and cost so far. No
// title and nothing it said. The most costly first (by its first currency), then the oldest.
func (m *Methods) live(ctx context.Context) wire.LiveBoard {
	out := []wire.LiveAgent{}
	hosts := m.records.Hosts()
	for k := range hosts {
		h := &hosts[k]
		copy := m.s.copies.current(ctx, h.ID)
		if copy == nil || copy.Agents == nil {
			continue
		}
		var agents []struct {
			ID                string             `json:"id"`
			RuntimeID         string             `json:"runtimeID"`
			State             string             `json:"state"`
			StartedByWorkflow string             `json:"startedByWorkflow"`
			CreatedAt         *wire.Date         `json:"createdAt"`
			CostToDate        map[string]float64 `json:"costToDate"`
			EventWait         json.RawMessage    `json:"eventWait"`
		}
		if json.Unmarshal(copy.Agents, &agents) != nil {
			continue
		}
		owner := m.s.ownerOf(h.ID)
		ownerName := m.s.personName(owner)
		// As the audit names them (actorFor).
		if owner == m.s.localOwner() {
			ownerName = audit.LocalOwnerName
		}
		heard := dateOf(copy.HeardAt.Time)
		for _, a := range agents {
			if !liveStates[a.State] {
				continue
			}
			row := wire.LiveAgent{Host: wire.MachineRef(h.ID), HostName: h.Name, Owner: owner, OwnerName: ownerName,
				Agent: wire.UUID(a.ID), Runtime: a.RuntimeID, State: wire.AgentState(a.State),
				Since: a.CreatedAt, CostToDate: a.CostToDate, HeardAt: &heard}
			if a.StartedByWorkflow != "" {
				workflow := a.StartedByWorkflow
				row.Workflow = &workflow
			}
			if len(a.EventWait) > 0 && string(a.EventWait) != "null" {
				row.WaitsOnOthers = new(true)
			}
			out = append(out, row)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := firstCost(out[i].CostToDate), firstCost(out[j].CostToDate)
		if a != b {
			return a > b
		}
		return string(out[i].Agent) < string(out[j].Agent)
	})
	return wire.LiveBoard{Agents: out}
}

// firstCost is a cost in US dollars, or else in the first currency by name, for sorting.
func firstCost(cost map[string]float64) float64 {
	if v, ok := cost["USD"]; ok {
		return v
	}
	names := make([]string, 0, len(cost))
	for c := range cost {
		names = append(names, c)
	}
	sort.Strings(names)
	if len(names) == 0 {
		return 0
	}
	return cost[names[0]]
}

// stopAgentOn stops one agent by the machine's own agents/stop, kept for it for 10 seconds.
func (m *Methods) stopAgentOn(host string, agent wire.UUID, from Caller) error {
	answer := m.router.DeliverKept(wire.CallAgentsStop.Name, wire.AgentStopRequest{AgentID: agent, ByAdmin: new(true)}, from.Client, from.Kind, host,
		10*time.Second)
	if answer == nil {
		return fail(hostOffline, "%s is not online.", m.records.Host(host).Name)
	}
	if len(answer.Error) > 0 {
		var refused RPCError
		if json.Unmarshal(answer.Error, &refused) == nil && refused.Message != "" {
			return &refused
		}
		return fail(invalidParams, "%s did not stop it.", m.records.Host(host).Name)
	}
	return nil
}
