package agentsd

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/yamlnode"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Ports PinsTests and DaemonPinsTests: a folder's pins in .agents/pins.json, in the bytes
// the Swift host writes, under its limits and in its words.

func folder(t testing.TB, c *conn, n int) string {
	t.Helper()
	dir := t.TempDir()
	c.call(t, n, "folders/add", map[string]any{"folder": store.FolderURL(dir)})
	return dir
}

func TestPinsAreTheSwiftFile(t *testing.T) {
	t.Parallel()

	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	dir := folder(t, c, 1)
	must(t, os.MkdirAll(filepath.Join(dir, "docs"), 0o755))                               //nolint:gosec // G301: the mode this folder always had; only its error is new
	must(t, os.WriteFile(filepath.Join(dir, "docs", "README.md"), []byte("# hi"), 0o644)) //nolint:gosec // G306: the mode this file always had; only its error is new
	must(t, os.WriteFile(filepath.Join(dir, "plan.md"), []byte("# plan"), 0o644))         //nolint:gosec // G306: the mode this file always had; only its error is new
	folder := store.FolderURL(dir)
	var views []wire.PinView
	mustUnmarshal(t, c.call(t, 2, "pins/pin", map[string]any{"folder": folder, "path": "docs/README.md"}), &views)
	if len(views) != 1 || views[0].Title != "docs" || views[0].Kind != wire.PinKindMarkdown || views[0].Missing ||
		views[0].PinnedBy != (wire.PinnerView{Kind: wire.PinnerKindPerson, ID: "", Name: "the person"}) {
		t.Fatalf("%+v", views)
	}
	mustUnmarshal(t, c.call(t, 3, "pins/pin", map[string]any{"folder": folder, "path": filepath.Join(dir, "plan.md"), "title": "The plan"}), &views)
	b, _ := os.ReadFile(filepath.Join(dir, ".agents", "pins.json"))
	want := `{
  "pins" : [
    {
      "path" : "docs/README.md",
      "pinned_by" : {
        "person" : true
      }
    },
    {
      "path" : "plan.md",
      "pinned_by" : {
        "person" : true
      },
      "title" : "The plan"
    }
  ]
}
`
	if string(b) != want {
		t.Fatalf("pins.json\n%s", b)
	}
	c.call(t, 4, "pins/arrange", map[string]any{"folder": folder, "paths": []string{"plan.md", "nope.md"}})
	if f := d.readPins(dir); f.pins[0].path != "plan.md" || len(f.pins) != 2 {
		t.Fatalf("%+v", f.pins)
	}
	for i, tc := range []struct {
		params map[string]any
		want   string
	}{
		{map[string]any{"folder": folder, "path": "../x.md"}, "Nothing was pinned: ../x.md is not in this folder."},
		{map[string]any{"folder": folder, "path": "gone.md"}, "Nothing was pinned: there is no file at gone.md in the folder."},
		{map[string]any{"folder": folder, "path": "plan.md", "title": strings.Repeat("t", 61)}, "Nothing was pinned: `title` is at most 60 characters."},
		{map[string]any{"folder": store.FolderURL(t.TempDir()), "path": "plan.md"}, ""},
	} {
		e := c.callError(t, 10+i, "pins/pin", tc.params)
		if tc.want != "" && e.Message != tc.want || e.Code != wire.FailurePinRefused {
			t.Fatalf("%d: %+v", i, e)
		}
	}
	must(t, os.WriteFile(filepath.Join(dir, "x.txt"), nil, 0o644)) //nolint:gosec // G306: the mode this file always had; only its error is new
	if e := c.callError(t, 20, "pins/pin", map[string]any{"folder": folder, "path": "x.txt"}); e.Message != "Nothing was pinned: only a Markdown (.md) or HTML (.html) page can be pinned." {
		t.Fatal(e.Message)
	}
	for i := 0; i < 8; i++ {
		name := filepath.Join(dir, strings.Repeat("p", i+1)+".md")
		must(t, os.WriteFile(name, nil, 0o644)) //nolint:gosec // G306: the mode this file always had; only its error is new
		c.call(t, 30+i, "pins/pin", map[string]any{"folder": folder, "path": filepath.Base(name)})
	}
	must(t, os.WriteFile(filepath.Join(dir, "eleven.md"), nil, 0o644)) //nolint:gosec // G306: the mode this file always had; only its error is new
	if e := c.callError(t, 40, "pins/pin", map[string]any{"folder": folder, "path": "eleven.md"}); !strings.Contains(e.Message, "already has 10 pins") {
		t.Fatal(e.Message)
	}
	// Read and typed on, as a page.
	var r wire.FileReading
	mustUnmarshal(t, c.call(t, 41, "pins/read", map[string]any{"folder": folder, "path": "plan.md"}), &r)
	if r.Text == nil || *r.Text != "# plan" {
		t.Fatalf("%+v", r)
	}
	c.call(t, 42, "pins/write", map[string]any{"folder": folder, "path": "plan.md", "text": "# new"})
	if b, _ := os.ReadFile(filepath.Join(dir, "plan.md")); string(b) != "# new" {
		t.Fatal(string(b))
	}
	if e := c.callError(t, 43, "pins/write", map[string]any{"folder": folder, "path": "x.txt", "text": "x"}); e.Message != "Only a Markdown page can be typed on." {
		t.Fatal(e.Message)
	}
	c.call(t, 44, "pins/unpin", map[string]any{"folder": folder, "path": "plan.md"})
	if e := c.callError(t, 45, "pins/unpin", map[string]any{"folder": folder, "path": "plan.md"}); e.Message != "Nothing was unpinned: plan.md is not pinned in this folder." {
		t.Fatal(e.Message)
	}
	var all []wire.FolderPins
	mustUnmarshal(t, c.call(t, 46, "pins/list", nil), &all)
	if len(all) != 1 || len(all[0].Pins) != 9 {
		t.Fatalf("%+v", all)
	}
}

