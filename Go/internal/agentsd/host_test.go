package agentsd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Ports what CatchUpTests, DiskSpaceTests, DropboxTests and ArtifactTests hold of a server.

func TestCatchUpIsOneAnswer(t *testing.T) {
	t.Parallel()

	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	dir := folder(t, c, 1)
	seeded(t, d, dir, nil)
	must(t, os.WriteFile(filepath.Join(dir, "a.md"), nil, 0o644)) //nolint:gosec // G306: the mode this file always had; only its error is new
	c.call(t, 2, "pins/pin", map[string]any{"folder": store.FolderURL(dir), "path": "a.md"})
	var s map[string]json.RawMessage
	mustUnmarshal(t, c.call(t, 3, "client/catchUp", map[string]any{"parts": []string{"pins", "someday"}}), &s)
	for _, k := range []string{"folders", "agents", "permissions", "elicitations", "attention", "resuming", "disk", "storeNotes", "pins"} {
		if _, ok := s[k]; !ok {
			t.Fatalf("no %s in %v", k, s)
		}
	}
	var agents []wire.Agent
	mustUnmarshal(t, s["agents"], &agents)
	var pins []wire.FolderPins
	mustUnmarshal(t, s["pins"], &pins)
	if len(agents) != 1 || len(pins) != 1 {
		t.Fatalf("%d agents, %d pins", len(agents), len(pins))
	}
	// Asked for nothing: the lists of a first page, and no pins.
	s = nil
	mustUnmarshal(t, c.call(t, 4, "client/catchUp", nil), &s)
	if _, ok := s["pins"]; ok {
		t.Fatal("pins not asked for")
	}
	var status wire.DaemonStatus
	mustUnmarshal(t, c.call(t, 5, "daemon/status", nil), &status)
	if status != (wire.DaemonStatus{}) {
		t.Fatalf("%+v", status)
	}
}

func TestDiskLevelsTakeAWideGapToGetBetter(t *testing.T) {
	const g = gigabyte
	// A 100 GB disk at the default lines: critical below 1 GB, low below 10 GB, ok again at 20 GB.
	low, critical, ok := int64(10*g), int64(1*g), int64(20*g)
	steps := []struct {
		free int64
		want wire.DiskLevel
	}{{30 * g, "ok"}, {9 * g, "low"}, {g / 2, "critical"}, {5 * g, "critical"}, {9 * g, "critical"},
		{10 * g, "low"}, {19 * g, "low"}, {20 * g, "ok"}}
	var level wire.DiskLevel
	for i, s := range steps {
		if level = nextDiskLevel(level, s.free, low, critical, ok); level != s.want {
			t.Fatalf("%d: %s at %d GB, want %s", i, level, s.free/g, s.want)
		}
	}
	// The default lines are a percent of the disk, capped in GB (#10779).
	d := defaultDiskThresholds
	for _, tc := range []struct{ total, low, critical, ok int64 }{
		{100 * g, 10 * g, 1 * g, 20 * g},           // a small disk: the percents
		{494 * g, 20 * g, 4940 * g / 1000, 30 * g}, // this Mac: low capped, critical 1%, ok 10 GB above low
		{2000 * g, 20 * g, 5 * g, 30 * g},          // a large disk: every cap
	} {
		if low, critical, ok := d.lowLine(tc.total), d.criticalLine(tc.total), d.okLine(tc.total); low != tc.low || critical != tc.critical || ok != tc.ok {
			t.Errorf("%d GB: low %d, critical %d, ok %d; want %d, %d, %d", tc.total/g, low, critical, ok, tc.low, tc.critical, tc.ok)
		}
	}
	// A folder's own percent has no cap; the ok gap is still at most 10 GB.
	for _, tc := range []struct{ low, ok float64 }{{5, 15}, {20, 30}, {50, 60}, {95, 100}} {
		if got := (diskThresholds{lowPercent: tc.low}).okLine(100 * g); got != int64(tc.ok*g) {
			t.Errorf("low %v%%: ok at %d GB, want %v", tc.low, got/g, tc.ok)
		}
	}
	if got := (diskThresholds{lowPercent: 30}).lowLine(1000 * g); got != 300*g {
		t.Errorf("a folder's 30%% of 1 TB: low at %d GB, want 300", got/g)
	}
	if got := (diskThresholds{lowPercent: 30}).okLine(1000 * g); got != 310*g {
		t.Errorf("a folder's 30%% of 1 TB: ok at %d GB, want 310", got/g)
	}
	// The mount takes the strictest line in bytes: a folder's 5% of 1 TB (50 GB) beats the
	// capped default (20 GB) another folder leaves.
	m := diskMount{reading: wire.DiskReading{TotalBytes: 1000 * g},
		all: []diskThresholds{{lowPercent: 5, criticalPercent: 1}, {lowPercent: 10, criticalPercent: 2}}}
	if low, critical, ok := m.lines(); low != 50*g || critical != 20*g || ok != 60*g {
		t.Errorf("strictest: %d, %d, %d GB", low/g, critical/g, ok/g)
	}
}

