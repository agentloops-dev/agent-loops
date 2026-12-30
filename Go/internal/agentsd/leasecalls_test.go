package agentsd

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Ports LeaseCallTests: an agent's lease, refused or waited for in line, its place a wait
// on its own lease.granted (#2361).

func (m *mcpClient) tool(id int, name string, args map[string]any) (string, bool) {
	m.t.Helper()
	text, isErr, err := m.tryTool(id, name, args)
	if err != nil {
		m.t.Fatal(err)
	}
	return text, isErr
}

// tryTool is tool that says what failed rather than failing the test (#6495).
func (m *mcpClient) tryTool(id int, name string, args map[string]any) (string, bool, error) {
	code, r, err := m.tryPost("tools/call", map[string]any{"name": "mcp__agents__" + name, "arguments": args}, id)
	if err != nil {
		return "", false, err
	}
	var res struct {
		Content []struct{ Text string } `json:"content"`
		IsError bool                    `json:"isError"`
	}
	if err := json.Unmarshal(r["result"], &res); err != nil && len(r["result"]) > 0 {
		return "", false, fmt.Errorf("%s: %s: %w", name, r["result"], err)
	}
	if len(res.Content) == 0 {
		return "", false, fmt.Errorf("%s: %d %s", name, code, r["error"])
	}
	return res.Content[0].Text, res.IsError, nil
}

func TestAgentsTakeTurnsWithAResource(t *testing.T) {
	t.Parallel()

	fakeRuntimes(t)
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	dir := t.TempDir()
	titled := func(title string) func(*wire.Agent) {
		return func(a *wire.Agent) { a.Title = &title }
	}
	first := appClient(t, d, seeded(t, d, dir, titled("Build it")).ID)
	secondAgent := seeded(t, d, dir, titled("Test it"))
	second := appClient(t, d, secondAgent.ID)
	first.post("initialize", map[string]any{}, 1)
	second.post("initialize", map[string]any{}, 1)

	if text, _ := first.tool(2, "lease_resource", map[string]any{"name": "Build", "minutes": 10}); !strings.HasPrefix(text, "You hold Build until ") ||
		!strings.Contains(text, "(10 minutes)") {
		t.Fatal(text)
	}
	if text, _ := first.tool(3, "lease_resource", map[string]any{"name": "build", "minutes": "20"}); !strings.HasPrefix(text, "You still hold Build, now until ") {
		t.Fatal(text)
	}
	if text, _ := second.tool(2, "lease_resource", map[string]any{"name": "build", "wait": false}); !strings.HasPrefix(text, "Build is held by “Build it” until ") ||
		!strings.HasSuffix(text, ". You are not in line.") {
		t.Fatal(text)
	}
	// Held: answered at once, and the place in line is a wait on its own grant (#2361).
	if text, _ := second.tool(3, "lease_resource", map[string]any{"name": "build"}); !strings.HasPrefix(text, "Build is held by “Build it” until ") ||
		!strings.HasSuffix(text, ". You are 1st in line. You will get a lease.granted event when it is yours. End your turn, and you will be started again with it.") {
		t.Fatal(text)
	}
	w := d.Store.Agent(secondAgent.ID).EventWait
	if name, ok := lineWaitResource(w, secondAgent.ID); !ok || name != "build" || w.Deadline == nil {
		t.Fatalf("%+v", w)
	}
	checkBuildLineCallOpen(t, c)
	if s := d.waitStatus(d.Store.Agent(secondAgent.ID)); s == nil || !strings.HasPrefix(s.Line, "◷ Waiting for your turn with build · since ") {
		t.Fatalf("%+v", s)
	}
	// The release hands it on, and lease.granted wakes the one in line.
	if text, _ := first.tool(4, "release_resource", map[string]any{"name": "Build"}); text != "Released Build. It has gone to “Test it”." {
		t.Fatal(text)
	}
	waitForBuildGrantedWake(t, d, secondAgent.ID)
	if w := d.Store.Agent(secondAgent.ID).EventWait; w == nil || w.Ending == nil || w.Ending.Matched == nil {
		t.Fatalf("%+v", w)
	}
	waitFor(t, "its turn over", func() bool { return d.Store.Agent(secondAgent.ID).State == wire.AgentStateFinished })
	// Its turn gave it a new token: a new client.
	second = appClient(t, d, secondAgent.ID)
	second.post("initialize", map[string]any{}, 1)
	text, _ := second.tool(4, "list_resources", nil)
	if !strings.HasPrefix(text, "Yours:\n- Holding Build (build) until ") || !strings.Contains(text, "On this Mac:\n- screen — Screen, mouse and keyboard: free.") ||
		!strings.Contains(text, "- Build (named by an agent): held by you until ") {
		t.Fatal(text)
	}
	// In line again: release_resource leaves the line, and its wait goes with it.
	if text, _ := first.tool(5, "lease_resource", map[string]any{"name": "build"}); !strings.HasSuffix(text, "You are 1st in line. You will get a lease.granted event when it is yours. End your turn, and you will be started again with it.") {
		t.Fatal(text)
	}
	if text, _ := first.tool(6, "release_resource", map[string]any{"name": "build"}); text != "You left the line for Build." {
		t.Fatal(text)
	}
	if text, isErr := first.tool(7, "release_resource", map[string]any{}); !isErr || text != "Nothing was released: say which resource, in `name`." {
		t.Fatal(text)
	}
}

