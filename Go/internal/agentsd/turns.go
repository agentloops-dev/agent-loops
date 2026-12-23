package agentsd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/acp"
	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/redact"
	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/safe"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// live is an agent with a runtime behind it: its session, its queue of prompts, and the
// cards it is waiting on.
type live struct {
	d       *Daemon
	id      wire.UUID
	mu      sync.Mutex
	session *acp.Session
	running bool
	pending map[wire.UUID]*pendingPermission
	// elicitations is the forms it is waiting on (elicitations.go).
	elicitations map[wire.UUID]*pendingElicitation
	// completedEarly is the runtime's own ids of forms it took down before the daemon held
	// them (#6832): elicitation/complete can pass the elicitation/create it follows. At most
	// completedEarlyMost, the oldest dropped first.
	completedEarly []string
	stop           context.CancelFunc
	// turnDone is closed when the turn in flight is stopped or ends.
	turnDone <-chan struct{}
	// inTurn is whether a turn is in flight: a form is asked only in one.
	inTurn bool
	// stopEarly is a stop that came after kick and before the turn began (#3621): turn
	// ends that turn stopped instead of clearing it.
	stopEarly bool
	// kicks counts kick calls, and kicksAtEnd is kicks when the last turn began to end: a
	// kick between a turn's end and the run loop's return found it running, so the loop
	// goes on for it rather than leave its message in the queue (#4907).
	kicks, kicksAtEnd int
	// onHeld is called when the run loop has decided to hold what is queued and has not
	// returned yet; only a test sets it, before it kicks (#6989).
	onHeld func()
	// prompting is whether the turn's words are with the runtime; a stop before then is
	// kept in stopped, and the turn ends there instead of sending them.
	prompting, stopped bool
	// turnSeq counts turns, so a cancel sent again is only for the turn it was meant for.
	turnSeq int
	// changesKept is the turnSeq of the last turn whose changes were kept (keepTurnChanges):
	// from then on that turn changes no file, though inTurn is true until it returns, after
	// its record says it ended (#6274).
	changesKept int
	// reported is whether this turn said how it went itself (a wait on agents), so its
	// ending keeps that rather than one worked out from its last words.
	reported bool
	// showedFile is whether this turn called show_file (#1802): ending 2, which no
	// archive_session puts away unseen.
	showedFile bool
	// heldBlock is the open wait on agents a turn not the person's began over (#3173): a
	// message from another agent does not end it, so the turn's end puts it back.
	heldBlock *wire.WorkReport
	// messageText is the text of the agent's last message this turn, for its report.
	lastMessageID string
	lastMessage   strings.Builder
	// held is the end of the last message chunk, held back for the next (chunkseam.go),
	// and heldID its message.
	held   string
	heldID *string
	// toolCalls is the tool calls recorded, by id, so a card waits for the call it names:
	// the SDK hands a request over on a goroutine of its own, ahead of the notifications
	// that came before it on the wire.
	toolCalls     map[string]bool
	documentEdits map[string][]wire.ToolCallLocation
	seen          *sync.Cond
	// filing is the open tool calls that file a forge issue, by id (lineagefiled.go): the
	// issue's address comes in a later update than the command. The value is the repository
	// an fj call files on, none for the others.
	filing map[string]forgeRepo
	// evidence is what this turn's commands printed and what it replied, for a sandbox
	// that could not start (sandboxfailure.go).
	evidence turnEvidence
	// failure is the turn's typed failure and rateLimit the latest plan window the
	// runtime reported (limits.go); lastSent the turn's prompt, sent again after a rate
	// limit as resend, which is not recorded twice; rateLimitStreak and rateLimitAttempts
	// this chat's rate limits; stops counts the person's stops, which end a retry's wait.
	failure *sessionFailure
	// endedMessage is what the runtime's error said, for the agent's endedMessage when
	// this turn ends with runtimeError (#8308); end takes it.
	endedMessage      string
	rateLimit         *wire.RateLimitInfo
	lastSent          *wire.QueuedPrompt
	resend            wire.UUID
	rateLimitStreak   []time.Time
	rateLimitAttempts int
	stops             int
	// stopCame is a stop of the turn in flight, or of the last one: a permission asked
	// after it is answered at once, with no card (#9724). A new turn clears it.
	stopCame bool
	// briefDue is whether the next prompt carries the brief (brief.go): a new conversation
	// on a runtime that takes no system prompt.
	briefDue bool
	// tools is the turn's tool calls in flight, for Agent.RunningTool (runningtool.go).
	tools toolsInFlight
	// denied is the title of the tool call the person last refused on a card this turn,
	// until the agent says or calls something after it (#3722).
	denied string
	// lastUpdate is when the runtime last sent a session/update (opencoderefusal.go).
	lastUpdate atomic.Int64
	// firstOutput is what this live knows of the first output of an allowance
	// replacement's first prompt (allowancehandoff.go, #8037): firstOutputUnknown until
	// it looks, then seen, or none to look for.
	firstOutput atomic.Int32
	// noticeTurn is the prompt entry of a turn that told parent notices (#7538), until the
	// runtime answers it.
	noticeTurn atomic.Pointer[wire.UUID]
	// unprompted is whether the turn in flight is the runtime's own, begun with no prompt
	// (unprompted.go, #4323), and quiet the timer that ends it when nothing more comes.
	unprompted      bool
	quiet           *time.Timer
	quietGeneration uint64 // identifies the current timer, even within the same turn
	quietWork       int    // turn starts and runtime updates still being recorded
	// answered is whether the prompt in flight has had its answer, while its turn still
	// ends; late is work the runtime began in that gap, a cycle of its own that begins
	// once the turn has ended (#4568), and latePrefix the last words it came after.
	answered, late bool
	latePrefix     string
	// warm is what its runtime started with, and pool its place in the warm pool
	// (warmpool.go, #4044).
	warm warmStart
	pool warmLive
}

type pendingPermission struct {
	req           wire.PermissionRequest
	answer        chan string
	requirePerson bool
	// by is the session that answered it with answer_permission (#5440); nil for the
	// person. taken is set by the first answer, so a second one never names itself.
	by    *permissionAnswerer
	taken bool
}

// permissionAnswerer is the session that answered a helper's card (#5440).
type permissionAnswerer struct {
	agent wire.UUID
	title string
}

// noteShown is show_file's mark on the turn in flight (#1802).
func (l *live) noteShown() {
	l.mu.Lock()
	l.showedFile = true
	l.mu.Unlock()
}

func (d *Daemon) live(id wire.UUID) *live {
	d.mu.Lock()
	defer d.mu.Unlock()
	l := d.lives[id]
	if l == nil {
		l = &live{d: d, id: id, pending: map[wire.UUID]*pendingPermission{}, elicitations: map[wire.UUID]*pendingElicitation{},
			toolCalls: map[string]bool{}}
		l.seen = sync.NewCond(&l.mu)
		d.lives[id] = l
	}
	return l
}

func now() wire.Date { return wire.DateOf(nowFunc()) }

// record appends an entry to an agent's transcript and tells the clients showing it.
func (d *Daemon) record(id wire.UUID, kind wire.TranscriptEntryKind) { //nolint:gocritic // hugeParam: the body takes the address of its own copy
	d.recordFrom(id, &kind, nil)
}

// recordFrom is record with the agent that sent the words, for a message between agents.
func (d *Daemon) recordFrom(id wire.UUID, kind *wire.TranscriptEntryKind, sender *wire.MessageSender) {
	d.recordEntry(id, store.NewUUID(), kind, sender)
}

// recordEntry is record with the entry's id chosen first, for one named before it is
// written: a notice's need is its entry, so a tap on its banner goes to its line (#2860).
func (d *Daemon) recordEntry(id, entryID wire.UUID, kind *wire.TranscriptEntryKind, sender *wire.MessageSender) {
	if kind.AgentMessage != nil {
		d.stampReply(id, kind.AgentMessage)
	}
	e := wire.TranscriptEntry{ID: entryID, At: now(), Kind: *kind, Sender: sender}
	n, e, err := d.Store.AppendOne(id, e)
	if err != nil {
		log.Printf("agent %s: could not record an entry: %v", id, err)
		d.tellRefused(id, err)
		if !errors.Is(err, store.ErrHeld) {
			return
		}
	} else {
		d.refusalsOver()
	}
	d.tellEntry(id, e, n)
	// Where the turn's time went (#852), banked when it ends.
	if _, ok := timeMarkOf(&e); ok {
		if a := d.Store.Agent(id); a != nil {
			d.noteTime(e, id, a.RuntimeID)
		}
	}
	// A turn starting or ending can earn the first agent or five at once (#984).
	if kind.StateChanged != nil {
		d.checkAchievementsSoon()
	}
}

func notice(severity, title, detail string) wire.TranscriptEntryKind {
	n := wire.SessionNotice{Severity: severity, Title: title}
	if detail != "" {
		n.Detail = &detail
	}
	return wire.TranscriptEntryKind{Notice: &wire.TranscriptEntryKindNotice{Value: n}}
}

func stateChanged(s wire.AgentState, reason *wire.EndedReason) wire.TranscriptEntryKind {
	return wire.TranscriptEntryKind{StateChanged: &wire.TranscriptEntryKindStateChanged{Value: s, Reason: reason}}
}

// change saves an agent's record, moved on to now, and tells every client and its folder.
func (d *Daemon) change(id wire.UUID, edit func(a *wire.Agent)) *wire.Agent {
	return d.changeAgent(id, true, edit)
}

// changeFromArchive is change for the one edit that may take an agent out of the archive:
// an unarchive (#1611, #8388).
func (d *Daemon) changeFromArchive(id wire.UUID, edit func(a *wire.Agent)) *wire.Agent {
	return d.writeChange(id, true, true, edit)
}

// changeAgent is change; with moveOn false, the record keeps its last activity, so a mark
// does not move the session up its list.
func (d *Daemon) changeAgent(id wire.UUID, moveOn bool, edit func(a *wire.Agent)) *wire.Agent {
	return d.writeChange(id, moveOn, false, edit)
}

// writeChange is changeAgent; with mayUnarchive, the edit may take the agent out of the
// archive (changeFromArchive).
func (d *Daemon) writeChange(id wire.UUID, moveOn, mayUnarchive bool, edit func(a *wire.Agent)) *wire.Agent {
	a, err := d.editAgentRecord(id, moveOn, mayUnarchive, func(a *wire.Agent) (bool, error) {
		edit(a)
		return true, nil
	})
	if err != nil {
		return nil
	}
	return a
}

// editAgentRecord runs a conditional edit in the same order as ordinary session writes.
func (d *Daemon) editAgentRecord(id wire.UUID, moveOn, mayUnarchive bool, edit func(*wire.Agent) (bool, error)) (*wire.Agent, error) {
	// agentMu covers only the read, the edit and the save; the tell lock keeps this
	// agent's tells in the order of its saves (agenttell.go, #4509).
	unlockTell := d.lockAgentTell(id)
	defer unlockTell()
	a, before, changed, err := d.saveChange(id, moveOn, mayUnarchive, edit)
	if err != nil || !changed {
		return a, err
	}
	if told := d.changeTold; told != nil {
		told(*a)
	}
	d.noteLineage(&before, *a)
	d.tellChanged(*a, &before)
	d.folderChanged(folderPath(a))
	// A folder quiet after working says folder.idle (#1368).
	if before.State != a.State {
		folder := folderPath(a)
		d.goJob("folder idle", func() { d.watchForIdle(folder) })
	}
	// Every place a need begins or ends moves the record (DaemonCore.move's reconsider).
	d.goJob("reconsider", d.reconsider)
	return a, nil
}

// saveChange is changeAgent's part under agentMu: the record after the edit, saved, and
// the record before it; nil when there is no such agent, the save failed, or the edit would
// take an archived agent out of the archive without mayUnarchive.
func (d *Daemon) saveChange(id wire.UUID, moveOn, mayUnarchive bool, edit func(a *wire.Agent) (bool, error)) (*wire.Agent, wire.Agent, bool, error) {
	d.agentMu.Lock()
	defer d.agentMu.Unlock()
	a := d.Store.Agent(id)
	if a == nil {
		return nil, wire.Agent{}, false, noSuchAgent()
	}
	before := *a
	changed, err := edit(a)
	if err != nil || !changed {
		return &before, before, false, err
	}
	// An edit that set a state from what it saw before the archive (a turn's ending, a
	// stop) would bring the session back, as Save clears ArchivedAt (#6619): it is dropped.
	if before.State == wire.AgentStateArchived && a.State != wire.AgentStateArchived && !mayUnarchive {
		log.Printf("agent %s: kept archived; a change to %s came after the archive", id, a.State)
		return nil, before, false, Invalid("The session is archived.")
	}
	if moveOn {
		a.LastActivityAt = now()
	}
	if err := d.Store.Save(*a); err != nil {
		log.Printf("agent %s: %v", id, err)
		return nil, before, false, &Error{Code: wire.FailureCouldNotSave, Message: "The session could not be saved: " + err.Error()}
	}
	return a, before, true, nil
}

func reason(r wire.EndedReason) *wire.EndedReason { return &r }

// start makes an agent and queues its first turn.
func (d *Daemon) start(r *wire.StartRequest) (wire.UUID, error) {
	return d.startFor(*r, startedBy{owner: wire.SessionLabelOwnerPerson})
}

// startAs is start for a person's call: agent.started names them (#1751).
func (d *Daemon) startAs(r *wire.StartRequest, actor *wire.AuditActor) (wire.UUID, error) {
	return d.startFor(*r, startedBy{owner: wire.SessionLabelOwnerPerson, actor: actor})
}

// startedBy is who a start is for: an agent that started it (a helper), the owner its
// work refs are given, and the queued record it takes the place of.
type startedBy struct {
	agent    *wire.UUID
	owner    wire.SessionLabelOwner
	queued   *wire.Agent
	pending  *pendingAdmissionStart
	replaces *wire.Agent
	// actor is the person whose call started it, when one did (#1751).
	actor *wire.AuditActor
	// identity records the reservation for a start sent by the control plane.
	identity *reservedStartIdentity
}

