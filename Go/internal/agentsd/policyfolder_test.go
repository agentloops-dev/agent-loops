package agentsd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// A folder's own layer, .agents/policy.json (#2957, T023): written in a stable order; a
// change from outside the app that only tightens applies at once; one that loosens waits,
// with the guarded-file actions .agents/folder.json's guard already has; an invalid file is
// pending with the reason; an unknown rule is ignored; a folder value looser than the
// person's effective value is kept, not used.

func readPolicyJSON(t *testing.T, dir string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, folderPolicyFile))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestSetFolderPolicyWritesAStableOrder covers FR-014: only the rules the folder sets,
// sorted keys, two-space indents, a trailing newline.
func TestSetFolderPolicyWritesAStableOrder(t *testing.T) {
	t.Parallel()

	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	dir := folder(t, c, 1)
	total := int64(2)
	rules := wire.PolicyRules{Helpers: &wire.PolicyHelpers{MostNotArchived: &total}}
	var got wire.PolicyRules
	mustUnmarshal(t, c.call(t, 2, "policy/setFolder", map[string]any{"folder": store.FolderURL(dir), "rules": rules}), &got)
	if got.Helpers == nil || got.Helpers.MostNotArchived == nil || *got.Helpers.MostNotArchived != 2 {
		t.Fatalf("%+v", got)
	}
	text := readPolicyJSON(t, dir)
	if text != "{\n  \"helpers\": {\n    \"mostNotArchived\": 2\n  }\n}\n" {
		t.Fatalf("%q", text)
	}
	// Written again with a second rule: the keys stay sorted (archiveMyChats before helpers).
	off := false
	rules.ArchiveMyChats = &off
	c.call(t, 3, "policy/setFolder", map[string]any{"folder": store.FolderURL(dir), "rules": rules})
	text = readPolicyJSON(t, dir)
	if !strings.HasPrefix(text, "{\n  \"archiveMyChats\": false,\n  \"helpers\": {") {
		t.Fatalf("%q", text)
	}
}

// TestAFolderPolicyThatOnlyTightensAppliesAtOnce covers research R10's fast path.
func TestAFolderPolicyThatOnlyTightensAppliesAtOnce(t *testing.T) {
	t.Parallel()

	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	dir := folder(t, c, 1)
	total := int64(5)
	c.call(t, 2, "policy/setFolder", map[string]any{"folder": store.FolderURL(dir),
		"rules": wire.PolicyRules{Helpers: &wire.PolicyHelpers{MostNotArchived: &total}}})
	// From outside the app, tighter: 5 -> 2.
	must(t, os.WriteFile(filepath.Join(dir, folderPolicyFile), []byte(`{"helpers":{"mostNotArchived":2}}`), 0o644)) //nolint:gosec // G306: the mode this file always had; only its error is new
	var state wire.PolicyFolderState
	mustUnmarshal(t, c.call(t, 3, "policy/folder", map[string]any{"folder": store.FolderURL(dir)}), &state)
	if state.Pending != nil {
		t.Fatalf("a tighter change is pending: %+v", state.Pending)
	}
	if state.Rules.Helpers == nil || state.Rules.Helpers.MostNotArchived == nil || *state.Rules.Helpers.MostNotArchived != 2 {
		t.Fatalf("the tighter change was not applied: %+v", state.Rules)
	}
}