// checkBuildLineCallOpen checks that the snapshot's build has one in line, whose call
// is still open.
func checkBuildLineCallOpen(t *testing.T, c *conn) {
	t.Helper()
	var snap wire.LeaseSnapshot
	mustUnmarshal(t, c.call(t, 1, "resources/snapshot", nil), &snap)
	for i := range snap.Resources {
		r := &snap.Resources[i]
		if r.Name == "build" && (len(r.Line) != 1 || !r.Line[0].IsCallOpen) {
			t.Fatalf("%+v", *r)
		}
	}
}

// waitForBuildGrantedWake waits for the lease.granted wake for build in the agent's chat.
func waitForBuildGrantedWake(t *testing.T, d *Daemon, id wire.UUID) {
	t.Helper()
	waitFor(t, "the wake in its chat", func() bool {
		for _, u := range userMessages(d, id) {
			if strings.HasPrefix(u, "The event you were waiting for happened.\n\nlease.granted at ") && strings.Contains(u, "\nresource: build") {
				return true
			}
		}
		return false
	})
}

// Stop Waiting, and cancel_wait, take an agent out of the line; a wait that replaces its
// place keeps it, and its turn starts it again all the same (#2361).
func TestAPlaceInLineIsAWait(t *testing.T) {
	t.Parallel()

	fakeRuntimes(t)
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	dir := t.TempDir()
	holder := appClient(t, d, seeded(t, d, dir, nil).ID)
	a := seeded(t, d, dir, nil)
	m := appClient(t, d, a.ID)
	holder.post("initialize", map[string]any{}, 1)
	m.post("initialize", map[string]any{}, 1)
	holder.tool(2, "lease_resource", map[string]any{"name": "screen"})
	inLine := func() bool {
		d.leaseMu.Lock()
		defer d.leaseMu.Unlock()
		e := d.book.Entries["screen"]
		return e != nil && lineIndex(e, a.ID) >= 0
	}
	m.tool(2, "lease_resource", map[string]any{"name": "screen"})
	c.call(t, 1, "events/cancelWait", map[string]any{"agentID": a.ID})
	if inLine() || d.Store.Agent(a.ID).EventWait != nil {
		t.Fatal("Stop Waiting kept the place")
	}
	m.tool(3, "lease_resource", map[string]any{"name": "screen"})
	if text, _ := m.tool(4, "cancel_wait", nil); text != "Stopped waiting for your turn with screen." || inLine() {
		t.Fatal(text)
	}
	// A wait on something else replaces the line's wait and keeps the place.
	m.tool(5, "lease_resource", map[string]any{"name": "screen"})
	answered := make(chan string, 1)
	go func() {
		text, _ := m.tool(6, "wait_for_event", map[string]any{"events": "lease.released", "where": map[string]any{}, "until_minutes": 10})
		answered <- text
	}()
	waitFor(t, "the other wait", func() bool {
		w := d.Store.Agent(a.ID).EventWait
		return w != nil && w.Patterns[0].Name == "lease.released"
	})
	if !inLine() {
		t.Fatal("the place went with its wait")
	}
	d.endWait(a.ID, "agent", true)
	<-answered
	holder.tool(3, "release_resource", map[string]any{"name": "screen"})
	waitFor(t, "started with the event", func() bool {
		for _, u := range userMessages(d, a.ID) {
			if strings.HasPrefix(u, "The event you were waiting for happened.\n\nlease.granted at ") && strings.Contains(u, "You hold Screen, mouse and keyboard for ") {
				return true
			}
		}
		return false
	})
	waitFor(t, "its turn over", func() bool { return d.Store.Agent(a.ID).State == wire.AgentStateFinished })
}

