package agentsd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// The app's workspace tools for agents (#691 US6, #1444), as DaemonCore+WorkspaceTools: list,
// start, stop, make and delete, relayed to this host's control plane on channel 0 as
// machine/machines, which answers them as a client's request would be. Making and deleting
// ask the person first, on the agent's question card, and do nothing without a yes (FR-051).

// What an agent may ask of the control plane through machine/machines.
const (
	machinesForAgent   = "machines/forAgent"
	hostsStart         = "machines/start"
	hostsStop          = "machines/stop"
	providersCreate    = "providers/create"
	hostsDeleteMachine = "machines/deleteMachine"
	// A provider's machine that no host is linked to, or a failed make's row (#4610, #6078, #6080).
	providersDeleteWS = "providers/deleteWorkspace"
	// Try Again on a machine's failed set-up step (#8711).
	hostsRetrySetup = "machines/retrySetup"
)

// askControl is a request of the control plane on channel 0, and its answer.
type askControl = func(ctx context.Context, method string, params any) (json.RawMessage, error)

// SetControlAsk is how this host asks its control plane something (machine/machines): the
// uplink's Ask. Not set off a control plane.
func (d *Daemon) SetControlAsk(ask askControl) {
	if ask == nil {
		d.askControl.Store(nil)
		return
	}
	d.askControl.Store(&ask)
	// What ended on other machines while this one was away (#2927).
	d.goJob("ask how sessions elsewhere stand", d.askThereWaits)
}

// SetControlCapabilities is how this host reads what its control plane said it can do
// (#4100): the uplink's ControlCapabilities.
func (d *Daemon) SetControlCapabilities(list func() []string) {
	d.controlCapabilities.Store(&list)
}

// controlHas says whether the control plane said capability when this link came up, so a
// host asks an older one nothing it would refuse (#4100).
func (d *Daemon) controlHas(capability string) bool {
	list := d.controlCapabilities.Load()
	return list != nil && wire.Has((*list)(), capability)
}

// ControlCapabilitiesKnown is told when the control plane said what it can do on a new link
// (#5410). That answer comes after the link is up, so the sends that ControlUplinkChanged
// starts found no capability yet: those that need one go again now.
func (d *Daemon) ControlCapabilitiesKnown() {
	d.wakeSetupWork()
	d.setupPublishMu.Lock()
	d.setupPublished = ""
	d.setupPublishMu.Unlock()
	if d.controlHas(wire.CapProjectsRepository1) {
		d.sendJoinedSoon()
	}
	d.sendBusSubscriptions(true)
	d.sendLineage()
	d.sendCITimings()
	// The deploys go whole on each new link (#5496): a new control plane has no copy.
	d.sendDeploys(true)
	d.personApprovalsOn.Do(d.watchPersonApprovals)
	d.goJob("refreshPersonApprovals", func() { d.refreshPersonApprovals() })
}

// askWorkspaces is one machine/machines call for an agent, named for the control plane's log.
func (d *Daemon) askWorkspaces(agent wire.UUID, method string, params any) (json.RawMessage, error) {
	return d.askWorkspacesCtx(d.ctx, agent, method, params)
}

// askWorkspacesPatient is askWorkspaces that gives up after patience rather than waiting on
// d.ctx's own lifetime (P20261030-1): a status probe that must not keep list_sessions, or
// askThereWaits, waiting on one slow machine as long as the control plane itself would.
func (d *Daemon) askWorkspacesPatient(agent wire.UUID, method string, params any, patience time.Duration) (json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(d.ctx, patience)
	defer cancel()
	return d.askWorkspacesCtx(ctx, agent, method, params)
}

func (d *Daemon) askWorkspacesCtx(ctx context.Context, agent wire.UUID, method string, params any) (json.RawMessage, error) {
	ask := d.askControl.Load()
	if ask == nil {
		return nil, &Error{Code: wire.FailureNotSupported, Message: "This machine isn’t on a control plane, so it has no machines."}
	}
	deliver := d.signedDelivery(agent, method, params)
	p, _ := json.Marshal(d.sentOnce(params, deliver))
	call := wire.MachineWorkspaceCall{Agent: d.agentWho(agent), Method: method, Params: json.RawMessage(p), Deliver: deliver}
	out, err := (*ask)(ctx, "machine/machines", call)
	var refused *controllink.AskError
	if errors.As(err, &refused) {
		return nil, &Error{Code: refused.Code, Message: refused.Message}
	}
	if err != nil {
		return nil, &Error{Code: wire.FailureNotSupported, Message: "Nothing was done: " + err.Error() + "."}
	}
	return out, nil
}

func (d *Daemon) agentWorkspaces(agent wire.UUID) (wire.AgentMachines, error) {
	return d.agentWorkspacesWithin(agent, 0)
}