type reservedStartIdentity struct {
	id         *wire.UUID
	projectRun *projectRunStart
}

func (by startedBy) reservedID() *wire.UUID {
	if by.identity == nil {
		return nil
	}
	return by.identity.id
}

func (by startedBy) projectRun() *projectRunStart {
	if by.identity == nil {
		return nil
	}
	return by.identity.projectRun
}

func (d *Daemon) startFor(r wire.StartRequest, by startedBy) (wire.UUID, error) { //nolint:gocritic // hugeParam: the function is used as a value of this type
	return d.startForWorkflow(r, by, nil)
}

func (d *Daemon) startForWorkflow(r wire.StartRequest, by startedBy, workflow *string) (wire.UUID, error) { //nolint:gocritic // hugeParam: the body takes the address of its own copy
	original := r

	// The same start sent again (a window retrying) is the agent it made.
	if by.replaces == nil {
		if id, ok := d.agentOfStartRequest(r.RequestID); ok {
			return id, nil
		}
	}
	// A helper takes its starter's request answers before Auto picks a runtime (#2658).
	// A session started from another machine already carries those answers (#2887): the
	// starter is not on this machine, and a miss on Auto would force Request cards over
	// what was sent (#8965).
	if by.agent != nil && by.replaces == nil && r.StartedFrom == nil {
		starter := d.Store.Agent(*by.agent)
		d.helperRequests(&r, starter)
		d.inheritRequests(&r, starter)
	}
	pick, client, levelsNote, err := d.resolveLevels(&r, by)
	if err != nil {
		return "", err
	}
	// The organisation's policy first (#998): its refusal says why, in its own words.
	policyNote, client, err := d.policyStart(&r, by, client)
	if err != nil {
		return "", err
	}
	policyNote = strings.TrimSpace(levelsNote + " " + policyNote)
	if err := d.startRefusal(); err != nil {
		return "", err
	}
	rt := runtimeByID(r.RuntimeID)
	if rt == nil {
		return "", &Error{Code: CodeRuntimeNotFound, Message: "no runtime " + r.RuntimeID}
	}
	path := store.FolderPath(r.Cwd)
	if !isDir(path) {
		return "", &Error{Code: CodeFolderGone, Message: path + " is not there any more."}
	}
	policyNote, err = d.startAccount(&r, by, rt, policyNote)
	if err != nil {
		return "", err
	}
	return d.materializeStart(r, original, by, pick, client, policyNote, path, workflow)
}

func (d *Daemon) materializeStart(r, original wire.StartRequest, by startedBy, pick *wire.AutoPick, //nolint:gocritic // hugeParam: the body takes the address of its own copy
	client *wire.ClientPermissionMode, policyNote, path string, workflow *string) (wire.UUID, error) {
	edit := wire.SetRefsRequest{Add: r.WorksOn}
	if len(edit.Add) == 0 && by.agent == nil && by.owner == wire.SessionLabelOwnerPerson {
		edit.Add = d.promptChargeRefs(r.Prompt)
	}
	add, remove, err := refChanges(&edit)
	if err != nil {
		return "", err
	}
	if r.DraftID != nil {
		d.closeDraft(*r.DraftID)
	}
	options := d.startOptionValues(&r, by)
	var wt *wire.AgentWorktree
	if r.Worktree != nil {
		wt, path, err = d.prepareWorktree(path, *r.Worktree, r.Prompt)
		if err != nil {
			return "", err
		}
	}
	saved := false
	defer func() {
		if !saved && wt != nil {
			undoWorktree(*r.Worktree, wt)
		}
	}()
	t := now()
	a := d.newStartedAgent(&r, by, path, options, pick, client, t)
	a.StartedByWorkflow = workflow
	projectRun := by.projectRun()
	if by.pending != nil && by.pending.ProjectRun != nil {
		projectRun = by.pending.ProjectRun
	}
	if projectRun != nil {
		a.StartedByWorkflow = &projectRun.Workflow
		a.StartedByRun = &projectRun.LocalID
		a.ProjectRunReceipts = map[string]wire.ProjectDeliveryScope{projectRun.ID: projectRun.Scope}
	}
	a.Worktree = wt
	// An attached owned document is checked out in the final folder before the session
	// is saved (#7995); the Brief names it once it is there.
	if r.Attachments, _, err = d.attachAgentDocuments(context.Background(), &a, r.Attachments); err != nil {
		return "", err
	}
	if by.replaces != nil {
		prepareAllowanceSuccessor(&a, by.replaces, &r)
	}
	if err := d.prepareStartedRefs(&a, by, &edit, add, remove); err != nil {
		return "", err
	}
	pending := d.identifyAdmissionStart(&a, &original, by)
	id, admitted, err := d.saveAdmittedStart(&a, r, pending, by, t)
	if err != nil {
		if admitted && by.replaces == nil && pendingStartWait(err) && by.pending == nil && by.queued == nil {
			// As written with why it waits (#8343).
			if kept := d.findAdmissionStart(pending.ID); kept != nil {
				pending = *kept
			}
			d.tellChanged(pending.compatibilityRow(), nil)
			return a.ID, nil
		}
		return "", err
	}
	if id != "" {
		return id, nil
	}
	saved = true
	d.actedOn(a.ID, by.actor)
	d.noteLineage(nil, a)
	d.tellChanged(a, nil)
	d.folderChanged(folderPath(&a))
	d.recordStartNotes(a.ID, &r, wt, pick, policyNote)
	if r.Purpose == nil {
		d.goJob("starting point", func() { d.takeStartingPoint(a.ID, path) })
	}
	if admitted || by.replaces != nil {
		d.live(a.ID).kick()
		return a.ID, nil
	}
	return a.ID, d.enqueue(a.ID, firstPrompt(&r, t), false)
}

func firstPrompt(r *wire.StartRequest, at wire.Date) wire.QueuedPrompt {
	attachments := r.Attachments
	if attachments == nil {
		attachments = []wire.Attachment{}
	}
	return wire.QueuedPrompt{ID: store.NewUUID(), Text: r.Prompt, Attachments: attachments,
		QueuedAt: at, From: wire.PromptOriginPerson, Preface: startVoicePreface(r.Voice)}
}

// prepareStartedRefs sets the refs before admission and the new session's durable save.
func (d *Daemon) prepareStartedRefs(a *wire.Agent, by startedBy, edit *wire.SetRefsRequest,
	add map[wire.SessionRefKey]wire.SessionRefInput, remove map[wire.SessionRefKey]bool) error {
	if a.Purpose != nil {
		return nil
	}
	migrateRefLabels(a, nil, nil)
	_, err := applyRefChanges(a, *edit, by.owner, add, remove)
	return err
}

// startAccount sets the account the start runs on, and checks that it may run there. It
// returns policyNote with a line added when the runtime's default account was taken.
func (d *Daemon) startAccount(r *wire.StartRequest, by startedBy, rt *runtimeDef, policyNote string) (string, error) {
	// An added account has its own sign-in (#840): the host's is not wanted for it.
	// "default" names the runtime's own sign-in (#999).
	ownNamed := r.AccountID != nil && *r.AccountID == ownSignIn
	if r.AccountID != nil && (*r.AccountID == "" || ownNamed) {
		r.AccountID = nil
	}
	// A helper on its starter's runtime uses its starter's account, where the policy lets it.
	if r.AccountID == nil && by.agent != nil {
		if id := d.starterAccountFor(r.RuntimeID, *by.agent); id != nil {
			r.AccountID = id
		}
	}
	// A session that names no account takes the runtime's default (#999, FR-016); a helper
	// or a workflow says so in its chat.
	if r.AccountID == nil && !ownNamed {
		if def := d.defaultAccount(r.RuntimeID); def != nil {
			r.AccountID = &def.ID
			if by.agent != nil || by.owner != wire.SessionLabelOwnerPerson {
				policyNote = strings.TrimSpace(policyNote + " It runs on " + def.Name + ", " + rt.Name + "'s default account.")
			}
		}
	}
	var account *wire.AccountProfile
	if r.AccountID != nil {
		if account = d.accountProfile(r.RuntimeID, *r.AccountID); account == nil {
			return policyNote, Invalid("%s has no such account. It may have been removed.", rt.Name)
		}
	}
	// The organisation's policy may require the org path (#999, FR-015).
	if err := d.accountRefusal(r.RuntimeID, account); err != nil {
		return policyNote, err
	}
	// A server with no sign-in for the runtime starts the agent all the same: its first turn
	// waits and the first sign-in card shows (holdsForSignIn, #7609). Refused here, there was
	// no agent to show the card on, and only a Mac that could lend got past it.
	return policyNote, nil
}

// starterAccountFor is the starter's account, for a helper on its starter's runtime,
// when the policy lets the helper use it; else nil.
func (d *Daemon) starterAccountFor(runtimeID string, starter wire.UUID) *string {
	c := d.Store.Agent(starter)
	if c == nil || c.RuntimeID != runtimeID || c.AccountID == nil {
		return nil
	}
	if p := d.accountProfile(c.RuntimeID, *c.AccountID); p != nil && reachRefusal(d.orgPolicy(), runtimeID, p, nil) == nil {
		return c.AccountID
	}
	return nil
}

// agentOfStartRequest is the agent an earlier start with the same request id made.
func (d *Daemon) agentOfStartRequest(requestID *wire.UUID) (wire.UUID, bool) {
	if requestID == nil {
		return "", false
	}
	list := d.Store.Agents()
	for i := range list {
		a := &list[i]
		if a.StartRequestID != nil && strings.EqualFold(string(*a.StartRequestID), string(*requestID)) {
			return a.ID, true
		}
	}
	return "", false
}

// startOptionValues is the start's options, with none left nil, and with Codex's mode
// set by the sandbox choice in force.
func (d *Daemon) startOptionValues(r *wire.StartRequest, by startedBy) wire.StartOptions {
	values := r.StartOptions.Values
	if values == nil {
		values = map[string]wire.JSONValue{}
	}
	extra := r.StartOptions.ExtraArguments
	if extra == nil {
		extra = []string{}
	}
	// Codex's sandbox is its mode, so the choice in force picks the mode it starts in.
	choice, _ := d.resolveSandbox(r.RuntimeID, r.Sandbox, by.agent)
	if mode, ok := codexStartMode(r.RuntimeID, choice, stringValue(values["mode"])); ok {
		values = maps.Clone(values)
		values["mode"], _ = json.Marshal(mode)
	}
	return wire.StartOptions{Values: values, ExtraArguments: extra}
}

// newStartedAgent is the record of the agent the start makes, not saved yet. An agent out
// of the queue keeps its id, title and priority.
func (d *Daemon) newStartedAgent(r *wire.StartRequest, by startedBy, path string, options wire.StartOptions,
	pick *wire.AutoPick, client *wire.ClientPermissionMode, t wire.Date) wire.Agent {
	title := titleFrom(r.Prompt)
	a := wire.Agent{
		ID: store.NewUUID(), RuntimeID: r.RuntimeID, Cwd: store.FolderURL(path), State: wire.AgentStateStarting,
		StartOptions:      options,
		AdvertisedOptions: []wire.ConfigOption{}, AvailableCommands: []wire.SlashCommand{},
		CreatedAt: t, LastActivityAt: t, MadeInRoot: &d.Store.RootID, StartRequestID: r.RequestID,
		StartedByAgent: by.agent, SandboxOverride: r.Sandbox, AutopilotLane: r.AutopilotLane, AccountID: r.AccountID,
		Auto: pick, ClientPermission: client, PrioritySet: r.Priority,
	}
	if id := by.reservedID(); id != nil {
		a.ID = *id
	}
	// Start from what was asked for, or Auto's pick: OpenCode's Ask and Approve for me cells
	// set the same native options, and without this the first match would always win (#6822).
	requested := r.Levels
	if pick != nil {
		requested = &pick.Levels
	}
	if requested != nil {
		levels := *requested
		a.Levels = &levels
	}
	a.Levels = d.matchLevels(&a)
	if q := by.queued; q != nil {
		// Out of the queue, the same agent: its id, its title, when it was asked for and the
		// priority set on it (#5847).
		a.ID, a.CreatedAt, a.Title = q.ID, q.CreatedAt, q.Title
		a.PrioritySet, a.Priority, a.PrioritySource = q.PrioritySet, q.Priority, q.PrioritySource
		a.WorksOn, a.RefsRevision, a.UnresolvedRefs = q.WorksOn, q.RefsRevision, q.UnresolvedRefs
		a.LegacyRefScope, a.RemovedWorkRefs = q.LegacyRefScope, q.RemovedWorkRefs
		a.Parent, a.ParentNotices = q.Parent, q.ParentNotices
	}
	if title != "" && a.Title == nil {
		a.Title = &title
	}
	return a
}

// recordStartNotes puts the start's notes in the new chat: what Auto chose, where it was
// started from, its worktree, Auto's pick and the policy's note.
func (d *Daemon) recordStartNotes(id wire.UUID, r *wire.StartRequest, wt *wire.AgentWorktree, pick *wire.AutoPick, policyNote string) {
	// Auto picked this machine (#5375): the line the control plane made is the chat's first.
	if r.AutoChose != nil && strings.TrimSpace(*r.AutoChose) != "" {
		d.record(id, runtimeNote(strings.TrimSpace(*r.AutoChose)))
	}
	if r.StartedFrom != nil {
		d.record(id, runtimeNote(startedFromNote(r.StartedFrom)))
	}
	if wt != nil {
		d.record(id, runtimeNote(worktreeNote(*wt)))
	}
	if pick != nil {
		d.record(id, runtimeNote(autoNote(pick)))
	}
	if policyNote != "" {
		d.record(id, runtimeNote(policyNote))
	}
}

// startVoicePreface is the preface of a start from voice mode (#2375), or nil.
func startVoicePreface(voice *bool) *string {
	if voice != nil && *voice {
		p := voicePreface
		return &p
	}
	return nil
}

func titleFrom(prompt string) string {
	t := strings.TrimSpace(strings.SplitN(strings.TrimSpace(prompt), "\n", 2)[0])
	if r := []rune(t); len(r) > 60 {
		t = string(r[:60]) + "…"
	}
	return t
}

