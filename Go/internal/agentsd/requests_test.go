package agentsd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// #3863: a form an agent shows is a request, kept on disk; answering or dropping it ends it
// once, and its end wakes every session that waits on it.

func listedRequests(t *testing.T, c *conn, id int, state string) []wire.Request {
	t.Helper()
	var out wire.RequestsListResult
	mustUnmarshal(t, c.call(t, id, "requests/list", map[string]any{"state": state}), &out)
	return out.Requests
}

func TestARequestIsOpenedKeptAndAnswered(t *testing.T) {
	t.Parallel()

	fakeRuntimes(t)
	root := t.TempDir()
	d, c := start(t, root)
	defer d.Shutdown()
	var id wire.UUID
	mustUnmarshal(t, c.call(t, 1, "agents/start", map[string]any{"runtimeID": "claude", "cwd": "file://" + t.TempDir(),
		"prompt": "a form please"}), &id)
	var form wire.ElicitationRequest
	c.until(t, "a form", asked(&form))
	open := listedRequests(t, c, 2, "open")
	if len(open) != 1 || open[0].ID != form.ID || open[0].Kind != wire.RequestKindDecide || open[0].Source != wire.RequestSourceQuestion ||
		open[0].Title != "Which colour?" || open[0].AskedBy == nil || *open[0].AskedBy != id || len(open[0].Waiters) != 1 {
		t.Fatalf("%+v", open)
	}
	if _, err := os.Stat(filepath.Join(root, "requests", string(form.ID)+".json")); err != nil {
		t.Fatal(err)
	}
	c.call(t, 3, "requests/answer", map[string]any{"id": form.ID, "answer": map[string]any{"form": map[string]any{
		"action": "accept", "content": map[string]any{"colour": "blue"}}}})
	// On the record, not by its notification: the turn can end before the answer above
	// goes, and c.call drops what comes before its answer (#5744).
	waitFor(t, "the end", func() bool { return d.Store.Agent(id).State == wire.AgentStateFinished })
	r := d.request(form.ID)
	if r.State != wire.RequestStateAnswered || r.Answer == nil || !strings.HasSuffix(*r.Answer, ": blue") || r.AnsweredAt == nil {
		t.Fatalf("%+v", r)
	}
	if n := names(d); !contains(n, "request.opened") || !contains(n, "request.answered") {
		t.Fatalf("%v", n)
	}
	if len(listedRequests(t, c, 4, "open")) != 0 || len(listedRequests(t, c, 5, "ended")) != 1 {
		t.Fatal("not ended")
	}
	// Ended once: a late answer is refused, with the record.
	e := c.callError(t, 6, "requests/answer", map[string]any{"id": form.ID, "answer": map[string]any{"form": map[string]any{"action": "decline"}}})
	if e.Code != wire.FailureNoSuchAgent || e.Data == nil {
		t.Fatalf("%+v", e)
	}
	// A restart keeps it.
	d.Shutdown()
	d2, c2 := start(t, root)
	defer d2.Shutdown()
	if got := listedRequests(t, c2, 1, "all"); len(got) != 1 || got[0].State != wire.RequestStateAnswered {
		t.Fatalf("%+v", got)
	}
}

func TestADroppedRequestTakesItsFormDown(t *testing.T) {
	t.Parallel()

	fakeRuntimes(t)
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	var id wire.UUID
	mustUnmarshal(t, c.call(t, 1, "agents/start", map[string]any{"runtimeID": "claude", "cwd": "file://" + t.TempDir(),
		"prompt": "a form please"}), &id)
	var form wire.ElicitationRequest
	c.until(t, "a form", asked(&form))
	c.in <- `{"jsonrpc":"2.0","id":2,"method":"requests/drop","params":{"id":"` + string(form.ID) + `"}}`
	c.until(t, "the form taken down", takenDown(form.ID))
	r := d.request(form.ID)
	if r.State != wire.RequestStateDropped || r.DroppedWhy == nil || *r.DroppedWhy != wire.RequestEndedWhyByPerson {
		t.Fatalf("%+v", r)
	}
	if n := names(d); !contains(n, "request.dropped") {
		t.Fatalf("%v", n)
	}
}

