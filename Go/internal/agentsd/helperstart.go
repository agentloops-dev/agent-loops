package agentsd

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/sessionadmission"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// start_session and the helper queue (#362), as DaemonCore+Helpers and +HelperQueue answer
// them on the Swift host: an agent starts a session in its own folder. At the folder's total
// (helpers.mostNotArchived) the start is refused; nothing limits how many run (#8542). While
// the machine or a workflow holds starts, or behind others already held, it queues, first
// in first out, and starts by itself once the hold ends.

const defaultRuntimeID = "claude"

type helperQueueState struct {
	queueMu           sync.Mutex
	startingFromQueue map[wire.UUID]string // queued agents being started now, with the limitScope that held each place
	reservedHelpers   map[string]int       // by limitScope: direct starts decided and not yet on the record
	projectCounts     projectCounts        // each project's helpers on the other machines (#3281)
	thereMachines     thereMachines        // the machines of the sessions started elsewhere (#5976)
}

// modeRanks is ModeLooseness: how much each mode lets an agent do without asking.
var modeRanks = map[string]int{"plan": 0, "ask": 0, "default": 1, "read-only": 1, "acceptEdits": 2, "workspace-write": 2,
	"agent": 3, "auto": 3,
	"bypassPermissions": 4, "autopilot": 4, "agent-full-access": 4}

func modeRank(m string) (int, bool) {
	if i := strings.LastIndex(m, "#"); i >= 0 {
		m = m[i+1:]
	}
	r, ok := modeRanks[m]
	return r, ok
}

// noLooser says if a helper may run in mode wanted when its starter runs in limit. The
// strictest modes (rank 0, such as plan) are never looser, also than a mode with no rank,
// such as OpenCode's build (#7141); another mode with no rank must be the starter's own.
func noLooser(wanted, limit string) bool {
	if wanted == limit {
		return true
	}
	w, ok1 := modeRank(wanted)
	if ok1 && w == 0 {
		return true
	}
	l, ok2 := modeRank(limit)
	return ok1 && ok2 && w <= l
}

// inheritedMode is the caller's own mode, when the helper runs on its runtime.
func inheritedMode(caller *wire.Agent, runtime string) *string {
	if runtime == "" {
		runtime = defaultRuntimeID
	}
	if runtime != caller.RuntimeID {
		return nil
	}
	o := modeOption(caller.AdvertisedOptions)
	if o == nil {
		return nil
	}
	v, ok := caller.StartOptions.Values[o.ID]
	if !ok {
		v = o.CurrentValue
	}
	var s string
	if json.Unmarshal(v, &s) != nil || s == "" {
		return nil
	}
	return &s
}

// reportsTo is whether the target set the sender going: it started the sender, or ran the
// workflow the sender belongs to (#1728). It may then answer the sender's cards.
func (d *Daemon) reportsTo(sender, target *wire.Agent) bool {
	if sender.StartedByAgent != nil && *sender.StartedByAgent == target.ID {
		return true
	}
	ran := d.ranBy(sender)
	return ran != nil && *ran == target.ID
}

func (d *Daemon) unavailableRuntime(rt *runtimeDef) string {
	if p, _, _ := d.locate(rt); p == "" {
		return rt.Name + " is not installed on this machine"
	}
	if err := d.needsSignIn(rt.ID); err != nil {
		if e, ok := err.(*Error); ok {
			return strings.TrimSuffix(e.Message, ".")
		}
		return err.Error()
	}
	return ""
}

func knownRuntimes() string {
	ids := make([]string, 0, len(catalog))
	for _, r := range catalog {
		ids = append(ids, r.ID)
	}
	return strings.Join(ids, ", ")
}

// helperWorktree is where a helper is to work: a new worktree, one there is, or a branch.
func (d *Daemon) helperWorktree(written, folder string) (*wire.WorktreeChoice, error) {
	written = strings.TrimSpace(written)
	if written == "" {
		return nil, nil
	}
	if strings.EqualFold(written, "new") {
		return &wire.WorktreeChoice{New: &struct{}{}}, nil
	}
	if _, ok := repositoryOf(folder); !ok {
		return nil, &Error{Code: wire.FailureNotAWorktree, Message: "this folder is not a git repository, so it has no worktrees"}
	}
	list, _ := worktreeList(folder)
	var names []string
	var onBranch []worktreeEntry
	branches := branchForms(written)
	for _, w := range list {
		if canonical(w.root) == canonical(folder) {
			continue
		}
		name := filepathBase(w.root)
		if name == written {
			return &wire.WorktreeChoice{Existing: &wire.WorktreeChoiceExisting{Value: store.FolderURL(w.root)}}, nil
		}
		if w.branch != "" && slices.Contains(branches, w.branch) {
			onBranch = append(onBranch, w)
		}
		names = append(names, name)
	}
	// The worktree's branch, with or without agents/ and origin/ (#6033): leads give
	// agents/<name> or origin/agents/<name> for the worktree <name>.
	switch len(onBranch) {
	case 0:
	case 1:
		return &wire.WorktreeChoice{Existing: &wire.WorktreeChoiceExisting{Value: store.FolderURL(onBranch[0].root)}}, nil
	default:
		var both []string
		for _, w := range onBranch {
			both = append(both, filepathBase(w.root)+" (on "+w.branch+")")
		}
		return nil, &Error{Code: wire.FailureNotAWorktree, Message: `more than one worktree has the branch "` + written + `": ` +
			strings.Join(both, ", ") + `. Say which by its name.`}
	}
	if _, err := git(folder, "rev-parse", "--verify", "--quiet", "refs/heads/"+written); err == nil {
		return &wire.WorktreeChoice{Branch: &wire.WorktreeChoiceBranch{Value: written}}, nil
	}
	// A plain name that is not there yet makes a new worktree with that name, on the
	// branch agents/<name> (#5185): a lead names its lanes fix-github-issue-<n>.
	// A name with a slash is a branch, so one that is not there is still refused.
	if !strings.Contains(written, "/") && worktreeName(written, true, time.Now()) == written {
		return &wire.WorktreeChoice{Named: &wire.WorktreeChoiceNamed{Value: written}}, nil
	}
	if len(names) == 0 {
		return nil, &Error{Code: wire.FailureNotAWorktree, Message: `there is no worktree called "` + written + `" here. There are none yet; say "new" to make one.`}
	}
	return nil, &Error{Code: wire.FailureNotAWorktree, Message: `there is no worktree called "` + written + `" here. There are: ` +
		strings.Join(names, ", ") + `, or say "new".`}
}