// TestAFolderPolicyThatLoosensWaits covers research R10: a looser change waits, the last
// approved copy applies, and the guarded-file actions (readGuardedChange, keepGuardedChange,
// undoGuardedChange) behave as .agents/folder.json's guard does (#502).
func TestAFolderPolicyThatLoosensWaits(t *testing.T) {
	t.Parallel()

	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	dir := folder(t, c, 1)
	total := int64(2)
	c.call(t, 2, "policy/setFolder", map[string]any{"folder": store.FolderURL(dir),
		"rules": wire.PolicyRules{Helpers: &wire.PolicyHelpers{MostNotArchived: &total}}})
	approved := readPolicyJSON(t, dir)
	// From outside the app, looser: 2 -> 5.
	must(t, os.WriteFile(filepath.Join(dir, folderPolicyFile), []byte(`{"helpers":{"mostNotArchived":5}}`), 0o644)) //nolint:gosec // G306: the mode this file always had; only its error is new
	var state wire.PolicyFolderState
	mustUnmarshal(t, c.call(t, 3, "policy/folder", map[string]any{"folder": store.FolderURL(dir)}), &state)
	if state.Pending == nil {
		t.Fatal("a looser change did not wait")
	}
	if state.Rules.Helpers == nil || *state.Rules.Helpers.MostNotArchived != 2 {
		t.Fatalf("the last approved copy did not apply: %+v", state.Rules)
	}
	// The card says which rule it loosens, from what to what (frame D, GuardedChange.policy).
	if p := state.Pending.Policy; p == nil || len(p.Looser) != 1 || p.Looser[0] != wire.PolicyRuleNameHelpersMostNotArchived ||
		!strings.HasPrefix(p.Words, "Helpers in total in each project: ") || !strings.Contains(p.Words, " → ") || p.Was == nil {
		t.Fatalf("pending policy = %+v", state.Pending.Policy)
	}
	// The guarded-file actions behave as any other guarded file's do.
	var reading wire.GuardedChangeReading
	mustUnmarshal(t, c.call(t, 4, "folders/readGuardedChange", map[string]any{"folder": store.FolderURL(dir), "path": folderPolicyFile}), &reading)
	if reading.Approved == nil || *reading.Approved != approved || reading.Current == nil {
		t.Fatalf("%+v", reading)
	}
	c.call(t, 5, "folders/keepGuardedChange", map[string]any{"folder": store.FolderURL(dir), "path": folderPolicyFile, "digest": reading.Digest})
	state = wire.PolicyFolderState{}
	mustUnmarshal(t, c.call(t, 6, "policy/folder", map[string]any{"folder": store.FolderURL(dir)}), &state)
	if state.Pending != nil || state.Rules.Helpers == nil || *state.Rules.Helpers.MostNotArchived != 5 {
		t.Fatalf("Allow did not keep the looser change: %+v", state)
	}
}

// TestAnInvalidFolderPolicyIsPendingWithTheReason: not JSON, or a value out of range.
func TestAnInvalidFolderPolicyIsPendingWithTheReason(t *testing.T) {
	t.Parallel()

	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	dir := folder(t, c, 1)
	must(t, os.WriteFile(filepath.Join(dir, folderPolicyFile), []byte(`not json`), 0o644)) //nolint:gosec // G306: the mode this file always had; only its error is new
	var state wire.PolicyFolderState
	mustUnmarshal(t, c.call(t, 2, "policy/folder", map[string]any{"folder": store.FolderURL(dir)}), &state)
	if state.Pending == nil || state.Invalid == nil || *state.Invalid == "" {
		t.Fatalf("%+v", state)
	}
	// Out of range: helpers.mostNotArchived is 1-1000.
	must(t, os.WriteFile(filepath.Join(dir, folderPolicyFile), []byte(`{"helpers":{"mostNotArchived":5000}}`), 0o644)) //nolint:gosec // G306: the mode this file always had; only its error is new
	// A fresh guarded state for this test's second file (the previous one is still pending
	// for digest reasons; approve it first, as the person would).
	var reading wire.GuardedChangeReading
	mustUnmarshal(t, c.call(t, 3, "folders/readGuardedChange", map[string]any{"folder": store.FolderURL(dir), "path": folderPolicyFile}), &reading)
	c.call(t, 4, "folders/undoGuardedChange", map[string]any{"folder": store.FolderURL(dir), "path": folderPolicyFile, "digest": reading.Digest})
	must(t, os.WriteFile(filepath.Join(dir, folderPolicyFile), []byte(`{"helpers":{"mostNotArchived":5000}}`), 0o644)) //nolint:gosec // G306: the mode this file always had; only its error is new
	mustUnmarshal(t, c.call(t, 5, "policy/folder", map[string]any{"folder": store.FolderURL(dir)}), &state)
	if state.Pending == nil || state.Invalid == nil || *state.Invalid == "" {
		t.Fatalf("%+v", state)
	}
}