// enqueue keeps the words on the agent's record (QueuedPrompt), first or last, and sends
// what is queued once the agent is free (DaemonCore.enqueue). The queue is the daemon's,
// never the runtime's, and outlives a restart.
func (d *Daemon) enqueue(id wire.UUID, q wire.QueuedPrompt, first bool) error { //nolint:gocritic // hugeParam: the body changes its own copy
	if q.Attachments == nil {
		q.Attachments = []wire.Attachment{}
	}
	q = d.withViewContext(id, q)
	var refused error
	a := d.change(id, func(a *wire.Agent) {
		if refused = handoffRefusal(a); refused != nil {
			return
		}
		if first {
			a.QueuedPrompts = append([]wire.QueuedPrompt{q}, a.QueuedPrompts...)
		} else {
			a.QueuedPrompts = append(append([]wire.QueuedPrompt{}, a.QueuedPrompts...), q)
		}
		if q.From == wire.PromptOriginPerson {
			a.Report, a.OutcomeAsked = nil, nil
		}
		// Any message goes now, so the chat no longer waits for its allowance (#1859).
		a.ContinueWhenBack = nil
	})
	if a == nil {
		return &Error{Code: CodeNoSuchAgent, Message: "That agent is not here."}
	}
	if refused != nil {
		return refused
	}
	d.live(id).kick()
	return nil
}

// hasTurn is whether something in the agent's queue may go now.
func hasTurn(a *wire.Agent) bool {
	return len(a.QueuedPrompts) > 0
}

// kick starts the agent's turns unless they are running, or the host is going.
func (l *live) kick() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.kicks++
	if !l.running {
		l.stopEarly = false
		l.running = l.d.goAfterTurn("agent "+string(l.id), l.run)
	}
}

// nextTurn is QueuedPrompt.nextTurn and merging: the run of the person's prompts at the
// head goes as one (#346), since what was typed later so often corrects what came first;
// anything else goes alone.
func nextTurn(queue []wire.QueuedPrompt) (wire.QueuedPrompt, []wire.QueuedPrompt, bool) {
	if len(queue) == 0 {
		return wire.QueuedPrompt{}, queue, false
	}
	n := 1
	if queue[0].From == wire.PromptOriginPerson {
		for n < len(queue) && queue[n].From == wire.PromptOriginPerson {
			n++
		}
	}
	merged := queue[0]
	var texts, prefaces []string
	merged.Attachments = []wire.Attachment{}
	for _, q := range queue[:n] {
		texts = append(texts, q.Text)
		if q.Preface != nil {
			prefaces = append(prefaces, *q.Preface)
		}
		merged.Attachments = append(merged.Attachments, q.Attachments...)
	}
	merged.Text = strings.Join(texts, "\n\n")
	merged.Preface = nil
	if len(prefaces) > 0 {
		p := strings.Join(prefaces, "\n\n")
		merged.Preface = &p
	}
	return merged, append([]wire.QueuedPrompt(nil), queue[n:]...), true
}

// blocks is QueuedPrompt.blocks: the words, then what is attached.
func blocks(q *wire.QueuedPrompt) []wire.ContentBlock {
	out := make([]wire.ContentBlock, 0, 1+len(q.Attachments))
	out = append(out, textBlock(q.Text))
	for _, a := range q.Attachments {
		out = append(out, a.Block)
	}
	return out
}

func textBlock(text string) wire.ContentBlock {
	return wire.ContentBlock{Type: "text", Text: &text}
}

// run sends what is queued, one turn at a time, until the queue is empty or a turn was
// stopped: a stop leaves the queue where it is (drainQueue).
func (l *live) run() {
	defer func() {
		a := l.d.Store.Agent(l.id)
		if handoffStatus(a) == wire.AllowanceHandoffStatusPending {
			l.d.startAllowanceHandoff(l.id)
		} else if a != nil && a.ContinueWhenBack != nil {
			l.d.armContinue(l.id, *a.ContinueWhenBack)
		}
	}()
	// A wait that cleared or came due in a turn could not resume it then (#3173).
	defer l.d.resumeIfCleared(l.id)
	// The runtime left goes to the warm pool, which may release it (#4044).
	defer l.d.warmSoon(l)
	// Work the runtime began as the last turn ended is a turn of its own (#4568).
	defer l.beginLate()
	for {
		l.mu.Lock()
		a := l.d.Store.Agent(l.id)
		// A queued record's words wait for its place: only startQueued takes it out of the
		// queue, on the runtime Auto picks then (#4380). A day rolling over or a message
		// kicks it too. While it moves to another machine, what is queued waits too (#8166):
		// endMove kicks it again when it stays here.
		if a == nil || a.State == wire.AgentStateQueued || l.d.allowanceDispatchBlocked(a) || !hasTurn(a) || l.d.isMoving(l.id) {
			l.running = false
			l.mu.Unlock()
			return
		}
		kicks := l.kicks
		l.mu.Unlock()
		// What is queued waits while the organisation's policy refuses the turn (#998),
		// and while the agent or the day is at its limit.
		// And while this server has no sign-in for the runtime (#7609).
		if l.d.holdsForPolicy(l) || l.d.holdsForLimit(l.id) || l.d.holdsForSignIn(l.id) {
			if l.onHeld != nil {
				l.onHeld()
			}
			l.mu.Lock()
			if l.kicks != kicks {
				// Released as it was held (a limit raised, a day rolled over): that kick found
				// it running, so the loop looks again rather than leave the queue (#6989).
				l.mu.Unlock()
				continue
			}
			l.running = false
			l.mu.Unlock()
			return
		}
		drain := false
		if v := safe.Catch("turn of "+string(l.id), func() { drain = l.turn() }); v != nil {
			// The turn's own defers ran; end it so the window does not wait on it.
			l.d.record(l.id, notice("error", "The machine hit a bug", fmt.Sprint(v)))
			l.d.end(l, wire.AgentStateStopped, wire.EndedReasonRuntimeError)
		}
		if !drain {
			l.mu.Lock()
			if l.kicks != l.kicksAtEnd {
				// Something was queued as the turn ended: it is looked at again, held or sent,
				// once for each such kick (a turn that returns before it ends sets no new mark).
				l.kicksAtEnd = l.kicks
				l.mu.Unlock()
				continue
			}
			l.running = false
			l.mu.Unlock()
			return
		}
	}
}

// turn starts the runtime if it has none, then takes the next turn's words off the queue
// and sends them: a runtime that will not start leaves them where they were. It is true
// when what is queued behind may go next.
func (l *live) turn() bool {
	d := l.d
	a := d.Store.Agent(l.id)
	if a == nil {
		return false
	}
	ctx, cancel := context.WithCancel(d.ctx)
	noSession, early := l.resetForTurn(cancel)
	defer cancel()
	l.mu.Lock()
	l.turnDone = ctx.Done()
	l.mu.Unlock()
	// Stopped before the turn began: it ends cancelled, as a stop while it got ready.
	if early {
		cancel()
	}
	defer func() {
		l.mu.Lock()
		l.inTurn, l.prompting = false, false
		l.mu.Unlock()
	}()
	// No turn starts once the host is going (#3828). The run loop can come back here after
	// stopAll looked, with a stop it never saw: the queue waits for the next start.
	if d.going() {
		return false
	}

	if !hasTurn(a) || a.State == wire.AgentStateArchived || a.State == wire.AgentStateQueued {
		return false
	}
	release, ok := l.claimTurn(a)
	if !ok {
		return false
	}
	defer release()
	// A runtime kept warm since a start that differs from this one's is not reused (#4044).
	if !noSession && !d.warmFits(ctx, l, a) {
		noSession = true
	}
	if noSession && !l.open(ctx, a, false) {
		return false
	}
	if !l.markTurnWorker(a) {
		return false
	}
	q, notices, taken := l.takeTurnWords()
	if !taken {
		return false
	}
	bs, from, branch, turnEntry := l.recordTurnPrompt(a, q, notices.entry)
	// The folder as the turn begins, for Undo These Changes (#3437); its end is the second.
	snap := d.snapshotTurn(l.id, turnEntry)
	defer l.keepTurnChanges(snap)
	l.clearForTurn(from)
	// Archived or stopped while it got ready (#1611): its context is gone, and the state
	// is left as the stop wrote it.
	if ctx.Err() != nil {
		d.end(l, wire.AgentStateStopped, wire.EndedReasonCancelled)
		return false
	}
	l.forgetTools()
	if hook := d.turnGoesRunning; hook != nil {
		hook(l.id)
	}
	// Running since the take (#8161); said here, after the prompt, as before.
	d.saidState(l.id, wire.AgentStateRunning, notices.moved, notices.started)
	// Archived after the turn read it, before halt ended its context (#8388): the archive
	// stands, and the turn ends as a stop while it got ready.
	if cur := d.Store.Agent(l.id); cur == nil || cur.State == wire.AgentStateArchived {
		d.end(l, wire.AgentStateStopped, wire.EndedReasonCancelled)
		return false
	}
	bs = l.turnPrefaceBlocks(bs, &q, branch)
	l.noticeTurn.Store(nil)
	if notices.text != "" {
		bs = append([]wire.ContentBlock{textBlock(notices.text)}, bs...)
		l.noticeTurn.Store(&turnEntry)
	}
	bs, s, stopped := l.addTurnBrief(bs)
	if stopped || s == nil {
		l.endWithoutPrompt(ctx, stopped)
		return false
	}
	r, refused, err := l.promptRuntime(ctx, a, s, bs)
	if err != nil {
		if refused != "" && ctx.Err() == nil {
			return d.openCodeRefused(l, a, refused)
		}
		return l.endFailedPrompt(ctx, a, s, err)
	}
	// On an org account, the relay's count of the provider's answers goes beside what the
	// runtime says (#999, FR-019), also from a runtime that says nothing.
	d.recordTurnUsage(l.id, r)
	return l.endAnsweredTurn(a, s, r, refused)
}

// turnDoneSignal is closed when the turn in flight is stopped or ends; nil outside a turn.
func (l *live) turnDoneSignal() <-chan struct{} {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.turnDone
}

// resetForTurn sets up the turn's state on l, with cancel as its stop. It returns
// whether there is no runtime yet, and whether a stop came before the turn began.
func (l *live) resetForTurn(cancel context.CancelFunc) (noSession, early bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.stop = cancel
	l.turnSeq++
	l.inTurn, l.prompting, l.stopped, l.reported, l.showedFile = true, false, false, false, false
	l.completedEarly = nil // a complete from an earlier turn takes no form of this one
	l.heldBlock = nil
	// A prompt takes over from the runtime's own turn (#4323): its end is this turn's.
	l.unprompted = false
	l.answered, l.late, l.latePrefix = false, false, ""
	if l.quiet != nil {
		l.quiet.Stop()
		l.quiet = nil
	}
	noSession = l.session == nil
	early = l.stopEarly
	l.stopEarly = false
	l.stopCame = early
	return noSession, early
}

// turnNotices is what a turn tells of parent changes (#7538), and the entry of its prompt.
// moved and started are what the take's move to Running did (#8161), said once the prompt
// is in the transcript.
type turnNotices struct {
	entry          wire.UUID
	text           string
	moved, started bool
}

// takeTurnWords takes the next turn's words off the queue, now the runtime is there to
// take them, and the parent notices with them in the same write. False when nothing may go
// now.
//
// The same write moves the agent to Running (#8161): a host that stops after it leaves an
// agent that startup recovery picks up. Taken in one write and Running in a later one, a
// stop between the two lost the words, and nothing woke the agent again (a lease's grant
// ran out with no turn).
func (l *live) takeTurnWords() (wire.QueuedPrompt, turnNotices, bool) {
	d := l.d
	var q wire.QueuedPrompt
	taken := false
	tn := turnNotices{entry: store.NewUUID()}
	var told []wire.ParentNotice
	var more int64
	var held *wire.WorkReport
	if d.change(l.id, func(a *wire.Agent) {
		if d.allowanceDispatchBlocked(a) {
			return
		}
		q, a.QueuedPrompts, taken = nextTurn(a.QueuedPrompts)
		if taken {
			held = blockToHold(a, &q)
			tn.moved, tn.started = moveAgentState(a, wire.AgentStateRunning)
			if a.PredecessorID != nil && q.ID == a.ID {
				started := true
				a.HandoffDispatchStarted = &started
			}
			told, more = takeNotices(a, tn.entry)
			// The runtime is up and the turn begins: a pickup has not stopped the app, so
			// a later restart counts from none again (#8435). Zero, not nil: the agent was
			// still picked up, for the workflow runs that wait on it.
			if a.RestartPickUps != nil {
				var none int64
				a.RestartPickUps = &none
			}
		}
	}) == nil {
		taken = false
	}
	if !taken {
		return q, tn, false
	}
	if held != nil {
		l.mu.Lock()
		l.heldBlock = held
		l.mu.Unlock()
	}
	if len(told) > 0 {
		tn.text = d.noticeText(l.id, told, more)
	}
	// What labelled workflows send goes with the turn, as the notices do (#6954).
	if bt := d.broadcastTurnText(l.id); bt != "" {
		tn.text = strings.TrimSpace(tn.text + "\n\n" + bt)
	}
	d.change(l.id, func(a *wire.Agent) {
		if a.PendingSandboxFailure != nil {
			a.PendingSandboxFailure = nil
		}
	})
	return q, tn, true
}