// branchForms are the local branches that a written branch can mean: as written, and
// with refs/heads/, refs/remotes/origin/ or origin/ taken off, each also with agents/
// before it when it has none (#6033).
func branchForms(written string) []string {
	b := strings.TrimPrefix(written, "refs/heads/")
	b = strings.TrimPrefix(b, "refs/remotes/")
	b = strings.TrimPrefix(b, "origin/")
	forms := []string{written, b}
	if !strings.HasPrefix(b, "agents/") {
		forms = append(forms, "agents/"+b)
	}
	return forms
}

func filepathBase(p string) string {
	p = strings.TrimSuffix(p, "/")
	if i := strings.LastIndex(p, "/"); i >= 0 {
		return p[i+1:]
	}
	return p
}

func errMessage(err error) (int, string) {
	if e, ok := err.(*Error); ok {
		return e.Code, e.Message
	}
	return CodeInternal, err.Error()
}

// helperLimitRefusal is why the folder has no place for another helper now, or "": only
// the total (helpers.mostNotArchived) refuses; nothing limits how many run (#8542).
func (d *Daemon) helperLimitRefusal(folder string) string {
	d.queueMu.Lock()
	defer d.queueMu.Unlock()
	return d.helperLimitRefusalLocked(folder, "")
}

// helperLimitRefusalLocked is helperLimitRefusal with queueMu held.
func (d *Daemon) helperLimitRefusalLocked(folder string, except wire.UUID) string {
	notArchived := d.helperTotalIn(folder)
	reserved := d.reservedInLocked(limitScope(folder))
	quotedList := func(as []wire.Agent) string {
		if len(as) == 0 {
			return ""
		}
		var names []string
		for i := range as {
			names = append(names, quotedTitle(as[i].Title))
		}
		return " — " + strings.Join(names, ", ")
	}
	starting := ""
	if reserved > 0 {
		starting = fmt.Sprintf(" (%d still starting)", reserved)
	}
	kept := d.helpersIn(folder)
	if except != "" {
		kept = slices.DeleteFunc(kept, func(a wire.Agent) bool { return a.ID == except })
	}
	if int64(len(kept)+reserved) < notArchived {
		return ""
	}
	then := "Only the person can archive one to free that place."
	if d.agentsMayArchive(folder) {
		then = "Archive one of yours with archive_session once its work is merged or abandoned, or let the person approve archiving one, to free that place."
	}
	return fmt.Sprintf("%s already has %d of %d sessions not yet archived (helpers.mostNotArchived)%s%s%s. %s",
		scopeWords(folder), len(kept)+reserved, notArchived, quotedList(kept), starting, d.countedHereWords(folder), then)
}

type helperStartHold struct {
	reason string
	until  string
}

// helperHold gives the folder limits and the active hold for a new helper.
func (d *Daemon) helperHold(folder string, priority *wire.SessionPriority) (full string, hold helperStartHold) {
	if !d.hasProjectAdmission(folder) {
		full = d.helperLimitRefusal(folder)
	}
	if why := d.broadcastStartHold(folder, priority != nil && *priority == wire.SessionPriorityHigh); why != "" {
		return full, helperStartHold{reason: why, until: "the workflow releases its hold and " + scopeWords(folder) + " has a place free"}
	}
	if why := d.capacityHold(); why != "" {
		return full, helperStartHold{reason: why, until: "the machine has room and " + scopeWords(folder) + " has a place free"}
	}
	return full, helperStartHold{}
}

