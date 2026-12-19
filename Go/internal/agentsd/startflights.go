package agentsd

import (
	"encoding/json"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// A start_session call can outlast the caller's wait (#9763): the runtime's client gives
// up at about a minute, and the worktree is made before the session is saved. The daemon
// keeps each start from before that work until it ends, and one that outlasted its caller's
// wait for a short time more. A second call
// with the same arguments gets the first call's answer, list_sessions
// shows the start while it runs, and a worktree that a session or a start uses is refused.

var (
	// startHoldLimit is how long start_session waits for the start. The client's own wait
	// is about a minute, as with formHoldLimit, so the answer comes back first.
	startHoldLimit = 45 * time.Second
	// startSameWindow is how long a start that outlasted its caller's wait, and then
	// succeeded, is the answer to the same call.
	startSameWindow = 2 * time.Minute
)

// startFlights is the daemon's starts that are going or just ended, by startFlightKey.
// mu is taken before the store's lock, and never while a start's work runs.
type startFlights struct {
	mu    sync.Mutex
	byKey map[string]*startFlight
	// slow, when set, runs before each start's work: a test holds the start there.
	slow func()
}

// startFlight is one start_session call. note, err and finished are set once, under
// startFlights.mu, before done closes.
type startFlight struct {
	key      string
	caller   wire.UUID
	folder   string
	title    string
	labels   []string
	worktree string // startWorktreeWord of the worktree it named
	late     bool // a caller was told that it is still starting
	done     chan struct{}
	note     string
	err      error
	finished time.Time
}

// startSession is start_session. It answers within startHoldLimit: a start that takes
// longer keeps going, and the answer says so.
func (d *Daemon) startSession(caller wire.UUID, args map[string]json.RawMessage) (string, error) {
	me := d.Store.Agent(caller)
	prompt := strings.TrimSpace(argString(args, "prompt"))
	labels, err := stringList(args, "labels")
	if me == nil || prompt == "" || err != nil {
		return d.startSessionNow(caller, args) // it refuses these
	}
	f, again, err := d.beginStart(me, prompt, labels, args)
	if err != nil {
		return "", err
	}
	if !again {
		run := func() {
			note, err := "", error(&Error{Code: CodeInternal, Message: "Nothing was started: the start failed. Try again."})
			defer func() { d.endStart(f, note, err) }() // also when the start panics
			if d.starts.slow != nil {
				d.starts.slow()
			}
			note, err = d.startSessionNow(caller, args)
		}
		if !d.goJobAt("start session", callerSite(0), run) {
			d.endStart(f, "", &Error{Code: CodeInternal, Message: "Nothing was started: this machine's host is stopping."})
		}
	}
	timer := time.NewTimer(startHoldLimit)
	defer timer.Stop()
	select {
	case <-f.done:
	case <-timer.C:
		d.starts.mu.Lock()
		going := f.finished.IsZero()
		f.late = going
		d.starts.mu.Unlock()
		if going {
			return "The session is still starting, and has no id yet. Do not start another: list_sessions shows it as starting, " +
				"and the same start_session call (the same arguments) gives back this session, not a new one.", nil
		}
	}
	if again && f.err == nil {
		return "This is the session that the same start_session call started before, not a new one. " + f.note, nil
	}
	return f.note, f.err
}

// beginStart is the start that the same call already made (again is true), or a new one.
// It refuses a worktree that a session or another start uses.
func (d *Daemon) beginStart(me *wire.Agent, prompt string, labels []string, args map[string]json.RawMessage) (f *startFlight, again bool, err error) {
	folder := folderPath(me)
	key := startFlightKey(me.ID, prompt, labels, args)
	word := ""
	if !d.helperUsesMachine(args) {
		word = startWorktreeWord(argString(args, "worktree"))
	}
	now := time.Now()
	d.starts.mu.Lock()
	defer d.starts.mu.Unlock()
	for k, old := range d.starts.byKey {
		if !old.finished.IsZero() && (now.Sub(old.finished) > startSameWindow || d.startEnded(old)) {
			delete(d.starts.byKey, k)
		}
	}
	if old := d.starts.byKey[key]; old != nil {
		return old, true, nil
	}
	if who := d.worktreeUser(me.ID, folder, word); who != "" {
		return nil, false, &Error{Code: wire.FailureNotAWorktree, Message: "Nothing was started: " + who + " uses the worktree " +
			strings.TrimSpace(argString(args, "worktree")) + ", and two sessions cannot share one. Stop that session first, or name another worktree."}
	}
	f = &startFlight{key: key, caller: me.ID, folder: folder, title: titleFrom(prompt), labels: labels, worktree: word, done: make(chan struct{})}
	if d.starts.byKey == nil {
		d.starts.byKey = map[string]*startFlight{}
	}
	d.starts.byKey[key] = f
	return f, false, nil
}

// endStart records how the start ended. A start that failed is forgotten, so the same
// call tries again. So is one that answered its caller in time: the same call is then a
// new start, as before. Only a start whose caller was told to wait is kept.
func (d *Daemon) endStart(f *startFlight, note string, err error) {
	d.starts.mu.Lock()
	defer d.starts.mu.Unlock()
	f.note, f.err, f.finished = note, err, time.Now()
	if err != nil || !f.late {
		delete(d.starts.byKey, f.key)
	}
	close(f.done)
}

// startEnded is whether the session that a finished start made has stopped or been
// archived: the same call then starts a new one.
func (d *Daemon) startEnded(f *startFlight) bool {
	id := uuidIn.FindString(f.note)
	if id == "" {
		return false
	}
	a := d.Store.Agent(wire.UUID(strings.ToUpper(id)))
	return a != nil && !usesWorktree(a.State)
}

// startFlightKey is the caller and every argument of the call, with the prompt trimmed
// and the labels in any order. Another runtime, machine or worktree is another start.
func startFlightKey(caller wire.UUID, prompt string, labels []string, args map[string]json.RawMessage) string {
	same := make(map[string]json.RawMessage, len(args))
	for k, v := range args {
		same[k] = v
	}
	sorted := append([]string(nil), labels...)
	sort.Strings(sorted)
	same["prompt"], _ = json.Marshal(prompt)
	same["labels"], _ = json.Marshal(sorted)
	raw, _ := json.Marshal(same)
	return string(caller) + "\n" + canonicalJSON(raw)
}

// startWorktreeWord is the name that a worktree argument, a worktree's name or its branch
// share: agents/fix-1, origin/agents/fix-1 and fix-1 are the worktree fix-1 (#6033). It
// is "" for no worktree and for "new", which makes a worktree of its own each time.
func startWorktreeWord(written string) string {
	w := strings.TrimSpace(written)
	if strings.EqualFold(w, "new") {
		return ""
	}
	for _, prefix := range []string{"refs/heads/", "refs/remotes/", "origin/", "agents/"} {
		w = strings.TrimPrefix(w, prefix)
	}
	return w
}

// usesWorktree is whether a session in this state still works in its worktree. One that
// finished, stopped or was archived leaves it free for the session that takes over.
func usesWorktree(s wire.AgentState) bool {
	return s == wire.AgentStateStarting || s == wire.AgentStateRunning || s == wire.AgentStateWaitingOnUser || s == wire.AgentStateQueued
}

// worktreeUser names the session, or the start still going, that uses the worktree word
// of folder, or "" when none does. The starter's own worktree is not refused: a helper may
// share it. The caller holds starts.mu.
func (d *Daemon) worktreeUser(starter wire.UUID, folder, word string) string {
	if word == "" {
		return ""
	}
	agents := d.Store.Agents()
	for i := range agents {
		a := &agents[i]
		if a.ID == starter || !usesWorktree(a.State) || !sameStartFolder(folderPath(a), folder) {
			continue
		}
		var names []string
		if w := a.Worktree; w != nil {
			names = append(names, w.Name)
			if w.Branch != nil {
				names = append(names, *w.Branch)
			}
		}
		if q := a.QueuedStart; a.State == wire.AgentStateQueued && q != nil && q.Worktree != nil {
			switch c := q.Worktree; {
			case c.Named != nil:
				names = append(names, c.Named.Value)
			case c.Branch != nil:
				names = append(names, c.Branch.Value)
			case c.Existing != nil:
				names = append(names, filepathBase(string(c.Existing.Value)))
			}
		}
		for _, n := range names {
			if startWorktreeWord(n) == word {
				return quotedTitle(a.Title) + " (id " + string(a.ID) + ")"
			}
		}
	}
	for _, f := range d.starts.byKey {
		if f.finished.IsZero() && f.worktree == word && sameStartFolder(f.folder, folder) {
			return "a start that is still going (" + quotedTitle(&f.title) + ")"
		}
	}
	return ""
}

func sameStartFolder(a, b string) bool {
	if canonical(a) == canonical(b) {
		return true
	}
	pa := projectOfFolder(a)
	return pa != "" && pa == projectOfFolder(b)
}

// startingLines are the starts in folder's project that have not answered yet, for
// list_sessions: they have no session to list. only, when set, keeps that agent's starts.
func (d *Daemon) startingLines(folder string, only wire.UUID) []string {
	d.starts.mu.Lock()
	defer d.starts.mu.Unlock()
	var lines []string
	for _, f := range d.starts.byKey {
		if !f.finished.IsZero() || (only != "" && f.caller != only) || !sameStartFolder(f.folder, folder) {
			continue
		}
		labels := ""
		if len(f.labels) > 0 {
			labels = " Labels: " + strings.Join(f.labels, ", ") + "."
		}
		lines = append(lines, "- "+quotedTitle(&f.title)+" — starting, with no id yet."+labels+
			" Do not start it again: the same start_session call gives back this session.")
	}
	sort.Strings(lines)
	return lines
}
