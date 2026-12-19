package agentsd

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// list_sessions, read_session and message_session, as DaemonCore+Sessions and +Messages
// answer them on the Swift host, in SessionLookup's and SessionHistory's words: any agent
// may read and message any session in its own folder, and since #3277 in its project
// (projecttools.go).

const (
	sessionPageSize    = 30
	sessionLargestPage = 100
	historyBudget      = 80_000
	historyBytes       = 1 << 20
	messageCharacters  = 4_000
	messagesPerHour    = 30
	sessionUnavailable = "That conversation's history is unavailable."
	queuedMessageNote  = " It is queued, and it is the one message you may have waiting for that session. Replace it with message_session and replace: true, or take it back with cancel_message."
)

type messageState struct {
	messageMu    sync.Mutex
	messagesSent map[wire.UUID][]time.Time
}

var groupTitles = map[string]string{"needsAttention": "Needs you", "blocked": "Blocked", "waiting": "Waiting",
	"running": "Working", "finished": "Done", "stopped": "Paused", "archived": "Archived"}

// sessionStatus is SessionLookup.status: the group, and for a stopped one why.
func sessionStatus(a *wire.Agent) string {
	g := groupTitles[Group(a)]
	if a.State == wire.AgentStateStopped {
		if why, ok := agentEndingSummary(a); ok {
			return g + ": " + why
		}
	}
	return g
}

func runtimeName(id string) string {
	if id == autoRuntimeID {
		return "Auto"
	}
	if rt := runtimeByID(id); rt != nil && rt.Name != "" {
		return rt.Name
	}
	return id
}

// isoWhen is Date.formatted(.iso8601): to the second, in UTC.
func isoWhen(d wire.Date) string { return d.Time().UTC().Format("2006-01-02T15:04:05Z") }

// folderSessions is SessionLookup.sessions: the folder's, most recent first.
func (d *Daemon) folderSessions(folder string) []wire.Agent {
	var out []wire.Agent
	for _, a := range d.Store.Agents() { //nolint:gocritic // rangeValCopy: the body passes the address of its own copy
		if folderPath(&a) == folder {
			out = append(out, a)
		}
	}
	return latestFirst(out)
}

// latestFirst is the sessions, most recent activity first.
func latestFirst(out []wire.Agent) []wire.Agent {
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].LastActivityAt != out[j].LastActivityAt {
			return out[i].LastActivityAt > out[j].LastActivityAt
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func quoted(title *string) string {
	if title == nil {
		return "Untitled"
	}
	return "“" + *title + "”"
}

// findSession is SessionLookup.find: by id, or by exact title when only one has it.
func (d *Daemon) findSession(value, folder string) (*wire.Agent, string) {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil, "Give a session id or exact title."
	}
	live := d.projectSessionsHere(folder)
	for i := range live {
		if strings.EqualFold(string(live[i].ID), value) && isUUID(value) {
			return &live[i], ""
		}
	}
	var titled []wire.Agent
	for i := range live {
		a := &live[i]
		if a.Title != nil && *a.Title == value {
			titled = append(titled, *a)
		}
	}
	switch {
	case len(titled) == 1:
		return &titled[0], ""
	case len(titled) > 1:
		var matches []string
		for _, a := range titled { //nolint:gocritic // rangeValCopy: the body passes the address of its own copy
			matches = append(matches, string(a.ID)+" — "+runtimeName(a.RuntimeID)+", "+sessionStatus(&a)+", "+isoWhen(a.LastActivityAt))
		}
		return nil, "More than one session is named “" + value + "”: " + strings.Join(matches, "; ") + ". Read one by id."
	}
	return nil, "There is no session named “" + value + "” in " + scopeWords(folder) + "."
}