// recordTurnPrompt puts the prompt in the transcript, unless it is one sent again. It
// returns the prompt's blocks, who sent it, the branch's preface and the prompt's entry.
func (l *live) recordTurnPrompt(a *wire.Agent, q wire.QueuedPrompt, entry wire.UUID) ([]wire.ContentBlock, wire.PromptOrigin, *string, wire.UUID) { //nolint:gocritic // hugeParam: the body takes the address of its own copy
	d := l.d
	bs := blocks(&q)
	from := q.From
	if from == "" {
		from = wire.PromptOriginPerson
	}
	um := &wire.TranscriptEntryKindUserMessage{Value: q.Text, From: &from}
	if len(bs) > 1 {
		um.Blocks = bs
	}
	// A prompt sent again after a rate limit is in the conversation already.
	l.mu.Lock()
	resent := l.resend == q.ID
	l.resend = ""
	sent := q
	l.lastSent = &sent
	l.mu.Unlock()
	// A branch's first prompt carries the record it was branched with (#1658), read here
	// as it goes rather than kept on the queued prompt, which every client is sent on each
	// change (#1851); before the prompt is recorded, so the record is the one it went on from.
	branch := d.branchPreface(a)
	turnEntry := entry
	if !resent {
		d.recordEntry(l.id, turnEntry, &wire.TranscriptEntryKind{UserMessage: um}, q.Sender)
	} else if id, ok := d.lastPrompt(l.id); ok {
		turnEntry = id
		// The notices this turn took go with the prompt it sends again (#7538).
		d.changeAgent(l.id, false, func(a *wire.Agent) {
			if n := a.ParentNotices; n != nil && n.SentWith != nil && *n.SentWith == entry {
				n.SentWith = &id
			}
		})
	}
	return bs, from, branch, turnEntry
}

// clearForTurn clears the suggested prompts when the person sent the words, and what l
// kept of the last turn's messages, tools and failure.
func (l *live) clearForTurn(from wire.PromptOrigin) {
	// What was suggested has been answered, taken or typed past; only by the person.
	if from == wire.PromptOriginPerson {
		l.d.change(l.id, func(a *wire.Agent) {
			if len(a.SuggestedPrompts) > 0 {
				a.SuggestedPrompts = nil
			}
		})
	}
	l.mu.Lock()
	l.lastMessageID = ""
	l.lastMessage.Reset()
	clear(l.toolCalls)
	l.evidence = turnEvidence{}
	l.failure = nil
	l.denied = ""
	l.mu.Unlock()
}

// blockToHold is the open block of the agent's wait to keep while words that are not the
// person's are answered: only the person's words carry an agent on past its wait
// (dropBlock); another agent's message, or the app's, is answered in a turn and the wait
// goes on after it (#3173). Read before the move to Running clears the report.
func blockToHold(a *wire.Agent, q *wire.QueuedPrompt) *wire.WorkReport {
	if q.From == "" || q.From == wire.PromptOriginPerson || !isOpenBlock(a.Report) || a.Report.Block == nil {
		return nil
	}
	held := *a.Report
	return &held
}

// turnPrefaceBlocks puts the notes before the prompt's blocks: the page edits, the undo
// notes, the prompt's preface and the branch's preface, the last one first.
func (l *live) turnPrefaceBlocks(bs []wire.ContentBlock, q *wire.QueuedPrompt, branch *string) []wire.ContentBlock {
	d := l.d
	// What the person changed on a live page since this agent's last turn (022 FR-016),
	// whoever sent the prompt, told once: the edit itself is in the file.
	if note := d.pageEdits.take(l.id); note != "" {
		bs = append([]wire.ContentBlock{textBlock(note)}, bs...)
	}
	// And the files the person put back with Undo These Changes (#3437).
	if note := d.undoNotes.take(l.id); note != "" {
		bs = append([]wire.ContentBlock{textBlock(note)}, bs...)
	}
	if q.Preface != nil {
		bs = append([]wire.ContentBlock{textBlock(*q.Preface)}, bs...)
	}
	if branch != nil {
		bs = append([]wire.ContentBlock{textBlock(*branch)}, bs...)
	}
	return bs
}

// addTurnBrief puts the brief first of all (#763), once per conversation: our words
// before the person's, so theirs are the last thing the agent reads. It returns the
// blocks, the runtime's session and whether the turn was stopped.
func (l *live) addTurnBrief(bs []wire.ContentBlock) ([]wire.ContentBlock, *acp.Session, bool) {
	d := l.d
	l.mu.Lock()
	due := l.briefDue
	l.mu.Unlock()
	brief := ""
	if a := d.Store.Agent(l.id); due && a != nil {
		brief = d.briefFor(a)
	}
	l.mu.Lock()
	s, stopped := l.session, l.stopped
	if brief != "" && !stopped && s != nil {
		l.briefDue = false
		bs = append([]wire.ContentBlock{textBlock(brief)}, bs...)
	}
	l.prompting = !stopped && s != nil
	l.mu.Unlock()
	return bs, s, stopped
}

// endWithoutPrompt ends a turn that was stopped, or whose runtime went, before the
// prompt was sent.
func (l *live) endWithoutPrompt(ctx context.Context, stopped bool) {
	d := l.d
	if stopped {
		d.end(l, wire.AgentStateStopped, wire.EndedReasonCancelled)
		return
	}
	// The runtime went since it started (#1619): a stop, the host's going or an exit of its
	// own, not a bug of the host's, so the host's going says it was cut off.
	if ctx.Err() != nil {
		d.end(l, wire.AgentStateStopped, wire.EndedReasonCancelled)
	} else {
		d.record(l.id, notice("error", "The turn failed", "The runtime ended before it took the prompt."))
		d.end(l, wire.AgentStateStopped, wire.EndedReasonProcessDied)
	}
}

// promptRuntime sends the blocks to the runtime and waits for its answer. It returns
// the answer, what an OpenCode provider said when it refused the turn, and the error.
func (l *live) promptRuntime(ctx context.Context, a *wire.Agent, s *acp.Session, bs []wire.ContentBlock) (sdk.PromptResponse, string, error) {
	d := l.d
	// An OpenCode turn its provider refused never ends by itself (#3736): its log says why.
	promptCtx, endPrompt := context.WithCancel(ctx)
	var result <-chan string
	var watchCancelled atomic.Bool
	if a.RuntimeID == "opencode" {
		path := openCodeLog(openCodeLogDir(s.Getenv))
		if path != "" && s.ID != "" {
			tail := newOpenCodeLogTail(path)
			done := make(chan string, 1)
			if d.goJobAt("watch OpenCode refusal", callerSite(0), func() {
				defer close(done)
				done <- watchOpenCodeRefusal(promptCtx, tail, string(s.ID),
					func() time.Time { return time.Unix(0, l.lastUpdate.Load()) },
					func(string) {
						if promptCtx.Err() == nil {
							watchCancelled.Store(true)
							_ = s.Cancel(promptCtx)
							endPrompt()
						}
					})
			}) {
				result = done
			}
		}
	}
	// What the runtime begins from its answer on is its own, not this prompt's (#4568): it is
	// marked before the runtime's next update is handed on (#9091).
	r, err := s.PromptThen(promptCtx, acpBlocks(bs), func() {
		l.mu.Lock()
		l.answered = true
		l.mu.Unlock()
	})
	endPrompt()
	if err == nil {
		l.noticesAnswered()
	}
	if hold := promptAnswered.Load(); hold != nil {
		(*hold)(l)
	}
	// The turn is over: what a message chunk held back goes now (#1001).
	l.flushHeld()
	var refused string
	if result != nil {
		said := <-result
		if watchCancelled.Load() && r.StopReason == sdk.StopReasonCancelled {
			err = context.Canceled
		}
		if err == nil || watchCancelled.Load() {
			refused = said
		}
	}
	return r, refused, err
}

// endFailedPrompt ends a turn whose prompt the runtime did not answer. It returns
// whether the queue goes on, as turn does.
func (l *live) endFailedPrompt(ctx context.Context, a *wire.Agent, s *acp.Session, err error) bool {
	d := l.d
	if ctx.Err() != nil {
		d.end(l, wire.AgentStateStopped, wire.EndedReasonCancelled)
		return false
	}
	log.Printf("agent %s: prompt: %v", l.id, err)
	l.closeForms(false)
	if detail := l.sandboxFailure(err.Error()); detail != "" {
		d.end(l, wire.AgentStateStopped, wire.EndedReasonSandboxFailed)
		return false
	}
	// What the refusal says about the runtime's allowance (052).
	if code, msg := refusal(err); code != nil {
		l.mu.Lock()
		window := l.rateLimit
		l.mu.Unlock()
		// Codex refuses a spent plan as the prompt's error, its typed failure in the
		// error's data (#10229).
		failure := failureInError(err)
		if failure != nil {
			d.noteFailure(l.id, a.RuntimeID, failure)
		}
		lim := classifyLimit(a.RuntimeID, failure, window, code, msg, "")
		if a.RuntimeID == "codex" && lim.kind == limitSpent && codexPremiumRefusal(s, failure) {
			// As on an end_turn refusal (#8245): this turn only, the sign-in stays in.
			d.record(l.id, notice("error", "The turn failed", turnFailedDetail(err, runtimeErrorWords(err))))
			d.end(l, wire.AgentStateStopped, wire.EndedReasonRuntimeError)
			return false
		}
		if why, ok, retryAt := d.applyLimit(l, lim, false); ok {
			d.end(l, wire.AgentStateStopped, why)
			if !retryAt.IsZero() {
				l.retryLater(retryAt)
			}
			return false
		}
	}
	// This server's own sign-in ended (#7472): said as that, with a Sign in again card.
	l.mu.Lock()
	failure := l.failure
	l.mu.Unlock()
	if code, _ := refusal(err); (code != nil && *code == authRequired || signInEnded(failure)) && d.ownSignInEnded(a) {
		d.end(l, wire.AgentStateStopped, wire.EndedReasonSignInRefused)
		return false
	}
	// An added account with no sign-in in its folder (#840): said as that, with where to fix it.
	if code, _ := refusal(err); code != nil && *code == authRequired && a.AccountID != nil {
		d.record(l.id, notice("error", d.credentialName(agentKey(a))+" is not signed in",
			"Sign it in from "+runtimeName(a.RuntimeID)+"’s sign-in sheet on the Mac, under Accounts."))
		d.end(l, wire.AgentStateStopped, wire.EndedReasonSignInRefused)
		return false
	}
	said := runtimeErrorWords(err)
	d.record(l.id, notice("error", "The turn failed", turnFailedDetail(err, said)))
	l.mu.Lock()
	l.endedMessage = said
	l.mu.Unlock()
	select {
	case <-s.Done():
		d.end(l, wire.AgentStateStopped, wire.EndedReasonProcessDied)
	default:
		d.end(l, wire.AgentStateStopped, wire.EndedReasonRuntimeError)
	}
	return true
}

// runtimeErrorWords is what a failed prompt's error says to a person (#8308): the ACP
// error's own message ("Authentication required"), without its code or its data, which
// can hold raw diagnostics; one line, its tokens cut out. Empty when it has none.
func runtimeErrorWords(err error) string {
	var re *sdk.RequestError
	if !errors.As(err, &re) {
		return ""
	}
	line, _, _ := strings.Cut(strings.TrimSpace(re.Message), "\n")
	line = strings.TrimSpace(redact.Text(line))
	if r := []rune(line); len(r) > runtimeErrorWordsMost {
		line = strings.TrimSpace(string(r[:runtimeErrorWordsMost-1])) + "…"
	}
	return line
}

// runtimeErrorWordsMost is the longest message runtimeErrorWords keeps, in characters.
const runtimeErrorWordsMost = 200

// turnFailedDetail is the line under "The turn failed": what the runtime said, else, for
// an ACP error with no message, its code, else the error as Go says it (#8308).
func turnFailedDetail(err error, said string) string {
	if said != "" {
		return said
	}
	var re *sdk.RequestError
	if errors.As(err, &re) {
		return fmt.Sprintf("The runtime gave no message (error %d).", re.Code)
	}
	return redact.Text(err.Error())
}

// recordTurnUsage records the runtime's turn tokens and banks
// them on the agent, the day and the charts (finishTurn's banking).
func (d *Daemon) recordTurnUsage(id wire.UUID, r sdk.PromptResponse) {
	if r.Usage == nil {
		return
	}
	u := wire.TurnUsage{}
	if r.Usage != nil {
		u = wire.TurnUsage{TotalTokens: int64(r.Usage.TotalTokens), InputTokens: int64(r.Usage.InputTokens), OutputTokens: int64(r.Usage.OutputTokens)}
		optional := func(n *int) *int64 {
			if n == nil {
				return nil
			}
			v := int64(*n)
			return &v
		}
		u.ThoughtTokens, u.CachedReadTokens, u.CachedWriteTokens = optional(r.Usage.ThoughtTokens), optional(r.Usage.CachedReadTokens), optional(r.Usage.CachedWriteTokens)
	}
	d.record(id, wire.TranscriptEntryKind{UsageRecorded: &wire.TranscriptEntryKindUsageRecorded{Value: u}})
	// The turn's tokens on the agent, the day and the charts (finishTurn's banking).
	d.bankTurnUsage(id, u)
}