// TestAnUnknownFolderRuleIsIgnored: a newer file's field still lets an older machine apply
// the rules it knows (policylayers.Validate's own behaviour, exercised through the folder
// layer).
func TestAnUnknownFolderRuleIsIgnored(t *testing.T) {
	t.Parallel()

	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	dir := folder(t, c, 1)
	must(t, os.WriteFile(filepath.Join(dir, folderPolicyFile), []byte(`{"helpers":{"mostNotArchived":2},"somethingNew":true}`), 0o644)) //nolint:gosec // G306: the mode this file always had; only its error is new
	var state wire.PolicyFolderState
	mustUnmarshal(t, c.call(t, 2, "policy/folder", map[string]any{"folder": store.FolderURL(dir)}), &state)
	if state.Pending != nil {
		t.Fatalf("an unknown field made it pending: %+v", state)
	}
	if state.Rules.Helpers == nil || *state.Rules.Helpers.MostNotArchived != 2 {
		t.Fatalf("the known rule was not read: %+v", state.Rules)
	}
}

// TestAFolderValueLooserThanYoursIsKept covers US3 scenario 6: the folder's own choice is
// kept in .agents/policy.json, but your tighter layer decides the effective value.
func TestAFolderValueLooserThanYoursIsKept(t *testing.T) {
	t.Parallel()

	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	dir := folder(t, c, 1)
	var yours wire.YourPolicyState
	mustUnmarshal(t, c.call(t, 2, "policy/yours", map[string]any{}), &yours)
	tight := int64(2)
	c.call(t, 3, "policy/setYours", map[string]any{"rules": wire.PolicyRules{Helpers: &wire.PolicyHelpers{MostNotArchived: &tight}}, "revision": yours.Policy.Revision})
	loose := int64(8)
	c.call(t, 4, "policy/setFolder", map[string]any{"folder": store.FolderURL(dir),
		"rules": wire.PolicyRules{Helpers: &wire.PolicyHelpers{MostNotArchived: &loose}}})
	// The folder's own file still says 8: nothing here rewrites what the person chose there.
	if text := readPolicyJSON(t, dir); !strings.Contains(text, "8") {
		t.Fatalf("the folder's own choice was not kept on disk: %q", text)
	}
	eff := d.effective(dir)
	r := effectiveRule(eff, wire.PolicyRuleNameHelpersMostNotArchived)
	if r == nil || r.Decides == nil || r.Decides.Kind != "you" {
		t.Fatalf("your tighter layer should decide: %+v", r)
	}
	for _, l := range r.Layers {
		if l.Layer.Kind == "folder" && !l.Kept {
			t.Fatalf("the folder's looser value should be kept, not used: %+v", l)
		}
	}
	// The effective helper limit in force is the tighter one.
	if total := d.helperTotalIn(dir); total != 2 {
		t.Fatalf("helperTotalIn did not use the tighter effective value: %d", total)
	}
	s, ok := d.folderSummary(dir)
	if !ok || s.EffectiveHelperTotal == nil || *s.EffectiveHelperTotal != 2 ||
		s.HelperLimitsSetBy == nil || s.HelperLimitsSetBy.By != "you" {
		t.Fatalf("the folder summary should report 2 from your policy: total=%v, source=%+v",
			s.EffectiveHelperTotal, s.HelperLimitsSetBy)
	}
	if l := s.Folder.HelperLimits; l == nil || l.NotArchived == nil || *l.NotArchived != 8 {
		t.Fatalf("the summary must still carry the folder's saved choice: %+v", l)
	}

	// Settings gets the new effective total while it is open.
	c.call(t, 5, "policy/setYours", map[string]any{
		"rules":    wire.PolicyRules{Helpers: &wire.PolicyHelpers{MostNotArchived: new(int64(3))}},
		"revision": yours.Policy.Revision + 1,
	})
	c.until(t, "the effective total from the updated personal policy", func(method string, params json.RawMessage) bool {
		var changed wire.FolderSummary
		return method == wire.NotifyFolderChanged.Name && json.Unmarshal(params, &changed) == nil &&
			store.FolderPath(changed.Folder.Folder) == dir && changed.EffectiveHelperTotal != nil &&
			*changed.EffectiveHelperTotal == 3 && changed.HelperLimitsSetBy != nil && changed.HelperLimitsSetBy.By == "you"
	})
}