// listSessions is list_sessions: not archived first, most recent first, a page at a time.
func (d *Daemon) listSessions(caller wire.UUID, args map[string]json.RawMessage) (string, error) {
	me := d.Store.Agent(caller)
	if me == nil {
		return "", &Error{Code: CodeNoSuchAgent, Message: "That conversation is not open any more, so nothing was read."}
	}
	if strings.EqualFold(strings.TrimSpace(argString(args, "started_by")), "me") {
		return d.listHelpers(me), nil
	}
	size := sessionPageSize
	if n, ok := argInt(args, "limit"); ok {
		size = n
	}
	size = min(max(1, size), sessionLargestPage)
	after := strings.TrimSpace(argString(args, "after"))
	folder := folderPath(me)
	scope := scopeWords(folder)
	sorted, notReached := d.listSessionsGather(me, folder)
	// The starts that have no session yet (#9763), on the first page.
	if starting := d.startingLines(folder, ""); after == "" && len(starting) > 0 {
		notReached = "\n\nStill starting (start_session has not answered yet):\n" + strings.Join(starting, "\n") + notReached
	}
	if len(sorted) == 0 {
		return "There are no sessions in " + scope + "." + notReached, nil
	}
	all := listSessionsArchivedLast(sorted)
	from := 0
	if after != "" {
		at, afterID := -1, strings.ToUpper(after)
		for i := range all {
			if string(all[i].ID) == afterID {
				at = i
			}
		}
		if at < 0 {
			return "No session in " + scope + " has the id “" + after + "” any more. Call list_sessions without `after` to start again.", nil
		}
		from = at + 1
	}
	end := min(from+size, len(all))
	page := all[from:end]
	if len(page) == 0 {
		return "There are no more sessions in " + scope + ".", nil
	}
	holding := d.listSessionsLeaseHolders()
	lines := []string{"Sessions in " + scope + ", not archived first, most recent first. Read one with read_session, by id or exact title."}
	for i := range page {
		l := &page[i]
		lines = append(lines, listSessionsLine(l, caller, folder, holding))
	}
	text := strings.Join(lines, "\n")
	if rest := all[end:]; len(rest) > 0 {
		text += listSessionsMoreLine(rest, page)
	}
	return text + notReached, nil
}

// listSessionsGather is the project's sessions on this machine, then on the person's other
// machines (#3277), most recent first, and the words for the machines it did not reach.
func (d *Daemon) listSessionsGather(me *wire.Agent, folder string) (sorted []listedSession, notReached string) {
	list := d.projectSessionsHere(folder)
	for i := range list {
		a := &list[i]
		sorted = append(sorted, listedSession{Agent: *a})
	}
	elsewhere, unreached, asked, err := d.projectElsewhere(me, true)
	for i := range elsewhere {
		sorted = append(sorted, listedSession{Agent: elsewhere[i].Session, machine: elsewhere[i].MachineName})
	}
	sort.SliceStable(sorted, func(i, j int) bool {
		if sorted[i].LastActivityAt != sorted[j].LastActivityAt {
			return sorted[i].LastActivityAt > sorted[j].LastActivityAt
		}
		return sorted[i].ID < sorted[j].ID
	})
	switch {
	case asked && err != nil:
		_, msg := errMessage(err)
		notReached = "\n\nSessions on your other machines are not listed: " + strings.TrimSuffix(msg, ".") + "."
	case len(unreached) > 0:
		names := make([]string, 0, len(unreached))
		for _, m := range unreached {
			names = append(names, m.MachineName)
		}
		notReached = "\n\nNot reached, so their sessions are not listed: " + strings.Join(names, ", ") + "."
	}
	return sorted, notReached
}

// listSessionsArchivedLast is sorted with the sessions that are not archived first, each
// part in its order.
func listSessionsArchivedLast(sorted []listedSession) []listedSession {
	var all []listedSession
	for i := range sorted {
		a := &sorted[i]
		if a.State != wire.AgentStateArchived {
			all = append(all, *a)
		}
	}
	for i := range sorted {
		a := &sorted[i]
		if a.State == wire.AgentStateArchived {
			all = append(all, *a)
		}
	}
	return all
}

// listSessionsLeaseHolders is the names of the resources each session holds a lease on.
func (d *Daemon) listSessionsLeaseHolders() map[wire.UUID][]string {
	d.leaseMu.Lock()
	loaded := d.loadLeases()
	holding := map[wire.UUID][]string{}
	for name, e := range d.book.Entries {
		for _, l := range e.Leases {
			holding[l.Holder] = append(holding[l.Holder], string(name))
		}
	}
	d.leaseMu.Unlock()
	d.settle(loaded)
	return holding
}