// endAnsweredTurn ends a turn the runtime answered. It returns whether the queue goes
// on, as turn does.
func (l *live) endAnsweredTurn(a *wire.Agent, s *acp.Session, r sdk.PromptResponse, providerError string) bool {
	d := l.d
	// What the ending says about the runtime's allowance (052): its typed failure, on the
	// answer or on an update during the turn, paid overage begun, or a refusal said in
	// words in a turn ended as usual.
	l.mu.Lock()
	failure, window, said := l.failure, l.rateLimit, l.lastMessage.String()
	silent := !l.evidence.replied && len(l.toolCalls) == 0 && !l.reported
	l.mu.Unlock()
	failure = failure.supersededBy(failureIn(r.Meta))
	if r.StopReason != sdk.StopReasonEndTurn {
		said = ""
	}
	// A warning is a retry the runtime is making: said, and the turn's own ending stands.
	// An error is said too, and the turn failed whatever its stop reason.
	failed := failure != nil && failure.isError()
	// This server's own sign-in ended (#7472): said as that, not as a general error.
	if signInEnded(failure) && d.ownSignInEnded(a) {
		d.end(l, wire.AgentStateStopped, wire.EndedReasonSignInRefused)
		return false
	}
	if failure != nil {
		d.noteFailure(l.id, a.RuntimeID, failure)
	}
	if a.RuntimeID == "opencode" && r.StopReason == sdk.StopReasonEndTurn && silent && !failed {
		if l.sandboxFailure("") != "" {
			d.end(l, wire.AgentStateStopped, wire.EndedReasonSandboxFailed)
			return false
		}
		if providerError != "" {
			return d.openCodeRefused(l, a, providerError)
		}
		if failure == nil {
			d.record(l.id, notice("error", "The turn failed", "OpenCode ended the turn without sending a reply or an error."))
		}
		d.end(l, wire.AgentStateStopped, wire.EndedReasonRuntimeError)
		return true
	}
	lim := classifyLimit(a.RuntimeID, failure, window, nil, "", said)
	if a.RuntimeID == "codex" && lim.kind == limitSpent && codexPremiumRefusal(s, failure) {
		// The runtime's note already explains the refusal. Keep this turn's failure
		// local so other routes stay eligible and account recovery is not scheduled.
		d.end(l, wire.AgentStateStopped, wire.EndedReasonRuntimeError)
		return false
	}
	worked := r.StopReason == sdk.StopReasonEndTurn && !failed
	if why, ok, retryAt := d.applyLimit(l, lim, worked); ok {
		d.end(l, wire.AgentStateStopped, why)
		if !retryAt.IsZero() {
			l.retryLater(retryAt)
		}
		return false
	}
	if failed {
		d.end(l, wire.AgentStateStopped, wire.EndedReasonRuntimeError)
		return true
	}
	if worked && lim.kind == limitNone {
		d.allowanceWorked(l, agentKey(a))
	}
	// A command whose sandbox could not be set up: the turn ran to its end, and the agent
	// stops there with the card. Never once it said how it went itself (#224).
	if r.StopReason == sdk.StopReasonEndTurn && l.sandboxFailure("") != "" {
		d.end(l, wire.AgentStateStopped, wire.EndedReasonSandboxFailed)
		return false
	}
	// A turn that took the agent to its limit stops it there, the turn finished first.
	if r.StopReason == sdk.StopReasonEndTurn && l.stopAtCostLimit() {
		return false
	}
	return d.endByStopReason(l, r.StopReason)
}

// stopAtCostLimit stops the agent when the turn took it to its cost or token limit.
func (l *live) stopAtCostLimit() bool {
	d := l.d
	a := d.Store.Agent(l.id)
	if a == nil {
		return false
	}
	note := d.crossedLimit(a)
	if note == "" {
		return false
	}
	d.raiseCostLimit("agent", a)
	rule := "budgets.perAgent"
	if d.agentAtLimit(a) == "tokens" {
		rule = "budgets.perAgentTokens"
	}
	d.record(l.id, policyStopped(d.yourBudgetStop(a, rule, note)))
	d.end(l, wire.AgentStateStopped, wire.EndedReasonCostLimit)
	return true
}

// endByStopReason ends the turn by the runtime's stop reason. It returns whether the
// queue goes on: a stop leaves what is queued behind it.
func (d *Daemon) endByStopReason(l *live, reason sdk.StopReason) bool {
	switch reason {
	case sdk.StopReasonEndTurn:
		d.carryOnAfterDeny(l)
		d.end(l, wire.AgentStateFinished, wire.EndedReasonEndTurn)
	case sdk.StopReasonCancelled:
		// A stop leaves what is queued behind it.
		d.end(l, wire.AgentStateStopped, wire.EndedReasonCancelled)
		return false
	case sdk.StopReasonMaxTokens:
		d.end(l, wire.AgentStateStopped, wire.EndedReasonMaxTokens)
	case sdk.StopReasonMaxTurnRequests:
		d.end(l, wire.AgentStateStopped, wire.EndedReasonMaxTurnRequests)
	case sdk.StopReasonRefusal:
		d.end(l, wire.AgentStateStopped, wire.EndedReasonRefusal)
	default:
		d.end(l, wire.AgentStateStopped, wire.EndedReasonUnrecognised)
	}
	return true
}

// acpBlocks is the blocks as ACP has them: the same shape, in the SDK's types.
func acpBlocks(bs []wire.ContentBlock) []sdk.ContentBlock {
	out := make([]sdk.ContentBlock, 0, len(bs))
	for _, b := range bs {
		var c sdk.ContentBlock
		raw, _ := json.Marshal(b)
		if json.Unmarshal(raw, &c) == nil {
			out = append(out, c)
		}
	}
	return out
}

// setState moves a running agent's state, clearing an ending and a report it had. A card
// answered mid-turn (waiting on the person, then running again) keeps the turn's report:
// a block reported before the card is still how the turn ends (#1432).
func (d *Daemon) setState(id wire.UUID, s wire.AgentState) {
	d.moveState(id, s, nil)
}

// moveState is setState. It never takes an agent out of the archive: only unarchive does
// (#1611, #8388), so a card, an answer or a turn that began before the archive leaves it
// there. With from, it moves only an agent in that state, in the same change (#6367).
func (d *Daemon) moveState(id wire.UUID, s wire.AgentState, from *wire.AgentState) {
	changed, started := false, false
	d.change(id, func(a *wire.Agent) {
		if from != nil && a.State != *from {
			return
		}
		changed, started = moveAgentState(a, s)
	})
	d.saidState(id, s, changed, started)
}

// moveAgentState is moveState's edit of the record: whether it moved, and whether the move
// began the first turn.
func moveAgentState(a *wire.Agent, s wire.AgentState) (changed, started bool) {
	if a.State == s || a.State == wire.AgentStateArchived {
		return false, false
	}
	started = a.State == wire.AgentStateStarting && s == wire.AgentStateRunning
	answered := a.State == wire.AgentStateWaitingOnUser
	a.State = s
	a.EndedReason, a.EndedMessage = nil, nil
	a.ArchivedReason = nil
	if s == wire.AgentStateRunning && !answered {
		a.Report = nil
		a.RunningTool = nil // a new turn begins thinking (#1902)
	}
	return true, started
}

// saidState says a move moveAgentState made: in the transcript, and as agent.started when
// it began the first turn (042).
func (d *Daemon) saidState(id wire.UUID, s wire.AgentState, changed, started bool) {
	if changed {
		d.record(id, stateChanged(s, nil))
	}
	if started {
		d.raiseAgentEvent("agent.started", id, "started working.", nil)
	}
}

// end closes a turn: the state, its reason, and for a finished turn a report derived
// from the agent's last words (DaemonCore+DerivedEnding): needs_answer when it ends on a
// question, done with its first sentence otherwise.
func (d *Daemon) end(l *live, s wire.AgentState, why wire.EndedReason) {
	d.checkpointAgentDocuments(d.Store.Agent(l.id), "", "unknown")
	l.mu.Lock()
	last, reported, showedFile, held, sent := l.lastMessage.String(), l.reported, l.showedFile, l.heldBlock, l.lastSent
	l.heldBlock = nil
	l.kicksAtEnd = l.kicks
	said := l.endedMessage
	l.endedMessage = ""
	l.mu.Unlock()
	d.noteDocLinks(l.id, last)
	// The report says the last message as the transcript does: whole, so a token in it,
	// or split across its chunks, is cut out (#1001).
	last = redact.Text(last)
	// A turn its archive cut off (#1611): the session stays archived, and the ending is not
	// said, as a stop or a crash, nor picked up after a restart.
	if a := d.Store.Agent(l.id); a != nil && a.State == wire.AgentStateArchived {
		l.forgetTools()
		d.endScreenDrive(l.id)
		d.endBrowserDrive(l.id)
		d.endArchivedTurn(l.id, a)
		return
	}
	why = d.endedReasonFor(l.id, s, why)
	before := d.Store.Agent(l.id)
	d.settleAllowanceFirstTurn(before, l.acceptedByOutput() || s == wire.AgentStateFinished && why == wire.EndedReasonEndTurn,
		why == wire.EndedReasonAllowanceSpent || why == wire.EndedReasonRateLimited)
	var wait *wire.ContinueWhenBack
	var claim *wire.AllowanceHandoff
	if s == wire.AgentStateStopped && why == wire.EndedReasonAllowanceSpent {
		if before != nil && (before.PredecessorID == nil || d.allowanceFirstTurnAccepted(before)) {
			wait, claim = d.allowanceStopPlan(before, sent)
		}
	}
	var requested, archiveNow, keptBlock bool
	l.forgetTools()
	d.endScreenDrive(l.id)
	d.endBrowserDrive(l.id)
	// Archived since the look above (#6619): saveChange keeps it so, and the ending is
	// not said. A save that failed goes on as before.
	if d.change(l.id, func(a *wire.Agent) {
		a.State, a.EndedReason, a.RunningTool = s, reason(why), nil
		a.EndedMessage = nil
		if why == wire.EndedReasonRuntimeError && said != "" {
			a.EndedMessage = &said
		}
		if why != wire.EndedReasonDaemonGone {
			a.RestartPickUps = nil // any ending but the daemon's going clears the count
		}
		unread := s == wire.AgentStateFinished
		a.IsUnread = &unread
		if s == wire.AgentStateFinished && !(reported && a.Report != nil) {
			keptBlock = setFinishedTurnReport(a, last, held)
		}
		requested, archiveNow = d.settleArchiveRequest(a, s, why, showedFile)
		if !archiveNow && a.State != wire.AgentStateArchived && a.ContinueWhenBack == nil {
			a.ContinueWhenBack = wait
			if claim != nil {
				a.AllowanceHandoff = claim
			}
		}
	}) == nil {
		if a := d.Store.Agent(l.id); a != nil && a.State == wire.AgentStateArchived {
			d.endArchivedTurn(l.id, a)
			return
		}
	}
	d.publishTurnEnding(l.id, s, why, requested, archiveNow, keptBlock)
}

// publishTurnEnding runs the effects of a saved turn ending. A continuing
// allowance stop keeps the workflow and the logical child wait open.
func (d *Daemon) publishTurnEnding(id wire.UUID, s wire.AgentState, why wire.EndedReason, requested, archiveNow, keptBlock bool) {
	d.record(id, stateChanged(s, reason(why)))
	// A stopped session holds nothing (#6190): a runtime that died, or an error that ended
	// the turn, let go of its leases at once, not when they run out, so its line moves. Only
	// the daemon's going keeps them: the next start picks the session up with them.
	if s == wire.AgentStateStopped && why != wire.EndedReasonDaemonGone {
		d.dropLeases(id, "holderStopped")
	}
	if keptBlock {
		d.keptBlock(id)
	}
	// A move asked for in this turn is made now, before the ending is heard and before an
	// archive, so the worktree left is removed either way (053).
	// An agent that moved itself and goes on in the new folder has not finished (#1955):
	// no agent.finished, its workflow run goes on, and those waiting on it wait on.
	goesOn := d.afterTurnMove(id, s, requested || archiveNow)
	// The event after the record (042): what a waiting agent hears and what the log keeps.
	current := d.Store.Agent(id)
	continuing := current != nil && (handoffHolds(current) || current.ContinueWhenBack != nil ||
		(current.PredecessorID != nil && !d.allowanceFirstTurnAccepted(current)))
	if !goesOn && !continuing {
		d.raiseAgentEnding(id, s, reason(why), archiveNow)
		d.workflowRunFinished(id)
	}
	d.afterArchiveRequest(id, requested, archiveNow)
	// What the turn did to the app's own files is looked at as it ends (guardedTurnEnded).
	d.guardedTurnEnded(id)
	// A place may have come free for a queued helper, and those waiting on it may go on.
	if a := d.Store.Agent(id); a != nil {
		d.checkQueueSoon(folderPath(a))
	}
	if goesOn || continuing {
		return
	}
	d.agentEnded(id)
	if s == wire.AgentStateFinished {
		d.scoreAssessmentIfDue(id)
	}
	// A move to another machine asked for in this turn goes now (#3717).
	d.afterTurnMachineMove(id, s)
}

// endArchivedTurn is the rest of the ending of a turn its archive cut off (#1611), after its
// tools and drives: the session stays archived, and the ending is not said.
func (d *Daemon) endArchivedTurn(id wire.UUID, a *wire.Agent) {
	d.workflowRunFinished(id)
	d.guardedTurnEnded(id)
	d.checkQueueSoon(folderPath(a))
	d.agentEnded(id)
}

// endedReasonFor is the reason a turn ends with: the daemon's going when the host's going
// cut it off (#1605), so the next start picks it up as after a crash; and an admin's stop
// from the Console (#2435), said so to the owner, not "Stopped by you".
func (d *Daemon) endedReasonFor(id wire.UUID, s wire.AgentState, why wire.EndedReason) wire.EndedReason {
	if d.going() && s == wire.AgentStateStopped && (why == wire.EndedReasonCancelled || why == wire.EndedReasonProcessDied) {
		why = wire.EndedReasonDaemonGone
		if a := d.Store.Agent(id); a != nil {
			d.noteCutOff(id, a.State)
		}
	}
	if adminStopped := d.takeAdminStop(id); adminStopped && s == wire.AgentStateStopped && why == wire.EndedReasonCancelled {
		why = wire.EndedReasonStoppedByAdmin
	}
	return why
}

// setFinishedTurnReport sets the report of a finished turn from its last words. It
// returns true when the held block of a wait was kept as the report.
func setFinishedTurnReport(a *wire.Agent, last string, held *wire.WorkReport) bool {
	outcome, message := wire.WorkOutcomeDone, firstSentence(last)
	switch {
	case strings.HasSuffix(strings.TrimSpace(last), "?"):
		outcome = wire.WorkOutcomeNeedsAnswer
	case waitingOnEvents(a):
		// Ended in a lease's line or on wait_for_event's held call (#2911): it is
		// started again when the wait ends, not done.
		outcome = wire.WorkOutcomeWaiting
	}
	if message == "" {
		message = "Finished."
	}
	a.Report = &wire.WorkReport{Outcome: outcome, Message: message, At: now()}
	// A turn another agent's message began over a wait on agents, which ended
	// neither asking nor waiting anew, goes back to that wait (#3173).
	if held != nil && outcome == wire.WorkOutcomeDone {
		a.Report = held
		return true
	}
	return false
}