// An entry this build cannot read is kept, written back after the rest, and counts.
// A pins.json in the folder before it is a folder is said when it is added (#1622), so a
// window that read pins/list before then shows the pin at once.
func TestPinsThereBeforeTheFolderAreSaidOnAdd(t *testing.T) {
	t.Parallel()

	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	dir := t.TempDir()
	must(t, os.MkdirAll(filepath.Join(dir, ".agents"), 0o755))                    //nolint:gosec // G301: the mode this folder always had; only its error is new
	must(t, os.WriteFile(filepath.Join(dir, "plan.md"), []byte("# plan"), 0o644)) //nolint:gosec // G306: the mode this file always had; only its error is new
	must(t, os.WriteFile(filepath.Join(dir, ".agents", "pins.json"),              //nolint:gosec // G306: the mode this file always had; only its error is new
		[]byte(`{"pins":[{"path":"plan.md","pinned_by":{"person":true}}]}`), 0o644))
	c.in <- `{"jsonrpc":"2.0","id":1,"method":"folders/add","params":{"folder":"` + string(store.FolderURL(dir)) + `"}}`
	c.until(t, "pins/changed with plan.md", func(method string, p json.RawMessage) bool {
		if method != "pins/changed" {
			return false
		}
		var n wire.PinsChangedNotification
		if json.Unmarshal(p, &n) != nil {
			return false // another notification, or not this one yet
		}
		return len(n.Pins) == 1 && n.Pins[0].Path == "plan.md"
	})
}

func TestAnUnreadPinIsKept(t *testing.T) {
	t.Parallel()

	f, err := readPinsFile([]byte(`{"pins":[{"future":{"x":1},"pinned_by":{"person":true}},{"path":"a.md","pinned_by":{"agent":"A"}},{"path":"a.md","pinned_by":{"person":true}},{"path":"../b.md","pinned_by":{"person":true}}],"sessions":[{"session":"S","pinned_by":{"person":true}},{"session":"S","pinned_by":{"person":true}}]}`))
	if err != nil || len(f.pins) != 1 || len(f.unread) != 1 || len(f.sessions) != 1 {
		t.Fatalf("%+v %v", f, err)
	}
	b, _ := f.data()
	if !strings.Contains(string(b), `"future" : {`) || bytes.Index(b, []byte(`"a.md"`)) > bytes.Index(b, []byte(`"future"`)) {
		t.Fatalf("%s", b)
	}
}

// The pins' byte limits (#6725): a pin, a hidden view and the file past them are refused, and
// a file written by hand past them can be made smaller.
func TestPinsAreBounded(t *testing.T) {
	t.Parallel()

	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	dir := folder(t, c, 1)
	url := store.FolderURL(dir)
	long := "ui://" + strings.Repeat("v", pinMost)
	if e := c.callError(t, 2, "pins/hideView", map[string]any{"folder": url, "uri": long, "hidden": true}); e.Code != wire.FailurePinRefused {
		t.Fatalf("%+v", e)
	}
	entry := pinEntry{path: long, pinnedBy: thePerson(), view: &wire.ViewPin{Server: "ci", URI: long, Tool: "board"}}
	if err := d.pin(entry, dir, ""); err == nil || !strings.Contains(err.Error(), "at most 4 KB") {
		t.Fatal(err)
	}

	big := pinsFile{unread: []json.RawMessage{json.RawMessage(`{"later":"` + strings.Repeat("x", pinsFileMost) + `"}`)}}
	if err := d.writePins(&big, dir); err == nil || !strings.Contains(err.Error(), "at most 128 KB") {
		t.Fatal(err)
	}
	big.hiddenViews = []string{"ui://ci/a", "ui://ci/b"}
	b, err := big.data()
	must(t, err)
	must(t, os.MkdirAll(filepath.Join(dir, ".agents"), 0o755)) //nolint:gosec // G301: the mode the folder has
	must(t, os.WriteFile(pinsFileOf(dir), b, 0o644))           //nolint:gosec // G306: the mode the file has
	big.hiddenViews = big.hiddenViews[:1]
	must(t, d.writePins(&big, dir))
	big.hiddenViews = nil
	big.unread = nil
	big.sessions = []sessionPin{{Session: store.NewUUID(), PinnedBy: thePerson()}}
	must(t, d.writePins(&big, dir))
}