func TestTwoSessionsThatWaitOnOneRequestBothWake(t *testing.T) {
	t.Parallel()

	fakeRuntimes(t)
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	dir := t.TempDir()
	asker := seeded(t, d, dir, nil)
	msg := "Which port?"
	req := wire.ElicitationRequest{ID: store.NewUUID(), AgentID: asker.ID, Message: &msg, AskedAt: now()}
	// Its held call went with a restart: only the record is left.
	d.openFormRequest(&req)
	woke := make(chan string, 2)
	var waiters []wire.UUID
	for i := 0; i < 2; i++ {
		w := seeded(t, d, dir, nil)
		waiters = append(waiters, w.ID)
		m := appClient(t, d, w.ID)
		m.post("initialize", map[string]any{}, 1)
		go func() {
			text, _ := m.tool(2, "wait_for_event", map[string]any{"events": []string{"request.answered", "request.dropped"},
				"where": map[string]any{"request": string(req.ID)}, "until_minutes": 10})
			woke <- text
		}()
	}
	waitFor(t, "both waiting", func() bool {
		r := d.request(req.ID)
		return r != nil && len(r.Waiters) == 3
	})
	// Waiting only on a request holds no running place.
	for _, w := range waiters {
		waitFor(t, "the wait on the record", func() bool { return d.Store.Agent(w).EventWait != nil })
	}
	c.call(t, 3, "requests/answer", map[string]any{"id": req.ID, "answer": map[string]any{"form": map[string]any{"action": "decline"}}})
	for i := 0; i < 2; i++ {
		select {
		case text := <-woke:
			if !strings.HasPrefix(text, "request.answered happened at ") {
				t.Fatal(text)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("a waiter did not wake")
		}
	}
	waitFor(t, "the asker prompted", func() bool {
		for _, u := range userMessages(d, asker.ID) {
			if strings.HasPrefix(u, "The person replied to your form \"Which port?\"") {
				return true
			}
		}
		return false
	})
}

func TestAWaitHoldsNoRunningPlace(t *testing.T) {
	t.Parallel()

	yes := true
	cases := []struct {
		state   wire.AgentState
		wait    *wire.EventWait
		holding bool
	}{
		{wire.AgentStateFinished, &wire.EventWait{Patterns: []wire.EventPattern{{Name: "request.answered"}, {Name: "request.dropped"}}}, false},
		{wire.AgentStateFinished, &wire.EventWait{Patterns: []wire.EventPattern{{Name: "review.requested"}}, ForPerson: &yes}, false},
		// A wait on CI or a merge holds none either (#4377).
		{wire.AgentStateFinished, &wire.EventWait{Patterns: []wire.EventPattern{{Name: "request.answered"}, {Name: "branch.moved"}}}, false},
		{wire.AgentStateFinished, &wire.EventWait{ServerEvents: []wire.WaitServerEvent{{Servers: []string{"github"}}}}, false},
		{wire.AgentStateRunning, &wire.EventWait{Patterns: []wire.EventPattern{{Name: "request.answered"}}}, true},
		{wire.AgentStateRunning, nil, true},
	}
	for i, tc := range cases {
		a := wire.Agent{State: tc.state, EventWait: tc.wait}
		if got := helperRunning(&a); got != tc.holding {
			t.Errorf("case %d: holds a place = %v, want %v", i, got, tc.holding)
		}
		if tc.wait != nil && !helperBusy(&a) {
			t.Errorf("case %d: a waiting helper is not archived at once", i)
		}
	}
}

func TestRequestsAreBounded(t *testing.T) {
	d, _ := start(t, t.TempDir())
	defer d.Shutdown()
	at := time.Now()
	put := func(state wire.RequestState, endedAgo time.Duration) wire.UUID {
		ended := wire.DateOf(at.Add(-endedAgo))
		r := &wire.Request{ID: store.NewUUID(), State: state, Title: "t", Folder: "file:///x", Waiters: []wire.RequestWaiter{}, AskedAt: ended}
		if state != wire.RequestStateOpen {
			r.AnsweredAt = &ended
		}
		d.requests.mu.Lock()
		d.requests.byID[r.ID] = r
		d.saveRequestLocked(r)
		d.requests.mu.Unlock()
		return r.ID
	}
	old := put(wire.RequestStateAnswered, 15*24*time.Hour)
	recent := put(wire.RequestStateDropped, time.Hour)
	stillOpen := put(wire.RequestStateOpen, 30*24*time.Hour)
	d.pruneRequests(at)
	if d.request(old) != nil || d.request(recent) == nil || d.request(stillOpen) == nil {
		t.Fatal("not pruned by age")
	}
	if _, err := os.Stat(filepath.Join(d.requestsDir(), string(old)+".json")); !os.IsNotExist(err) {
		t.Fatalf("file kept: %v", err)
	}
	setFor(t, &requestFileLimit, 3)
	older := put(wire.RequestStateAnswered, 2*time.Hour)
	put(wire.RequestStateAnswered, time.Minute)
	d.pruneRequests(at)
	if d.request(older) != nil || d.request(recent) == nil || d.request(stillOpen) == nil || len(d.listRequests(wire.RequestsListStateAll, "")) != 3 {
		t.Fatalf("not pruned to the limit: %+v", d.listRequests(wire.RequestsListStateAll, ""))
	}
}

// Old request records can still be listed and answered after an upgrade and restart.
func TestLegacyDeferredRequestRemainsActionable(t *testing.T) {
	t.Parallel()

	fakeRuntimes(t)
	root := t.TempDir()
	d, _ := start(t, root)
	asker := seeded(t, d, t.TempDir(), nil)
	msg := "Which port?"
	req := wire.ElicitationRequest{ID: store.NewUUID(), AgentID: asker.ID, Message: &msg, AskedAt: now()}
	d.openFormRequest(&req)
	original := d.request(req.ID)
	records := d.requestRecords()
	saved, err := records.Get(string(req.ID))
	if err != nil {
		t.Fatal(err)
	}
	var legacy map[string]json.RawMessage
	mustUnmarshal(t, saved, &legacy)
	deferral, err := json.Marshal(map[string]any{
		"at": now(), "atMac": true, "until": wire.DateOf(time.Now().Add(time.Hour)),
	})
	if err != nil {
		t.Fatal(err)
	}
	legacy["deferred"] = deferral
	saved, err = json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if err := records.Put(string(req.ID), saved); err != nil {
		t.Fatal(err)
	}
	d.Shutdown()

	upgraded, c := start(t, root)
	for i, method := range []string{"requests/defer", "requests/undefer"} {
		if e := c.callError(t, i+1, method, map[string]any{"id": req.ID, "atMac": true}); e.Code != CodeMethodNotFound {
			t.Fatalf("%s: %+v", method, e)
		}
	}
	checkOpen := func(c *conn, callID int) {
		t.Helper()
		open := listedRequests(t, c, callID, "open")
		if len(open) != 1 || open[0].ID != req.ID || open[0].State != wire.RequestStateOpen ||
			!slices.Equal(open[0].Waiters, original.Waiters) {
			t.Fatalf("request or waiters changed: %+v", open)
		}
	}
	checkOpen(c, 3)
	upgraded.Shutdown()

	restarted, c := start(t, root)
	defer restarted.Shutdown()
	checkOpen(c, 1)
	c.call(t, 2, "requests/answer", map[string]any{"id": req.ID, "answer": map[string]any{"form": map[string]any{"action": "decline"}}})
	if r := restarted.request(req.ID); r.State != wire.RequestStateAnswered {
		t.Fatalf("request was not answered: %+v", r)
	}
}

// A form is shown and its request is opened in one step (#5974): a client that sees the card
// and answers it at once leaves no open request behind. Before, the answer could come between
// the two, so the request opened after it stayed open: a lost form (#4990) that a second
// answer turned into a prompt, and a turn that the agent was never asked for.
func TestAFormAnsweredAsItIsShownLeavesNoOpenRequest(t *testing.T) {
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	// What the daemon tells its client is not read here: drained, so no broadcast waits on it.
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		for {
			select {
			case <-c.out:
			case <-stop:
				return
			}
		}
	}()
	a := seeded(t, d, t.TempDir(), func(a *wire.Agent) { a.State, a.EndedReason = wire.AgentStateRunning, nil })
	l := d.live(a.ID)
	l.mu.Lock()
	l.inTurn = true
	l.mu.Unlock()
	q, _ := json.Marshal([]map[string]any{{"id": "go", "prompt": "Go?", "options": []map[string]string{{"id": "yes"}, {"id": "no"}}}})
	for i := range 100 {
		done := make(chan string, 1)
		go func() {
			note, _, _ := d.askForm(a.ID, map[string]json.RawMessage{"questions": q}, nil, time.Now().Add(time.Minute), false)
			done <- note
		}()
		// The first look that sees the card answers it, as a window that polls does.
		var id wire.UUID
		for id == "" {
			l.mu.Lock()
			for each := range l.elicitations {
				id = each
				if d.request(each) == nil {
					l.mu.Unlock()
					t.Fatalf("round %d: the card is shown with no request", i)
				}
			}
			l.mu.Unlock()
		}
		if err := d.answerElicitation(wire.AnswerElicitationRequest{RequestID: id, Action: wire.AnswerElicitationRequestActionAccept,
			Content: map[string]wire.JSONValue{"go": wire.JSONValue(`"no"`)}}); err != nil {
			t.Fatal(err)
		}
		<-done
		if r := d.request(id); r == nil || r.State != wire.RequestStateAnswered {
			t.Fatalf("round %d: %+v", i, r)
		}
		if lost := d.lostForms(""); len(lost) != 0 {
			t.Fatalf("round %d: lost forms %+v", i, lost)
		}
	}
	if q := d.Store.Agent(a.ID).QueuedPrompts; len(q) != 0 {
		t.Fatalf("queued %+v", q)
	}
}

