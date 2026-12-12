package agentsd

import (
	"os"
	"path/filepath"
	"testing"
)

// A ready-made skill the person did not edit follows the pin; an edited copy, or a link, stays
// theirs (#5559).
func TestReadyMadeSkillsFollowThePin(t *testing.T) {
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	home := t.TempDir()
	d.PersonalHome = home
	skillPath := func(id string) string { return filepath.Join(home, ".agents", "skills", id, "SKILL.md") }
	write := func(id, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(skillPath(id)), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(skillPath(id), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	set := readyMadeFixture()
	docsSkill := set.Skills["map-a-docs-server"]
	_, workSkill := set.text("work-an-issue")
	_, sentrySkill := set.text("file-a-bug-from-sentry")
	_, linkedSkill := set.text("fix-failed-checks")
	if docsSkill == "" || workSkill == "" || sentrySkill == "" || linkedSkill == "" {
		t.Fatal("the fixture has no such skills")
	}

	// map-a-docs-server as an earlier version left it, with no record of what was made.
	earlier := "---\nname: map-a-docs-server\n---\nThe first copy.\n"
	saved := earlierReadyMadeSkills["map-a-docs-server"]
	earlierReadyMadeSkills["map-a-docs-server"] = map[string]bool{readyMadeSkillDigest(earlier): true}
	defer func() { earlierReadyMadeSkills["map-a-docs-server"] = saved }()
	write("map-a-docs-server", earlier)
	// A workflow's skill as the daemon made an older pin: it is updated.
	madeOlder := workSkill + "\nAn older line.\n"
	write("work-an-issue", madeOlder)
	markReadyMadeSkillMade(home, "work-an-issue", readyMadeSkillDigest(madeOlder))
	// A skill the person edited: it stays.
	edited := sentrySkill + "\nMy own line.\n"
	write("file-a-bug-from-sentry", edited)
	// A link the person made: it stays a link.
	mine := filepath.Join(t.TempDir(), "SKILL.md")
	if err := os.WriteFile(mine, []byte("mine\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(skillPath("fix-failed-checks")), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(mine, skillPath("fix-failed-checks")); err != nil {
		t.Fatal(err)
	}

	c.call(t, 1, "workflows/list", map[string]any{"scope": "user"})
	if !fileHas(t, skillPath("map-a-docs-server"), docsSkill) || !fileHas(t, skillPath("work-an-issue"), workSkill) {
		t.Fatal("an unedited skill was not updated")
	}
	if !fileHas(t, skillPath("file-a-bug-from-sentry"), edited) {
		t.Fatal("the edited skill was changed")
	}
	if fi, err := os.Lstat(skillPath("fix-failed-checks")); err != nil || fi.Mode()&os.ModeSymlink == 0 || !fileHas(t, mine, "mine\n") {
		t.Fatal("the person's link was changed")
	}
	made := madeReadyMadeSkills(home)
	if made["map-a-docs-server"] != readyMadeSkillDigest(docsSkill) || made["work-an-issue"] != readyMadeSkillDigest(workSkill) {
		t.Fatalf("the record of what was made: %v", made)
	}
	if _, ok := made["file-a-bug-from-sentry"]; ok {
		t.Fatal("an edited copy was recorded as made")
	}

	// The next pin writes over a copy this daemon made, with no earlier version needed.
	earlierReadyMadeSkills["map-a-docs-server"] = nil
	next := docsSkill + "\nThe next pin.\n"
	ensureReadyMadeSkill(home, "map-a-docs-server", next, madeReadyMadeSkills(home)["map-a-docs-server"])
	if !fileHas(t, skillPath("map-a-docs-server"), next) {
		t.Fatal("a copy the daemon made did not follow the next pin")
	}
}

// An older cache must never restore a retired skill. The daemon removes a copy
// it installed only when the file still has a known digest.
func TestRetiredNewAppSkill(t *testing.T) {
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	d.PersonalHome = t.TempDir()
	home := d.PersonalHome
	const oldSkill = "---\nname: start-a-new-app\n---\nOld copy.\n"
	set := *readyMadeFixture()
	set.Skills = map[string]string{retiredNewAppSkill: oldSkill}
	must(t, saveReadyMade(home, &set))

	path := filepath.Join(home, ".agents", "skills", retiredNewAppSkill, "SKILL.md")
	scan := func() { c.call(t, 1, "workflows/list", map[string]any{"scope": "user"}) }
	scan()
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("the cached skill was installed: %v", err)
	}

	must(t, os.MkdirAll(filepath.Dir(path), 0o750))
	must(t, os.WriteFile(path, []byte(oldSkill), 0o600))
	markReadyMadeSkillMade(home, retiredNewAppSkill, readyMadeSkillDigest(oldSkill))
	scan()
	if _, err := os.Lstat(filepath.Dir(path)); !os.IsNotExist(err) {
		t.Fatalf("the unedited skill folder was not removed: %v", err)
	}

	const edited = oldSkill + "My own line.\n"
	must(t, os.MkdirAll(filepath.Dir(path), 0o750))
	must(t, os.WriteFile(path, []byte(edited), 0o600))
	scan()
	if !fileHas(t, path, edited) {
		t.Fatal("the edited skill was changed")
	}
}
