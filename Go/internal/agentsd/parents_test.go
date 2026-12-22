package agentsd

import (
	"reflect"
	"strings"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Session parents (#7538, specs/7535-session-parents).

func seededLead(t *testing.T, d *Daemon, cwd, title string) wire.Agent {
	t.Helper()
	return seeded(t, d, cwd, func(a *wire.Agent) {
		a.Title, a.Persona = &title, new(leadPersona)
	})
}

// An older client cannot change an existing parent after a host upgrade (#10000).
func TestSetParentRemoved(t *testing.T) {
	t.Parallel()
	root, dir := t.TempDir(), t.TempDir()
	d, _ := start(t, root)
	lead := seededLead(t, d, dir, "Lead")
	other := seededLead(t, d, dir, "Other")
	child := seeded(t, d, dir, func(a *wire.Agent) {
		a.Parent = &wire.SessionParent{ID: &lead.ID, SetAt: now(), SetBy: wire.SessionParentSetByPerson}
	})
	d.Shutdown()
	host, c := start(t, root)
	defer host.Shutdown()
	before := host.Store.Agent(child.ID)
	if before == nil || before.Parent == nil || before.Parent.ID == nil || *before.Parent.ID != lead.ID {
		t.Fatal("restart lost the stored lead")
	}
	for i, placement := range []string{"under", "top", "starter"} {
		params := map[string]any{"agentID": child.ID, "placement": placement}
		if placement == "under" {
			params["parentID"] = other.ID
		}
		if e := c.callError(t, i+1, "agents/setParent", params); e == nil || e.Code != -32601 {
			t.Fatalf("%s: expected method not found, got %v", placement, e)
		}
		if got := host.Store.Agent(child.ID); got == nil || !reflect.DeepEqual(got.Parent, before.Parent) {
			t.Fatalf("%s changed the stored parent", placement)
		}
	}
}

func TestStartParentDepthAndChildLimits(t *testing.T) {
	t.Parallel()
	d, _ := start(t, t.TempDir())
	defer d.Shutdown()
	dir := t.TempDir()
	last := seededLead(t, d, dir, "L0").ID
	for i := 1; i < parentLevelsMost; i++ {
		last = seeded(t, d, dir, func(a *wire.Agent) {
			if err := d.startUnder(a, last, now()); err != nil {
				t.Fatalf("level %d: %v", i, err)
			}
		}).ID
	}
	if err := d.startUnder(&wire.Agent{}, last, now()); err == nil || err.(*Error).Code != wire.FailureParentTooDeep {
		t.Fatalf("7 levels: %v", err)
	}
	// 100 live children, the most.
	full := seededLead(t, d, dir, "Full")
	for range parentChildrenMost {
		seeded(t, d, dir, func(a *wire.Agent) {
			id := full.ID
			a.Parent = &wire.SessionParent{ID: &id, SetAt: now(), SetBy: wire.SessionParentSetByPerson}
		})
	}
	if _, err := d.start(&wire.StartRequest{RuntimeID: "claude", Cwd: store.FolderURL(dir), Prompt: "hi", Attachments: []wire.Attachment{},
		AdditionalDirectories: []wire.URL{}, McpServers: []wire.MCPServer{}, ParentID: &full.ID}); err == nil || err.(*Error).Code != wire.FailureParentFull {
		t.Fatalf("start under a full lead: %v", err)
	}
}

func pendingOf(d *Daemon, id wire.UUID) []wire.ParentNotice {
	a := d.Store.Agent(id)
	if a == nil || a.ParentNotices == nil {
		return nil
	}
	return a.ParentNotices.Pending
}

func TestParentNoticesCoalesce(t *testing.T) {
	t.Parallel()
	var child, lead wire.Agent
	first, second, id := store.NewUUID(), store.NewUUID(), store.NewUUID()
	addChildNotice(&child, "", false, first, true, now())
	addChildNotice(&child, first, true, second, true, now())
	if p := child.ParentNotices.Pending; len(p) != 1 || p[0].About != second || p[0].Was != nil {
		t.Fatalf("child: %+v", p)
	}
	addChildNotice(&child, second, true, "", false, now())
	addLeadNotice(&lead, id, wire.ParentNoticeChangeJoined, now())
	addLeadNotice(&lead, id, wire.ParentNoticeChangeLeft, now())
	if child.ParentNotices != nil || lead.ParentNotices != nil {
		t.Fatal("opposite notices did not cancel")
	}
}

// Seed the parent and pending notices that an older host saved before the upgrade.
func seedParentNotices(d *Daemon, child, lead wire.UUID) {
	at := now()
	d.change(child, func(a *wire.Agent) {
		a.Parent = &wire.SessionParent{ID: &lead, SetAt: at, SetBy: wire.SessionParentSetByPerson}
		addChildNotice(a, "", false, lead, true, at)
	})
	d.change(lead, func(a *wire.Agent) { addLeadNotice(a, child, wire.ParentNoticeChangeJoined, at) })
}

func TestParentNoticesBound(t *testing.T) {
	t.Parallel()

	var a wire.Agent
	for range parentNoticesMost + 3 {
		addLeadNotice(&a, store.NewUUID(), wire.ParentNoticeChangeJoined, now())
	}
	if n := a.ParentNotices; len(n.Pending) != parentNoticesMost || n.More == nil || *n.More != 3 {
		t.Fatalf("%d %v", len(n.Pending), n.More)
	}
}

// Each notice goes with the recipient's next turn, once.
func TestParentNoticeGoesWithTheNextTurnOnce(t *testing.T) {
	t.Parallel()

	fakeRuntimes(t)
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	dir := t.TempDir()
	lead := seededLead(t, d, dir, "The lead")
	child := seeded(t, d, dir, nil)
	seedParentNotices(d, child.ID, lead.ID)
	c.call(t, 1, "agents/prompt", map[string]any{"agentID": child.ID, "text": "say your brief", "from": "person"})
	waitFor(t, "the child's turn", func() bool { return strings.Contains(agentMessages(d, child.ID), "Before:") })
	if said := agentMessages(d, child.ID); !strings.Contains(said, "You now work under “The lead”") {
		t.Fatalf("not told: %s", said)
	}
	waitFor(t, "the notice cleared", func() bool { return d.Store.Agent(child.ID).ParentNotices == nil })
	c.call(t, 2, "agents/prompt", map[string]any{"agentID": child.ID, "text": "say your brief", "from": "person"})
	waitFor(t, "the second turn", func() bool { return strings.Count(agentMessages(d, child.ID), "Before:") == 2 })
	if said := agentMessages(d, child.ID); strings.Count(said, "You now work under") != 1 {
		t.Fatalf("told twice: %s", said)
	}
	// The lead hears of it on its own next turn.
	c.call(t, 3, "agents/prompt", map[string]any{"agentID": lead.ID, "text": "say your brief", "from": "person"})
	waitFor(t, "the lead's turn", func() bool { return strings.Contains(agentMessages(d, lead.ID), "Before:") })
	if said := agentMessages(d, lead.ID); !strings.Contains(said, "now works under you") {
		t.Fatalf("lead not told: %s", said)
	}
}

// A restart keeps what is pending, clears what a runtime answered and tells again what a
// cut-off turn took with no answer.
func TestParentNoticesAcrossARestart(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	d, _ := start(t, root)
	dir := t.TempDir()
	lead := seededLead(t, d, dir, "The lead")
	pending := seeded(t, d, dir, nil)
	answered := seeded(t, d, dir, nil)
	cutOff := seeded(t, d, dir, nil)
	for _, id := range []wire.UUID{pending.ID, answered.ID, cutOff.ID} {
		seedParentNotices(d, id, lead.ID)
	}
	// Two turns took their notices; one runtime answered before the host went.
	for _, id := range []wire.UUID{answered.ID, cutOff.ID} {
		entry := store.NewUUID()
		d.change(id, func(a *wire.Agent) { takeNotices(a, entry) })
		d.recordEntry(id, entry, &wire.TranscriptEntryKind{UserMessage: &wire.TranscriptEntryKindUserMessage{Value: "go"}}, nil)
		if id == answered.ID {
			d.record(id, wire.TranscriptEntryKind{AgentMessage: &wire.TranscriptEntryKindAgentMessage{Text: "ok"}})
		}
	}
	d.Shutdown()
	d2, _ := start(t, root)
	defer d2.Shutdown()
	if p := pendingOf(d2, pending.ID); len(p) != 1 || p[0].Change != wire.ParentNoticeChangeParent {
		t.Fatalf("pending lost: %+v", p)
	}
	if n := d2.Store.Agent(answered.ID).ParentNotices; n != nil {
		t.Fatalf("answered kept: %+v", n)
	}
	n := d2.Store.Agent(cutOff.ID).ParentNotices
	if n == nil || len(n.Sent) != 1 || n.SentWith != nil || n.Sent[0].Again == nil || !*n.Sent[0].Again {
		t.Fatalf("cut off: %+v", n)
	}
	// Its next turn tells it again, saying so.
	var told []wire.ParentNotice
	var more int64
	d2.change(cutOff.ID, func(a *wire.Agent) { told, more = takeNotices(a, store.NewUUID()) })
	if text := d2.noticeText(cutOff.ID, told, more); !strings.Contains(text, "(Said again after a restart.)") {
		t.Fatalf("%q", text)
	}
}

// A deleted lead's children go back under their starters, and are told.
func TestDeletedLeadLetsGoOfItsChildren(t *testing.T) {
	t.Parallel()

	d, _ := start(t, t.TempDir())
	defer d.Shutdown()
	dir := t.TempDir()
	lead := seededLead(t, d, dir, "The lead")
	child := seeded(t, d, dir, nil)
	seedParentNotices(d, child.ID, lead.ID)
	d.change(child.ID, func(a *wire.Agent) { a.ParentNotices = nil })
	d.change(lead.ID, func(a *wire.Agent) {
		r := wire.AgentArchivedReasonByUser
		a.State, a.ArchivedReason = wire.AgentStateArchived, &r
	})
	if err := d.delete(lead.ID); err != nil {
		t.Fatal(err)
	}
	got := d.Store.Agent(child.ID)
	if got.Parent != nil {
		t.Fatalf("%+v", got.Parent)
	}
	if p := pendingOf(d, child.ID); len(p) != 1 || p[0].Change != wire.ParentNoticeChangeNoParent {
		t.Fatalf("%+v", p)
	}
}

// A session started under a lead knows it from its brief; the lead is told it joined.
func TestStartUnderALead(t *testing.T) {
	t.Parallel()

	fakeRuntimes(t)
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	dir := t.TempDir()
	lead := seededLead(t, d, dir, "The lead")
	var id wire.UUID
	mustUnmarshal(t, c.call(t, 1, "agents/start", map[string]any{"runtimeID": "claude", "cwd": "file://" + dir, "prompt": "say your brief", "parentID": lead.ID}), &id)
	if parent, ok := d.Store.ParentOf(id); !ok || parent != lead.ID {
		t.Fatalf("child indexed under %s, want %s", parent, lead.ID)
	}
	waitFor(t, "the turn", func() bool { return strings.Contains(agentMessages(d, id), "Before:") })
	if said := agentMessages(d, id); !strings.Contains(said, "you work under “The lead”") {
		t.Fatalf("%s", said)
	}
	if p := pendingOf(d, lead.ID); len(p) != 1 || p[0].About != id || p[0].Change != wire.ParentNoticeChangeJoined {
		t.Fatalf("%+v", p)
	}
}