// openFormRequest opens the request of a form that no agent holds: a lost form (#4990).
func (d *Daemon) openFormRequest(req *wire.ElicitationRequest) {
	if r := d.formRequest(req); r != nil {
		d.requestOpened(d.keepFormRequest(r))
	}
}

// #6718: an open request is dropped at 90 days, and its asker told once.
func TestAnOpenRequestExpires(t *testing.T) {
	t.Parallel()

	fakeRuntimes(t)
	d, _ := start(t, t.TempDir())
	defer d.Shutdown()
	asker := seeded(t, d, t.TempDir(), nil)
	msg := "Which port?"
	req := wire.ElicitationRequest{ID: store.NewUUID(), AgentID: asker.ID, Message: &msg, AskedAt: now()}
	d.openFormRequest(&req) // lost: its held call went with a restart
	d.sweepRequests(time.Now().Add(89 * 24 * time.Hour))
	if r := d.request(req.ID); r == nil || r.State != wire.RequestStateOpen {
		t.Fatalf("expired before 90 days: %+v", r)
	}
	for range 2 {
		d.sweepRequests(time.Now().Add(91 * 24 * time.Hour))
	}
	if r := d.request(req.ID); r != nil {
		t.Fatalf("kept after 90 days: %+v", r)
	}
	if ids, _, _ := d.requestRecords().List("", 10); len(ids) != 0 {
		t.Fatalf("files kept: %v", ids)
	}
	if !contains(names(d), "request.dropped") {
		t.Fatal("no event")
	}
	told := func() (n int) {
		for _, u := range userMessages(d, asker.ID) {
			if strings.HasPrefix(u, "Your request \"Which port?\" expired") {
				n++
			}
		}
		return n
	}
	waitFor(t, "the asker told", func() bool { return told() > 0 })
	if n := told(); n != 1 {
		t.Fatalf("told %d times", n)
	}
	entries, _, _ := d.Store.Transcript(asker.ID, 0)
	noted := false
	for _, e := range entries {
		noted = noted || e.Kind.RuntimeNote != nil && strings.Contains(e.Kind.RuntimeNote.Value, "in 90 days, so it expired")
	}
	if !noted {
		t.Fatal("the chat has no line")
	}
}