// startSessionNow is the work of start_session: startSession (startflights.go) runs it
// once for the same call (#9763).
func (d *Daemon) startSessionNow(caller wire.UUID, args map[string]json.RawMessage) (string, error) {
	me := d.Store.Agent(caller)
	if me == nil {
		return "", &Error{Code: CodeNoSuchAgent, Message: "That conversation is not open any more, so nothing was changed."}
	}
	prompt := strings.TrimSpace(argString(args, "prompt"))
	if prompt == "" {
		return "", Invalid("Nothing was started: say what the agent is to do.")
	}
	if err := d.checkStartOS(args); err != nil {
		return "", err
	}
	runtimeID := helperRuntimeID(me, args)
	model := strings.TrimSpace(argString(args, "model"))
	// Session labels were removed (#9848): an agent from before that names some is told so.
	if labels, err := stringList(args, "labels"); err != nil || len(labels) > 0 {
		return "", labelsRemoved()
	}
	var refs []wire.SessionRefInput
	if raw, ok := args["works_on"]; ok {
		if err := json.Unmarshal(raw, &refs); err != nil {
			return "", Invalid("Invalid work refs.")
		}
		if _, _, err := refChanges(&wire.SetRefsRequest{Add: refs}); err != nil {
			return "", err
		}
	}
	effort := strings.TrimSpace(argString(args, "effort"))
	priority, err := startPriority(args)
	if err != nil {
		return "", err
	}
	mode := inheritedMode(me, runtimeID)
	if runtimeID == autoRuntimeID {
		if effort != "" {
			return "", Invalid("Nothing was started: on Auto the effort follows the model's level (fast, balanced or smart), so name no effort, or name a runtime.")
		}
		return d.startAutoHelper(me, args, prompt, model, refs, priority)
	}
	if mode, err = helperPermissionMode(me, args, mode); err != nil {
		return "", err
	}
	rt := runtimeByID(runtimeID)
	if rt == nil {
		return "", Invalid("Nothing was started: there is no runtime called \"%s\" — this version knows %s.", runtimeID, knownRuntimes())
	}
	var effortID string
	if effort != "" {
		var why string
		if effortID, effort, why = d.helperEffort(runtimeID, effort); why != "" {
			return "", Invalid("Nothing was started: %s", why)
		}
	}
	// Another machine has runtimes, folders and limits of its own (#2887).
	if d.helperUsesMachine(args) {
		r := withPriority(withEffort(helperRequest(runtimeID, "", prompt, model, mode, nil), effortID, effort), priority)
		r.WorksOn = refs
		return d.startOnMachine(me, args, r)
	}
	if why := d.unavailableRuntime(rt); why != "" {
		return "", Invalid("Nothing was started: %s.", why)
	}
	folder := folderPath(me)
	worktree, err := d.helperWorktree(argString(args, "worktree"), folder)
	if err != nil {
		code, msg := errMessage(err)
		return "", &Error{Code: code, Message: "Nothing was started: " + msg}
	}
	d.countProject(folder)
	if full, hold := d.helperHold(folder, priority); !d.hasProjectAdmission(folder) {
		// At the total an agent's start is refused, never queued (#8542).
		if full != "" {
			return "", &Error{Code: wire.FailureNotAllowed, Message: "Nothing was started: " + full}
		}
		if hold.reason != "" || len(d.helperQueue(folder)) > 0 {
			return d.queueHelper(me, prompt, runtimeID, model, effort, mode, worktree, refs, priority, hold)
		}
	}
	scope := limitScope(folder)
	d.queueMu.Lock()
	if d.reservedHelpers == nil {
		d.reservedHelpers = map[string]int{}
	}
	d.reservedHelpers[scope]++
	d.queueMu.Unlock()
	defer func() {
		d.queueMu.Lock()
		d.reservedHelpers[scope]--
		d.queueMu.Unlock()
	}()
	r := withPriority(withEffort(helperRequest(runtimeID, folder, prompt, model, mode, worktree), effortID, effort), priority)
	r.WorksOn = refs
	id, err := d.startFor(r, startedBy{agent: &caller, owner: wire.SessionLabelOwnerAgent})
	if err != nil {
		code, msg := errMessage(err)
		return "", &Error{Code: code, Message: "Nothing was started: " + msg}
	}
	return d.helperStartedNote(folder, id), nil
}

// helperRuntimeID uses the named runtime first. Leads and Auto callers leave the
// default choice to Auto.
func helperRuntimeID(me *wire.Agent, args map[string]json.RawMessage) string {
	runtimeID := strings.TrimSpace(argString(args, "runtime"))
	if runtimeID != "" {
		return runtimeID
	}
	if me.Auto != nil || isLead(me) {
		return autoRuntimeID
	}
	return me.RuntimeID
}

// helperPermissionMode is the mode a helper starts in: the one named, when it lets the
// helper do no more without asking than the caller may, else mode.
func helperPermissionMode(me *wire.Agent, args map[string]json.RawMessage, mode *string) (*string, error) {
	wanted := strings.TrimSpace(argString(args, "permission_mode"))
	if wanted == "" {
		return mode, nil
	}
	own := inheritedMode(me, me.RuntimeID)
	if own == nil || !noLooser(wanted, *own) {
		ownWords := "your runtime's own mode"
		if own != nil {
			ownWords = *own
		}
		return nil, Invalid("Nothing was started: %s would let it do more without asking than you may (%s). Name no mode and it takes yours.", wanted, ownWords)
	}
	return &wanted, nil
}