// A reading that swings around the low line says machine.disk_low once and machine.disk_ok
// only once it reaches the ok line, ten points above (#6953).
func TestDiskOscillatingAtTheLowLineDoesNotFlap(t *testing.T) {
	const g = gigabyte
	low, critical, ok := int64(10*g), int64(1*g), int64(20*g)
	level := wire.DiskLevelOk
	lows, oks := 0, 0
	for range 10 {
		for _, free := range []int64{9 * g, 11 * g, 15 * g, 19 * g} {
			was := level
			level = nextDiskLevel(level, free, low, critical, ok)
			if was == wire.DiskLevelOk && level != wire.DiskLevelOk {
				lows++
			}
			if was != wire.DiskLevelOk && level == wire.DiskLevelOk {
				oks++
			}
		}
	}
	if lows != 1 || oks != 0 || level != wire.DiskLevelLow {
		t.Fatalf("%d low and %d ok crossings, now %s", lows, oks, level)
	}
	if level = nextDiskLevel(level, 20*g, low, critical, ok); level != wire.DiskLevelOk {
		t.Fatalf("%s at the ok line", level)
	}
}

func TestSettingsTheWindowReads(t *testing.T) {
	t.Parallel()

	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	must(t, os.MkdirAll(d.SettingsDir, 0o700))
	must(t, os.WriteFile(filepath.Join(d.SettingsDir, "sandbox.json"), []byte(`{"defaults":{"claude":"off","codex":"runtime","x":"maybe"}}`), 0o600))
	must(t, os.WriteFile(filepath.Join(d.SettingsDir, "client-permissions.json"), []byte(`{"cursor":"autoReview","grok":"what"}`), 0o600))
	must(t, os.WriteFile(filepath.Join(d.SettingsDir, "retention.json"), []byte(`{"keepFor":"days7"}`), 0o600))
	var sb wire.SandboxSettings
	mustUnmarshal(t, c.call(t, 1, "sandbox/state", nil), &sb)
	if len(sb.Defaults) != 1 || sb.Defaults["claude"] != "off" {
		t.Fatalf("%+v", sb)
	}
	var cp wire.ClientPermissionSettings
	mustUnmarshal(t, c.call(t, 2, "clientPermissions/state", nil), &cp)
	if cp.Cursor != "alwaysApprove" || cp.Grok != "default" || cp.Opencode != "default" {
		t.Fatalf("%+v", cp)
	}
	archived := seeded(t, d, t.TempDir(), func(a *wire.Agent) {
		at := now()
		by := wire.AgentArchivedReasonByUser
		a.State, a.ArchivedAt, a.ArchivedReason = wire.AgentStateArchived, &at, &by
	})
	var r wire.RetentionState
	mustUnmarshal(t, c.call(t, 3, "retention/state", nil), &r)
	if r.Settings.KeepFor != "days7" || r.ArchivedCount != 1 || r.ArchivedBytes == 0 {
		t.Fatalf("%+v (%s)", r, archived.ID)
	}
}