func firstSentence(s string) string {
	// Code is not a sentence: fenced blocks are left out.
	var prose []string
	fenced := false
	for _, line := range strings.Split(s, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "```") {
			fenced = !fenced
			continue
		}
		if !fenced && strings.TrimSpace(line) != "" {
			prose = append(prose, line)
		}
	}
	s = strings.TrimSpace(strings.Join(prose, "\n"))
	for i, r := range s {
		if (r == '.' || r == '!' || r == '?') && (i+1 == len(s) || unicode.IsSpace(rune(s[i+1]))) {
			return s[:i+1]
		}
		if r == '\n' {
			return strings.TrimSpace(s[:i])
		}
	}
	if r := []rune(s); len(r) > 200 {
		return string(r[:200]) + "…"
	}
	return s
}

// MARK: acp.Sink

// toolCall is SessionUpdate.toolCall(in:): ACP's tool call or update as today's ToolCall
// record. The title is the runtime's, else its kind, else "Tool call"; raw is the update
// without the parts kept as fields of their own.
func toolCall(v any) wire.ToolCall {
	b, _ := json.Marshal(v)
	var u map[string]json.RawMessage
	_ = json.Unmarshal(b, &u) // b is v marshalled; one that is not an object leaves every field empty
	str := func(k string) *string {
		var s string
		if json.Unmarshal(u[k], &s) == nil {
			return &s
		}
		return nil
	}
	tc := wire.ToolCall{ToolCallID: str("toolCallId"), Name: str("name"), Kind: str("kind"), Status: str("status"),
		Content: []wire.ToolCallContent{}, Locations: []wire.ToolCallLocation{}}
	switch {
	case str("title") != nil:
		tc.Title = *str("title")
	case tc.Kind != nil:
		tc.Title = *tc.Kind
	default:
		tc.Title = "Tool call"
	}
	if raw, ok := u["content"]; ok {
		var c []wire.ToolCallContent
		if json.Unmarshal(raw, &c) == nil && c != nil {
			for i := range c {
				c[i] = withoutMedia(c[i])
			}
			tc.Content = c
		}
	}
	if raw, ok := u["locations"]; ok {
		var l []wire.ToolCallLocation
		if json.Unmarshal(raw, &l) == nil && l != nil {
			tc.Locations = l
		}
	}
	if raw, ok := u["rawInput"]; ok && string(raw) != "null" {
		tc.RawInput = raw
	}
	if raw, ok := u["rawOutput"]; ok && string(raw) != "null" {
		tc.RawOutput = rawWithoutMedia(raw)
	}
	trimmed := map[string]json.RawMessage{}
	for k, v := range u {
		switch k {
		case "content", "rawInput", "rawOutput", "_meta":
		default:
			if string(v) != "null" {
				trimmed[k] = v
			}
		}
	}
	tc.Raw, _ = json.Marshal(trimmed)
	return tc
}

// mediaBound is the most base64 a tool call keeps in turns.jsonl (#3110): a bigger image,
// audio clip or blob (a drive_screen screenshot is 100-300 KB) becomes a one-line stand-in.
const mediaBound = 16 << 10

func mediaStandIn(kind string, n int) string {
	return fmt.Sprintf("%s, %d KB", kind, (n+1023)/1024)
}

// withoutMedia is c with an image, audio clip or blob over mediaBound left out.
func withoutMedia(c wire.ToolCallContent) wire.ToolCallContent {
	b := c.Content
	if b == nil {
		return c
	}
	n, kind := 0, b.Type
	switch {
	case b.Data != nil:
		n = len(*b.Data)
	case b.Resource != nil && b.Resource.Blob != nil:
		n, kind = len(*b.Resource.Blob), "blob"
	}
	if n <= mediaBound {
		return c
	}
	text := mediaStandIn(kind, n)
	c.Content = &wire.ContentBlock{Type: "text", Text: &text}
	return c
}

// rawWithoutMedia is a tool's raw output with each image or audio block, and each blob,
// over mediaBound left out, wherever the runtime put it.
func rawWithoutMedia(raw json.RawMessage) json.RawMessage {
	if len(raw) <= mediaBound {
		return raw
	}
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return raw
	}
	changed := false
	var walk func(any) any
	walk = func(v any) any {
		switch x := v.(type) {
		case []any:
			for i := range x {
				x[i] = walk(x[i])
			}
		case map[string]any:
			if data, ok := x["data"].(string); ok && len(data) > mediaBound {
				if t, _ := x["type"].(string); t == "image" || t == "audio" {
					changed = true
					return map[string]any{"type": "text", "text": mediaStandIn(t, len(data))}
				}
			}
			if blob, ok := x["blob"].(string); ok && len(blob) > mediaBound {
				changed = true
				x["blob"] = mediaStandIn("blob", len(blob))
			}
			for k := range x {
				x[k] = walk(x[k])
			}
		}
		return v
	}
	v = walk(v)
	if !changed {
		return raw
	}
	b, err := json.Marshal(v)
	if err != nil {
		return raw
	}
	return b
}

func configOptions(v any) []wire.ConfigOption {
	b, err := json.Marshal(v)
	if err != nil || string(b) == "null" {
		return nil
	}
	var out []wire.ConfigOption
	if json.Unmarshal(b, &out) != nil {
		return nil
	}
	return out
}

// Update turns one ACP session update into today's transcript records.
func (l *live) Update(n sdk.SessionNotification) { //nolint:gocritic // hugeParam: the interface sets this signature
	l.mu.Lock()
	l.quietWork++
	l.mu.Unlock()
	defer l.finishQuietWork()

	l.lastUpdate.Store(time.Now().UnixNano())
	l.noticesAnswered()
	u := n.Update
	// The runtime working with no prompt in flight is a turn of its own (#4323).
	if beginsWork(&u) {
		l.beginWork()
		l.noteFirstOutput()
	}
	// What a message chunk held back goes before any other update (#1001).
	if u.AgentMessageChunk == nil {
		l.flushHeld()
	}
	switch {
	case u.AgentMessageChunk != nil || u.AgentThoughtChunk != nil:
		l.updateMessageChunk(&u)
	case u.ToolCall != nil:
		l.updateToolCall(u.ToolCall)
	case u.ToolCallUpdate != nil:
		l.updateToolCallUpdate(u.ToolCallUpdate)
	case u.Plan != nil:
		l.updatePlan(u.Plan)
	case u.CurrentModeUpdate != nil:
		l.updateCurrentMode(u.CurrentModeUpdate)
	case u.ConfigOptionUpdate != nil:
		l.updateConfigOptions(u.ConfigOptionUpdate)
	case u.AvailableCommandsUpdate != nil:
		b, _ := json.Marshal(u.AvailableCommandsUpdate.AvailableCommands)
		var cmds []wire.SlashCommand
		if json.Unmarshal(b, &cmds) == nil && cmds != nil {
			l.d.change(l.id, func(a *wire.Agent) { a.AvailableCommands = cmds })
		}
	case u.UsageUpdate != nil:
		l.updateUsage(u.UsageUpdate)
	case u.SessionInfoUpdate != nil:
		l.updateSessionInfo(u.SessionInfoUpdate)
	default:
		b, _ := json.Marshal(u)
		log.Printf("agent %s: an update not drawn yet: %.120s", l.id, b)
	}
}

// updateMessageChunk records a chunk of the agent's message or thought.
func (l *live) updateMessageChunk(u *sdk.SessionUpdate) {
	d := l.d
	var c sdk.ContentBlock
	var id *string
	thought := u.AgentThoughtChunk != nil
	if thought {
		c, id = u.AgentThoughtChunk.Content, messageID(u.AgentThoughtChunk.MessageId)
	} else {
		c, id = u.AgentMessageChunk.Content, messageID(u.AgentMessageChunk.MessageId)
	}
	if c.Text == nil || c.Text.Text == "" {
		return
	}
	text := c.Text.Text
	if thought {
		d.record(l.id, wire.TranscriptEntryKind{AgentThought: &wire.TranscriptEntryKindAgentThought{MessageID: id, Text: text}})
		return
	}
	l.mu.Lock()
	mid := ""
	if id != nil {
		mid = *id
	}
	said := ""
	if mid != l.lastMessageID {
		said = l.lastMessage.String()
		l.lastMessage.Reset()
		l.lastMessageID = mid
	}
	l.lastMessage.WriteString(text)
	l.evidence.takeReply(text)
	l.denied = ""
	l.mu.Unlock()
	// The docs a message names, once it is whole (#3308).
	d.noteDocLinks(l.id, said)
	// The end that could start a token waits for the next chunk (#1001).
	earlier, now := l.holdChunk(id, text)
	if earlier != nil {
		d.record(l.id, wire.TranscriptEntryKind{AgentMessage: earlier})
	}
	if now != "" {
		d.record(l.id, wire.TranscriptEntryKind{AgentMessage: &wire.TranscriptEntryKindAgentMessage{MessageID: id, Text: now}})
	}
}

// updateToolCall records a new tool call.
func (l *live) updateToolCall(tc *sdk.SessionUpdateToolCall) {
	d := l.d
	call := toolCall(tc)
	d.record(l.id, wire.TranscriptEntryKind{ToolCall: &wire.TranscriptEntryKindToolCall{Value: call}})
	d.noteAgentViewCall(l.id, &call)
	d.noteDocRead(l.id, &call)
	d.noteIssueFiled(l, call)
	l.mu.Lock()
	l.evidence.takeCall(call)
	said := l.lastMessage.String()
	l.lastMessageID, l.lastMessage = "", strings.Builder{}
	l.toolCalls[string(tc.ToolCallId)] = true
	l.denied = ""
	l.seen.Broadcast()
	l.mu.Unlock()
	l.noteToolCall(call, true)
	l.checkpointDocumentTool(&call)
	d.noteDocLinks(l.id, said)
}

// updateToolCallUpdate records a change to a tool call.
func (l *live) updateToolCallUpdate(tc *sdk.SessionToolCallUpdate) {
	d := l.d
	call := toolCall(tc)
	d.record(l.id, wire.TranscriptEntryKind{ToolCallUpdate: &wire.TranscriptEntryKindToolCallUpdate{Value: call}})
	d.noteAgentViewCall(l.id, &call)
	d.noteDocRead(l.id, &call)
	d.noteIssueFiled(l, call)
	l.mu.Lock()
	l.evidence.takeCall(call)
	l.mu.Unlock()
	l.noteToolCall(call, false)
	l.checkpointDocumentTool(&call)
}

// updatePlan keeps the runtime's plan as the agent's one current plan, and records it.
func (l *live) updatePlan(p *sdk.SessionUpdatePlan) {
	d := l.d
	b, _ := json.Marshal(p.Entries)
	var entries []wire.PlanEntry
	if err := json.Unmarshal(b, &entries); err != nil {
		log.Printf("plan: could not read the runtime's entries: %v", err)
	}
	if entries == nil {
		entries = []wire.PlanEntry{}
	}
	id := "plan"
	plan := wire.Plan{PlanID: &id, Entries: entries, State: wire.PlanStateCurrent, At: now()}
	d.change(l.id, func(a *wire.Agent) { a.Plans = []wire.Plan{plan} })
	d.record(l.id, wire.TranscriptEntryKind{PlanUpdated: &wire.TranscriptEntryKindPlanUpdated{Value: plan}})
}

// updateCurrentMode keeps the runtime's new mode, and records it.
func (l *live) updateCurrentMode(m *sdk.SessionCurrentModeUpdate) {
	d := l.d
	v, _ := json.Marshal(m.CurrentModeId)
	d.change(l.id, func(a *wire.Agent) {
		id := "mode"
		if o := modeOption(a.AdvertisedOptions); o != nil {
			id = o.ID
		}
		keepMode(a, id, v)
	})
	d.record(l.id, wire.TranscriptEntryKind{OptionChanged: &wire.TranscriptEntryKindOptionChanged{ID: "mode", Value: v}})
}

// updateConfigOptions keeps the runtime's options, and records a mode that moved on its own.
func (l *live) updateConfigOptions(c *sdk.SessionConfigOptionUpdate) {
	d := l.d
	opts := configOptions(c.ConfigOptions)
	if opts == nil {
		return
	}
	var changedID string
	var changedValue wire.JSONValue
	d.change(l.id, func(a *wire.Agent) {
		was, now := modeOption(a.AdvertisedOptions), modeOption(opts)
		if was != nil && now != nil && was.ID == now.ID && len(now.CurrentValue) > 0 && !bytes.Equal(was.CurrentValue, now.CurrentValue) {
			keepMode(a, now.ID, now.CurrentValue)
			changedID, changedValue = now.ID, now.CurrentValue
		}
		a.AdvertisedOptions = d.markOptions(a.RuntimeID, withAppOptions(a.RuntimeID, a.StartOptions.Values, opts))
		a.Levels = d.matchLevels(a)
	})
	// A mode moving on its own (Claude leaving plan mode, or a stale update after a
	// reconnect) is visible in the transcript, as CurrentModeUpdate already is (#3082).
	if changedID != "" {
		d.record(l.id, wire.TranscriptEntryKind{OptionChanged: &wire.TranscriptEntryKindOptionChanged{ID: changedID, Value: changedValue}})
	}
}

// updateUsage keeps the context window and, where the runtime prices it, the session's
// cost so far; Claude's plan window beside them.
func (l *live) updateUsage(uu *sdk.SessionUsageUpdate) {
	d := l.d
	if w := rateLimitIn(uu.Meta); w != nil {
		if a := d.Store.Agent(l.id); a != nil {
			d.notePlanWindow(l, agentKey(a), w)
		}
	}
	usage := wire.Usage{Used: int64(uu.Used), Size: int64(uu.Size), At: now()}
	if uu.Cost != nil && uu.Cost.Amount != 0 && uu.Cost.Currency != "" {
		usage.Cost = &wire.Cost{Amount: uu.Cost.Amount, Currency: uu.Cost.Currency}
	}
	d.change(l.id, func(a *wire.Agent) { a.Usage = &usage })
	if usage.Cost != nil {
		d.bankSessionCost(l.id, *usage.Cost)
	}
	// The result of a cycle the runtime began itself ends its turn (#4323).
	if endsCycle(uu.Meta) {
		l.cycleEnded()
	}
}