// A wait without agent is for the caller's grant. A session in line keeps its
// original wait and wakes when it gets the lease (#9056). The resource is one of the
// test's own: "rig" is given back at the end of every turn (letGoOfScreen), so the
// first session's woken turn would hand it on before the test could see it held (#10422).
func TestAGrantWakesOnlyItsSession(t *testing.T) {
	t.Parallel()

	fakeRuntimes(t)
	d, _ := start(t, t.TempDir())
	defer d.Shutdown()
	dir := t.TempDir()
	client := func(a wire.Agent) *mcpClient {
		m := appClient(t, d, a.ID)
		m.post("initialize", map[string]any{}, 1)
		return m
	}
	holder := client(seeded(t, d, dir, nil))
	first := seeded(t, d, dir, nil)
	firstM := client(first)
	queued := seeded(t, d, dir, nil)
	inLine := client(queued)
	watcher := seeded(t, d, dir, nil)
	watcherM := client(watcher)

	for i, where := range []map[string]any{
		{"agent": string(queued.ID)},
		{"agent": []string{string(watcher.ID), string(queued.ID)}},
	} {
		words, isErr := watcherM.tool(10+i, "wait_for_event", map[string]any{
			"events": "lease.granted", "where": where, "until_minutes": 10,
		})
		if !isErr || !strings.Contains(words, "only name your own session ID") || d.Store.Agent(watcher.ID).EventWait != nil {
			t.Fatal(where, words)
		}
	}

	holder.tool(2, "lease_resource", map[string]any{"name": "rig"})
	firstM.tool(2, "lease_resource", map[string]any{"name": "rig"})
	inLine.tool(2, "lease_resource", map[string]any{"name": "rig"})
	lineWait := d.Store.Agent(queued.ID).EventWait
	if lineWait == nil {
		t.Fatal("the queued session has no wait")
	}
	for i, event := range []string{"lease.granted", "lease.*"} {
		words, isErr := inLine.tool(10+i, "wait_for_event", map[string]any{
			"events": event, "where": map[string]any{"resource": "rig"}, "until_minutes": 10,
		})
		if isErr || !strings.Contains(words, "already in line for rig. End your turn.") {
			t.Fatal(event, words)
		}
		if w := d.Store.Agent(queued.ID).EventWait; w == nil || w.ID != lineWait.ID || w.Ending != nil {
			t.Fatalf("the queue's wait changed: %+v", w)
		}
	}

	type answer struct {
		words string
		isErr bool
		err   error
	}
	answered := make(chan answer, 1)
	go func() {
		words, isErr, err := watcherM.tryTool(20, "wait_for_event", map[string]any{
			"events": "lease.*", "where": map[string]any{"resource": "rig"}, "until_minutes": 10,
		})
		answered <- answer{words, isErr, err}
	}()
	waitFor(t, "the wait without agent", func() bool {
		w := d.Store.Agent(watcher.ID).EventWait
		return w != nil && w.Ending == nil
	})

	holder.tool(3, "release_resource", map[string]any{"name": "rig"})
	waitFor(t, "the first session's grant", func() bool { return d.heldLease(first.ID, "rig") != nil })
	if w := d.Store.Agent(queued.ID).EventWait; w == nil || w.ID != lineWait.ID || w.Ending != nil {
		t.Fatalf("the first grant changed the second session's wait: %+v", w)
	}
	// A resumed turn changes the tool token. Release through the daemon after a grant.
	rig := map[string]json.RawMessage{"name": json.RawMessage(`"rig"`)}
	_, err := d.releaseResource(first.ID, rig)
	must(t, err)
	waitFor(t, "the queued session started", func() bool {
		for _, u := range userMessages(d, queued.ID) {
			if strings.HasPrefix(u, "The event you were waiting for happened.\n\nlease.granted at ") {
				return true
			}
		}
		return false
	})
	if w := d.Store.Agent(watcher.ID).EventWait; w == nil || w.Ending != nil {
		t.Fatalf("another session's grant ended the wait without agent: %+v", w)
	}
	_, err = d.releaseResource(queued.ID, rig)
	must(t, err)
	_, err = d.leaseResource(watcher.ID, rig)
	must(t, err)
	select {
	case a := <-answered:
		must(t, a.err)
		if a.isErr || !strings.Contains(a.words, "lease.granted") || !strings.Contains(a.words, string(watcher.ID)) {
			t.Fatal(a.words)
		}
	case <-afterLimit(t):
		t.Fatal("the caller's grant did not answer its wait")
	}
}