// helperStartedNote tells the caller which helper started, its places and its worktree.
func (d *Daemon) helperStartedNote(folder string, id wire.UUID) string {
	a := d.Store.Agent(id)
	if a == nil {
		answer, _, _ := d.admissionSnapshot(folder)
		return fmt.Sprintf("Queued a start (id %s) until the project has a place: %s. %s now has %s. "+
			"It has no session until then; list_sessions with started_by me shows it.",
			id, d.pendingStartWaitWords(&answer, id), scopeTitle(folder), d.helperPlaces(folder))
	}
	note := fmt.Sprintf("Started %s (id %s). %s now has %s.", quotedTitle(a.Title), id, scopeTitle(folder), d.helperPlaces(folder))
	if w := a.Worktree; w != nil {
		note += " It is working in worktree " + w.Name
		if w.Branch != nil {
			note += " on " + *w.Branch + "."
		} else {
			note += "."
		}
	}
	return note
}

func helperRequest(runtimeID, folder, prompt, model string, mode *string, worktree *wire.WorktreeChoice) wire.StartRequest {
	values := map[string]wire.JSONValue{}
	// On Auto the model and mode are the shared words (#2658); on a named runtime they are its
	// own, and a workflow has made its words levels already (runAgent).
	var levels *wire.Levels
	if runtimeID == autoRuntimeID {
		levels, model, mode, _, _ = fileLevels(runtimeID, model, mode, "", "")
	}
	if mode != nil {
		values["mode"], _ = json.Marshal(*mode)
	}
	if model != "" {
		values["model"], _ = json.Marshal(model)
	}
	return wire.StartRequest{RuntimeID: runtimeID, Cwd: store.FolderURL(folder), Prompt: prompt, Attachments: []wire.Attachment{},
		StartOptions: wire.StartOptions{Values: values, ExtraArguments: []string{}}, AdditionalDirectories: []wire.URL{},
		McpServers: []wire.MCPServer{}, Worktree: worktree, Levels: levels}
}

// startPriority is start_session's priority (#5847), set on the new
// session; nil when it names none, and the session follows its issue, then its starter.
func startPriority(args map[string]json.RawMessage) (*wire.SessionPriority, error) {
	word := strings.TrimSpace(argString(args, "priority"))
	if word == "" {
		return nil, nil
	}
	p, ok := priorityOf(word)
	if !ok {
		return nil, Invalid("Nothing was started: priority is urgent, high, medium, low or lowest; leave it out and the session follows its issue's priority, else yours.")
	}
	return &p, nil
}

// withPriority is r with p set on the session it starts.
func withPriority(r wire.StartRequest, p *wire.SessionPriority) wire.StartRequest { //nolint:gocritic // hugeParam: the body changes its own copy
	r.Priority = p
	return r
}

// helperEffort is start_session's effort (#5441) as the runtime's effort option takes it:
// the option's id and the value, matched by value or by name as the start form shows them,
// or why it is refused. With nothing offered yet on this machine, the word is taken as
// written, under the option Auto's table knows for the runtime, as offeredMode does.
func (d *Daemon) helperEffort(runtimeID, effort string) (id, value, why string) {
	name := runtimeName(runtimeID)
	offers := d.runtimeOffers(runtimeID)
	id = effortOptionID(offers)
	if id == "" {
		if len(offers) == 0 {
			if id = knownEffortOptionID(runtimeID); id != "" {
				return id, effort, ""
			}
		}
		return "", "", name + " offers no effort to choose, so name none."
	}
	choices, _ := optionChoices(offers, id)
	values := make([]string, 0, len(choices))
	for _, c := range choices {
		if strings.EqualFold(c.Value, effort) || strings.EqualFold(c.Name, effort) {
			return id, c.Value, ""
		}
		values = append(values, c.Value)
	}
	return "", "", name + " does not offer the effort " + effort + ". It offers: " + strings.Join(values, ", ") + "."
}

// knownEffortOptionID is the effort option's id in Auto's model table, or "".
func knownEffortOptionID(runtimeID string) string {
	for _, cell := range autoModels[runtimeID] {
		for k := range cell.options {
			if strings.Contains(k, "effort") {
				return k
			}
		}
	}
	return ""
}

// withEffort is r with the effort set, when there is one.
func withEffort(r wire.StartRequest, id, value string) wire.StartRequest { //nolint:gocritic // hugeParam: callers pass values that have no address
	if id != "" && value != "" {
		r.StartOptions.Values[id] = jsonString(value)
	}
	return r
}