func TestADropBoxAndAnArtifact(t *testing.T) {
	t.Parallel()

	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	dir := folder(t, c, 1)
	var put wire.DropboxPutResponse
	mustUnmarshal(t, c.call(t, 2, "dropbox/put", map[string]any{"folder": store.FolderURL(dir), "subfolder": "in/box",
		"name": "../note.txt", "data": "aGk="}), &put)
	real, _ := store.Resolve(dir)
	if put.Path != filepath.Join(real, ".agents", "dropbox", "in", "box", "note.txt") {
		t.Fatal(put.Path)
	}
	if b, _ := os.ReadFile(put.Path); string(b) != "hi" {
		t.Fatal(string(b))
	}
	for i, tc := range []struct {
		params map[string]any
		want   string
	}{
		{map[string]any{"folder": store.FolderURL(t.TempDir()), "name": "x", "data": ""}, "That is not a folder here."},
		{map[string]any{"folder": store.FolderURL(dir), "name": ".x", "data": ""}, "A drop box file needs a name that does not start with a dot."},
		{map[string]any{"folder": store.FolderURL(dir), "subfolder": "a/.b", "name": "x", "data": ""}, "A folder in the drop box cannot start with a dot."},
	} {
		if e := c.callError(t, 10+i, "dropbox/put", tc.params); e.Message != tc.want {
			t.Fatalf("%d: %s", i, e.Message)
		}
	}
	// #3648: a put that takes the drop box past its total is refused; the file the put
	// would replace does not count. A sparse file holds the bytes without the disk.
	big := filepath.Join(real, ".agents", "dropbox", "big.bin")
	if f, err := os.Create(big); err != nil || f.Truncate(dropboxTotal-1) != nil || f.Close() != nil {
		t.Fatal(err)
	}
	if e := c.callError(t, 30, "dropbox/put", map[string]any{"folder": store.FolderURL(dir), "name": "more.txt", "data": "aGk="}); !strings.HasPrefix(e.Message, "The drop box is full") {
		t.Fatal(e.Message)
	}
	c.call(t, 31, "dropbox/put", map[string]any{"folder": store.FolderURL(dir), "name": "big.bin", "data": "aGk="})
	// What a cut-off put left goes after a day; a person's own dot file stays.
	stale := filepath.Join(real, ".agents", "dropbox", ".x.1234abcd.part")
	kept := filepath.Join(real, ".agents", "dropbox", ".mine")
	writeFile(t, stale, "x")
	writeFile(t, kept, "x")
	old := time.Now().Add(-48 * time.Hour)
	must(t, os.Chtimes(stale, old, old))
	must(t, os.Chtimes(kept, old, old))
	d.sweepDropboxes(time.Now())
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatal("a day-old .part stayed")
	}
	if _, err := os.Stat(kept); err != nil {
		t.Fatal(err)
	}
	a := seeded(t, d, dir, nil)
	path := filepath.Join(dir, "new", "page.md")
	c.call(t, 20, "artifact/write", map[string]any{"agentID": a.ID, "path": path, "text": "# hi"})
	if b, _ := os.ReadFile(path); string(b) != "# hi" {
		t.Fatal(string(b))
	}
	if e := c.callError(t, 21, "artifact/write", map[string]any{"agentID": a.ID, "path": "/etc/x", "text": ""}); !strings.HasPrefix(e.Message, "Outside this agent's folders (") {
		t.Fatal(e.Message)
	}
	if e := c.callError(t, 22, "artifact/write", map[string]any{"agentID": a.ID, "path": "rel.md", "text": ""}); e.Message != "The path has to be absolute, starting at `/`." {
		t.Fatal(e.Message)
	}
	// With a base (#1858): written over the text the edit began from, refused over any other.
	c.call(t, 23, "artifact/write", map[string]any{"agentID": a.ID, "path": path, "text": "# mine", "base": textDigest("# hi")})
	must(t, os.WriteFile(path, []byte("# an agent's"), 0o644)) //nolint:gosec // G306: the mode this file always had; only its error is new
	e := c.callError(t, 24, "artifact/write", map[string]any{"agentID": a.ID, "path": path, "text": "# mine again", "base": textDigest("# mine")})
	if e == nil || e.Code != wire.FailureFileChanged {
		t.Fatalf("written over a change made since: %+v", e)
	}
	if b, _ := os.ReadFile(path); string(b) != "# an agent's" {
		t.Fatal(string(b))
	}
}