// The line and the waits outlive a restart and agree after it: a place whose wait was lost
// is still started when its turn comes, and a wait whose place was lost ends, the agent
// started again and told why (#2361). The Linux agentsd is this one.
func TestALineOutlivesARestart(t *testing.T) {
	t.Parallel()

	fakeRuntimes(t)
	root := t.TempDir()
	dir := t.TempDir()
	at := time.Now().UTC()
	deadline := wire.DateOf(at.Add(time.Hour))
	holder := leftWorking(t, root, wire.AgentStateFinished, "", func(a *wire.Agent) {
		a.Cwd = store.FolderURL(dir)
		a.EndedReason = reason(wire.EndedReasonEndTurn)
	})
	placed := leftWorking(t, root, wire.AgentStateFinished, "", func(a *wire.Agent) {
		a.Cwd = store.FolderURL(dir)
		a.EndedReason = reason(wire.EndedReasonEndTurn)
	})
	var orphan wire.UUID
	orphan = leftWorking(t, root, wire.AgentStateFinished, "", func(a *wire.Agent) {
		a.Cwd = store.FolderURL(dir)
		a.EndedReason = reason(wire.EndedReasonEndTurn)
		a.EventWait = &wire.EventWait{ID: store.NewUUID(), Patterns: []wire.EventPattern{linePattern(a.ID, "build").wire()},
			Deadline: &deadline, Since: now()}
	})
	stamp := at.Format("2006-01-02T15:04:05.000Z")
	book := map[string]any{"entries": map[string]any{"build": map[string]any{
		"kind": "named", "displayName": "build", "rules": map[string]any{"holders": 1},
		"leases": []any{map[string]any{"resource": "build", "displayName": "build", "holder": holder,
			"grantedAt": stamp, "expiresAt": at.Add(20 * time.Minute).Format("2006-01-02T15:04:05.000Z"), "warned": false}},
		"line": []any{map[string]any{"agentID": placed, "askedAt": stamp}}}}, "notices": map[string]any{}}
	b, _ := json.Marshal(book)
	must(t, os.WriteFile(filepath.Join(root, "leases.json"), b, 0o644)) //nolint:gosec // G306: the mode this file always had; only its error is new

	d, c := start(t, root)
	defer d.Shutdown()
	waitFor(t, "the wait without its place told", func() bool {
		for _, u := range userMessages(d, orphan) {
			if u == lostPlaceWords("build") {
				return true
			}
		}
		return false
	})
	if w := d.Store.Agent(orphan).EventWait; w == nil || w.Ending == nil || w.Ending.Cancelled == nil {
		t.Fatalf("%+v", w)
	}
	c.call(t, 1, "resources/end", map[string]any{"name": "build"})
	waitFor(t, "the place without its wait started", func() bool {
		for _, u := range userMessages(d, placed) {
			if strings.HasPrefix(u, "The event you were waiting for happened.\n\nlease.granted at ") {
				return true
			}
		}
		return false
	})
	waitFor(t, "its turn over", func() bool { return d.Store.Agent(placed).State == wire.AgentStateFinished })
	waitFor(t, "the other's turn over", func() bool { return d.Store.Agent(orphan).State == wire.AgentStateFinished })
}