// queueHelper is queueHelper: a queued record, started by itself when the hold ends (the
// machine's capacity or a workflow's hold). The session limits never queue a start (#8542).
func (d *Daemon) queueHelper(caller *wire.Agent, prompt, runtimeID, model, effort string, mode *string, worktree *wire.WorktreeChoice,
	refs []wire.SessionRefInput, priority *wire.SessionPriority, hold helperStartHold) (string, error) {
	folder := folderPath(caller)
	busy := hold.reason
	why := busy
	waiting := d.queuedCount(folder)
	if waiting >= sessionadmission.MaxStarts {
		return "", &Error{Code: wire.FailureNotYours, Message: "Nothing was started: the machine's start queue is full. Wait for a start or stop a queued session."}
	}
	t := now()
	title := titleFrom(prompt)
	rt := runtimeID
	a := wire.Agent{ID: store.NewUUID(), RuntimeID: runtimeID, Cwd: store.FolderURL(folder), State: wire.AgentStateQueued,
		AdvertisedOptions: []wire.ConfigOption{}, AvailableCommands: []wire.SlashCommand{},
		StartOptions: wire.StartOptions{Values: map[string]wire.JSONValue{}, ExtraArguments: []string{}},
		CreatedAt:    t, LastActivityAt: t, MadeInRoot: &d.Store.RootID, StartedByAgent: &caller.ID, PrioritySet: priority,
		QueuedPrompts: []wire.QueuedPrompt{{ID: store.NewUUID(), Text: prompt, Attachments: []wire.Attachment{}, QueuedAt: t, From: wire.PromptOriginPerson}},
		QueuedStart:   &wire.QueuedStart{RuntimeID: &rt, PermissionMode: mode, Worktree: worktree}}
	if model != "" {
		a.QueuedStart.Model = &model
	}
	if effort != "" {
		a.QueuedStart.Effort = &effort
	}
	if title != "" {
		a.Title = &title
	}
	edit := wire.SetRefsRequest{Add: refs}
	add, remove, err := refChanges(&edit)
	if err != nil {
		return "", err
	}
	if err := d.prepareStartedRefs(&a, startedBy{owner: wire.SessionLabelOwnerAgent}, &edit, add, remove); err != nil {
		return "", err
	}
	if err := d.saveQueuedHelper(&a, t); err != nil {
		return "", err
	}
	d.noteLineage(nil, a)
	d.tellChanged(a, nil)
	d.folderChanged(folder)
	if busy != "" {
		d.record(a.ID, runtimeNote("Queued by "+d.holderName(caller.ID)+": "+busy+". It starts by itself when "+hold.until+"."))
	} else {
		d.record(a.ID, runtimeNote("Queued by "+d.holderName(caller.ID)+". It starts by itself when "+scopeWords(folder)+" has a place free."))
	}
	position := waiting + 1
	list := d.helperQueue(folder)
	for i := range list {
		q := &list[i]
		if q.ID == a.ID {
			position = i + 1
		}
	}
	ahead := "Others are queued ahead of it. "
	switch {
	case why != "":
		ahead = strings.TrimSuffix(upperFirst(why), ".") + ". "
	}
	when := "once the sessions ahead of it have started"
	if busy != "" {
		when = "once " + hold.until
	}
	note := fmt.Sprintf("Queued %s (id %s), %s in %s's queue: %sIt starts by itself, highest priority first, then the oldest, "+when+". Wait for it with wait_for_event on agent.ended as for any session, or take it off the queue with stop_session. "+
		"%s now has %s.", quotedTitle(a.Title), a.ID, ordinal(position), scopeWords(folder), ahead, scopeTitle(folder), d.helperPlaces(folder))
	d.checkQueueSoon(folder)
	return note, nil
}

// saveQueuedHelper validates the starter placement until the queue row is saved.
func (d *Daemon) saveQueuedHelper(a *wire.Agent, at wire.Date) error {
	d.parentMu.Lock()
	defer d.parentMu.Unlock()
	if err := d.startWithStarter(a, at); err != nil {
		return err
	}
	if err := d.Store.Save(*a); err != nil {
		return &Error{Code: wire.FailureCouldNotSave, Message: "Nothing was started: the queued agent could not be saved: " + err.Error()}
	}
	return nil
}

// checkEveryQueue looks at every folder with a queue, as a restart does.
func (d *Daemon) checkEveryQueue() {
	seen := map[string]bool{}
	for _, a := range d.Store.LiveAgents() { //nolint:gocritic // rangeValCopy: the body passes the address of its own copy
		if f := folderPath(&a); a.State == wire.AgentStateQueued && !seen[f] {
			seen[f] = true
			d.checkQueueSoon(f)
		}
	}
}

// checkQueueSoon starts what the folder's queue may start now, off this call.
func (d *Daemon) checkQueueSoon(folder string) {
	d.goAfterTurn("helper queue", func() { d.startFromQueue(folder) })
}

func (d *Daemon) startFromQueue(folder string) {
	d.countProject(folder)
	for {
		next := d.nextFromQueue(folder)
		if next == nil {
			return
		}
		d.startQueued(*next, folder)
		if d.hasProjectAdmission(folder) {
			return
		}
	}
}

// startQueuesAfterLook is each look at the machine while it is ok (#4580): every queue
// starts what the machine's room and its folder's total let it.
func (d *Daemon) startQueuesAfterLook() {
	var folders []string
	seen := map[string]bool{}
	for _, a := range d.Store.LiveAgents() { //nolint:gocritic // rangeValCopy: the body passes the address of its own copy
		if f := folderPath(&a); a.State == wire.AgentStateQueued && a.StartedByAgent != nil && !seen[f] {
			seen[f] = true
			folders = append(folders, f)
		}
	}
	for _, f := range folders {
		d.startFromQueue(f)
	}
}

