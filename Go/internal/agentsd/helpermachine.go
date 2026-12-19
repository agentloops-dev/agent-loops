package agentsd

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	goruntime "runtime"
	"strings"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// start_session on another machine (#2887): the session goes to another of the person's
// machines, by its name, through the control plane (machines/startSession), which sends
// that machine's own agents/start. With machine alone, it starts in the project's folder
// there (#3277). This folder's limits count the new session, and the starter's tools
// reach it through the control plane (elsewhere.go, #2927). With send, the branch goes
// to the destination first (#2929).

// sessionOnMachine is the control plane's method for it, through machine/machines.
const sessionOnMachine = "machines/startSession"

// onMachine is the machine start_session names, or "" for this folder.
func onMachine(args map[string]json.RawMessage) string {
	return strings.TrimSpace(argString(args, "machine"))
}

// startOnMachine is start_session with machine: r as a helper here would be, in the folder
// it names on that machine.
func (d *Daemon) startOnMachine(me *wire.Agent, args map[string]json.RawMessage, r wire.StartRequest) (string, error) { //nolint:gocritic // hugeParam: the body changes its own copy
	machine := onMachine(args)
	folder := strings.TrimSpace(argString(args, "folder"))
	if d.askControl.Load() == nil {
		return "", &Error{Code: wire.FailureNotSupported, Message: "Nothing was started: this machine isn’t on a control plane, so it has no other machines."}
	}
	// Auto (#5876): the control plane picks, as the New Session form's Auto does; with os,
	// only among machines of that os (#8196).
	autoWhy := ""
	os := wire.NormalOS(argString(args, "os"))
	if machine == "" || strings.EqualFold(machine, autoMachineWord) {
		picked, why, err := d.autoMachineIn(projectOfFolder(folderPath(me)), me.ID, r.RuntimeID, os)
		if err != nil {
			return "", err
		}
		machine, autoWhy = picked, why
	} else if os != "" {
		if err := d.checkMachineOS(me.ID, machine, os); err != nil {
			return "", err
		}
	}
	if folder == "" {
		// Machine alone: the project's folder there (#3277).
		there, err := d.projectFolderOn(me, machine)
		if err != nil {
			return "", err
		}
		folder = there
	}
	if !strings.HasPrefix(folder, "/") {
		return "", Invalid("Nothing was started: the folder on %s is an absolute path, such as /home/me/project, not %s.", machine, folder)
	}
	folder = filepath.Clean(folder)
	switch w := strings.TrimSpace(argString(args, "worktree")); {
	case w == "":
	case strings.EqualFold(w, "new"):
		r.Worktree = &wire.WorktreeChoice{New: &struct{}{}}
	default:
		r.Worktree = &wire.WorktreeChoice{Branch: &wire.WorktreeChoiceBranch{Value: w}}
	}
	// This folder's limits count it (#2927); with no queue there, a full one refuses.
	here := folderPath(me)
	if why := d.machineStartRefusal(here); why != "" {
		return "", Invalid("Nothing was started on %s: %s", machine, why)
	}
	// With send (#2929), the branch this agent is on goes there first.
	var sending *sendingBranch
	if argBool(args, "send") {
		b, err := d.branchToSend(me)
		if err != nil {
			_, msg := errMessage(err)
			return "", Invalid("Nothing was sent or started: %s", msg)
		}
		sending = &b
		if sending.heads, err = d.readyThere(me, machine, folder); err != nil {
			code, msg := errMessage(err)
			if code == wire.FailureHostOffline {
				msg += " Start it with start_machine, then try again."
			}
			return "", &Error{Code: code, Message: "Nothing was sent or started on " + machine + ": " + msg}
		}
	}
	// That machine's path: no link on this one is followed.
	r.Cwd = store.PathURL(folder)
	r.StartedFrom = &wire.StartedFrom{Agent: me.ID}
	title := titleFrom(r.Prompt)
	return d.startThere(me, here, machine, folder, title, r, sending, autoWhy)
}