// cardCheckPatience is how long make_machine and delete_machine wait for the list they check
// before the card (#4986): the control plane asks every provider for its options, and a slow
// one (GitHub Codespaces) left the card no time inside the tool's limit.
var cardCheckPatience = 25 * time.Second

// agentWorkspacesWithin is agentWorkspaces that gives up after patience, or waits on d.ctx
// when it is 0.
func (d *Daemon) agentWorkspacesWithin(agent wire.UUID, patience time.Duration) (wire.AgentMachines, error) {
	var listed wire.AgentMachines
	var out json.RawMessage
	var err error
	if patience > 0 {
		out, err = d.askWorkspacesPatient(agent, machinesForAgent, map[string]any{}, patience)
	} else {
		out, err = d.askWorkspaces(agent, machinesForAgent, map[string]any{})
	}
	if err != nil {
		var refused *Error
		if patience > 0 && errors.As(err, &refused) && strings.Contains(refused.Message, context.DeadlineExceeded.Error()) {
			return listed, &Error{Code: wire.FailureNotSupported, Message: "Nothing was done, and the person was not asked: " +
				"the control plane did not list the machines within " + patience.String() + ". Call it again."}
		}
		return listed, err
	}
	if err := json.Unmarshal(out, &listed); err != nil {
		return listed, &Error{Code: wire.FailureNotSupported, Message: "Nothing was done: the control plane's answer could not be read."}
	}
	return listed, nil
}

func named(args map[string]json.RawMessage, key, what string) (string, error) {
	if v := strings.TrimSpace(argString(args, key)); v != "" {
		return v, nil
	}
	return "", Invalid("Nothing was done: say which %s.", what)
}

const (
	recoveryWorkflow = "recover-stopped-machine"
	setupWorkflow    = "fix-machine-setup"
)

// machineWorkflowToolRules lets Copilot use the workflow's named app tools without cards.
// Copilot matches the MCP server and tool. The control plane still checks machine access.
func machineWorkflowToolRules(a *wire.Agent) []string {
	if a.RuntimeID != "copilot" || a.StartedByWorkflow == nil ||
		a.Levels == nil || a.Levels.Permission == nil || *a.Levels.Permission != wire.PermissionLevelApproveForMe {
		return nil
	}
	switch *a.StartedByWorkflow {
	case recoveryWorkflow:
		return []string{
			appServerName + "(list_machines)",
			appServerName + "(list_sessions)",
			appServerName + "(read_session)",
			appServerName + "(start_machine)",
			appServerName + "(wait_for_event)",
			appServerName + "(message_session)",
			appServerName + "(need_user_help)",
		}
	case setupWorkflow:
		return []string{
			appServerName + "(list_machines)",
			appServerName + "(list_sessions)",
			appServerName + "(read_session)",
			appServerName + "(retry_machine_setup)",
			appServerName + "(wait_for_event)",
			appServerName + "(need_user_help)",
		}
	default:
		return nil
	}
}

// listMachines is list_machines.
func (d *Daemon) listMachines(agent wire.UUID, _ map[string]json.RawMessage) (string, error) {
	listed, err := d.agentWorkspaces(agent)
	if err != nil {
		return "", err
	}
	var note strings.Builder
	note.WriteString(workspacesNote(listed))
	// A make that waits for the person's yes is no machine yet, but it is on its way (#4986).
	for _, card := range d.cardsOpen(makeCardTitle) {
		note.WriteString("\nWaiting for the person's yes, on " + card.who + "'s card: " + card.question + " Do not ask again.")
	}
	return note.String(), nil
}

// currentMachineSetupResult answers a wait after a retry ended before the wait started.
func (d *Daemon) currentMachineSetupResult(agent wire.UUID, name string) (string, error) {
	listed, err := d.agentWorkspacesWithin(agent, cardCheckPatience)
	if err != nil {
		return "", err
	}
	_, machine, err := findMachine(name, "", listed, "checked")
	if err != nil {
		return "", err
	}
	if machine == nil || machine.Setup == nil {
		return "", Invalid("No set-up state is available for %s. Nothing is waiting.", name)
	}
	if machine.Setup.ReadyAt != nil {
		return "The current set-up state of " + machine.Name + " is ready (machine.ready).", nil
	}
	for i := range machine.Setup.Steps {
		step := &machine.Setup.Steps[i]
		if step.RetryQueued != nil && *step.RetryQueued {
			return "", nil
		}
	}
	for _, change := range setupChanges(nil, &machineSeen{name: machine.Name, setup: machine.Setup}, nowFunc()) {
		if change.name == machineSetupFailed {
			return change.sentence + " Current state (machine.setup_failed): " + change.details["error"], nil
		}
	}
	return "", nil
}