// nextFromQueue is the next queued helper to start in folder, with its place held, or nil:
// none while the machine is near or full (#4580), nor past the total. Nothing limits how
// many run (#8542).
func (d *Daemon) nextFromQueue(folder string) *wire.Agent {
	if d.capacityHold() != "" {
		return nil
	}
	notArchived := d.helperTotalIn(folder)
	d.queueMu.Lock()
	defer d.queueMu.Unlock()
	scope := limitScope(folder)
	reserved := d.reservedInLocked(scope)
	for _, q := range d.helperQueue(folder) { //nolint:gocritic // rangeValCopy: the body passes the address of its own copy
		if _, starting := d.startingFromQueue[q.ID]; starting || d.broadcastStartHold(folderPath(&q), priorityRank(&q) == 0) != "" {
			continue
		}
		if !d.hasProjectAdmission(folder) && int64(len(d.helpersIn(folder))+reserved) >= notArchived {
			return nil
		}
		if d.startingFromQueue == nil {
			d.startingFromQueue = map[wire.UUID]string{}
		}
		d.startingFromQueue[q.ID] = scope
		q := q
		return &q
	}
	return nil
}

// reservedInLocked is how many places in scope are held for starts not yet on the record: the
// direct starts, and the queued sessions being started that are still queued. One that has
// left the queue counts in helpersIn already, so its place is not held twice (#5744): with
// both, Start now saw "3 of 2" while the session before it was still starting.
func (d *Daemon) reservedInLocked(scope string) int {
	n := d.reservedHelpers[scope]
	for id, s := range d.startingFromQueue {
		if s != scope {
			continue
		}
		if a := d.Store.Agent(id); a != nil && a.State == wire.AgentStateQueued {
			n++
		}
	}
	return n
}

// startQueued starts q in its own folder, which may be another folder here of folder's
// project; folder's scope held its place.
func (d *Daemon) startQueued(q wire.Agent, folder string) { //nolint:gocritic // hugeParam: a closure in the body keeps its own copy
	defer func() {
		d.queueMu.Lock()
		delete(d.startingFromQueue, q.ID)
		d.queueMu.Unlock()
	}()
	a := d.Store.Agent(q.ID)
	if a == nil || a.State != wire.AgentStateQueued || a.StartedByAgent == nil {
		return
	}
	// The record now: a choice made on it since the pass took its list of the queue is kept.
	q = *a
	s := q.QueuedStart
	if s == nil {
		s = &wire.QueuedStart{}
	}
	runtimeID := q.RuntimeID
	if s.RuntimeID != nil {
		runtimeID = *s.RuntimeID
	}
	prompt := ""
	if len(q.QueuedPrompts) > 0 {
		prompt = q.QueuedPrompts[0].Text
	} else if q.Title != nil {
		prompt = *q.Title
	}
	model := ""
	if s.Model != nil {
		model = *s.Model
	}
	r := helperRequest(runtimeID, folderPath(&q), prompt, model, s.PermissionMode, s.Worktree)
	// Request cards or Always Approve chosen on the queued session is its own choice.
	if q.ClientPermission != nil && clientAnswered[runtimeID] {
		r.Levels = &wire.Levels{PermissionRequests: q.ClientPermission}
	}
	reuse := q
	reuse.QueuedPrompts = nil
	var err error
	if s.Effort != nil && *s.Effort != "" {
		id, value, why := d.helperEffort(runtimeID, *s.Effort)
		if why != "" {
			err = Invalid("%s", why)
		}
		r = withEffort(r, id, value)
	}
	if err == nil {
		_, err = d.startFor(r, startedBy{agent: q.StartedByAgent, owner: wire.SessionLabelOwnerAgent, queued: &reuse})
	}
	if pendingStartWait(err) || errors.Is(err, sessionadmission.ErrUnavailable) {
		return
	}
	if err != nil {
		_, why := errMessage(err)
		if a := d.Store.Agent(q.ID); a != nil && a.State == wire.AgentStateQueued {
			d.record(q.ID, runtimeNote("It could not start from the queue: "+why))
			d.change(q.ID, func(a *wire.Agent) {
				a.State, a.EndedReason = wire.AgentStateStopped, reason(wire.EndedReasonRuntimeError)
			})
		}
	}
}

// listHelpers is list_sessions with started_by me: its own, and every one below them.
func (d *Daemon) listHelpers(caller *wire.Agent) string {
	folder := folderPath(caller)
	d.countProject(folder)
	places := scopeTitle(folder) + " has " + d.helperPlaces(folder) + "."
	var mine []wire.Agent
	for _, a := range append(d.helpersIn(folder), d.helperQueue(folder)...) { //nolint:gocritic // rangeValCopy: the body passes the address of its own copy
		if d.Store.Agent(a.ID) == nil {
			continue
		}
		for _, s := range d.starters(&a) {
			if s == caller.ID {
				mine = append(mine, a)
				break
			}
		}
	}
	runtimes := d.runtimeChoices(helperRuntimeID(caller, nil))
	there := append(d.myPendingStarts(caller), d.listThere(caller.ID)...)
	there = append(there, d.startingLines(folder, caller.ID)...)
	if len(mine) == 0 && len(there) == 0 {
		return "You have not started any sessions that are still here. " + places + "\n" + runtimes
	}
	lines := []string{places}
	queue := d.helperQueue(folder)
	for _, a := range mine { //nolint:gocritic // rangeValCopy: the body passes the address of its own copy
		below := ""
		if a.StartedByAgent != nil && *a.StartedByAgent != caller.ID {
			below = ", started by " + d.holderName(*a.StartedByAgent)
		}
		lines = append(lines, "- "+string(a.ID)+": "+quotedTitle(a.Title)+below+" — "+helperStatus(&a, queue)+workRefsLine(&a)+waitingLine(&a, caller.ID))
	}
	return strings.Join(append(append(lines, there...), runtimes), "\n")
}