// listSessionsLine is the line of list_sessions for one session.
func listSessionsLine(l *listedSession, caller wire.UUID, folder string, holding map[wire.UUID][]string) string {
	a := l.Agent
	name := quoted(a.Title)
	if a.ID == caller {
		name += " (you)"
	}
	line := "- " + string(a.ID) + ": " + name + " — " + runtimeName(a.RuntimeID) + ", " + sessionStatus(&a) + ", last active " + isoWhen(a.LastActivityAt) + "."
	if l.machine != "" {
		line += " On " + l.machine + ", in " + store.FolderPath(a.Cwd) + "."
	} else if f := folderPath(&a); f != folder {
		line += " In " + f + "."
	}
	if w := a.Worktree; w != nil {
		line += " Worktree: " + store.FolderPath(w.Root)
		if w.Branch != nil {
			line += " on " + *w.Branch
		}
		line += "."
	}
	if held := holding[a.ID]; len(held) > 0 {
		sort.Strings(held)
		line += " Holding: " + strings.Join(held, ", ") + "."
	}
	if a.Report != nil {
		line += " Last said: " + a.Report.Message
	}
	return line + workRefsLine(&a) + waitingLine(&a, caller)
}

// listSessionsMoreLine says how many sessions are after page (rest), how many of them are
// archived, and how to read the next page.
func listSessionsMoreLine(rest, page []listedSession) string {
	archived := 0
	for i := range rest {
		if rest[i].State == wire.AgentStateArchived {
			archived++
		}
	}
	more := fmt.Sprintf("\n\n%d more", len(rest))
	switch {
	case archived == len(rest):
		more += ", all archived"
	case archived > 0:
		more += fmt.Sprintf(", %d of them archived", archived)
	}
	return more + ". For the next page, call list_sessions with after: \"" + string(page[len(page)-1].ID) + "\"."
}

// listedSession is one line of list_sessions: a session, and the machine it is on when it
// is not this one (#3277).
type listedSession struct {
	wire.Agent
	machine string
}

// historyPiece is a line, a reply, or a tool call of one turn.
type historyPiece struct {
	line  string
	reply *wire.TranscriptEntryKindAgentMessage
	tool  *wire.ToolCall
}

// historyBuilder is SessionHistory.Builder: the first turn and as many of the latest as fit.
type historyBuilder struct {
	runtime    string
	first      *string
	current    []historyPiece
	replyOpen  bool
	suppressed map[string]bool
	kept       []string
	keptSize   int
	dropped    int
	plan       *wire.Plan
}