// TestPolicyEffectiveForAClient covers what Agents ▸ Policy draws (#2957, FR-019, FR-021):
// with no folder, the folders that set their own rules, with a count; with a folder, each
// rule capped by your layer, named "Your policy"; and policy/yours carries the signed copy
// the Mac window passes to a server.
func TestPolicyEffectiveForAClient(t *testing.T) {
	t.Parallel()

	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	dir := folder(t, c, 1)
	var yours wire.YourPolicyState
	mustUnmarshal(t, c.call(t, 2, "policy/yours", map[string]any{}), &yours)
	tight := int64(2)
	c.call(t, 3, "policy/setYours", map[string]any{"rules": wire.PolicyRules{Helpers: &wire.PolicyHelpers{MostNotArchived: &tight}}, "revision": yours.Policy.Revision})
	off := false
	c.call(t, 4, "policy/setFolder", map[string]any{"folder": store.FolderURL(dir),
		"rules": wire.PolicyRules{ArchiveMyChats: &off}})

	var none wire.EffectivePolicy
	mustUnmarshal(t, c.call(t, 5, "policy/effective", map[string]any{}), &none)
	if len(none.FoldersWithRules) != 1 || none.FoldersWithRules[0].Count != 1 || none.FoldersWithRules[0].Name != filepath.Base(dir) {
		t.Fatalf("foldersWithRules: %+v", none.FoldersWithRules)
	}
	if r := effectiveRule(none, wire.PolicyRuleNameHelpersMostNotArchived); r == nil || r.CapLine != nil {
		t.Fatalf("your own rule has no layer above it to cap it: %+v", r)
	}

	var inFolder wire.EffectivePolicy
	mustUnmarshal(t, c.call(t, 6, "policy/effective", map[string]any{"folder": store.FolderURL(dir)}), &inFolder)
	r := effectiveRule(inFolder, wire.PolicyRuleNameHelpersMostNotArchived)
	if r == nil || r.CapLine == nil || *r.CapLine != "Your policy: at most 2 not archived" {
		t.Fatalf("a folder's row is capped by yours: %+v", r)
	}

	mustUnmarshal(t, c.call(t, 7, "policy/yours", map[string]any{}), &yours)
	if yours.Signed == nil || yours.Signed.Policy == "" || yours.Signed.Key == nil {
		t.Fatalf("policy/yours carries the signed copy: %+v", yours.Signed)
	}
}

// A folder's policy.json first seen while it is written (empty, or half of it) is not
// approved as it stands (#6525): the whole copy is then a change against no rules.
func TestAFolderPolicyFirstSeenHalfWrittenIsNotApproved(t *testing.T) {
	t.Parallel()

	d, _ := start(t, t.TempDir())
	defer d.Shutdown()
	for _, half := range []string{"", `{"helpers":{"mostRu`} {
		// A folder the app has not added, so no watch: only the test checks the file.
		dir := t.TempDir()
		file := filepath.Join(dir, folderPolicyFile)
		must(t, os.MkdirAll(filepath.Dir(file), 0o755))  //nolint:gosec // G301: the mode .agents always has
		must(t, os.WriteFile(file, []byte(half), 0o644)) //nolint:gosec // G306: the mode policy.json always has
		d.checkFolderPolicyGuarded(dir)
		if s := guardedStateOf(d, dir, folderPolicyFile); s.ApprovedDigest != nil || s.Pending == nil {
			t.Fatalf("%q: %+v", half, s)
		}
		// The whole copy only tightens no rules, so it applies.
		whole := `{"helpers":{"mostNotArchived":2}}`
		must(t, store.WriteAtomically(file, []byte(whole), 0o644))
		d.checkFolderPolicyGuarded(dir)
		if s := guardedStateOf(d, dir, folderPolicyFile); string(s.ApprovedContent) != whole || s.Pending != nil {
			t.Fatalf("after %q: %+v", half, s)
		}
	}
}