func helperStatus(a *wire.Agent, queue []wire.Agent) string {
	if r := a.ArchiveRequest; r != nil && r.Requested != nil {
		return "waiting for the person to approve archiving it"
	} else if r != nil && r.WhenTurnEnds != nil {
		return "to wait for archive approval when the turn ends"
	}
	said := ""
	if a.Report != nil {
		said = ": " + string(a.Report.Outcome) + " — " + a.Report.Message
	}
	switch a.State {
	case wire.AgentStateQueued:
		for i := range queue {
			if queue[i].ID == a.ID {
				return fmt.Sprintf("queued (position %d)", i+1)
			}
		}
		return "queued"
	case wire.AgentStateStarting:
		return "starting"
	case wire.AgentStateRunning:
		return "working"
	case wire.AgentStateWaitingOnUser:
		return "waiting on the person"
	case wire.AgentStateFinished:
		return "finished" + said
	case wire.AgentStateStopped:
		why := ""
		if s, ok := agentEndingSummary(a); ok {
			why = " (" + strings.ToLower(s) + ")"
		}
		return "stopped" + why + said
	case wire.AgentStateArchived:
		// Nothing to do for these.
	}
	return "archived"
}

// runtimeChoices is which runtimes an agent may name, as this host has them now.
func (d *Daemon) runtimeChoices(defaultRuntime string) string {
	var available, not []string
	for i := range catalog {
		rt := &catalog[i]
		if why := d.unavailableRuntime(rt); why != "" {
			not = append(not, rt.ID+" ("+strings.TrimPrefix(why, rt.Name+" ")+")")
		} else {
			available = append(available, rt.ID)
		}
	}
	lines := []string{"No runtime can take a new agent on this machine right now."}
	if len(available) > 0 {
		choice := "your own runtime, " + defaultRuntime
		if defaultRuntime == autoRuntimeID {
			choice = "Auto"
		}
		lines = []string{"Runtimes you can start agents on (" + choice + ", if you name none): " + strings.Join(available, ", ") + "."}
	}
	if len(not) > 0 {
		lines = append(lines, "Not available on this machine: "+strings.Join(not, ", ")+".")
	}
	return strings.Join(lines, "\n")
}

// startAutoHelper is start_session on Auto (#2658, FR-012): the levels in the shared words,
// none looser than the caller's own permission mode, which it takes when it names none.
func (d *Daemon) startAutoHelper(me *wire.Agent, args map[string]json.RawMessage, prompt, model string, refs []wire.SessionRefInput, priority *wire.SessionPriority) (string, error) {
	var own *wire.PermissionLevel
	if me.Levels != nil {
		own = me.Levels.Permission
	}
	if own == nil && me.Auto != nil {
		own = me.Auto.Levels.Permission
	}
	var mode *string
	if wanted := strings.TrimSpace(argString(args, "permission_mode")); wanted != "" {
		mode = &wanted
	} else if own != nil {
		w := permissionWord(*own)
		mode = &w
	}
	levels, _, _, _, err := fileLevels(autoRuntimeID, model, mode, "", "")
	if err != nil {
		return "", &Error{Code: CodeInvalidParams, Message: "Nothing was started: " + err.(*Error).Message}
	}
	// With no mode of the caller's to take, the helper plans: the least it may do.
	if levels.Permission == nil {
		p := wire.PermissionLevelPlan
		levels.Permission = &p
	}
	rank := levelRank[wire.AutoFieldPermission]
	if wanted := rank[string(*levels.Permission)]; own == nil && wanted > 0 || own != nil && wanted > rank[string(*own)] {
		ownWords := "your runtime's own mode"
		if own != nil {
			ownWords = permissionWord(*own)
		}
		return "", Invalid("Nothing was started: %s would let it do more without asking than you may (%s). Name no mode and it takes yours.",
			permissionWord(*levels.Permission), ownWords)
	}
	if d.helperUsesMachine(args) {
		r := helperRequest(autoRuntimeID, "", prompt, "", nil, nil)
		r.Priority = priority
		r.Levels = levels
		r.WorksOn = refs
		d.helperRequests(&r, me)
		return d.startOnMachine(me, args, r)
	}
	folder := folderPath(me)
	worktree, err := d.helperWorktree(argString(args, "worktree"), folder)
	if err != nil {
		code, msg := errMessage(err)
		return "", &Error{Code: code, Message: "Nothing was started: " + msg}
	}
	d.countProject(folder)
	if full, hold := d.helperHold(folder, priority); !d.hasProjectAdmission(folder) {
		// At the total an agent's start is refused, never queued (#8542).
		if full != "" {
			return "", &Error{Code: wire.FailureNotAllowed, Message: "Nothing was started: " + full}
		}
		if hold.reason != "" || len(d.helperQueue(folder)) > 0 {
			w := permissionWord(*levels.Permission)
			m := ""
			if levels.Model != nil {
				m = string(*levels.Model)
			}
			return d.queueHelper(me, prompt, autoRuntimeID, m, "", &w, worktree, refs, priority, hold)
		}
	}
	r := helperRequest(autoRuntimeID, folder, prompt, "", nil, worktree)
	r.Priority = priority
	r.Levels = levels
	r.WorksOn = refs
	id, err := d.startFor(r, startedBy{agent: &me.ID, owner: wire.SessionLabelOwnerAgent})
	if err != nil {
		code, msg := errMessage(err)
		return "", &Error{Code: code, Message: "Nothing was started: " + msg}
	}
	a := d.Store.Agent(id)
	if a == nil {
		return d.helperStartedNote(folder, id), nil
	}
	return fmt.Sprintf("Started %s (id %s) on Auto, which picked %s. %s now has %s.", quotedTitle(a.Title), id,
		runtimeName(a.RuntimeID), scopeTitle(folder), d.helperPlaces(folder)), nil
}

