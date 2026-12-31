package providers

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/coderconnect"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// A guided Coder provider's set-up (#9831, epic #7791, "Set up"): once an operation knows its
// workspace (created, adopted or an existing one selected), the control plane makes a
// machine set-up for it with a new host code, and its carrier takes it the rest of the way
// over coder ssh. The steps keep their IDs: Create machine is Coder's build (for an existing
// workspace, a start when it is stopped), Install Agents begins with the SSH check from the
// carrier and is never begun when it fails, and Join machine and the digits are the trust path
// every made machine takes. The set-up installs before it joins (storedSetup.InstallFirst).
// Re-run is providers/create with the same operation: the same provider and workspace, and a
// new set-up, never a second workspace.

// coderSetupPatience is the longest the carrier's coder_ready and coder_install are waited for:
// their own bounds and a minute more.
const (
	coderReadyPatience   = coderconnect.ReadyWait + time.Minute
	coderInstallPatience = coderconnect.CheckWait + coderconnect.InstallWait + time.Minute
	coderWatchPatience   = coderconnect.CheckWait + coderconnect.InstallRunWait + time.Minute
)

// knownWorkspace says the operation's workspace is known and the operation is not cancelled.
func knownWorkspace(op *coderOp) bool {
	switch op.State {
	case opCreated, opAdopted, opSelected:
		return deref(op.WorkspaceId) != "" && !deref(op.CancelRequested)
	}
	return false
}

// setupFailedBeforeJoin is the failed step of a set-up whose machine never joined, or "".
// ok is false when the set-up runs, or its machine joined: Re-run then begins nothing.
func (p *Providers) setupFailedBeforeJoin(host string) (step wire.MachineSetupStepID, ok bool) {
	if p.records.Host(host) != nil {
		return "", false
	}
	setup := p.hooks.Setup(host)
	if setup == nil {
		// Its record is gone (swept): nothing runs it.
		return "", true
	}
	for i := range setup.Steps {
		s := &setup.Steps[i]
		if s.State == wire.MachineSetupStateFailed {
			return s.ID, true
		}
	}
	return "", false
}

// beginCoderSetup begins the set-up of an operation whose workspace is known, once: a
// repeated submit, or one while it runs, finds the set-up it has. After a failure before
// the machine joined, it begins a new one on the same workspace; after one once it joined,
// the machine's own Try Again runs the step again.
func (p *Providers) beginCoderSetup(op *coderOp, r *ProviderRecord, who string) (*coderOp, error) {
	if !knownWorkspace(op) {
		return op, nil
	}
	prev := deref(op.SetupId)
	if prev != "" {
		if p.records.Host(prev) != nil {
			if setup := p.hooks.Setup(prev); setup != nil && p.hooks.RetrySetup != nil {
				for i := range setup.Steps {
					s := &setup.Steps[i]
					if s.State == wire.MachineSetupStateFailed {
						return op, p.hooks.RetrySetup(prev, s.ID)
					}
				}
			}
			return op, nil
		}
		if _, failed := p.setupFailedBeforeJoin(prev); !failed {
			return op, nil
		}
	}
	name := p.coderMachineName(op)
	command, host, expires, err := p.hooks.HostCommand(op.Person, false)
	if err != nil {
		return op, err
	}
	moved := false
	op, err = p.changeCoderOp(op.Person, op.ID, func(o *coderOp) error {
		// Another submit began a set-up meanwhile: that one runs, and this code goes unused.
		if moved = deref(o.SetupId) != prev || !knownWorkspace(o); moved {
			return nil
		}
		o.SetupId = &host
		o.UpdatedAt = wire.DateOf(time.Now())
		return nil
	})
	if err != nil || moved {
		return op, err
	}
	if prev != "" {
		p.stopJoinWait(prev)
	}
	deadline := expires
	if deadline.IsZero() {
		deadline = time.Now().Add(2 * createRetryWindow)
	}
	p.startJoinWait(name, host, r.ID, deref(op.WorkspaceId), deadline, true)
	p.log(fmt.Sprintf("workspace: coder set-up %s (%s) at %s by %s: begun as %s", op.ID, op.Name, r.Name, who, name))
	record := *r
	go p.runCoderSetup(op.Person, op.ID, &record, host, name, command+" "+shellQuoted(name))
	return op, nil
}

// coderMachineName is the name the machine joins as: the workspace's, when it is a host name
// no host has, else the person's next machine-N.
func (p *Providers) coderMachineName(op *coderOp) string {
	if name, err := p.newMachineName(op.Name, op.Person, string(op.Provider)); err == nil {
		return name
	}
	name, _ := p.newMachineName("", op.Person, string(op.Provider))
	return name
}

