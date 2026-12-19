package agentsd

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"regexp"
	goruntime "runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// The user this machine belongs to (#1761, spec 736 US6): machine/user, which the control
// plane sends on channel 0 at each join and when the user changes. It says whether the
// user is a person or a bot, and the labels runs-on: matches (FR-034). On a bot's machine
// nobody answers: an agent has no ask tools, a permission is answered by its policy alone,
// and at the bot's spend cap no workflow starts (FR-032, FR-033).

// kindBot is machine/user's kind for a bot.
const kindBot = "bot"

// hostUserFile keeps the last machine/user, so a machine started with its control plane away
// is still a bot's. It stays in the data folder (Alex, 2026-11-24, #6753): a copy synced from a
// bot's machine would make this one a bot's.
const hostUserFile = "host-user.json"

// hostUserMostBytes bounds the kept machine/user.
const hostUserMostBytes = 256 << 10

type hostUserState struct {
	hostUserMu   sync.Mutex
	hostUserRead bool
	hostUser     *wire.MachineUser
}

func (d *Daemon) hostUserPath() string { return filepath.Join(d.Store.Loc.Root, hostUserFile) }

// user is the last machine/user, read from the root the first time; nil before any.
func (d *Daemon) user() *wire.MachineUser {
	d.hostUserMu.Lock()
	defer d.hostUserMu.Unlock()
	if !d.hostUserRead {
		d.hostUserRead = true
		var kept wire.MachineUser
		if b, err := os.ReadFile(d.hostUserPath()); err == nil && json.Unmarshal(b, &kept) == nil && kept.User != "" {
			d.hostUser = &kept
		}
	}
	return d.hostUser
}

// toldHostUser is machine/user.
func (d *Daemon) toldHostUser(params json.RawMessage) {
	var u wire.MachineUser
	if err := json.Unmarshal(params, &u); err != nil || u.User == "" {
		log.Printf("machine/user: %v", err)
		return
	}
	was := d.user()
	if err := d.keepHostUser(u); errors.Is(err, store.ErrLimit) {
		// Memory stays as the disk is.
		log.Printf("machine/user: refused: %v", err)
		return
	} else if err != nil {
		log.Printf("machine/user: not kept: %v", err)
	}
	d.hostUserMu.Lock()
	d.hostUser = &u
	d.hostUserMu.Unlock()
	if was == nil || was.Kind != u.Kind || strings.Join(was.Labels, ",") != strings.Join(u.Labels, ",") ||
		strings.Join(was.Bots, ",") != strings.Join(u.Bots, ",") {
		log.Printf("machine/user: %s %s, labels %s", u.Kind, u.Name, strings.Join(u.Labels, ", "))
		// Which workflows run here may have changed.
		d.tellEveryWorkflow()
	}
	// The budgets at a warning or reached (#5523): a notice for each new crossing.
	d.noteBudgetNotices()
}

// keepHostUser writes host-user.json. The bots' names and the labels are the parts that grow: one
// too long is kept without the first, then without both, so whose machine this is stays known.
// With fewer labels, fewer workflows run here. One that is too long without them is refused.
func (d *Daemon) keepHostUser(u wire.MachineUser) error { //nolint:gocritic // hugeParam: the body changes its own copy
	b, err := json.Marshal(u)
	if err == nil && tooLarge(hostUserFile, b, hostUserMostBytes) != nil {
		u.Bots = nil
		b, err = json.Marshal(u)
	}
	if err == nil && tooLarge(hostUserFile, b, hostUserMostBytes) != nil {
		u.Labels = []string{}
		b, err = json.Marshal(u)
	}
	if err == nil {
		err = tooLarge(hostUserFile, b, hostUserMostBytes)
	}
	if err != nil {
		return err
	}
	// store-bounds: kind=key-value; count=1; size=256KiB; age=until-deleted; applied=on write (its bots and labels are left out, then refused)
	return store.WriteAtomically(d.hostUserPath(), b, 0o600)
}

// isBot says this machine is a bot's: nobody answers here.
func (d *Daemon) isBot() bool {
	u := d.user()
	return u != nil && u.Kind == kindBot
}

// capped says a bot's machine is at its spend cap now, and until when.
func (d *Daemon) capped(at time.Time) (time.Time, bool) {
	u := d.user()
	if u == nil || u.Kind != kindBot || u.CapReachedUntil == nil {
		return time.Time{}, false
	}
	until := u.CapReachedUntil.Time()
	return until, at.Before(until)
}

