package store

import (
	"bytes"
	"encoding/json"
	"os"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// withLabels writes a's record again with the labels a build before #9848 kept on it.
func withLabels(t *testing.T, s *Store, a *wire.Agent, labels string) {
	t.Helper()
	b, err := os.ReadFile(s.Loc.Record(string(a.ID)))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	m["labels"] = json.RawMessage(labels)
	if b, err = json.Marshal(m); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s.Loc.Record(string(a.ID)), b, 0o600); err != nil {
		t.Fatal(err)
	}
}

// The labels on disk are deleted at the first open after the removal (#9848): a record whose refs
// were made already is saved again without them, archived ones too, and one whose refs are still
// to be made keeps them until the daemon takes them. A label lead is kept as the Lead persona.
func TestStoredLabelsAreDeletedOnOpen(t *testing.T) {
	root := t.TempDir()
	s, _ := Open(root)
	revision := int64(1)
	byUser := wire.AgentArchivedReasonByUser
	made := wire.Agent{ID: NewUUID(), RuntimeID: "claude", Cwd: "file:///w/", State: wire.AgentStateArchived, ArchivedReason: &byUser,
		AdvertisedOptions: []wire.ConfigOption{}, AvailableCommands: []wire.SlashCommand{}, MadeInRoot: &s.RootID, RefsRevision: &revision}
	waiting := wire.Agent{ID: NewUUID(), RuntimeID: "claude", Cwd: "file:///w/", State: wire.AgentStateRunning,
		AdvertisedOptions: []wire.ConfigOption{}, AvailableCommands: []wire.SlashCommand{}, MadeInRoot: &s.RootID}
	for _, a := range []wire.Agent{made, waiting} { //nolint:gocritic // rangeValCopy: two records in a test
		if err := s.Save(a); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.WriteSummaries(); err != nil {
		t.Fatal(err)
	}
	labels := `[{"value":"#12","owner":"person","addedAt":"2026-12-01T00:00:00Z"},{"value":"perf","owner":"agent","addedAt":"2026-12-01T00:00:00Z"}]`
	// made was a lead before it had the Lead persona: its label lead says so (#9857).
	withLabels(t, s, &made, `[{"value":"Lead","owner":"person","addedAt":"2026-12-01T00:00:00Z"}]`)
	withLabels(t, s, &waiting, labels)
	// A build before the removal wrote its summaries at version 1.
	b, err := os.ReadFile(s.Loc.Summaries())
	if err != nil {
		t.Fatal(err)
	}
	b = bytes.Replace(b, []byte(`"version":2`), []byte(`"version":1`), 1)
	if err := os.WriteFile(s.Loc.Summaries(), b, 0o600); err != nil { //nolint:gosec // G703: the test's own temporary folder
		t.Fatal(err)
	}

	s, _ = Open(root)
	if b, _ := os.ReadFile(s.Loc.Record(string(made.ID))); bytes.Contains(b, []byte(`"labels"`)) {
		t.Fatalf("the labels of a record with refs stayed on disk: %s", b)
	}
	if p := s.Agent(made.ID).Persona; p == nil || *p != "lead" {
		t.Fatalf("an old lead lost its role with its labels: %v", p)
	}
	if s.Agent(waiting.ID).Persona != nil {
		t.Fatal("a session with no label lead got the Lead persona")
	}
	if b, _ := os.ReadFile(s.Loc.Record(string(waiting.ID))); !bytes.Contains(b, []byte(`"labels"`)) {
		t.Fatalf("the labels of a record whose refs are still to be made went before the daemon took them: %s", b)
	}
	held := s.TakeLegacyLabels()
	if len(held) != 1 || len(held[waiting.ID]) != 2 || held[waiting.ID][0].Value != "#12" || held[waiting.ID][0].Owner != wire.SessionLabelOwnerPerson {
		t.Fatalf("held %+v", held)
	}
	if again := s.TakeLegacyLabels(); len(again) != 0 {
		t.Fatalf("taken twice: %+v", again)
	}
	if err := s.Save(*s.Agent(waiting.ID)); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(s.Loc.Record(string(waiting.ID))); bytes.Contains(b, []byte(`"labels"`)) {
		t.Fatalf("a save kept the labels: %s", b)
	}
}