// stopJoinWait ends the join wait of a set-up that a new one replaces.
func (p *Providers) stopJoinWait(host string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for name, j := range p.joining {
		if j.host == host {
			delete(p.joining, name)
		}
	}
}

// askCoderSetup is coder_ready or coder_install on the provider's carrier: providers.carry/10.
// A failure the carrier reports is in out; a call that did not reach it, the error.
func (p *Providers) askCoderSetup(r *ProviderRecord, call string, ask *coderconnect.SetupAsk, out *coderconnect.SetupResult, wait time.Duration) error {
	machine := deref(r.Machine)
	if p.router.Online(machine) && !p.router.HostCan(machine, wire.CapProvidersCarry10) {
		return providerFailure("%s can’t set up Coder workspaces: update Dragon Rider on it first.", p.hostName(machine))
	}
	record, err := json.Marshal(r)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(ask)
	if err != nil {
		return err
	}
	result, err := Ask(p.router, machine, p.hostName(machine), wire.CallProvidersCarry.Name, wire.ProviderCarry{
		Provider: wire.ProviderID(r.ID), Record: record, Call: call, Options: raw}, wait)
	if err != nil {
		return err
	}
	if len(result) == 0 || json.Unmarshal(result, out) != nil {
		return providerFailure("%s answered with something this control plane can’t read.", p.hostName(machine))
	}
	return nil
}

// runCoderSetup takes a set-up from Coder's build to the install: Create machine, then
// Install Agents with its SSH check first. Join machine then waits for the host, as for any
// made machine. A cancel asked before Install Agents stops it there, and one asked while it
// runs fails it and begins no Join machine (#9893); both keep the workspace.
func (p *Providers) runCoderSetup(person, id string, r *ProviderRecord, host, name, command string) {
	op, err := p.readCoderOp(context.Background(), person, id)
	if err != nil || op == nil {
		return
	}
	carrier := p.hostName(deref(r.Machine))
	workspace := op.Name
	ask := coderconnect.SetupAsk{Operation: op.ID, Workspace: deref(op.WorkspaceId), Name: workspace, Owner: deref(op.OwnerId)}
	fail := func(step wire.MachineSetupStepID, words string) {
		p.setupStep(host, step, wire.MachineSetupStateFailed, "", words)
		p.stopJoinWait(host)
		p.log(fmt.Sprintf("workspace: coder set-up %s at %s: %s failed: %s", id, r.Name, step, words))
	}
	if op.Choice == "template" {
		p.setupStep(host, wire.MachineSetupStepIDCreate, wire.MachineSetupStateRunning, "Coder is building "+workspace, "")
	} else {
		p.setupStep(host, wire.MachineSetupStepIDCreate, wire.MachineSetupStateRunning, "Uses your workspace "+workspace+": checking it runs", "")
	}
	// First until the build runs, then, when no agent is connected yet, for the agent, so
	// Create machine never says "building" while Coder has built (#10560).
	var ready coderconnect.SetupResult
	ask.UntilBuilt = true
	for {
		ready = coderconnect.SetupResult{}
		if err := p.askCoderSetup(r, "coder_ready", &ask, &ready, coderReadyPatience); err != nil {
			fail(wire.MachineSetupStepIDCreate, errorWords(err))
			return
		}
		if ready.Reason != "" {
			fail(wire.MachineSetupStepIDCreate, ready.Reason)
			return
		}
		if ready.Name != "" {
			workspace, ask.Name = ready.Name, ready.Name
		}
		if ready.Agent != "" || !ask.UntilBuilt || !ready.Built {
			break
		}
		ask.UntilBuilt = false
		p.setupStep(host, wire.MachineSetupStepIDCreate, wire.MachineSetupStateRunning,
			"Waiting for the agent in "+workspace+" to connect", "")
	}
	ask.UntilBuilt = false
	ask.Agent = ready.Agent
	p.setupStep(host, wire.MachineSetupStepIDCreate, wire.MachineSetupStateDone, readyWords(op, &ready, workspace), "")

	// Stop and Keep (#7798 W4): a cancel asked meanwhile stops before the install.
	if p.coderSetupCancelled(person, id) {
		fail(wire.MachineSetupStepIDInstall, "Set-up was cancelled before Install Agents. "+workspace+" is kept in Coder.")
		return
	}
	p.setupStep(host, wire.MachineSetupStepIDInstall, wire.MachineSetupStateRunning, "Checking SSH from "+carrier, "")
	ask.Command = command
	var installed coderconnect.SetupResult
	err = p.askCoderSetup(r, "coder_install", &ask, &installed, coderInstallPatience)
	if err == nil {
		// The provider's card says the carrier needs coder only while it has none (#10588).
		p.noteCarrierCLI(r.ID, deref(r.Machine), installed.Code == coderconnect.NoCLI)
	}
	switch {
	case err != nil:
		fail(wire.MachineSetupStepIDInstall, "SSH check failed: "+errorWords(err)+". Install did not start.")
		return
	case !installed.Checked:
		fail(wire.MachineSetupStepIDInstall, "SSH check failed: "+strings.TrimSuffix(installed.Reason, ".")+". Install did not start.")
		return
	case !installed.Installing:
		fail(wire.MachineSetupStepIDInstall, "SSH check passed, but the install did not begin: "+installed.Reason)
		return
	}
	// A cancel asked while the carrier installed (#9893): Join machine never begins.
	if p.coderSetupCancelled(person, id) {
		fail(wire.MachineSetupStepIDInstall, "Set-up was cancelled while Install Agents ran: the install began over coder ssh "+
			installed.Target+", and nothing more is done. "+workspace+" is kept in Coder.")
		return
	}
	p.setupStep(host, wire.MachineSetupStepIDInstall, wire.MachineSetupStateRunning,
		"✓ SSH check from "+carrier+" (coder ssh "+installed.Target+") · Installing Dragon Rider", "")
	p.setupStep(host, wire.MachineSetupStepIDJoin, wire.MachineSetupStateRunning, "Waiting for "+name+" to join", "")
	p.log(fmt.Sprintf("workspace: coder set-up %s at %s: installing over coder ssh %s", id, r.Name, installed.Target))
	// A cancel that came between the check above and these steps did not see them run.
	if p.coderSetupCancelled(person, id) {
		p.stopCancelledSetup(host, workspace)
		return
	}

	// The install line runs on its own in the workspace: one that ends with an error before
	// the machine joined fails Install Agents with its log's last line (#9892), and Re-run.
	ask.Command = ""
	var ended coderconnect.SetupResult
	if err := p.askCoderSetup(r, "coder_install_watch", &ask, &ended, coderWatchPatience); err != nil {
		p.log(fmt.Sprintf("workspace: coder set-up %s at %s: the install is not watched: %s", id, r.Name, errorWords(err)))
		return
	}
	if !ended.Ended || ended.Exit == 0 || p.records.Host(host) != nil {
		return
	}
	if now, err := p.readCoderOp(context.Background(), person, id); err != nil || now == nil || !knownWorkspace(now) || deref(now.SetupId) != host {
		// A cancel or a Re-run came meanwhile: its own steps say so.
		return
	}
	fail(wire.MachineSetupStepIDInstall, "Install failed on "+workspace+": "+strings.TrimSuffix(ended.Reason, "."))
	p.setupStep(host, wire.MachineSetupStepIDJoin, wire.MachineSetupStateFailed, "", name+" did not join: Install Agents failed.")
}