// helperRequests keeps a helper on Auto to Request cards unless its starter approves every
// request itself: Always Approve, the Approve for me cell on Cursor, Grok and OpenCode, answers
// shell commands too, which Approve for me on Claude still asks about.
func (d *Daemon) helperRequests(r *wire.StartRequest, starter *wire.Agent) {
	if r.RuntimeID != autoRuntimeID || starter != nil && d.approvesEverything(starter) {
		return
	}
	l := wire.Levels{}
	if r.Levels != nil {
		l = *r.Levels
	}
	l.PermissionRequests = requestCards
	r.Levels = &l
}

// inheritRequests gives a helper on its starter's own named runtime the starter's Always
// Approve (#7064), as inheritedMode gives it the starter's mode: without it, a helper of a
// starter that Settings answers for asks. The helper asks when the starter does, when its
// record is gone, when the start says how requests are answered, and when the mode is not the
// starter's now, so a plan mode named for it, or a starter made stricter while the start was
// queued, is never loosened.
func (d *Daemon) inheritRequests(r *wire.StartRequest, starter *wire.Agent) {
	if starter == nil || r.RuntimeID != starter.RuntimeID || !clientAnswered[r.RuntimeID] || r.Levels != nil {
		return
	}
	own := ""
	if m := inheritedMode(starter, starter.RuntimeID); m != nil {
		own = *m
	}
	if stringValue(r.StartOptions.Values["mode"]) != own || !d.agentAlwaysApproves(starter) {
		return
	}
	r.Levels = &wire.Levels{PermissionRequests: yesToAll}
}

// approvesEverything is an agent that runs every command without asking: in Bypass
// permissions, or answering its requests with Always Approve.
func (d *Daemon) approvesEverything(a *wire.Agent) bool {
	bypass := func(l *wire.Levels) bool {
		return l != nil && l.Permission != nil && *l.Permission == wire.PermissionLevelBypassPermissions
	}
	return bypass(a.Levels) || a.Auto != nil && bypass(&a.Auto.Levels) || d.agentAlwaysApproves(a)
}

// upperFirst is s with its first letter a capital, for the start of a sentence.
func upperFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// startWithinLimits is startFor for a start with no starting agent (Autopilot's lanes and leads):
// it checks the folder's helper limits and reserves the place under queueMu in one step, as
// startSession does, so a start_session landing between the check and the start cannot take the
// place (#8112). It returns the refusal as an error when the folder has no place.
func (d *Daemon) startWithinLimits(folder string, r wire.StartRequest) (wire.UUID, error) { //nolint:gocritic // hugeParam: the body takes the address of its own copy
	return d.startWithinLimitsBy(folder, &r, startedBy{owner: wire.SessionLabelOwnerAgent})
}

// startWithinLimitsBy is startWithinLimits for the start by (a lead's start through its target
// carries its reserved ID and target, #8108).
func (d *Daemon) startWithinLimitsBy(folder string, r *wire.StartRequest, by startedBy) (wire.UUID, error) {
	admitted := d.hasProjectAdmission(folder)
	if admitted {
		if why := d.admissionTotalRefusal(folder); why != "" {
			return "", Invalid("%s", why)
		}
	}
	scope := limitScope(folder)
	d.queueMu.Lock()
	if !admitted {
		if why := d.helperLimitRefusalLocked(folder, ""); why != "" {
			d.queueMu.Unlock()
			return "", Invalid("%s", why)
		}
	}
	if d.reservedHelpers == nil {
		d.reservedHelpers = map[string]int{}
	}
	d.reservedHelpers[scope]++
	d.queueMu.Unlock()
	defer func() {
		d.queueMu.Lock()
		d.reservedHelpers[scope]--
		d.queueMu.Unlock()
	}()
	return d.startFor(*r, by)
}

// admissionTotalRefusal is why the project's ledger has no place, as Reserve refuses one at the
// total (#8542); "" when it has one, or is not active yet (its Reserve decides then). A ledger
// that cannot be read gives no place.
func (d *Daemon) admissionTotalRefusal(folder string) string {
	answer, ok, err := d.admissionSnapshot(folder)
	switch {
	case err != nil:
		return "the project's places could not be read (" + sessionadmission.Why(err) + ")"
	case !ok:
		return ""
	case answer.Total >= answer.Limits.Total:
		return fmt.Sprintf("%s already has %d of %d sessions not yet archived (helpers.mostNotArchived)",
			scopeWords(folder), answer.Total, answer.Limits.Total)
	}
	return ""
}