// osLabel is the os label: macos or linux. darwin is a label too (machineLabels, #8195).
func osLabel() string {
	if goruntime.GOOS == "darwin" {
		return "macos"
	}
	return goruntime.GOOS
}

// machineLabels are what runs-on: matches here, in lower case: the machine's id, its os,
// and what the control plane said (its provider, its user's or bot's name).
func (d *Daemon) machineLabels() map[string]bool {
	labels := map[string]bool{strings.ToLower(d.machineID()): true, osLabel(): true}
	// The machine's os and arch fields as the control plane labels them (#8195): os=darwin,
	// with macos and os=macos kept as aliases so older runs-on: lists still match.
	goos, goarch := wire.NormalOS(goruntime.GOOS), wire.NormalArch(goruntime.GOARCH)
	if goos != "" {
		labels[goos], labels["os="+goos] = true, true
		if goos == wire.OSDarwin {
			labels["os=macos"] = true
		}
	}
	if goarch != "" {
		labels["arch="+goarch] = true
	}
	if u := d.user(); u != nil {
		for _, l := range u.Labels {
			labels[strings.ToLower(strings.TrimSpace(l))] = true
		}
		if u.Name != "" {
			labels[strings.ToLower(u.Name)] = true
		}
	}
	return labels
}

// runsOnHere says this machine matches a runs-on: list (#2064). Its machine ids are a
// choice: one of them is this machine's. Every other label (an os, a provider, a user's or
// bot's name) this machine has. A machine has one id, so two ids that all had to match
// would run nowhere, and the clients' Runs on, one switch per machine, names several.
func (d *Daemon) runsOnHere(runsOn []string) bool {
	labels := d.machineLabels()
	own := strings.ToLower(d.machineID())
	named, here := false, false
	for _, l := range runsOn {
		l = strings.ToLower(strings.TrimSpace(l))
		if l == own || isMachineID(l) {
			named = true
			here = here || l == own
			continue
		}
		if !labels[l] {
			return false
		}
	}
	return !named || here
}

// isMachineID says a label is a machine's id, as the clients tell it: a UUID, or 32 hex
// digits (Linux /etc/machine-id).
func isMachineID(label string) bool { return machineIDPattern.MatchString(label) }

var machineIDPattern = regexp.MustCompile(`^(?i:[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}|[0-9a-f]{32})$`)

// hearsFor is the bot a person's machine hears a workflow for (#2027): a runs-on: workflow
// that does not run here, names a bot of the person's groups, and has a server trigger.
// Once approved here, its server triggers are heard with this machine's servers, and each
// match goes to the control plane (workflows/trigger), which runs it on one of the bot's
// machines. Nothing of it runs here; "" for any other.
func (d *Daemon) hearsFor(w *wire.Workflow) string {
	u := d.user()
	if u == nil || u.Kind == kindBot || len(u.Bots) == 0 || len(w.RunsOn) == 0 || d.runsHere(w) {
		return ""
	}
	hasServer := false
	for _, t := range w.Triggers {
		if _, ok := serverTrigger(t); ok {
			hasServer = true
			break
		}
	}
	if !hasServer {
		return ""
	}
	for _, l := range w.RunsOn {
		l = strings.ToLower(strings.TrimSpace(l))
		for _, b := range u.Bots {
			if strings.EqualFold(b, l) {
				return b
			}
		}
	}
	return ""
}

// listedHere says a workflow is this machine's to show and approve: it runs here, or it is
// heard here for a bot.
func (d *Daemon) listedHere(w *wire.Workflow) bool { return d.runsHere(w) || d.hearsFor(w) != "" }

// claimsRuns says a run of this workflow is claimed first: a bot's machine, with runs-on:,
// runs a trigger once across all of that bot's machines (FR-034).
func (d *Daemon) claimsRuns(w *wire.Workflow) bool { return len(w.RunsOn) > 0 && d.isBot() }

// triggerID is the same words for the same trigger on every machine that heard it: a
// schedule's due time, or the event's name and details. Run now has none.
func triggerID(fr *fireRequest, event *wire.Event) string {
	if fr.dueAt != nil {
		return wire.ScheduleTriggerID(*fr.dueAt)
	}
	if event == nil {
		return ""
	}
	return wire.EventTriggerID(event.Name, event.Details)
}