// startMachine is start_machine.
func (d *Daemon) startMachine(agent wire.UUID, args map[string]json.RawMessage) (string, error) {
	host, machine, err := d.machineHost(agent, args, "started")
	if err != nil {
		return "", err
	}
	out, err := d.askWorkspaces(agent, hostsStart, map[string]any{"host": host})
	if err != nil {
		return "", err
	}
	var row struct {
		State       string `json:"state"`
		PowerChange int64  `json:"powerChange"`
	}
	if json.Unmarshal(out, &row) == nil && row.State == "online" {
		return host + " is running already.", nil
	}
	d.earnNow(firstCloudHost)
	d.raisePowerByAgent(agent, machineStarted, machine, row.PowerChange, d.agentWho(agent)+" started the machine "+machine+".",
		map[string]string{"host": host})
	return "Starting " + host + ". It is up when it connects: wait for the server.online event " +
		"(with wait_for_event) before you start anything there.", nil
}

// stopMachine is stop_machine.
func (d *Daemon) stopMachine(agent wire.UUID, args map[string]json.RawMessage) (string, error) {
	host, machine, err := d.machineHost(agent, args, "stopped")
	if err != nil {
		return "", err
	}
	params := map[string]any{"host": host}
	var confirm bool
	if json.Unmarshal(args["confirm_running"], &confirm) == nil && confirm {
		params["confirmRunning"] = true
	}
	out, err := d.askWorkspaces(agent, hostsStop, params)
	if err != nil {
		return "", err
	}
	var row struct {
		PowerChange int64 `json:"powerChange"`
	}
	_ = json.Unmarshal(out, &row)
	d.raisePowerByAgent(agent, machineStopped, machine, row.PowerChange, d.agentWho(agent)+" stopped the machine "+machine+".",
		map[string]string{"host": host})
	return "Stopping " + host + ".", nil
}

// retryMachineSetup is retry_machine_setup (#8711): the machine's failed or stuck set-up step
// (#9034), or the step named, runs again, as Try Again does in the window. The step's next end
// raises machine.ready or machine.setup_failed, and a new silence machine.stuck.
func (d *Daemon) retryMachineSetup(agent wire.UUID, args map[string]json.RawMessage) (string, error) {
	host, machine, err := d.machineHost(agent, args, "tried again")
	if err != nil {
		return "", err
	}
	params := map[string]any{"host": host}
	step := strings.TrimSpace(argString(args, "step"))
	if step != "" {
		params["step"] = step
	}
	if _, err := d.askWorkspaces(agent, hostsRetrySetup, params); err != nil {
		var refused *Error
		if errors.As(err, &refused) && refused.Code == wire.FailureNotPermitted {
			return "", &Error{Code: refused.Code, Message: "Nothing was tried again: this control plane is older than retry_machine_setup. " +
				"Ask the person to choose Try Again on the machine's set-up."}
		}
		return "", err
	}
	what := "its failed or stuck set-up step"
	if step != "" {
		what = "its set-up step " + step
	}
	return "Trying " + what + " again on " + machine + ". Wait for machine.ready, machine.setup_failed or machine.stuck, " +
		"with where {\"machine\": \"" + machine + "\"}, before you do anything more with it.", nil
}

