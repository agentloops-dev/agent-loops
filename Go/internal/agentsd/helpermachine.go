package agentsd

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// start_session on another machine (#2887): the session goes to another of the person's
// machines, by its name, through the control plane (machines/startSession), which sends
// that machine's own agents/start. With machine alone, it starts in the project's folder
// there (#3277). The person says yes first, unless the folder's switch
// says agents may start them without asking (#2928). The session is not in this folder,
// but this folder's limits count it, and the tools for an agent's own sessions reach it
// through the control plane (elsewhere.go, #2927). With send, the branch the agent is on
// goes to that folder first (sendthere.go, #2929).

// sessionOnMachine is the control plane's method for it, through machine/machines.
const sessionOnMachine = "machines/startSession"

// onMachine is the machine start_session names, or "" for this folder.
func onMachine(args map[string]json.RawMessage) string {
	return strings.TrimSpace(argString(args, "machine"))
}

// startOnMachine is start_session with machine: r as a helper here would be, in the folder
// it names on that machine.
func (d *Daemon) startOnMachine(me *wire.Agent, args map[string]json.RawMessage, r wire.StartRequest) (string, error) {
	machine := onMachine(args)
	folder := strings.TrimSpace(argString(args, "folder"))
	// Checked before the card: the person is never asked about what can't be done (#855).
	if d.askControl.Load() == nil {
		return "", &Error{Code: wire.FailureNotSupported, Message: "Nothing was started: this machine isn’t on a control plane, so it has no other machines."}
	}
	// Auto (#5876): the control plane picks, as the New Session form's Auto does; with os,
	// only among machines of that os (#8196).
	autoWhy := ""
	if err := checkAutoOS(args); err != nil {
		return "", err
	}
	if strings.EqualFold(machine, autoMachineWord) {
		picked, why, err := d.autoMachine(me, r.RuntimeID, wire.NormalOS(argString(args, "os")))
		if err != nil {
			return "", err
		}
		machine, autoWhy = picked, why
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
	if why := d.helperLimitRefusal(here); why != "" {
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
	if !d.agentsMayStartOnMachines(here) {
		ask := fmt.Sprintf("Start a session on %s, in %s, to %s?", machine, folder, quotedTitle(&title))
		if autoWhy != "" {
			ask += " " + autoWhy
		}
		if sending != nil {
			ask = fmt.Sprintf("Send %s, with its uncommitted changes, to %s on %s, then start a session there to %s?",
				sending.branch, folder, machine, quotedTitle(&title))
		}
		return d.personSaysYes(me.ID, d.agentWho(me.ID)+" wants to start a session on "+machine, ask, "Start it", func(yes bool) (string, error) {
			if !yes {
				return "Nothing was started: the person said no, or didn’t answer.", nil
			}
			return d.startThere(me, here, machine, folder, title, r, sending, autoWhy)
		})
	}
	return d.startThere(me, here, machine, folder, title, r, sending, autoWhy)
}

// checkAutoOS refuses start_session's os (#8196) unless it goes with machine auto and is an
// os Auto knows (darwin, linux or windows; macos is darwin), before anything is asked.
func checkAutoOS(args map[string]json.RawMessage) error {
	os := strings.TrimSpace(argString(args, "os"))
	if os == "" {
		return nil
	}
	if !strings.EqualFold(onMachine(args), autoMachineWord) {
		return Invalid("Nothing was started: os goes with machine auto only, which picks a machine that runs it.")
	}
	if wire.NormalOS(os) == "" {
		return Invalid("Nothing was started: %q is not an OS Auto knows. Say darwin, linux or windows.", os)
	}
	return nil
}

// autoMachineWord is start_session's machine for "let the control plane pick" (#5876).
const autoMachineWord = "auto"

// previewStartMethod is the control plane's sessions/previewStart for an agent, through machine/machines.
const previewStartMethod = "machines/previewStart"

// autoMachine asks the control plane which machine Auto picks for this folder's project and
// the runtime, as the New Session form does: its name and Auto's reason, or Auto's own
// words when no machine fits.
func (d *Daemon) autoMachine(me *wire.Agent, runtime, os string) (name, why string, err error) {
	return d.autoMachineIn(projectOfFolder(folderPath(me)), me.ID, runtime, os)
}

// autoMachineIn is autoMachine for a project, asked as the agent, or as the person with "".
// os is in wire.NormalOS form, "" for any (#8196).
func (d *Daemon) autoMachineIn(project string, agent wire.UUID, runtime, os string) (name, why string, err error) {
	if project == "" {
		return "", "", Invalid("Nothing was started: this folder is in no project, so Auto has no machines to choose from. Name a machine and a folder.")
	}
	request := wire.AutoMachineRequest{Project: project, RuntimeID: runtime}
	if os != "" {
		request.Os = &os
	}
	out, err := d.askWorkspaces(agent, previewStartMethod, request)
	if err != nil {
		_, msg := errMessage(err)
		return "", "", Invalid("Nothing was started: Auto could not pick a machine (%s).", strings.TrimSuffix(msg, "."))
	}
	var pick wire.AutoMachinePick
	if json.Unmarshal(out, &pick) != nil {
		return "", "", &Error{Code: wire.FailureNotSupported, Message: "Nothing was started: the control plane's answer could not be read."}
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
	return *pick.MachineName, text, nil
}

// startThere is start_session on another machine once it may start (#4261: also after a late yes).
func (d *Daemon) startThere(me *wire.Agent, here, machine, folder, title string, r wire.StartRequest, sending *sendingBranch, autoWhy string) (string, error) {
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
	// The answer to permission requests goes with the mode (#7064), as the starter answers now:
	// the person's yes can come late. That machine has no record of the starter, so its Settings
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

// agentsMayStartOnMachines is HelperLimits.agentsMayStartOnMachines (#2928): off unless the
// person turned it on in Folder Settings.
func (d *Daemon) agentsMayStartOnMachines(folder string) bool {
	s, ok := d.summaryFor(folder)
	return ok && s.Folder.HelperLimits != nil && s.Folder.HelperLimits.AgentsMayStartOnMachines != nil && *s.Folder.HelperLimits.AgentsMayStartOnMachines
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