func TestOrdinals(t *testing.T) {
	t.Parallel()

	for n, want := range map[int]string{1: "1st", 2: "2nd", 3: "3rd", 4: "4th", 11: "11th", 12: "12th", 13: "13th", 21: "21st", 112: "112th"} {
		if ordinal(n) != want {
			t.Errorf("%d: %s", n, ordinal(n))
		}
	}
}

// #4569: a lease that lease_resource grants or extends inside the warning window was told
// when it ends in that reply, so no ending-soon notice heads the next one; a longer lease
// is warned once its window comes. The clock is the test's, and lapse runs when it says.
func TestAShortLeaseIsNotWarnedAgain(t *testing.T) {
	fakeRuntimes(t)
	at := time.Now()
	setClock := func(m int) { setNowFunc(func() time.Time { return at.Add(time.Duration(m) * time.Minute) }) }
	t.Cleanup(func() { setNowFunc(time.Now) })
	setClock(0)
	d, _ := start(t, t.TempDir())
	defer d.Shutdown()
	m := appClient(t, d, seeded(t, d, t.TempDir(), nil).ID)
	m.post("initialize", map[string]any{}, 1)
	lapse := func() {
		d.leaseMu.Lock()
		events := d.lapse(now().Time())
		d.leasesChanged()
		d.leaseMu.Unlock()
		d.settle(events)
	}

	m.tool(2, "lease_resource", map[string]any{"name": "short", "minutes": 3})
	m.tool(3, "lease_resource", map[string]any{"name": "long", "minutes": 10})
	lapse()
	if text, _ := m.tool(4, "release_resource", map[string]any{"name": "short"}); text != "Released short." {
		t.Fatal(text)
	}
	setClock(6)
	lapse()
	if text, _ := m.tool(5, "lease_resource", map[string]any{"name": "long", "minutes": 3}); !strings.HasPrefix(text,
		"Your lease on long ends at "+clock(wire.DateOf(at.Add(10*time.Minute)))+". Extend it with lease_resource if you still need it.\n\nYou still hold long, now until ") {
		t.Fatal(text)
	}
	// The extension leaves four minutes, said in its reply: no second notice.
	lapse()
	if text, _ := m.tool(6, "release_resource", map[string]any{"name": "long"}); text != "Released long." {
		t.Fatal(text)
	}
}

func lineOf(d *Daemon, name wire.ResourceName) []wire.UUID {
	d.leaseMu.Lock()
	defer d.leaseMu.Unlock()
	var ids []wire.UUID
	if e := d.book.Entries[name]; e != nil {
		for _, w := range e.Line {
			ids = append(ids, w.AgentID)
		}
	}
	return ids
}

func sameLine(a, b []wire.UUID) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// #4041: after a restart, an agent whose place was lost and asks again goes back at the
// askedAt of its wait, in front of one that asked after it.
func TestALostPlaceIsKeptOverARestart(t *testing.T) {
	t.Parallel()

	fakeRuntimes(t)
	root := t.TempDir()
	dir := t.TempDir()
	at := time.Now().UTC()
	deadline := wire.DateOf(at.Add(time.Hour))
	finished := func(edit func(a *wire.Agent)) wire.UUID {
		return leftWorking(t, root, wire.AgentStateFinished, "", func(a *wire.Agent) {
			a.Cwd = store.FolderURL(dir)
			a.EndedReason = reason(wire.EndedReasonEndTurn)
			if edit != nil {
				edit(a)
			}
		})
	}
	holder := finished(nil)
	late := finished(nil)
	orphan := finished(func(a *wire.Agent) {
		a.EventWait = &wire.EventWait{ID: store.NewUUID(), Patterns: []wire.EventPattern{linePattern(a.ID, "build").wire()},
			Deadline: &deadline, Since: wire.DateOf(at.Add(-10 * time.Minute))}
	})
	stamp := func(t time.Time) string { return t.Format("2006-01-02T15:04:05.000Z") }
	book := map[string]any{"entries": map[string]any{"build": map[string]any{
		"kind": "named", "displayName": "build", "rules": map[string]any{"holders": 1},
		"leases": []any{map[string]any{"resource": "build", "displayName": "build", "holder": holder,
			"grantedAt": stamp(at), "expiresAt": stamp(at.Add(20 * time.Minute)), "warned": false}},
		"line": []any{map[string]any{"agentID": late, "askedAt": stamp(at.Add(-time.Minute))}}}}, "notices": map[string]any{}}
	b, _ := json.Marshal(book)
	must(t, os.WriteFile(filepath.Join(root, "leases.json"), b, 0o644)) //nolint:gosec // G306: the mode this file always had; only its error is new

	d, _ := start(t, root)
	defer d.Shutdown()
	waitFor(t, "the wait without its place told", func() bool {
		for _, u := range userMessages(d, orphan) {
			if u == lostPlaceWords("build") {
				return true
			}
		}
		return false
	})
	waitFor(t, "its turn over", func() bool { return d.Store.Agent(orphan).State == wire.AgentStateFinished })
	m := appClient(t, d, orphan)
	m.post("initialize", map[string]any{}, 1)
	if text, _ := m.tool(2, "lease_resource", map[string]any{"name": "build"}); !strings.Contains(text, "You are 1st in line.") {
		t.Fatal(text)
	}
	if got := lineOf(d, "build"); !sameLine(got, []wire.UUID{orphan, late}) {
		t.Fatalf("%v", got)
	}
}