// makeMachine is make_machine.
func (d *Daemon) makeMachine(agent wire.UUID, args map[string]json.RawMessage) (string, error) {
	since := nowFunc()
	given, err := named(args, "provider", "provider")
	if err != nil {
		return "", err
	}
	// With no name, the control plane takes the person's next machine-N (#3972).
	name := strings.TrimSpace(argString(args, "name"))
	// Checked before the card: the person is never asked about what can't be done (#855).
	listed, err := d.agentWorkspacesWithin(agent, cardCheckPatience)
	if err != nil {
		return "", err
	}
	found := workspaceProvider(given, listed)
	if found == nil {
		return "", Invalid("Nothing was made: %s", noProvider(given, listed))
	}
	if !found.CanMake {
		return "", Invalid("Nothing was made: %s can’t make machines.", found.Name)
	}
	for i := range found.Workspaces {
		if name != "" && strings.EqualFold(found.Workspaces[i].Name, name) {
			return "", Invalid("Nothing was made: %s has a machine called %s already.", found.Name, name)
		}
	}
	var options map[string]json.RawMessage
	_ = json.Unmarshal(args["options"], &options) // absent options are none
	keys := make([]string, 0, len(options))
	for k := range options {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var choices []string
	for _, k := range keys {
		var s string
		if json.Unmarshal(options[k], &s) != nil {
			s = string(options[k])
		}
		choices = append(choices, k+" "+s)
	}
	question := "Make a new machine at " + found.Name
	if name != "" {
		question = "Make a new machine, " + name + ", at " + found.Name
	}
	if len(choices) > 0 {
		question += " (" + strings.Join(choices, ", ") + ")"
	}
	// The person's scripts, when this machine sends them (#7157).
	scripts, err := d.scriptsBeforeMake(string(found.ID))
	if err != nil {
		return "", err
	}
	return d.personSaysYesSince(since, agent, d.agentWho(agent)+makeCardTitle, question+"?"+scripts, "Make it", func(yes bool) (string, error) {
		if !yes {
			return "Nothing was made: the person said no, or didn’t answer.", nil
		}
		params := machineCreateParams(found.ID, name, d.projectOfAgent(agent), args["options"])
		out, err := d.askWorkspaces(agent, providersCreate, params)
		if err != nil {
			return "", err
		}
		var made wire.ProviderCreated
		if err := json.Unmarshal(out, &made); err != nil {
			return "", err
		}
		d.raiseMade(agent, &made.Workspace, found.Name, options)
		at := " list_machines gives its public addresses once its provider has them."
		if len(made.Workspace.Addresses) > 0 {
			at = " Its public addresses: " + strings.Join(made.Workspace.Addresses, ", ") + "."
		}
		if made.Joining {
			return "Made " + made.Workspace.Name + "." + at + " It joins as the host " + made.Workspace.Name + " on its first boot: wait for server.online.", nil
		}
		return "Made " + made.Workspace.Name + "." + at + " It can’t install Dragon Rider on its first boot, so the person adds it from " +
			"Settings ▸ Machine Providers with Add as Machine….", nil
	})
}

func machineCreateParams(provider wire.ProviderID, name, project string, options json.RawMessage) map[string]any {
	params := map[string]any{"id": provider}
	if project != "" {
		params["projects"] = []string{project}
	}
	if name != "" {
		params["name"] = name
	}
	if len(options) > 0 && string(options) != "null" {
		params["options"] = options
	}
	return params
}

// deleteMachine is delete_machine.
func (d *Daemon) deleteMachine(agent wire.UUID, args map[string]json.RawMessage) (string, error) {
	since := nowFunc()
	given, err := named(args, "host", "host")
	if err != nil {
		return "", err
	}
	listed, err := d.agentWorkspacesWithin(agent, cardCheckPatience)
	if err != nil {
		return "", err
	}
	provider, machine, err := findMachine(given, argString(args, "provider"), listed, "deleted")
	if err != nil {
		return "", err
	}
	if provider == nil {
		return "", &Error{Code: wire.FailureNoSuchHost,
			Message: "Nothing was deleted: no machine provider has a machine called " + given + ". list_machines names the ones that do."}
	}
	if machine.Host == nil && machine.State == "failed" {
		return d.deleteFailedMake(since, agent, provider, machine)
	}
	if machine.Host == nil {
		// No host is linked to it (#6080): the provider deletes it, and there are no agents.
		if !provider.CanDelete {
			return "", Invalid("Nothing was deleted: %s can’t delete machines.", provider.Name)
		}
		return d.personSaysYesSince(since, agent, d.agentWho(agent)+" wants to delete a machine",
			"Delete the machine "+machine.Name+" at "+provider.Name+", with everything on its disk?", "Delete it",
			func(yes bool) (string, error) {
				if !yes {
					return "Nothing was deleted: the person said no, or didn’t answer.", nil
				}
				params := map[string]any{"id": provider.ID, "workspace": machine.ID}
				if _, err := d.askWorkspaces(agent, providersDeleteWS, params); err != nil {
					return "", err
				}
				d.raiseMachineByAgent(agent, machineDeleted, machine.Name, machine.ID,
					d.agentWho(agent)+" deleted the machine "+machine.Name+" at "+provider.Name+".", map[string]string{"id": machine.ID})
				return "Deleted the machine " + machine.Name + " at " + provider.Name + ".", nil
			})
	}
	host := *machine.Host
	if !provider.CanDelete {
		return "", Invalid("Nothing was deleted: %s runs on %s, which can’t delete machines.", host, provider.Name)
	}
	return d.personSaysYesSince(since, agent, d.agentWho(agent)+" wants to delete a machine",
		"Delete the machine "+host+" runs on, with everything on its disk, and remove the machine "+host+" with its agents?", "Delete it",
		func(yes bool) (string, error) {
			if !yes {
				return "Nothing was deleted: the person said no, or didn’t answer.", nil
			}
			if _, err := d.askWorkspaces(agent, hostsDeleteMachine, map[string]any{"host": host}); err != nil {
				return "", err
			}
			d.raiseMachineByAgent(agent, machineDeleted, machine.Name, machine.ID,
				d.agentWho(agent)+" deleted the machine "+machine.Name+" at "+provider.Name+".", map[string]string{"id": machine.ID, "host": host})
			return "Deleted the machine " + host + " ran on, and removed the machine.", nil
		})
}

// machineHost is the host that start_machine or stop_machine asks for (#6080): the machine
// the agent named, by its name in list_machines or by its host's name, or what it gave when
// no provider lists it (a host's id), for the control plane to find. Then the machine's
// name, as its lifecycle events name it (#8710).
func (d *Daemon) machineHost(agent wire.UUID, args map[string]json.RawMessage, done string) (string, string, error) {
	given, err := named(args, "host", "host")
	if err != nil {
		return "", "", err
	}
	listed, err := d.agentWorkspaces(agent)
	if err != nil {
		return "", "", err
	}
	provider, machine, err := findMachine(given, argString(args, "provider"), listed, done)
	if err != nil || provider == nil {
		return given, given, err
	}
	if machine.Host == nil {
		return "", "", &Error{Code: wire.FailureNoSuchHost, Message: "Nothing was " + done + ": the machine " + machine.Name + " at " +
			provider.Name + " has no host, so Dragon Rider does not run there. list_machines says why."}
	}
	return *machine.Host, machine.Name, nil
}

// findMachine is the machine an agent named (#6080): by the provider's name for it, as
// list_machines begins its line, then by its host's name. With provider given, only that
// provider's. Nil when none is called that; an error when two providers' are, naming both.
func findMachine(given, provider string, listed wire.AgentMachines, done string) (*wire.AgentMachinesProvider, *wire.AgentMachinesMachine, error) {
	provider = strings.TrimSpace(provider)
	var only *wire.AgentMachinesProvider
	if provider != "" {
		if only = workspaceProvider(provider, listed); only == nil {
			return nil, nil, Invalid("Nothing was %s: %s", done, noProvider(provider, listed))
		}
	}
	for _, byHost := range []bool{false, true} {
		found := findMachineMatches(given, only, listed, byHost)
		if len(found) == 1 {
			return found[0].provider, found[0].machine, nil
		}
		if len(found) > 1 {
			var where []string
			for _, m := range found {
				where = append(where, m.provider.Name+" (provider "+string(m.provider.ID)+")")
			}
			return nil, nil, Invalid("Nothing was %s: %s is a machine at %s. Say which, with provider.", done, given, strings.Join(where, " and at "))
		}
	}
	return nil, nil, nil
}

// foundMachine is a machine that findMachine found, with its provider.
type foundMachine struct {
	provider *wire.AgentMachinesProvider
	machine  *wire.AgentMachinesMachine
}

// findMachineMatches is each machine called given: by the provider's name for it, or with
// byHost by its host's name. With only given, only that provider's.
func findMachineMatches(given string, only *wire.AgentMachinesProvider, listed wire.AgentMachines, byHost bool) []foundMachine {
	var found []foundMachine
	for i := range listed.Providers {
		p := &listed.Providers[i]
		if only != nil && p.ID != only.ID {
			continue
		}
		for j := range p.Workspaces {
			w := &p.Workspaces[j]
			name := w.Name
			if byHost {
				if w.Host == nil {
					continue
				}
				name = *w.Host
			}
			if strings.EqualFold(name, given) {
				found = append(found, foundMachine{p, w})
			}
		}
	}
	return found
}

// deleteFailedMake is delete_machine on a make that failed (#6078): with the person's yes,
// its row goes. The provider made nothing, so nothing is deleted there.
func (d *Daemon) deleteFailedMake(since time.Time, agent wire.UUID, provider *wire.AgentMachinesProvider, failed *wire.AgentMachinesMachine) (string, error) {
	name := failed.Name
	return d.personSaysYesSince(since, agent, d.agentWho(agent)+" wants to delete a failed make's row",
		"Delete the row of "+name+", a make that failed at "+provider.Name+"? "+provider.Name+" never made it, so nothing is deleted there.",
		"Delete it",
		func(yes bool) (string, error) {
			if !yes {
				return "Nothing was deleted: the person said no, or didn’t answer.", nil
			}
			if _, err := d.askWorkspaces(agent, providersDeleteWS, map[string]any{"id": string(provider.ID), "workspace": failed.ID}); err != nil {
				return "", err
			}
			return "Deleted the row of " + name + ", a make that failed. Nothing was deleted at " + provider.Name + ".", nil
		})
}

// agentWho is an agent as the control plane's log and the card name it: "Claude (fix-login)".
func (d *Daemon) agentWho(agent wire.UUID) string {
	if agent == "" {
		// A person requested the transfer in a client.
		return "You"
	}
	a := d.Store.Agent(agent)
	if a == nil {
		return "An agent"
	}
	who := a.RuntimeID
	if r := runtimeByID(a.RuntimeID); r != nil {
		who = r.Name
	}
	if a.Title != nil && *a.Title != "" {
		who += " (" + *a.Title + ")"
	}
	return who
}

// personSaysYes is one yes-or-no question on the agent's card: then does what the answer
// says, with true only for the yes, and its words are the call's. A card still open after
// formHoldLimit keeps then (#4261): the call says so, and when the person answers, then
// runs and its words come to the agent as a prompt. A no, or no answer, never says yes.
func (d *Daemon) personSaysYes(agent wire.UUID, title, question, yes string, then func(yes bool) (string, error)) (string, error) {
	return d.personSaysYesSince(nowFunc(), agent, title, question, yes, then)
}

// personSaysYesSince is personSaysYes for a call that began at since (#4986): the card is held
// only for what is left of formHoldLimit, so the checks before it and the hold end together
// inside the tool's time limit. The same card open already is not asked again: the call says
// it is still open, and the one answer does what it says once.
func (d *Daemon) personSaysYesSince(since time.Time, agent wire.UUID, title, question, yes string, then func(yes bool) (string, error)) (string, error) {
	// The person said yes to this card already, and a restart took it before it was done
	// (#7511): it is done now, and the person is not asked again.
	if d.lostYes.take(agent, title, question) {
		return then(true)
	}
	for _, card := range d.cardsOpen(title) {
		if card.agent == agent && card.question == question {
			return yesStillOpen, nil
		}
	}
	q, _ := json.Marshal([]map[string]any{{"id": yesCardField, "prompt": question,
		"options": []map[string]string{{"id": "yes", "label": yes}, {"id": "no", "label": "Don’t"}}}})
	t, _ := json.Marshal(title)
	said := func(note string) bool { return strings.Contains(note, ": "+yes) }
	late := func(note string) {
		words, err := then(said(note))
		if err != nil {
			_, msg := errMessage(err)
			words = msg
		}
		if err := d.promptFromApp(agent, "The person answered your card \""+title+"\". "+words); err != nil {
			log.Printf("agent %s: card answer: %v", agent, err)
		}
	}
	note, answered, err := d.askForm(agent, map[string]json.RawMessage{"title": t, "questions": q}, late, since.Add(formHoldLimit), false)
	if err != nil {
		return "", err
	}
	if !answered {
		return yesStillOpen, nil
	}
	return then(said(note))
}

// yesCardField is the one question of a personSaysYes card: "yes" or "no".
const yesCardField = "go"

// yesCardOf is the title, question and yes label of a personSaysYes card, and false for
// any other form.
func yesCardOf(req *wire.ElicitationRequest) (title, question, yes string, ok bool) {
	if req.Message == nil || req.Mode.Form == nil || req.Secret != nil || req.HandOff != nil {
		return "", "", "", false
	}
	props := req.Mode.Form.Value.Properties
	if len(props) != 1 || props[0].Name != yesCardField || props[0].Title == nil || props[0].Kind.String == nil {
		return "", "", "", false
	}
	choices := props[0].Kind.String.Choices
	if len(choices) != 2 || choices[0].Value != "yes" || choices[1].Value != "no" {
		return "", "", "", false
	}
	return *req.Message, *props[0].Title, choices[0].Title, true
}

// lostYesFor is how long a yes on a card that a restart took is kept for the call made again.
const lostYesFor = time.Hour

// lostYesMost bounds lostYesBook: the oldest goes first.
const lostYesMost = 32

// lostYesBook is each yes given on a personSaysYes card whose held call a restart took
// (#7511): nothing was done, and the same call made again by the same agent does it without a
// second card, within lostYesFor.
type lostYesBook struct {
	mu  sync.Mutex
	yes []lostYes
}

type lostYes struct {
	agent           wire.UUID
	title, question string
	at              time.Time
}

func (b *lostYesBook) keep(agent wire.UUID, title, question string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.dropOld()
	if len(b.yes) == lostYesMost {
		b.yes = b.yes[1:]
	}
	b.yes = append(b.yes, lostYes{agent: agent, title: title, question: question, at: nowFunc()})
}

// take is whether a yes is kept for this card, and forgets it: it does what it says once.
func (b *lostYesBook) take(agent wire.UUID, title, question string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.dropOld()
	for i, y := range b.yes {
		if y.agent == agent && y.title == title && y.question == question {
			b.yes = append(b.yes[:i], b.yes[i+1:]...)
			return true
		}
	}
	return false
}

func (b *lostYesBook) dropOld() {
	cut := nowFunc().Add(-lostYesFor)
	kept := b.yes[:0]
	for _, y := range b.yes {
		if y.at.After(cut) {
			kept = append(kept, y)
		}
	}
	b.yes = kept
}

// lostYesCardWords is the prompt for an answer to a personSaysYes card whose held call a
// restart took (#7511): nothing was done, and with a yes, the same call made again does it.
func (d *Daemon) lostYesCardWords(req *wire.ElicitationRequest, action wire.AnswerElicitationRequestAction, content map[string]wire.JSONValue) (string, bool) {
	title, question, yes, ok := yesCardOf(req)
	if !ok {
		return "", false
	}
	said, _ := text(value(content[yesCardField]))
	if action != wire.AnswerElicitationRequestActionAccept || said != "yes" {
		return "The person answered your card \"" + title + "\": no. Nothing was done.", true
	}
	d.lostYes.keep(req.AgentID, title, question)
	return "The person answered your card \"" + title + "\": " + yes + ". Dragon Rider restarted while the card was open, " +
		"so nothing was done yet. Call the same tool again, with the same arguments, within " + lostYesFor.String() +
		": it goes ahead without asking the person again.", true
}

// yesStillOpen is what a call that asks with personSaysYes says when the card is not answered
// within formHoldLimit (#4261).
const yesStillOpen = "The card is still open: nothing is done until the person answers it. When they say yes, it is done then, " +
	"and you are started again with the result. End your turn (or go on with other work). Do not ask again."

// makeCardTitle ends the title of make_machine's card, after the agent's name.
const makeCardTitle = " wants to make a machine"

// openCard is a question card open on this machine: its agent, the agent as the card names
// it, and its one question.
type openCard struct {
	agent         wire.UUID
	who, question string
}

// cardsOpen is every card open on this machine whose title ends with title (#4986), held or
// left open, the oldest first.
func (d *Daemon) cardsOpen(title string) []openCard {
	type asked struct {
		card openCard
		at   wire.Date
	}
	var found []asked
	for _, l := range d.everyLive() {
		l.mu.Lock()
		for _, pe := range l.elicitations {
			m, form := pe.req.Message, pe.req.Mode.Form
			if m == nil || form == nil || !strings.HasSuffix(*m, title) || len(form.Value.Properties) != 1 {
				continue
			}
			question := deref(form.Value.Properties[0].Title)
			found = append(found, asked{openCard{agent: l.id, who: strings.TrimSuffix(*m, title), question: question}, pe.req.AskedAt})
		}
		l.mu.Unlock()
	}
	sort.Slice(found, func(i, j int) bool { return found[i].at < found[j].at })
	cards := make([]openCard, len(found))
	for i, f := range found {
		cards[i] = f.card
	}
	return cards
}

// workspaceProvider is the provider an agent named, by id or by name.
func workspaceProvider(given string, listed wire.AgentMachines) *wire.AgentMachinesProvider {
	for i := range listed.Providers {
		if string(listed.Providers[i].ID) == given {
			return &listed.Providers[i]
		}
	}
	for i := range listed.Providers {
		if strings.EqualFold(listed.Providers[i].Name, given) {
			return &listed.Providers[i]
		}
	}
	return nil
}

func noProvider(given string, listed wire.AgentMachines) string {
	if len(listed.Providers) == 0 {
		return "this control plane has no machine providers. The person adds them in Settings ▸ Machine Providers."
	}
	var names []string
	for _, p := range listed.Providers {
		names = append(names, p.Name)
	}
	return "no provider is called " + given + ". There are " + strings.Join(names, ", ") + "."
}

// workspacesNote is list_machines for an agent to read: each provider, its workspaces and
// their hosts, and what a new one takes.
func workspacesNote(listed wire.AgentMachines) string { return workspacesNoteAt(listed, time.Now()) }

// capacityTrusted is how old a machine's capacity figure may be before it is no figure: the
// control plane's rule for Auto (#5875).
const capacityTrusted = 2 * time.Minute

// hostCapacityNote is a machine's level, load per core and the figure's age, or "no figure"
// when it has none or it is older than capacityTrusted (#5875).
func hostCapacityNote(h wire.AgentMachinesHost, now time.Time) string {
	if h.Capacity == nil || h.CapacityAt == nil {
		return "no figure"
	}
	age := now.Sub(h.CapacityAt.Time())
	if age > capacityTrusted {
		return "no figure"
	}
	age = max(age, 0).Round(time.Second)
	note := "capacity " + string(*h.Capacity)
	if h.LoadPerCore5 != nil {
		note += fmt.Sprintf(", load %.2f per core (5 min)", *h.LoadPerCore5)
	}
	return note + ", " + age.String() + " ago"
}

func workspacesNoteAt(listed wire.AgentMachines, now time.Time) string {
	var lines []string
	if len(listed.Providers) == 0 {
		lines = append(lines, "This control plane has no machine providers. The person adds them in Settings ▸ Machine Providers.")
	}
	for i := range listed.Providers {
		lines = append(lines, workspacesNoteProvider(&listed.Providers[i])...)
	}
	if len(listed.Providers) > 0 {
		lines = append(lines, "Start, stop or delete one by its name at the start of its line, or by its host's name. Making and deleting ask the person first.")
	}
	// Every machine of the person's, for start_session's machine (#2887).
	if len(listed.Hosts) > 0 {
		lines = append(lines, "The person's machines, where start_session with machine starts a session, in this project's folder there or in folder:")
		for _, h := range listed.Hosts {
			lines = append(lines, "  - "+h.Name+": "+h.State+" ("+hostCapacityNote(h, now)+")")
		}
	}
	return strings.Join(lines, "\n")
}

// workspacesNoteProvider is list_machines's lines for one provider: what it can do, its
// machines, and the options a new machine takes.
func workspacesNoteProvider(p *wire.AgentMachinesProvider) []string {
	var lines []string
	var can []string
	if p.CanMake {
		can = append(can, "can make machines (make_machine)")
	}
	if p.CanDelete {
		can = append(can, "can delete them")
	}
	line := fmt.Sprintf("%s (provider %s)", p.Name, p.ID)
	if len(can) > 0 {
		line += ": " + strings.Join(can, ", ")
	}
	lines = append(lines, line)
	if len(p.Workspaces) == 0 {
		lines = append(lines, "  no machines")
	}
	for i := range p.Workspaces {
		w := &p.Workspaces[i]
		lines = append(lines, workspacesNoteMachine(w))
	}
	if p.CanMake && p.Options != nil {
		if b, err := json.Marshal(p.Options); err == nil && string(b) != "null" {
			lines = append(lines, "  New machine options (JSON Schema): "+string(b))
		}
	}
	return lines
}

// workspacesNoteMachine is list_machines's line for one machine: its state, its host or why
// it is no host, its cost, and its public addresses (#7466).
func workspacesNoteMachine(w *wire.AgentMachinesMachine) string {
	host := " — not a host"
	// A make that failed says why (#4706), not that it is no host.
	if w.Reason != nil && *w.Reason != "" {
		host = " — " + *w.Reason
	}
	if w.Host != nil {
		state := "unknown"
		if w.HostState != nil {
			state = *w.HostState
		}
		host = " — host " + *w.Host + ", " + state
	}
	cost := ""
	if w.Cost != nil {
		cost = ", " + *w.Cost
	}
	return "  - " + w.Name + ": " + w.State + host + cost + addressesNote(w.Addresses) + setupNote(w.Setup) + stoppedNote(w.StoppedThrough)
}

// stoppedNote is ", stopped by <who> through Dragon Rider" for a machine whose last stop went
// through the control plane (#8712). A stopped machine without it was stopped by its provider
// alone: a spot reclaim, a crash or its console.
func stoppedNote(through *string) string {
	if through == nil || *through == "" {
		return ""
	}
	return ", stopped by " + *through + " through Dragon Rider"
}

// setupNote is ", set-up failed at <step>: <error>" for a machine whose set-up has a failed
// step, ", set-up trying <step> again" while a retry waits (#8711), or ", set-up stuck at <step>
// (<reason> since <time>)" for a step that does not move (#9026): what the Fix machine set-up
// workflow acts on. Nothing for a set-up that is ready, or runs with no failure and no stall.
func setupNote(setup *wire.MachineSetup) string {
	if setup == nil || setup.ReadyAt != nil {
		return ""
	}
	for i := range setup.Steps {
		step := &setup.Steps[i]
		if step.RetryQueued != nil && *step.RetryQueued {
			return ", set-up trying " + string(step.ID) + " again"
		}
		if step.State != wire.MachineSetupStateFailed {
			continue
		}
		note := ", set-up failed at " + string(step.ID)
		if step.Error != nil && *step.Error != "" {
			text := strings.Join(strings.Fields(*step.Error), " ")
			if r := []rune(text); len(r) > 200 {
				text = "…" + string(r[len(r)-200:])
			}
			note += ": " + text
		}
		return note
	}
	for i := range setup.Steps {
		if stall := setupStall(setup, i, nowFunc()); stall != nil {
			step := &setup.Steps[i]
			note := ", set-up stuck at " + string(step.ID) + " (" + stall.reason + " since " + stall.since + ")"
			if d := strings.Join(strings.Fields(deref(step.Detail)), " "); d != "" {
				note += ": " + d
			}
			return note
		}
	}
	return ""
}

// addressesNote is ", addresses …" for a machine's public addresses, or nothing (#7466).
func addressesNote(addresses []string) string {
	if len(addresses) == 0 {
		return ""
	}
	return ", addresses " + strings.Join(addresses, ", ")
}