// updateSessionInfo takes a typed failure, the goal and the runtime's title from the
// session's info.
func (l *live) updateSessionInfo(info *sdk.SessionSessionInfoUpdate) {
	d := l.d
	// A typed failure (052): the turn's, kept for its end; between turns, said.
	if f := failureIn(info.Meta); f != nil {
		l.mu.Lock()
		inTurn := l.inTurn
		if inTurn {
			l.failure = l.failure.supersededBy(f)
		}
		l.mu.Unlock()
		if a := d.Store.Agent(l.id); !inTurn && a != nil {
			d.noteFailure(l.id, a.RuntimeID, f)
		}
	}
	// The goal it keeps working towards (#2742), drawn as a card over the plan's.
	if g, said := goalIn(info.Meta, now()); said {
		d.change(l.id, func(a *wire.Agent) { a.Goal = g })
	}
	// The runtime names the conversation (#492), unless the person named it.
	if t := info.Title; t != nil && *t != "" {
		d.change(l.id, func(a *wire.Agent) {
			a.RuntimeTitle = t
			if a.TitleIsPersons == nil || !*a.TitleIsPersons {
				a.Title = t
			}
		})
	}
}

func messageID(p *string) *string {
	if p == nil || *p == "" {
		return nil
	}
	return p
}

// isAppToolTitle is whether a permission card's title is a call to one of the app's own
// tools: Claude's mcp__agents__<tool>, or Antigravity's agents_<tool> (1.4.5, #1361), only
// for a tool this host serves, so a runtime's own tool named agents_… still asks.
func isAppToolTitle(title string) bool {
	if strings.HasPrefix(title, "mcp__agents__") {
		return true
	}
	name, ok := strings.CutPrefix(title, "agents_")
	if !ok {
		return false
	}
	_, browser := browserTools()
	return appToolServed(name) || browser[name]
}

// Permission asks the person, as a card, and waits for the answer: the option chosen, or
// "" when the turn was stopped.
func (l *live) Permission(ctx context.Context, p sdk.RequestPermissionRequest) string { //nolint:gocritic // hugeParam: the interface sets this signature
	return l.requestPermission(ctx, &p, false)
}

func (l *live) requestPermission(ctx context.Context, p *sdk.RequestPermissionRequest, connectorAsk bool) string {
	d := l.d
	l.noteFirstOutput()
	if !connectorAsk {
		l.waitForToolCall(string(p.ToolCall.ToolCallId), 500*time.Millisecond)
	}
	req := wire.PermissionRequest{ID: store.NewUUID(), AgentID: l.id, ToolCall: toolCall(p.ToolCall), AskedAt: now(),
		Options: []wire.PermissionOption{}}
	for _, o := range p.Options {
		req.Options = append(req.Options, wire.PermissionOption{OptionID: string(o.OptionId), Name: o.Name, Kind: wire.PermissionOptionKind(o.Kind)})
	}
	if connectorAsk {
		if d.isBot() {
			return l.refuseForBot(&req)
		}
	} else if option, ok := l.permissionAnswerWithoutCard(&req); ok {
		return option
	}
	permissionStep(l, "asked")
	pp := &pendingPermission{req: req, answer: make(chan string, 1), requirePerson: connectorAsk}
	l.mu.Lock()
	if l.stopCame {
		// The stop came first (#9724): it found no card to answer, so the answer is its
		// own now, and no client shows a card of a stopped turn.
		l.mu.Unlock()
		permissionStep(l, "refused")
		return ""
	}
	l.pending[req.ID] = pp
	l.mu.Unlock()
	permissionStep(l, "registered")
	d.record(l.id, wire.TranscriptEntryKind{PermissionAsked: &wire.TranscriptEntryKindPermissionAsked{Value: req}})
	// Only from running (#9724), as a form does (#4568): a stop can come, and the runtime
	// end its turn, after the card went into l.pending, and the session stays stopped.
	d.moveIf(l.id, wire.AgentStateRunning, wire.AgentStateWaitingOnUser)
	BroadcastIn(d, d.projectOfAgent(l.id), wire.NotifyAgentPermission, wire.PermissionNotification{AgentID: l.id, Request: &req, RequestID: req.ID})
	permissionStep(l, "said")
	d.raiseAgentEvent("agent.asked_permission", l.id, "is asking for permission.",
		map[string]string{"request": string(req.ID), "tool": req.ToolCall.Title})
	d.reconsider()
	var option string
	select {
	case option = <-pp.answer:
	case <-ctx.Done():
	}
	l.mu.Lock()
	delete(l.pending, req.ID)
	by := pp.by
	l.mu.Unlock()
	if option != "" {
		l.recordPermissionAnswer(&req, option, by)
	}
	BroadcastIn(d, d.projectOfAgent(l.id), wire.NotifyAgentPermission, wire.PermissionNotification{AgentID: l.id, RequestID: req.ID})
	d.reconsider()
	// Only from the card: a stop can end the turn before this wakes, as the runtime's own
	// session/cancel lets it go (#6367), and running would then outlive the turn.
	asked := ctx.Err() == nil
	move := func() {
		if asked {
			d.moveIf(l.id, wire.AgentStateWaitingOnUser, wire.AgentStateRunning)
		}
	}
	if hold := permissionLetGo.Load(); hold != nil {
		(*hold)(l, move)
	} else {
		move()
	}
	return option
}

// permissionLetGo runs as a permission card is let go, with the move back to running: a
// test holds it there until the turn has ended, as a slow wake-up does (#6367).
var permissionLetGo atomic.Pointer[func(*live, func())]

// permissionAsk runs at Permission's steps (#9724): "asked" before the card goes into
// l.pending, "registered" after it, "said" after the card is said, "refused" when a stop
// that came first answers it. A test holds a step there while the stop comes and the turn ends.
var permissionAsk atomic.Pointer[func(l *live, step string)]

func permissionStep(l *live, step string) {
	if hold := permissionAsk.Load(); hold != nil {
		(*hold)(l, step)
	}
}

// permissionAnswerWithoutCard is the answer to a request that needs no card: the app's
// own tools, a bot's machine, a connector's tool level, and Always Approve. False when
// the person is asked.
func (l *live) permissionAnswerWithoutCard(req *wire.PermissionRequest) (string, bool) {
	d := l.d
	// The app's own tools are allowed with no question, as the Swift host does.
	if isAppToolTitle(req.ToolCall.Title) {
		for _, o := range req.Options {
			if o.Kind == "allow_always" || o.Kind == "allow_once" {
				return o.OptionID, true
			}
		}
	}
	// On a bot's machine the policy alone answers (#1761, FR-032): what it did not allow
	// already is refused, and the agent carries on.
	if d.isBot() {
		return l.refuseForBot(req), true
	}
	// A connector's tool is answered by its level (#4099): Allow and Off before a card.
	if option, ok := l.toolLevelAnswer(*req); ok {
		return option, true
	}
	// Always Approve answers before a card, for Cursor, Grok and OpenCode (061). A request
	// with no allow option still waits for the person.
	if a := d.Store.Agent(l.id); a != nil && d.agentAlwaysApproves(a) {
		for _, kind := range []wire.PermissionOptionKind{wire.PermissionOptionKindAllowOnce, wire.PermissionOptionKindAllowAlways} {
			for _, o := range req.Options {
				if o.Kind == kind {
					return o.OptionID, true
				}
			}
		}
	}
	return "", false
}

// recordPermissionAnswer records the option chosen, and who chose it when a session did.
func (l *live) recordPermissionAnswer(req *wire.PermissionRequest, option string, by *permissionAnswerer) {
	d := l.d
	name := option
	for _, o := range req.Options {
		if o.OptionID == option {
			name = o.Name
		}
	}
	answered := &wire.TranscriptEntryKindPermissionAnswered{OptionID: option, OptionName: &name}
	if by != nil {
		answered.AnsweredBy, answered.AnsweredByTitle = &by.agent, &by.title
	}
	d.record(l.id, wire.TranscriptEntryKind{PermissionAnswered: answered})
	l.noteDenied(req, option)
	if by != nil {
		d.noteLeadAnswered(l.id, req, option, *by)
	}
}

// noteDenied keeps the tool call the person refused, for carryOnAfterDeny.
func (l *live) noteDenied(req *wire.PermissionRequest, option string) {
	for _, o := range req.Options {
		if o.OptionID == option {
			l.mu.Lock()
			if o.Kind == wire.PermissionOptionKindRejectOnce || o.Kind == wire.PermissionOptionKindRejectAlways {
				l.denied = req.ToolCall.Title
			} else {
				l.denied = ""
			}
			l.mu.Unlock()
			return
		}
	}
}

// carryOnAfterDeny starts the agent again when its turn ended right after the person
// refused a card, with no word after it (#3722): Copilot ends the whole turn on a reject,
// but to a person Deny is "not that", not "stop". Nothing is sent when a prompt is queued
// already, since that is the next turn.
func (d *Daemon) carryOnAfterDeny(l *live) {
	l.mu.Lock()
	tool := l.denied
	l.denied = ""
	l.mu.Unlock()
	if a := d.Store.Agent(l.id); tool == "" || a == nil || len(a.QueuedPrompts) > 0 {
		return
	}
	if err := d.enqueue(l.id, wire.QueuedPrompt{ID: store.NewUUID(), Text: carryOnAfterDenyWords(tool), QueuedAt: now(), From: wire.PromptOriginApp}, false); err != nil {
		log.Printf("agent %s: carry on after a deny: %v", l.id, err)
	}
}

func carryOnAfterDenyWords(tool string) string {
	return "The person denied “" + tool + "”. Carry on without it, or ask."
}

// refuseForBot answers a permission on a bot's machine: its reject option, said in the
// transcript; "" (the turn's own refusal) when it offers none.
func (l *live) refuseForBot(req *wire.PermissionRequest) string {
	option := ""
	for _, kind := range []wire.PermissionOptionKind{"reject_once", "reject_always"} {
		for _, o := range req.Options {
			if o.Kind == kind && option == "" {
				option = o.OptionID
			}
		}
	}
	l.d.record(l.id, wire.TranscriptEntryKind{PermissionAsked: &wire.TranscriptEntryKindPermissionAsked{Value: *req}})
	name := noOneAnswersWords
	l.d.record(l.id, wire.TranscriptEntryKind{PermissionAnswered: &wire.TranscriptEntryKindPermissionAnswered{OptionID: option, OptionName: &name}})
	return option
}

// waitForToolCall waits, at most for a while, until the tool call id has been recorded.
func (l *live) waitForToolCall(id string, most time.Duration) {
	if id == "" {
		return
	}
	timer := time.AfterFunc(most, l.d.jobFunc("turns timer", func() { l.mu.Lock(); l.seen.Broadcast(); l.mu.Unlock() }))
	defer timer.Stop()
	deadline := time.Now().Add(most)
	l.mu.Lock()
	for !l.toolCalls[id] && time.Now().Before(deadline) {
		l.seen.Wait()
	}
	l.mu.Unlock()
}

// Served is a file read or write, or a terminal, done for the runtime.
func (l *live) Served(kind, detail string) {
	log.Printf("agent %s: served %s %s", l.id, kind, detail)
}

func (l *live) answer(permissionID wire.UUID, option string) bool {
	return l.answerAs(permissionID, option, nil)
}

// answerAs answers a card, the person's (by nil) or the session's that started this one
// (#5440): false when it is not waiting, the option is not one of its, or another answer
// or a stop got there first.
func (l *live) answerAs(permissionID wire.UUID, option string, by *permissionAnswerer) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	pp := l.pending[permissionID]
	if pp == nil {
		return false
	}
	for _, o := range pp.req.Options {
		if o.OptionID == option {
			if by != nil && pp.requirePerson && o.Kind == wire.PermissionOptionKindAllowOnce {
				return false
			}
			if pp.taken {
				return by == nil // the person's second tap is no error
			}
			select {
			case pp.answer <- option:
				pp.taken, pp.by = true, by
				return true
			default:
				return by == nil
			}
		}
	}
	return false
}

// cancel stops the turn: session/cancel to the runtime, and every open card let go.
func (l *live) cancel() {
	l.closeForms(false)
	l.mu.Lock()
	l.stops++
	if l.inTurn {
		l.stopCame = true
	}
	s, stop, seq := l.session, l.stop, l.turnSeq
	if l.unprompted {
		// The runtime's own turn (#4323): no prompt waits to end it, so it ends here.
		l.mu.Unlock()
		if s != nil {
			ctx, c := context.WithTimeout(context.Background(), 5*time.Second)
			_ = s.Cancel(ctx)
			c()
		}
		// The runtime may have ended that cycle and begun another while session/cancel
		// went (#9721): the stop is for turn seq only, not for one begun since.
		l.mu.Lock()
		if !l.unprompted || l.turnSeq != seq {
			l.mu.Unlock()
			return
		}
		for _, pp := range l.pending {
			select {
			case pp.answer <- "":
			default:
			}
		}
		l.mu.Unlock()
		l.endUnpromptedTurn(seq, wire.AgentStateStopped, wire.EndedReasonCancelled)
		return
	}
	if l.running && !l.inTurn {
		// Kicked, but the turn has not begun: turn would clear stopped (#3621).
		l.stopEarly = true
	}
	if l.inTurn && !l.prompting {
		// Not with the runtime yet: session/cancel would find no turn to end.
		l.stopped = true
		if s != nil {
			s = nil
			stop = nil
		}
	}
	for _, pp := range l.pending {
		select {
		case pp.answer <- "":
		default:
		}
	}
	l.mu.Unlock()
	if s != nil {
		ctx, c := context.WithTimeout(context.Background(), 5*time.Second)
		defer c()
		if err := s.Cancel(ctx); err != nil && stop != nil {
			stop()
		} else if stop != nil {
			l.d.goJob("cancelAgain", func() { l.cancelAgain(s, seq, stop) })
		}
	} else if stop != nil {
		stop()
	}
}

// halt ends the turn and the runtime for the daemon's own reasons (an archive, a delete):
// the turn's context goes first, so the turn ends cancelled and the runtime's exit is not
// taken for a crash (#1611).
func (l *live) halt() {
	l.cancel()
	l.closeForms(true)
	l.mu.Lock()
	s, stop := l.session, l.stop
	l.session = nil
	l.mu.Unlock()
	if stop != nil {
		stop()
	}
	if s != nil {
		s.Stop()
	}
}