// machineStartRefusal is why here has no place for a session on another machine, or "". It
// is the count a start in this folder reads (#9852). Where project admission governs, the
// project's ledger decides, as it does for Autopilot: the helper count is not kept there, and
// it held sessions archived on a machine that did not answer. Elsewhere the helper count is
// asked again first (countProject), so a session archived since the last count holds no place.
func (d *Daemon) machineStartRefusal(here string) string {
	if d.hasProjectAdmission(here) {
		return d.admissionTotalRefusal(here)
	}
	d.countProject(here)
	return d.helperLimitRefusal(here)
}

// checkStartOS validates the OS before either helper start path can start a session.
func (d *Daemon) checkStartOS(args map[string]json.RawMessage) error {
	requested := strings.TrimSpace(argString(args, "os"))
	if requested == "" {
		return nil
	}
	os := wire.NormalOS(requested)
	if os == "" {
		return Invalid("Nothing was started: %q is not an OS Auto knows. Say macos, linux or windows.", requested)
	}
	if !d.helperUsesMachine(args) {
		return d.checkLocalStartOS(os)
	}
	return nil
}

func (d *Daemon) helperUsesMachine(args map[string]json.RawMessage) bool {
	return onMachine(args) != "" || (wire.NormalOS(argString(args, "os")) != "" &&
		(d.askControl.Load() != nil || argString(args, "folder") != "" || argBool(args, "send")))
}

func (d *Daemon) checkLocalStartOS(os string) error {
	if goruntime.GOOS != os {
		return &Error{Code: wire.FailureHostOffline, Message: "Nothing was started: no online machine runs " + os + "."}
	}
	if level := d.capacityLevel(); level == wire.CapacityLevelNear || level == wire.CapacityLevelFull {
		return &Error{Code: wire.FailureBusy, Message: "Nothing was started: capacity " + string(level) + "."}
	}
	return nil
}

func (d *Daemon) checkMachineOS(agent wire.UUID, machine, os string) error {
	machines, err := d.agentWorkspaces(agent)
	if err != nil {
		return err
	}
	for _, host := range machines.Hosts {
		if strings.EqualFold(host.Name, machine) {
			actual, _ := wire.PlatformOSArch(deref(host.Platform))
			if actual == os {
				return nil
			}
			return Invalid("Nothing was started: %s does not report %s as its OS.", machine, os)
		}
	}
	return Invalid("Nothing was started: no machine named %s was found.", machine)
}

// autoMachineWord is start_session's machine for "let the control plane pick" (#5876).
const autoMachineWord = "auto"

// previewStartMethod is the control plane's sessions/previewStart for an agent, through machine/machines.
const previewStartMethod = "machines/previewStart"

// autoMachineIn picks for a project, as the agent or as the person with "".
// os is in wire.NormalOS form, "" for any (#8196).
func (d *Daemon) autoMachineIn(project string, agent wire.UUID, runtime, os string) (name, why string, err error) {
	if project == "" {
		return "", "", Invalid("Nothing was started: this folder is in no project, so Auto has no machines to choose from. Name a machine and a folder.")
	}
	request := wire.AutoMachineRequest{Project: project, RuntimeID: runtime}
	if os != "" {
		request.Os = &os
	}
	pick, err := d.previewAutoMachine(agent, request)
	if err != nil {
		return "", "", err
	}
	text := ""
	if pick.Text != nil {
		text = *pick.Text
	}
	if pick.Machine == nil || pick.MachineName == nil || *pick.MachineName == "" {
		if text == "" {
			text = "Auto found no machine for this project."
		}
		return "", "", Invalid("Nothing was started: %s", text)
	}
	// A control plane older than #8196 ignores os and says no os in its pick.
	if os != "" && (pick.Os == nil || string(*pick.Os) != os) {
		return "", "", &Error{Code: wire.FailureNotSupported, Message: "Nothing was started: this control plane cannot pick a machine by OS yet. Name a machine from list_machines, or leave os out."}
	}
	if os != "" && pick.Tier != nil && (*pick.Tier == wire.CapacityLevelNear || *pick.Tier == wire.CapacityLevelFull) {
		return "", "", &Error{Code: wire.FailureBusy, Message: "Nothing was started: capacity " + string(*pick.Tier) + " on " + *pick.MachineName + "."}
	}
	return *pick.MachineName, text, nil
}