// A form whose call is still held hears cancel, and its card goes.
func TestAHeldFormExpires(t *testing.T) {
	t.Parallel()

	d, _ := start(t, t.TempDir())
	defer d.Shutdown()
	asker := seeded(t, d, t.TempDir(), nil)
	l := d.live(asker.ID)
	pe := l.showForm(&wire.ElicitationRequest{ID: store.NewUUID(), AgentID: asker.ID, AskedAt: now()})
	d.expireRequests(time.Now().Add(91 * 24 * time.Hour))
	select {
	case r := <-pe.reply:
		if r.action != wire.AnswerElicitationRequestActionCancel {
			t.Fatalf("%+v", r)
		}
	case <-afterLimit(t):
		t.Fatal("the held call did not hear")
	}
	if r := d.request(pe.req.ID); r == nil || r.DroppedWhy == nil || *r.DroppedWhy != wire.RequestEndedWhyExpired {
		t.Fatalf("%+v", r)
	}
	if l.elicitationFor(pe.req.ID) != nil {
		t.Fatal("the form is still there")
	}
}

// A person's open request is never evicted: a new one past the count or the size is refused.
func TestANewRequestPastTheBoundsIsRefused(t *testing.T) {
	d, _ := start(t, t.TempDir())
	defer d.Shutdown()
	setFor(t, &requestFileLimit, 2)
	asker := seeded(t, d, t.TempDir(), nil)
	form := func(msg string) *wire.ElicitationRequest {
		return &wire.ElicitationRequest{ID: store.NewUUID(), AgentID: asker.ID, Message: &msg, AskedAt: now()}
	}
	if err := d.formRefused(form(strings.Repeat("x", requestMaxNew))); err == nil {
		t.Fatal("too large, not refused")
	}
	for range 2 {
		req := form("q")
		if err := d.formRefused(req); err != nil {
			t.Fatal(err)
		}
		d.openFormRequest(req)
	}
	if err := d.formRefused(form("q")); err == nil {
		t.Fatal("too many, not refused")
	}
	if _, err := d.openSecretUseRequest(asker.ID, wire.RequestSecretUse{Name: "N", Use: wire.SecretUseFill, Place: "x"}); err == nil {
		t.Fatal("a secret's use past the count was not refused")
	}
	d.sweepRequests(time.Now())
	if n := len(d.listRequests(wire.RequestsListStateOpen, "")); n != 2 {
		t.Fatalf("%d open", n)
	}
	if err := d.requestRecords().Put("a", make([]byte, requestMaxBytes+1)); err == nil {
		t.Fatal("a record over its size was written")
	}
}

// A cut write and a file that is not a record age out too.
func TestRequestFilesThatAreNoRecordAgeOut(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	for _, n := range []string{"bad.json", ".a.json.00.tmp", "good.json"} {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("{"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	files := requestFiles{dir: dir}
	isRecord := func(id string) bool { return id == "good" }
	files.Expire(time.Now().Add(-time.Hour), isRecord)
	if e, _ := os.ReadDir(dir); len(e) != 3 {
		t.Fatalf("new files went: %v", e)
	}
	files.Expire(time.Now().Add(time.Hour), isRecord)
	if e, _ := os.ReadDir(dir); len(e) != 1 || e[0].Name() != "good.json" {
		t.Fatalf("%v", e)
	}
}