// cancelAgain sends session/cancel again while the same turn goes on, then ends it from
// this side: a cancel that reaches the runtime before its prompt is under way finds no
// turn to end, and the turn would wait for ever (#1296).
func (l *live) cancelAgain(s *acp.Session, seq int, stop context.CancelFunc) {
	still := func() bool {
		l.mu.Lock()
		defer l.mu.Unlock()
		return l.inTurn && l.turnSeq == seq
	}
	for range 3 {
		select {
		case <-l.d.ctx.Done():
			return
		case <-time.After(cancelAgainAfter):
		}
		if !still() {
			return
		}
		ctx, c := context.WithTimeout(context.Background(), 5*time.Second)
		err := s.Cancel(ctx)
		c()
		if err != nil {
			break
		}
	}
	if still() {
		stop()
	}
}

// cancelAgainAfter is how long a cancelled turn has to end before session/cancel goes again.
var cancelAgainAfter = time.Second

func (d *Daemon) pendingPermissions() []wire.PermissionRequest {
	d.mu.Lock()
	ls := make([]*live, 0, len(d.lives))
	for _, l := range d.lives {
		ls = append(ls, l)
	}
	d.mu.Unlock()
	out := []wire.PermissionRequest{}
	for _, l := range ls {
		l.mu.Lock()
		for _, pp := range l.pending {
			out = append(out, pp.req)
		}
		l.mu.Unlock()
	}
	return out
}

func (d *Daemon) stopAll() {
	d.mu.Lock()
	ls := make([]*live, 0, len(d.lives))
	for _, l := range d.lives {
		ls = append(ls, l)
	}
	d.mu.Unlock()
	for _, l := range ls {
		l.mu.Lock()
		s, stop := l.session, l.stop
		l.mu.Unlock()
		// A turn still starting its runtime has no session yet: its context ends it.
		if stop != nil {
			stop()
		}
		if s != nil {
			s.Stop()
		}
	}
}

// keepMode is the runtime moving itself to another mode (Claude leaving plan mode): the
// agent's mode now, as the Swift host kept it, so that the checks that read it
// (inheritedMode) see the mode it runs in, not the one it started in.
func keepMode(a *wire.Agent, id string, v wire.JSONValue) {
	values := make(map[string]wire.JSONValue, len(a.StartOptions.Values)+1)
	for k, old := range a.StartOptions.Values {
		values[k] = old
	}
	values[id] = v
	a.StartOptions.Values = values
	opts := append([]wire.ConfigOption(nil), a.AdvertisedOptions...)
	for i := range opts {
		if opts[i].ID == id {
			opts[i].CurrentValue = v
		}
	}
	a.AdvertisedOptions = opts
}

// openStartFailed ends a start whose runtime or session did not start, by why it failed:
// its sandbox, no sign-in, or the process.
func (l *live) openStartFailed(a *wire.Agent, rt *runtimeDef, account *wire.AccountProfile, err error,
	usedOwnSignIn bool, stopped func(why wire.EndedReason, say func()) bool) bool {
	d := l.d
	log.Printf("agent %s: %v", l.id, err)
	// Its sandbox first (064): a runtime that fell over because it could not set one up.
	if detail := sandboxMatch(a.RuntimeID, err.Error()); detail != "" {
		return stopped(wire.EndedReasonSandboxFailed, func() { d.recordSandboxFailure(l.id, detail, 0) })
	}
	code, detail := refusal(err)
	authRefused := code != nil && *code == authRequired
	// Codex wraps a revoked refresh token in a session/new internal error (#7770).
	codexRevoked := rt.ID == "codex" && code != nil && *code == -32603 &&
		strings.HasPrefix(err.Error(), "session/new: ") &&
		strings.Contains(strings.ToLower(detail), "refresh token was revoked")
	if usedOwnSignIn && (authRefused || codexRevoked) {
		return stopped(wire.EndedReasonSignInRefused, func() { d.recordOwnSignInEnded(a) })
	}
	// A runtime with no sign-in refuses session/new with -32000 (#1430): it is not
	// signed in, not crashed, and the Pool page says so.
	if authRefused {
		// An added account's sign-in is its own (#840): the runtime's is not in question.
		if account == nil {
			d.markNeedsSignIn(a.RuntimeID)
		}
		return stopped(wire.EndedReasonSignInRefused, func() {
			d.record(l.id, notice("error", d.credentialName(agentKey(a))+" is not signed in", err.Error()))
		})
	}
	return stopped(wire.EndedReasonProcessDied, func() { d.record(l.id, notice("error", rt.Name+" did not start", err.Error())) })
}

// keepRuntimeSession keeps the runtime's session id, whether it keeps a copy, and the
// options it said, on the agent. A prewarm (quiet) does not move the session up its list.
func (l *live) keepRuntimeSession(s *acp.Session, quiet bool) {
	d := l.d
	sessionID := string(s.ID)
	d.changeAgent(l.id, !quiet, func(a *wire.Agent) {
		a.RuntimeSessionID = &sessionID
		a.RuntimeKeepsCopy = nil
		if keepsCopy(a.RuntimeID, s.CanDelete()) {
			a.RuntimeKeepsCopy = new(true)
		}
		if opts := configOptions(s.NewResult.ConfigOptions); opts != nil {
			a.AdvertisedOptions = d.markOptions(a.RuntimeID, withAppOptions(a.RuntimeID, a.StartOptions.Values, opts))
			a.Levels = d.matchLevels(a)
		}
	})
}

// watchSessionEnd waits until the runtime's session s ends. When s is still the agent's
// session, it lets the session go, ends a turn of the runtime's own and drops its tokens.
func (l *live) watchSessionEnd(s *acp.Session) {
	d := l.d
	<-s.Done()
	l.mu.Lock()
	ours := l.session == s
	if ours {
		l.session = nil
		// Before the next runtime can start, so its stand-in is a new one.
		d.dropCredentialGrants(l.id)
	}
	l.mu.Unlock()
	if !ours {
		return
	}
	// A runtime gone in a turn of its own ends it (#4323).
	l.endUnprompted(wire.AgentStateStopped, wire.EndedReasonProcessDied)
	// A new process is a new MCP server, with a token of its own.
	d.dropAppTokens(l.id)
	// The folder of a route taken away while this ran goes now (#3127).
	if a := d.Store.Agent(l.id); a != nil && orgRouteOf(a.AccountID) != "" {
		d.sweepOrgAccountFolders()
	}
}

// pushStartOptions sends the start options the window chose (model, mode) first. What
// the runtime hands back replaces the handshake's own defaults, so the mode pill shows
// the person's choice, not the runtime's. It returns true when the runtime refused one,
// which is a notice, not a silent revert (#3082).
func (l *live) pushStartOptions(ctx context.Context, a *wire.Agent, s *acp.Session, quiet bool) bool {
	d := l.d
	var pushed []wire.ConfigOption
	refused := false
	for k, v := range a.StartOptions.Values {
		var sv string
		if json.Unmarshal(v, &sv) == nil && sv != "" {
			got, err := s.SetOption(ctx, k, sv)
			if err != nil {
				log.Printf("agent %s: set %s=%s: %v", l.id, k, sv, err)
				refused = true
				continue
			}
			if opts := configOptions(got); len(opts) > 0 {
				pushed = opts
			}
		}
	}
	if len(pushed) > 0 {
		d.changeAgent(l.id, !quiet, func(a *wire.Agent) {
			a.AdvertisedOptions = d.markOptions(a.RuntimeID, withAppOptions(a.RuntimeID, a.StartOptions.Values, pushed))
			a.Levels = d.matchLevels(a)
		})
	}
	return refused
}

// open starts the agent's runtime and its session, and is false when it did not start.
// For a turn, a runtime that will not start says why in the chat and ends the turn. Quiet
// is a prewarm (#4044): it says nothing in the chat and leaves the agent's state as it was,
// only the log saying why it did not start.
func (l *live) open(ctx context.Context, a *wire.Agent, quiet bool) bool {
	d := l.d
	// stopped ends a start that went wrong: said, and the turn ended, unless it is quiet.
	stopped := func(why wire.EndedReason, say func()) bool {
		if quiet {
			return false
		}
		if say != nil {
			say()
		}
		d.end(l, wire.AgentStateStopped, why)
		return false
	}
	say := func(kind wire.TranscriptEntryKind) {
		if !quiet {
			d.record(l.id, kind)
		}
	}
	rt := runtimeByID(a.RuntimeID)
	if rt == nil {
		log.Printf("agent %s: no runtime %s", l.id, a.RuntimeID)
		why := "This version has no runtime called " + a.RuntimeID + "."
		if a.RuntimeID == autoRuntimeID {
			why = "It is on Auto, and Auto had not picked a runtime for it."
		}
		return stopped(wire.EndedReasonRuntimeError, func() { d.record(l.id, notice("error", "It did not start", why)) })
	}
	dir := store.FolderPath(a.Cwd)
	// What the runtime starts with, read before anything is made for it (warmKey).
	key := d.warmKey(ctx, a)
	account, err := d.accountFor(a)
	var launch acp.Launch
	if err == nil {
		launch, err = d.launchOn(ctx, rt, dir, account, l.id)
	}
	if ctx.Err() != nil {
		return stopped(wire.EndedReasonCancelled, nil)
	}
	if err != nil {
		log.Printf("agent %s: %s did not start: %v", l.id, rt.Name, err)
		return stopped(wire.EndedReasonRuntimeError, func() { d.record(l.id, notice("error", rt.Name+" did not start", err.Error())) })
	}
	say(wire.TranscriptEntryKind{RuntimeNote: &wire.TranscriptEntryKindRuntimeNote{Value: "Starting " + rt.Name + "…"}})
	continuing := ""
	if a.RuntimeSessionID != nil {
		continuing = *a.RuntimeSessionID
	}
	sandbox, why := d.resolveSandbox(a.RuntimeID, a.SandboxOverride, a.StartedByAgent)
	launch, meta := withSandbox(launch, agentSessionMeta(a), a.RuntimeID, sandbox)
	launch, meta = withToolLevels(launch, meta, a.RuntimeID, d.offTools(a))
	for _, tool := range machineWorkflowToolRules(a) {
		launch.Args = append(launch.Args, "--allow-tool="+tool)
	}
	brief := d.briefFor(a)
	compatibilityMeta := withSystemPrompt(meta, a.RuntimeID, brief)
	if launch, err = withBriefFile(launch, a.RuntimeID, d.Store.Loc.Agent(string(l.id)), brief); err != nil {
		log.Printf("agent %s: the brief could not be written: %v", l.id, err)
		return stopped(wire.EndedReasonRuntimeError, func() {
			d.record(l.id, notice("error", rt.Name+" did not start", "The brief could not be written: "+err.Error()))
		})
	}
	// Codex can remove its auth file before returning the startup error.
	usedOwnSignIn := account == nil && d.usesOwnSignIn(a)
	s, err := acp.Start(ctx, launch, l, d.mcpServersFor(l.id), meta, compatibilityMeta, continuing, brief)
	if err != nil {
		d.dropAppTokens(l.id)
		d.dropCredentialGrants(l.id)
	}
	if err != nil && ctx.Err() != nil {
		return stopped(wire.EndedReasonCancelled, nil)
	}
	if err != nil {
		return l.openStartFailed(a, rt, account, err, usedOwnSignIn, stopped)
	}
	own := d.descendants(s.Pid())
	l.mu.Lock()
	l.session = s
	l.warm = warmStart{key: key, own: own}
	// A conversation begun, or begun again because the runtime lost it: the brief it
	// had lived in the history that is gone.
	l.briefDue = !s.Continued && brief != "" && !s.SupportsSystemPrompt() && !briefOutOfPrompt(a.RuntimeID)
	l.mu.Unlock()
	// Started as the host goes, after stopAll looked (#1272): it would be left running.
	if d.going() {
		s.Stop()
		return stopped(wire.EndedReasonCancelled, nil)
	}
	d.noteEffectiveSandbox(l.id, sandbox, why, !quiet)
	// The handshake says the runtime is ready, and what it takes (noteAccount).
	pc := s.Init.AgentCapabilities.PromptCapabilities
	image, audio, embedded := pc.Image, pc.Audio, pc.EmbeddedContext
	d.noteAccount(a.RuntimeID, s.SupportsSteering(), wire.ACPPromptCapabilities{Image: &image, Audio: &audio, EmbeddedContext: &embedded})
	switch {
	case s.Continued:
		say(runtimeNote("Picked the conversation back up."))
	case s.Lost:
		// Said also for a prewarm: what the agent remembers is not what the chat shows.
		d.record(l.id, runtimeNote(rt.Name+" no longer has this conversation. Carrying on in a new one; everything above is kept."))
	}
	l.keepRuntimeSession(s, quiet)
	// Work Shutdown waits for, once stopAll has ended the runtime (#4744): what it clears
	// writes into the root. Once the host is going it runs untracked, as before.
	watch := func() { l.watchSessionEnd(s) }
	if !d.goAfterTurn("session watch", watch) {
		l.d.goJob("session watch", watch)
	}
	if refused := l.pushStartOptions(ctx, a, s, quiet); refused {
		say(notice("error", rt.Name+" did not keep its mode and model",
			"Showing what it started with until the next reconnect."))
	}
	// The policy again, now the runtime has said its options: an agent with no model
	// or mode chosen runs on the runtime's own, which the check before it started
	// could not see. A refused one waits, as at the start of a turn; a prewarmed one is
	// looked at again before its turn, in run.
	if !quiet && d.holdsForPolicy(l) {
		return false
	}
	return true
}

// noticesAnswered clears the parent notices a turn told, once the runtime answers the
// prompt (#7538): its first update while prompted, or the end of the prompt.
func (l *live) noticesAnswered() {
	l.mu.Lock()
	prompting := l.prompting
	l.mu.Unlock()
	if !prompting {
		return
	}
	if turn := l.noticeTurn.Swap(nil); turn != nil {
		l.d.clearSentNotices(l.id, *turn)
	}
}