func TestSessionPinsAndArchive(t *testing.T) {
	t.Parallel()

	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	dir := folder(t, c, 1)
	folder := store.FolderURL(dir)
	one := seeded(t, d, dir, nil)
	two := seeded(t, d, dir, nil)
	c.call(t, 2, "pins/pinSession", map[string]any{"folder": folder, "agentID": one.ID})
	c.call(t, 3, "pins/pinSession", map[string]any{"folder": folder, "agentID": two.ID})
	c.call(t, 4, "pins/arrangeSessions", map[string]any{"folder": folder, "agentIDs": []wire.UUID{two.ID}})
	if f := d.readPins(dir); len(f.sessions) != 2 || f.sessions[0].Session != two.ID {
		t.Fatalf("%+v", f.sessions)
	}
	other := seeded(t, d, t.TempDir(), nil)
	if e := c.callError(t, 5, "pins/pinSession", map[string]any{"folder": folder, "agentID": other.ID}); e.Message != "Nothing was pinned: that session is not in this folder." {
		t.Fatal(e.Message)
	}
	c.call(t, 6, "agents/archive", map[string]any{"agentID": two.ID})
	if f := d.readPins(dir); len(f.sessions) != 1 || f.sessions[0].Session != one.ID {
		t.Fatalf("archived still pinned %+v", f.sessions)
	}
	c.call(t, 7, "pins/unpinSession", map[string]any{"folder": folder, "agentID": one.ID})
	if _, err := os.Stat(filepath.Join(dir, ".agents", "pins.json")); !os.IsNotExist(err) {
		t.Fatal("an empty pins file was left")
	}
}

func TestPreferencesMergeAndModes(t *testing.T) {
	t.Parallel()

	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	var got map[string]any
	mustUnmarshal(t, c.call(t, 1, "preferences/set", map[string]any{"a": 1, "b": "x/y"}), &got)
	got = nil
	mustUnmarshal(t, c.call(t, 2, "preferences/set", map[string]any{"a": nil, "c": true}), &got)
	if len(got) != 2 || got["b"] != "x/y" || got["c"] != true {
		t.Fatalf("%v", got)
	}
	if b, _ := os.ReadFile(filepath.Join(d.SettingsDir, "display.json")); string(b) != `{"b":"x/y","c":true}` {
		t.Fatalf("%s", b)
	}
	cat := "mode"
	a := seeded(t, d, t.TempDir(), func(a *wire.Agent) {
		a.AdvertisedOptions = []wire.ConfigOption{{ID: "permission", Name: "Mode", Type: "select", Category: &cat}}
	})
	c.call(t, 3, "agents/setOption", map[string]any{"agentID": a.ID, "optionID": "permission", "value": "plan"})
	var modes map[string]string
	mustUnmarshal(t, c.call(t, 4, "modes/remembered", nil), &modes)
	if modes["claude"] != "plan" {
		t.Fatalf("%v", modes)
	}
}

func TestTheAppsYAML(t *testing.T) {
	t.Parallel()

	m, err := yamlnode.MappingFrom([]string{"name: \"a: b\"", "on:", "  - schedule:", "      at: \"09:00\"", "days: [mon, 'tue']", "url: http://x#y"})
	if err != nil {
		t.Fatal(err)
	}
	if s, _ := m["name"].Text(); s != "a: b" {
		t.Fatal(s)
	}
	if at, _ := m["on"].Sequence[0].Mapping["schedule"].Mapping["at"].Text(); at != "09:00" {
		t.Fatal(at)
	}
	if v, _ := m["days"].Values(); strings.Join(v, ",") != "mon,tue" {
		t.Fatal(v)
	}
	if s, _ := m["url"].Text(); s != "http://x#y" {
		t.Fatal(s)
	}
	if _, err := yamlnode.MappingFrom([]string{"just words"}); err == nil || err.Error() != `Line 2: "just words" is not a key` {
		t.Fatal(err)
	}
}