// claimRun asks the control plane to run this trigger here. A shared schedule
// needs a claim even when the machine has no link.
func (d *Daemon) claimRun(folder, id, trigger string) bool {
	if trigger == "" {
		return true
	}
	ask := d.askControl.Load()
	if ask == nil {
		return !strings.HasPrefix(trigger, "schedule:")
	}
	out, err := (*ask)(d.ctx, wire.CallWorkflowsClaimRun.Name, wire.WorkflowClaim{Workflow: workflowName(folder, id), Trigger: trigger})
	if err != nil {
		log.Printf("workflow %s: the claim for %s was not answered: %v", id, trigger, err)
		return false
	}
	var claimed wire.WorkflowClaimed
	if json.Unmarshal(out, &claimed) != nil {
		return false
	}
	if !claimed.Won {
		log.Printf("workflow %s: another machine runs %s", id, trigger)
	}
	return claimed.Won
}

// linkCheckWait is how long a link check waits for the control plane: a message is not
// held up behind one that does not answer for the uplink's whole wait (#2060).
const linkCheckWait = 10 * time.Second

// senderChecks is what links/check said of each sender in one poll, so a burst of
// messages from one sender asks once, not once a message (#2060). Only for a poll: a link
// made a minute later is heard at the next.
type senderChecks map[string]senderCheck

type senderCheck struct {
	linked wire.ChannelLinkChecked
	ok     bool
}

// linked is senderLinked, asked once a sender for c; a nil c asks every time.
func (c senderChecks) linked(d *Daemon, sender wire.ChannelSender) (wire.ChannelLinkChecked, bool) {
	if c == nil {
		return d.senderLinked(sender)
	}
	// The whole sender is the key: its DKIM result is checked too.
	key, _ := json.Marshal(sender)
	if got, asked := c[string(key)]; asked {
		return got.linked, got.ok
	}
	linked, ok := d.senderLinked(sender)
	c[string(key)] = senderCheck{linked, ok}
	return linked, ok
}

// senderLinked asks the control plane whether a channel message's sender is linked to a
// person (#1762, FR-037). False, so nothing starts, when it is not, when it names no one,
// when it is refused (an email that fails DKIM), and when there is no control plane to ask or it does not answer.
func (d *Daemon) senderLinked(sender wire.ChannelSender) (wire.ChannelLinkChecked, bool) {
	if strings.TrimSpace(sender.Identity) == "" {
		log.Printf("channel message from %s names no one: nothing started", sender.Channel)
		return wire.ChannelLinkChecked{}, false
	}
	ask := d.askControl.Load()
	if ask == nil {
		log.Printf("channel message from %s: no control plane to say whom it is from", sender.Channel)
		return wire.ChannelLinkChecked{}, false
	}
	ctx, cancel := context.WithTimeout(d.ctx, linkCheckWait)
	defer cancel()
	out, err := (*ask)(ctx, wire.CallLinksCheck.Name, sender)
	if err != nil {
		log.Printf("channel message from %s: the link check was not answered: %v", sender.Channel, err)
		return wire.ChannelLinkChecked{}, false
	}
	var checked wire.ChannelLinkChecked
	if json.Unmarshal(out, &checked) != nil || checked.User == nil || *checked.User == "" {
		if checked.Refused != nil {
			log.Printf("channel message from %s refused: %s", sender.Channel, *checked.Refused)
		}
		return wire.ChannelLinkChecked{}, false
	}
	return checked, true
}

// noOneAnswersWords is said in an agent's transcript on a bot's machine, where a question
// or a permission has no one to answer it.
const noOneAnswersWords = "No one answers on a bot's machine: the bot's policy refused it, and the agent carries on."

// budgetStopRefusal is why a new turn in folder does not start (#5522): a Stop budget that the
// control plane says is reached covers its project, or every turn. A turn already running
// finishes; the refusal is checked at the start of each turn. nil when none covers it.
func (d *Daemon) budgetStopRefusal(folder string) error {
	u := d.user()
	if u == nil || len(u.BudgetStops) == 0 {
		return nil
	}
	now := nowFunc()
	project, read := "", false
	for _, stop := range u.BudgetStops {
		until := stop.Until.Time()
		if !now.Before(until) {
			continue
		}
		covers := stop.All != nil && *stop.All
		if !covers {
			if !read {
				project, read = projectOfFolder(folder), true
			}
			covers = project == "" && stop.NoProject != nil && *stop.NoProject || project != "" && slices.Contains(stop.Projects, project)
		}
		if covers {
			// The organisation's layer, as the budget a day has: the chat draws a Stopped by a
			// policy card, whose Ask for More asks the budget's holder for more (#5528).
			return policyRefusal("budget", "budgets."+stop.Budget, stop.Words, &until, orgLayerRef(nil))
		}
	}
	return nil
}