// previewAutoMachine uses the same control-plane picker for interactive starts and Autopilot.
func (d *Daemon) previewAutoMachine(agent wire.UUID, r wire.AutoMachineRequest) (wire.AutoMachinePick, error) {
	out, err := d.askWorkspaces(agent, previewStartMethod, r)
	if err != nil {
		_, msg := errMessage(err)
		return wire.AutoMachinePick{}, Invalid("Nothing was started: Auto could not pick a machine (%s).", strings.TrimSuffix(msg, "."))
	}
	var pick wire.AutoMachinePick
	if json.Unmarshal(out, &pick) != nil {
		return wire.AutoMachinePick{}, &Error{Code: wire.FailureNotSupported, Message: "Nothing was started: the control plane's answer could not be read."}
	}
	return pick, nil
}

// startThere sends any requested branch, then starts the session.
func (d *Daemon) startThere(me *wire.Agent, here, machine, folder, title string, r wire.StartRequest, sending *sendingBranch, autoWhy string) (string, error) { //nolint:gocritic // hugeParam: the body takes the address of its own copy
	sent := ""
	if autoWhy != "" {
		sent = autoWhy + " "
	}
	if sending != nil {
		if err := d.sendThere(me, machine, folder, *sending); err != nil {
			code, msg := errMessage(err)
			return "", &Error{Code: code, Message: "Nothing was started: " + sending.branch + " was not sent to " + machine + ": " + msg}
		}
		sent += fmt.Sprintf("Sent %s, with its uncommitted changes, to %s on %s. ", sending.branch, folder, machine)
	}
	// The starter's permission request settings go with the mode (#7064).
	// The other machine has no record of the starter, so its Settings
	// would answer: a helper that does not inherit Always Approve says Request cards. That
	// machine's own policy still applies.
	d.inheritRequests(&r, d.Store.Agent(me.ID))
	if r.RuntimeID == me.RuntimeID && clientAnswered[r.RuntimeID] && r.Levels == nil {
		r.Levels = &wire.Levels{PermissionRequests: requestCards}
	}
	out, err := d.askWorkspaces(me.ID, sessionOnMachine, wire.MachineSessionStart{Host: machine, Start: r})
	if e, ok := err.(*Error); ok && e.Code == wire.FailureKept {
		return sent + fmt.Sprintf("%s is starting: the session starts in %s when it connects. Its id comes only then, so the tools for your sessions don’t reach it; the person sees it under %s.",
			machine, folder, machine), nil
	}
	if e, ok := err.(*Error); ok && !strings.HasPrefix(e.Message, "Nothing") {
		return "", &Error{Code: e.Code, Message: "Nothing was started: " + e.Message}
	}
	if err != nil {
		return "", err
	}
	var id wire.UUID
	if json.Unmarshal(out, &id) != nil {
		return "", &Error{Code: wire.FailureNotSupported, Message: "Nothing was started: the control plane's answer could not be read."}
	}
	d.noteStartedThere(startedThere{Machine: machine, Session: id, Starter: me.ID, Folder: here, There: folder, Title: title, At: now()})
	return sent + fmt.Sprintf("Started %s on %s, in %s (id %s). list_sessions, read_session, message_session, wait_for_event on agent.ended, stop_session and archive_session "+
		"reach it by its id, and it counts in %s's limits until it is archived; the person sees it under %s. %s now has %s.",
		quotedTitle(&title), machine, folder, id, scopeWords(here), machine, scopeTitle(here), d.helperPlaces(here)), nil
}

// startedFromNote is what the chat of a session started from another machine says first.
func startedFromNote(from *wire.StartedFrom) string {
	who := from.Who
	if who == "" {
		who = "An agent"
	}
	if from.Machine == "" {
		return who + " on another machine started this session with start_session."
	}
	return who + " on " + from.Machine + " started this session with start_session."
}