// coderSetupCancelled says a cancel was asked for the operation (or it is gone) since its set-up began.
func (p *Providers) coderSetupCancelled(person, id string) bool {
	now, err := p.readCoderOp(context.Background(), person, id)
	return err == nil && (now == nil || !knownWorkspace(now))
}

// stopCancelledSetup is Stop and Keep for a set-up that runs (#9893, epic #7791 "Cancel"): each
// step that runs fails with the cancel's words, and the join wait ends. Steps not begun stay
// waiting, and runCoderSetup begins none. A set-up whose machine joined is the machine's own.
func (p *Providers) stopCancelledSetup(host, workspace string) {
	if host == "" || p.records.Host(host) != nil {
		return
	}
	p.stopJoinWait(host)
	setup := p.hooks.Setup(host)
	if setup == nil {
		return
	}
	// The last report of a step is its state.
	last := map[wire.MachineSetupStepID]wire.MachineSetupState{}
	var order []wire.MachineSetupStepID
	for i := range setup.Steps {
		s := &setup.Steps[i]
		if _, seen := last[s.ID]; !seen {
			order = append(order, s.ID)
		}
		last[s.ID] = s.State
	}
	for _, step := range order {
		if last[step] == wire.MachineSetupStateRunning {
			p.setupStep(host, step, wire.MachineSetupStateFailed, "", "Set-up was cancelled. "+workspace+" is kept in Coder.")
		}
	}
}

// readyWords is Create machine's words once the workspace runs with its agent connected.
func readyWords(op *coderOp, ready *coderconnect.SetupResult, workspace string) string {
	agent := " · agent “" + ready.Agent + "” connected"
	if op.Choice == "template" {
		words := "Coder made " + workspace
		if ready.Template != "" {
			words += " from " + ready.Template
		}
		if ready.Build > 0 {
			words += fmt.Sprintf(" · build #%d", ready.Build)
		}
		return words + agent
	}
	if ready.Started {
		return "Uses your workspace " + workspace + " · started it" + agent
	}
	return "Uses your workspace " + workspace + " · it was running" + agent
}
