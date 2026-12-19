package agentsd

import (
	"encoding/json"
	"strconv"
	"sync/atomic"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Project-scoped notifications (#8956): a connection whose presence/report names projects
// hears a project's notifications only when it names that project; one that names none
// (an old client) hears every project's, as before.

func TestProjectNotificationsGoOnlyToItsWatchers(t *testing.T) {
	t.Parallel()

	d, setup := start(t, t.TempDir())
	one, other := wire.NewProjectID(), wire.NewProjectID()
	dirOne, dirOther := t.TempDir(), t.TempDir()
	setup.call(t, 1, "folders/add", map[string]any{"folder": store.FolderURL(dirOne), "project": one})
	setup.call(t, 2, "folders/add", map[string]any{"folder": store.FolderURL(dirOther), "project": other})
	a := seeded(t, d, dirOne, nil)

	conns := map[string]*conn{}
	for name, projects := range map[string][]string{"one": {one}, "both": {one, other}, "other": {other}, "old": nil} {
		c := newConn()
		go d.Accept(c)
		t.Cleanup(func() { close(c.in) })
		c.call(t, 1, "presence/report", map[string]any{"active": true, "projects": projects})
		conns[name] = c
	}
	setup.drain()

	// agent/changed for a session in project one.
	d.change(a.ID, func(a *wire.Agent) { a.LastActivityAt = now() })
	for name, wants := range map[string]bool{"one": true, "both": true, "other": false, "old": true} {
		if got := len(heard(t, conns[name], 2)["agent/changed"]); (got > 0) != wants {
			t.Errorf("%s: %d agent/changed, wanted some: %v", name, got, wants)
		}
	}

	// requests/changed for a request in the other project's folder, and one with no folder.
	tellRequestChanged(d, &wire.Request{ID: store.NewUUID(), Folder: string(store.FolderURL(dirOther))})
	tellRequestChanged(d, &wire.Request{ID: store.NewUUID()})
	for name, wants := range map[string]int{"one": 1, "both": 2, "other": 2, "old": 2} {
		if got := len(heard(t, conns[name], 3)["requests/changed"]); got != wants {
			t.Errorf("%s: %d requests/changed, want %d", name, got, wants)
		}
	}

	// A folder that moves from one project to the other is told to every connection, so
	// the windows of the project it left hear it; after that, only to its new project's.
	if _, err := d.sendFolder(dirOne); err != nil {
		t.Fatal(err)
	}
	for name, wants := range map[string]bool{"one": true, "both": true, "other": false, "old": true} {
		if got := len(heard(t, conns[name], 4)["folder/changed"]); (got > 0) != wants {
			t.Errorf("%s: %d folder/changed before the move, wanted some: %v", name, got, wants)
		}
	}
	d.putInProject(dirOne, other)
	if _, err := d.sendFolder(dirOne); err != nil {
		t.Fatal(err)
	}
	for name, c := range conns {
		if got := len(heard(t, c, 5)["folder/changed"]); got == 0 {
			t.Errorf("%s: no folder/changed for the move", name)
		}
	}
	if _, err := d.sendFolder(dirOne); err != nil {
		t.Fatal(err)
	}
	for name, wants := range map[string]bool{"one": false, "both": true, "other": true, "old": true} {
		if got := len(heard(t, conns[name], 6)["folder/changed"]); (got > 0) != wants {
			t.Errorf("%s: %d folder/changed after the move, wanted some: %v", name, got, wants)
		}
	}

	// A report that names no projects again hears everything.
	conns["other"].call(t, 7, "presence/report", map[string]any{"active": true})
	tellRequestChanged(d, &wire.Request{ID: store.NewUUID(), Folder: string(store.FolderURL(dirOne))})
	if got := len(heard(t, conns["other"], 8)["requests/changed"]); got != 1 {
		t.Errorf("a connection that names no projects: %d requests/changed", got)
	}
}

// countingConn counts the notifications a connection hears, as frames and bytes.
type countingConn struct {
	*conn
	frames, bytes atomic.Int64
	pong          chan struct{}
}

func countOn(d *Daemon) *countingConn {
	c := &countingConn{conn: newConn(), pong: make(chan struct{}, 1)}
	go d.Accept(c.conn)
	go func() {
		for {
			select {
			case line := <-c.out:
				var m message
				if json.Unmarshal([]byte(line), &m) == nil && m.Method == "" {
					c.pong <- struct{}{}
					continue
				}
				c.frames.Add(1)
				c.bytes.Add(int64(len(line)))
			case <-c.gone:
				return
			}
		}
	}()
	return c
}

// ask sends a call and waits for its answer, which comes after every notification sent
// before it.
func (c *countingConn) ask(tb testing.TB, method string, params any) {
	p, _ := json.Marshal(params)
	c.in <- `{"jsonrpc":"2.0","id":1,"method":"` + method + `","params":` + string(p) + `}`
	select {
	case <-c.pong:
	case <-afterLimit(tb):
		tb.Fatal("no answer to " + method)
	}
}

// BenchmarkProjectNotifications is one session's writes (a change to its record and an
// entry in its transcript) with 5 connections on 5 projects, one of them showing the
// session: the frames and bytes each connection hears per write (#8956). A connection on
// another project hears none of them; before #8956 each heard every agent/changed.
func BenchmarkProjectNotifications(b *testing.B) {
	d, setup := start(b, b.TempDir())
	setup.drain()
	const projects = 5
	ids := make([]string, 0, projects)
	dirs := make([]string, 0, projects)
	for i := range projects {
		id, dir := wire.NewProjectID(), b.TempDir()
		setup.call(b, i+1, "folders/add", map[string]any{"folder": store.FolderURL(dir), "project": id})
		ids, dirs = append(ids, id), append(dirs, dir)
	}
	a := wire.Agent{ID: store.NewUUID(), RuntimeID: "claude", Cwd: store.FolderURL(dirs[0]), State: wire.AgentStateFinished,
		EndedReason: reason(wire.EndedReasonEndTurn), AdvertisedOptions: []wire.ConfigOption{}, AvailableCommands: []wire.SlashCommand{},
		StartOptions: wire.StartOptions{Values: map[string]wire.JSONValue{}, ExtraArguments: []string{}}, CreatedAt: now(), LastActivityAt: now()}
	if err := d.Store.Save(a); err != nil {
		b.Fatal(err)
	}
	conns := make([]*countingConn, 0, projects)
	for i := range projects {
		c := countOn(d)
		b.Cleanup(func() { close(c.in); close(c.gone) })
		report := map[string]any{"active": true, "projects": []string{ids[i]}}
		if i == 0 {
			report["showing"] = a.ID
		}
		c.ask(b, "presence/report", report)
		c.frames.Store(0)
		c.bytes.Store(0)
		conns = append(conns, c)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		d.change(a.ID, func(a *wire.Agent) { a.LastActivityAt = now() })
		d.record(a.ID, runtimeNote("write "+strconv.Itoa(i)))
	}
	b.StopTimer()
	var frames, bytes, otherFrames, otherBytes int64
	for i, c := range conns {
		c.ask(b, "daemon/ping", nil)
		frames += c.frames.Load()
		bytes += c.bytes.Load()
		if i > 0 {
			otherFrames += c.frames.Load()
			otherBytes += c.bytes.Load()
		}
	}
	n := float64(b.N)
	b.ReportMetric(float64(frames)/n, "frames/write")
	b.ReportMetric(float64(bytes)/n, "bytes/write")
	b.ReportMetric(float64(conns[0].frames.Load())/n, "frames-own/write")
	b.ReportMetric(float64(otherFrames)/n/float64(projects-1), "frames-other/conn/write")
	b.ReportMetric(float64(otherBytes)/n/float64(projects-1), "bytes-other/conn/write")
}