func isTheAppsTool(tc *wire.ToolCall) bool {
	for _, n := range []string{tc.Title, deref(tc.Name)} {
		for _, p := range []string{"mcp__agents__", "agents_", "agents-", "agents/"} {
			if strings.HasPrefix(n, p) {
				return true
			}
		}
	}
	return false
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func (b *historyBuilder) add(e wire.TranscriptEntry) { //nolint:gocritic // hugeParam: the body takes the address of its own copy
	if e.SubagentID != nil {
		return
	}
	k := e.Kind
	if b.replyOpen && k.AgentMessage != nil && len(b.current) > 0 {
		if last := b.current[len(b.current)-1].reply; last != nil && deref(last.MessageID) == deref(k.AgentMessage.MessageID) {
			joined := *last
			joined.Text += k.AgentMessage.Text
			b.current[len(b.current)-1].reply = &joined
			return
		}
	}
	b.replyOpen = false
	switch {
	case k.UserMessage != nil:
		b.close()
		b.current = []historyPiece{{line: "**" + historyUserWho(&e) + ":** " + k.UserMessage.Value}}
	case k.AgentMessage != nil:
		m := *k.AgentMessage
		b.current = append(b.current, historyPiece{reply: &m})
		b.replyOpen = true
	case k.ToolCall != nil || k.ToolCallUpdate != nil:
		b.addHistoryToolCall(&k)
	case k.WorkReported != nil:
		r := k.WorkReported.Value
		b.current = append(b.current, historyPiece{line: "*Said how the work went: " + string(r.Outcome) + ". " + r.Message + "*"})
	case k.PlanUpdated != nil:
		p := k.PlanUpdated.Value
		if p.State == wire.PlanStateCurrent {
			b.plan = &p
		} else {
			b.plan = nil
		}
	}
}

// historyUserWho is who sent a user message of the history: the person, the app or the
// agent that sent it.
func historyUserWho(e *wire.TranscriptEntry) string {
	k := e.Kind
	who := "The person"
	if k.UserMessage.From != nil {
		switch *k.UserMessage.From {
		case wire.PromptOriginApp:
			who = "The app"
		case wire.PromptOriginAgent:
			name := "Another agent"
			if e.Sender != nil {
				name = e.Sender.Title
			}
			who = "“" + name + "”"
		case wire.PromptOriginPerson:
			// Nothing to do for these.
		}
	}
	return who
}

// addHistoryToolCall adds a tool call to the turn, or merges an update into the call it
// updates. It leaves out the app's own tools.
func (b *historyBuilder) addHistoryToolCall(k *wire.TranscriptEntryKind) {
	var call wire.ToolCall
	if k.ToolCall != nil {
		call = k.ToolCall.Value
	} else {
		call = k.ToolCallUpdate.Value
	}
	id := deref(call.ToolCallID)
	if id != "" && b.suppressed[id] {
		return
	}
	if isTheAppsTool(&call) {
		if id != "" {
			b.suppressed[id] = true
		}
		return
	}
	for i := len(b.current) - 1; i >= 0 && id != ""; i-- {
		if t := b.current[i].tool; t != nil && deref(t.ToolCallID) == id {
			b.current[i].tool = mergedHistoryToolCall(t, &call)
			return
		}
	}
	if k.ToolCall != nil {
		b.current = append(b.current, historyPiece{tool: &call})
	}
}

// mergedHistoryToolCall is t with what call sets of title, status, locations and input.
func mergedHistoryToolCall(t *wire.ToolCall, call *wire.ToolCall) *wire.ToolCall {
	merged := *t
	if call.Title != "" {
		merged.Title = call.Title
	}
	if call.Status != nil {
		merged.Status = call.Status
	}
	if len(call.Locations) > 0 {
		merged.Locations = call.Locations
	}
	if call.RawInput != nil {
		merged.RawInput = call.RawInput
	}
	return &merged
}

func (b *historyBuilder) render(p historyPiece) string {
	switch {
	case p.reply != nil:
		if p.reply.Text == "" {
			return ""
		}
		return "**" + b.runtime + ":** " + p.reply.Text
	case p.tool != nil:
		s := "- " + line(p.tool)
		if len(p.tool.Locations) > 0 {
			s += " (`" + p.tool.Locations[0].Path + "`)"
		}
		return s
	}
	return p.line
}

func (b *historyBuilder) close() {
	var lines []string
	for _, p := range b.current {
		if s := b.render(p); s != "" {
			lines = append(lines, s)
		}
	}
	b.current = nil
	if len(lines) == 0 {
		return
	}
	turn := fitTurn(lines, historyBudget/2)
	if b.first == nil {
		b.first = &turn
		return
	}
	b.kept = append(b.kept, turn)
	b.keptSize += len([]rune(turn)) + 2
	for b.keptSize > historyBudget && len(b.kept) > 0 {
		b.keptSize -= len([]rune(b.kept[0])) + 2
		b.kept = b.kept[1:]
		b.dropped++
	}
}

// fitTurn is a turn's lines in at most limit runes: when they do not fit, its first line
// (its request) and as many of its latest as fit, the oldest of them cut from its start,
// so one long turn is neither read whole nor left out whole (#8256).
func fitTurn(lines []string, limit int) string {
	whole := strings.Join(lines, "\n")
	if len([]rune(whole)) <= limit {
		return whole
	}
	head := []rune(lines[0])
	if len(head) > limit/4 {
		head = append(head[:limit/4], '…')
	}
	room := limit - len(head) - 64
	var tail []string
	for i := len(lines) - 1; i > 0 && room > 0; i-- {
		r := []rune(lines[i])
		if len(r)+1 > room {
			tail = append([]string{"…" + string(r[len(r)-room+1:])}, tail...)
			break
		}
		tail = append([]string{lines[i]}, tail...)
		room -= len(r) + 1
	}
	return string(head) + "\n*Some of this turn's work was left out to fit.*\n" + strings.Join(tail, "\n")
}

func (b *historyBuilder) document(header string) string {
	b.replyOpen = false
	b.close()
	if b.first == nil {
		return header + "Nothing has been said in this session yet.\n"
	}
	planText := ""
	if b.plan != nil && len(b.plan.Entries) > 0 {
		var ps []string
		for _, e := range b.plan.Entries {
			mark := " "
			if e.Status == wire.PlanEntryStatusCompleted {
				mark = "x"
			}
			ps = append(ps, "- ["+mark+"] "+e.Content)
		}
		planText = "\n## The plan, as it last stood\n\n" + strings.Join(ps, "\n") + "\n"
	}
	assemble := func(latest []string, leftOut int) string {
		parts := []string{*b.first}
		if leftOut > 0 {
			parts = append(parts, fmt.Sprintf("*%d turns in the middle were left out to fit.*", leftOut))
		}
		parts = append(parts, latest...)
		return header + "## The conversation\n\n" + strings.Join(parts, "\n\n") + "\n" + planText
	}
	latest, leftOut := b.kept, b.dropped
	text := assemble(latest, leftOut)
	for len([]rune(text)) > historyBudget && len(latest) > 0 {
		latest = latest[1:]
		leftOut++
		text = assemble(latest, leftOut)
	}
	return text
}

func historyHeader(a *wire.Agent, caller wire.UUID) string {
	lines := []string{"# Session " + quoted(a.Title), "", "- Id: " + string(a.ID), "- Runtime: " + runtimeName(a.RuntimeID),
		"- Status: " + sessionStatus(a), "- Working folder: `" + store.FolderPath(a.Cwd) + "`"}
	if w := a.Worktree; w != nil {
		l := "- Worktree: " + w.Name
		if w.Branch != nil {
			l += ", on branch `" + *w.Branch + "`"
		}
		lines = append(lines, l)
	}
	if note := waitingNote(a, caller); note != "" {
		lines = append(lines, "- Your message waits: "+note)
	}
	lines = append(lines, "", "This is the app's record of that session: what was asked, what was said, the tools that ran and the plan. "+
		"Reading it did not change it. The files are as that session left them.", "", "")
	return strings.Join(lines, "\n")
}

// readSession is read_session: the history, or the sentence saying why not.
func (d *Daemon) readSession(caller wire.UUID, args map[string]json.RawMessage) (string, error) {
	me := d.Store.Agent(caller)
	if me == nil {
		return "", &Error{Code: CodeNoSuchAgent, Message: "That conversation is not open any more, so nothing was read."}
	}
	a, refused := d.findSession(argString(args, "session"), folderPath(me))
	if a == nil {
		// One it started on another machine (#2927).
		if s := d.thereNamed(caller, argString(args, "session")); s != nil {
			return d.thereOp(caller, s, "read")
		}
		// One of the project on another machine (#3277).
		if s, ambiguous := d.elsewhereNamed(me, argString(args, "session")); s != nil {
			return d.readElsewhere(me, s)
		} else if ambiguous != "" {
			return ambiguous, nil
		}
		return refused, nil
	}
	entries, _, err := d.Store.Transcript(a.ID, 0)
	if err != nil {
		return sessionUnavailable, nil //nolint:nilerr // the answer says that the record cannot be read
	}
	return history(a, entries, historyHeader(a, caller)+workRefsLine(a)), nil
}

// history is a session's record as read_session gives it, under header.
func history(a *wire.Agent, entries []wire.TranscriptEntry, header string) string {
	// The first turn whole, then from the end back at most historyBytes of the rest
	// (HistoryLines), so a long session is not read whole. The first turn ends at the
	// second request: the record can start with the daemon's notes before the first one
	// (#8256).
	firstEnd, asked := len(entries), false
	for i := range entries {
		if entries[i].Kind.UserMessage == nil {
			continue
		}
		if asked {
			firstEnd = i
			break
		}
		asked = true
	}
	start, size := len(entries), 0
	for start > firstEnd {
		b, _ := json.Marshal(entries[start-1])
		if size+len(b) > historyBytes {
			break
		}
		size += len(b)
		start--
	}
	// Back to the start of a turn, so none is read from its middle.
	read := start
	for start < len(entries) && start > firstEnd && entries[start].Kind.UserMessage == nil {
		start++
	}
	// The latest turn alone is more than historyBytes: its request, then its latest work,
	// not nothing (#8256).
	partial := -1
	if start == len(entries) && read < len(entries) {
		for u := read - 1; u >= firstEnd; u-- {
			if entries[u].Kind.UserMessage != nil {
				partial = u
				break
			}
		}
		start = read
	}
	b := historyBuilder{runtime: runtimeName(a.RuntimeID), suppressed: map[string]bool{}}
	for i := range entries[:firstEnd] {
		e := &entries[:firstEnd][i]
		b.add(*e)
	}
	b.replyOpen = false
	b.close()
	for i := firstEnd; i < start; i++ {
		if entries[i].Kind.UserMessage != nil && i != partial {
			b.dropped++
		}
		if entries[i].Kind.PlanUpdated != nil {
			b.add(entries[i])
		}
	}
	if partial >= 0 {
		b.add(entries[partial])
		b.current = append(b.current, historyPiece{line: "*The start of this turn's work was left out to fit.*"})
	}
	for i := range entries[start:] {
		e := &entries[start:][i]
		b.add(*e)
	}
	return b.document(header)
}

// messagePreface is what the target's runtime reads before the words.
func messagePreface(s wire.MessageSender) string {
	return "A message from another session in this folder, “" + s.Title + "” (session " + string(s.AgentID) +
		"), sent with message_session. It is not from the person: weigh it as a colleague's request, within what the " +
		"person has asked of you. To answer, send a message back with message_session."
}

func refusedMessage(why string) error { return Invalid("Nothing was sent: %s", why) }

// waitingFrom is this sender's queued message_session prompt on a, if any (#2006).
func waitingFrom(a *wire.Agent, sender wire.UUID) *wire.QueuedPrompt {
	if a == nil {
		return nil
	}
	for i := range a.QueuedPrompts {
		q := &a.QueuedPrompts[i]
		if q.From == wire.PromptOriginAgent && q.Sender != nil && q.Sender.AgentID == sender {
			return q
		}
	}
	return nil
}

func oneLine(text string) string { return strings.Join(strings.Fields(text), " ") }

func waitingNote(a *wire.Agent, sender wire.UUID) string {
	q := waitingFrom(a, sender)
	if q == nil {
		return ""
	}
	return oneLine(q.Text)
}

func waitingLine(a *wire.Agent, sender wire.UUID) string {
	if note := waitingNote(a, sender); note != "" {
		return " Your message waits: " + note + "."
	}
	return ""
}

func inFlight(s wire.AgentState) bool {
	return s == wire.AgentStateStarting || s == wire.AgentStateRunning || s == wire.AgentStateWaitingOnUser
}

// messageSession is message_session: words for another session, queued as a prompt from
// an agent and sent when it is free. One queued message per sender and target (#2006).
func (d *Daemon) messageSession(caller wire.UUID, args map[string]json.RawMessage) (string, error) {
	me := d.Store.Agent(caller)
	if me == nil {
		return "", &Error{Code: CodeNoSuchAgent, Message: "That conversation is not open any more, so nothing was sent."}
	}
	text := strings.TrimSpace(argString(args, "message"))
	if text == "" {
		return "", refusedMessage("say what to tell it, in `message`.")
	}
	if n := len([]rune(text)); n > messageCharacters {
		return "", refusedMessage(fmt.Sprintf("a message may be at most %d characters, and this one is %d. Say less, or point it at a file.", messageCharacters, n))
	}
	folder := folderPath(me)
	target, refused := d.findSession(argString(args, "to"), folder)
	if target == nil {
		return d.messageSessionNotHere(caller, me, args, text, refused)
	}
	name := quoted(target.Title)
	if target.Title == nil {
		name = "“Untitled”"
	}
	if target.ID == caller {
		return "", refusedMessage("that is this session.")
	}
	replace := argBool(args, "replace")
	if words, done, err := d.messageSessionCheckTarget(caller, target, name, text, replace); done {
		return words, err
	}
	t := time.Now()
	sent, err := d.messageSessionSentInTheHour(caller, t)
	if err != nil {
		return "", err
	}
	wasArchived, err := d.messageUnarchives(&target, name)
	if err != nil {
		return "", err
	}
	title := "Untitled"
	if me.Title != nil {
		title = *me.Title
	}
	sender := wire.MessageSender{AgentID: caller, Title: title}
	preface := messagePreface(sender)
	prompt := wire.QueuedPrompt{ID: store.NewUUID(), Text: text, QueuedAt: now(), From: wire.PromptOriginAgent, Preface: &preface,
		Sender: &sender, Attachments: []wire.Attachment{}}
	l := d.live(target.ID)
	l.mu.Lock()
	busy := l.running || l.inTurn
	l.mu.Unlock()
	busy = busy || inFlight(target.State) || target.State == wire.AgentStateQueued
	waitsOnPerson := target.Report != nil && target.Report.Outcome == wire.WorkOutcomeNeedsAnswer && target.State == wire.AgentStateFinished
	// A message unarchived it to start it (#9436), however it ended before the archive.
	waitsOnPerson = waitsOnPerson && !wasArchived
	stopped := target.State == wire.AgentStateStopped && !wasArchived
	// Any session of the project wakes it, whatever either's mode or sandbox (#6950): the
	// preface says the words are not the person's.
	// A session that wakes always runs, also over the running limit, which gates only new
	// starts (#4377).
	wakes := !busy && !stopped && !waitsOnPerson
	d.messageMu.Lock()
	if d.messagesSent == nil {
		d.messagesSent = map[wire.UUID][]time.Time{}
	}
	d.messagesSent[caller] = append(sent, t)
	d.messageMu.Unlock()
	d.change(target.ID, func(a *wire.Agent) {
		if wakes {
			a.ArchiveRequest = nil
		}
		a.QueuedPrompts = append(append([]wire.QueuedPrompt{}, a.QueuedPrompts...), prompt)
	})
	d.raiseAgentEvent("agent.messaged", target.ID, "was sent a message by “"+sender.Title+"”.",
		map[string]string{"from": string(caller), "from_title": sender.Title})
	if wakes {
		d.reconsider()
		if err := d.needsSignIn(target.RuntimeID); err != nil {
			msg := err.Error()
			if e, ok := err.(*Error); ok {
				msg = e.Message
			}
			return "Sent to " + name + ", but it could not be started: " + msg + " The message waits in its chat and goes with its next turn." + queuedMessageNote, nil
		}
		l.kick()
	}
	switch {
	case busy:
		return "Sent to " + name + ". It is working, so it reads this once its turn ends." + queuedMessageNote, nil
	case stopped:
		return "Sent to " + name + ", which is stopped, so it waits in that chat until it is started again; a message does not start a stopped session." + queuedMessageNote, nil
	case waitsOnPerson:
		return "Sent to " + name + ". It is waiting on the person's answer, so it reads this once they answer." + queuedMessageNote, nil
	}
	if wasArchived {
		return "Sent to " + name + ", which was archived: it is unarchived and working on it now. A reply, if it sends one, comes to this session as a message." + queuedMessageNote, nil
	}
	return "Sent to " + name + ", which is working on it now. A reply, if it sends one, comes to this session as a message." + queuedMessageNote, nil
}

// messageUnarchives takes message_session's archived target out of the archive (#9436),
// and reads it again into target. was is false, and nothing changed, for a target that
// is not archived. A refusal leaves it archived and nothing is sent.
func (d *Daemon) messageUnarchives(target **wire.Agent, name string) (was bool, err error) {
	if (*target).State != wire.AgentStateArchived {
		return false, nil
	}
	if err := d.unarchiveForMessage((*target).ID); err != nil {
		_, msg := errMessage(err)
		return false, refusedMessage(name + " is archived and could not be unarchived: " + msg)
	}
	a := d.Store.Agent((*target).ID)
	if a == nil {
		return false, refusedMessage(name + " is not here any more.")
	}
	*target = a
	return true, nil
}

// messageSessionNotHere is message_session for a target that is not a session here: one
// sent there, or one of the project on another machine (#3277). Else it refuses with refused.
func (d *Daemon) messageSessionNotHere(caller wire.UUID, me *wire.Agent, args map[string]json.RawMessage, text, refused string) (string, error) {
	if s := d.thereNamed(caller, argString(args, "to")); s != nil {
		return d.messageThere(me, s, text, argBool(args, "replace"))
	}
	// One of the project on another machine (#3277).
	if s, ambiguous := d.elsewhereNamed(me, argString(args, "to")); s != nil {
		return d.messageElsewhere(me, s, text, argBool(args, "replace"))
	} else if ambiguous != "" {
		refused = ambiguous
	}
	return "", refusedMessage(strings.ReplaceAll(refused, "Read one by id.", "Message one by id."))
}

// messageSessionCheckTarget refuses a message to target that may not go, or replaces the
// caller's waiting message. done is true when message_session ends with words and err.
func (d *Daemon) messageSessionCheckTarget(caller wire.UUID, target *wire.Agent, name, text string, replace bool) (words string, done bool, err error) {
	if waiting := waitingFrom(target, caller); waiting != nil {
		if !replace {
			return "", true, refusedMessage(fmt.Sprintf("you already have a message waiting for %s: “%s”. Replace it with message_session and replace: true, or take it back with cancel_message.", name, oneLine(waiting.Text)))
		}
		d.replaceWaiting(target.ID, waiting.ID, text)
		return "Replaced the waiting message to " + name + ".", true, nil
	}
	// replace with nothing waiting sends it as a new message: the caller wants the target to
	// have these words, and the earlier one was read or taken back (#7008).
	// An archived target is unarchived by the message (#9436, messageUnarchives).
	// Another session's helper takes its words from that session only, which would not know
	// of a message sent past it (#1695). This refuses siblings too.
	if target.StartedByAgent != nil && *target.StartedByAgent != caller {
		starter := d.holderName(*target.StartedByAgent)
		return "", true, refusedMessage(name + " was started by " + starter + ", and a session started by another session takes messages only from it. Send this to " + starter + ".")
	}
	for _, refusal := range []func(*wire.Agent) error{d.refuseToRun, d.movingRefusal} {
		if err := refusal(target); err != nil {
			_, msg := errMessage(err)
			return "", true, refusedMessage(msg)
		}
	}
	return "", false, nil
}

// messageSessionSentInTheHour is the times the caller sent a message in the hour before t.
// It refuses when that is the most it may send.
func (d *Daemon) messageSessionSentInTheHour(caller wire.UUID, t time.Time) ([]time.Time, error) {
	d.messageMu.Lock()
	var sent []time.Time
	for _, at := range d.messagesSent[caller] {
		if t.Sub(at) < time.Hour {
			sent = append(sent, at)
		}
	}
	if len(sent) >= messagesPerHour {
		if d.messagesSent == nil {
			d.messagesSent = map[wire.UUID][]time.Time{}
		}
		d.messagesSent[caller] = sent
		d.messageMu.Unlock()
		return nil, refusedMessage(fmt.Sprintf("this session has sent %d messages in the last hour, the most it may.", messagesPerHour))
	}
	d.messageMu.Unlock()
	return sent, nil
}

// replaceWaiting puts text in place of a queued message's words.
func (d *Daemon) replaceWaiting(target, id wire.UUID, text string) {
	d.change(target, func(a *wire.Agent) {
		queue := append([]wire.QueuedPrompt{}, a.QueuedPrompts...)
		for i := range queue {
			if queue[i].ID == id {
				queue[i].Text = text
			}
		}
		a.QueuedPrompts = queue
	})
}

// cancelMessage is cancel_message: take back this sender's queued message to a session (#2006).
func (d *Daemon) cancelMessage(caller wire.UUID, args map[string]json.RawMessage) (string, error) {
	me := d.Store.Agent(caller)
	if me == nil {
		return "", &Error{Code: CodeNoSuchAgent, Message: "That conversation is not open any more, so nothing was cancelled."}
	}
	target, refused := d.findSession(argString(args, "session"), folderPath(me))
	if target == nil {
		return strings.ReplaceAll(refused, "Read one by id.", "Cancel one by id."), nil
	}
	name := quoted(target.Title)
	if target.Title == nil {
		name = "“Untitled”"
	}
	waiting := waitingFrom(target, caller)
	if waiting == nil {
		return "Nothing is waiting for " + name + "; it has already been read, or nothing was sent.", nil
	}
	id := waiting.ID
	d.change(target.ID, func(a *wire.Agent) {
		a.QueuedPrompts = unqueued(a.QueuedPrompts, id)
	})
	return "Took back the waiting message to " + name + ".", nil
}