// #4041: an agent whose lease ran out and asks again in time goes after those that waited
// when it ran out and before those that came later; one that asks too late goes last.
func TestALeaseThatRanOutKeepsItsPlace(t *testing.T) {
	fakeRuntimes(t)
	at := time.Now()
	setClock := func(m int) { setNowFunc(func() time.Time { return at.Add(time.Duration(m) * time.Minute) }) }
	t.Cleanup(func() { setNowFunc(time.Now) })
	setClock(0)
	d, _ := start(t, t.TempDir())
	defer d.Shutdown()
	dir := t.TempDir()
	agent := func() (wire.UUID, *mcpClient) {
		a := seeded(t, d, dir, nil)
		m := appClient(t, d, a.ID)
		m.post("initialize", map[string]any{}, 1)
		return a.ID, m
	}
	lapse := func() {
		d.leaseMu.Lock()
		events := d.lapse(now().Time())
		d.leasesChanged()
		d.leaseMu.Unlock()
		d.settle(events)
	}
	ranOut, a := agent()
	_, b := agent()
	waiting, w := agent()
	later, c := agent()

	a.tool(2, "lease_resource", map[string]any{"name": "build", "minutes": 3})
	setClock(1)
	b.tool(2, "lease_resource", map[string]any{"name": "build"})
	setClock(2)
	w.tool(2, "lease_resource", map[string]any{"name": "build"})
	setClock(3)
	lapse() // a's lease runs out; b has it now
	setClock(4)
	c.tool(2, "lease_resource", map[string]any{"name": "build"})
	setClock(6)
	text, _ := a.tool(3, "lease_resource", map[string]any{"name": "build"})
	if !strings.HasPrefix(text, "You no longer hold build: your lease ran out at "+clock(wire.DateOf(at.Add(3*time.Minute)))+
		". Ask for it again by "+clock(wire.DateOf(at.Add(8*time.Minute)))+" to keep your place in its line.") ||
		!strings.Contains(text, "You are 2nd in line.") {
		t.Fatal(text)
	}
	if got := lineOf(d, "build"); !sameLine(got, []wire.UUID{waiting, ranOut, later}) {
		t.Fatalf("%v", got)
	}

	// Too late: it goes to the end of the line.
	setClock(10)
	a.tool(4, "lease_resource", map[string]any{"name": "other", "minutes": 1})
	c.tool(3, "lease_resource", map[string]any{"name": "other"})
	setClock(11)
	lapse() // a's lease on other runs out; c has it now
	w.tool(3, "lease_resource", map[string]any{"name": "other"})
	setClock(17)
	if text, _ := a.tool(5, "lease_resource", map[string]any{"name": "other"}); !strings.Contains(text, "You are 2nd in line.") {
		t.Fatal(text)
	}
	if got := lineOf(d, "other"); !sameLine(got, []wire.UUID{waiting, ranOut}) {
		t.Fatalf("%v", got)
	}
}
