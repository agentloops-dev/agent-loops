package usersettings

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func TestAutoSelectionPatchesKeepLegacySettings(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	storage := store.NewMemory()
	b := localBook(t, storage)
	legacy := json.RawMessage(`{"order":["claude","codex"],"excluded":[],"overrides":[]}`)
	_, err := b.SetPart(ctx, "bea", wire.UserSettingsPartNameAuto, legacy)
	must(t, err)
	_, saved, err := b.PatchAuto(ctx, "bea", json.RawMessage(`{"selectionMode":"weighted","weights":{"codex":0,"unknown":4}}`), 0)
	must(t, err)
	if saved.SelectionRevision == nil || *saved.SelectionRevision != 1 || !slices.Equal(saved.Order, []string{"claude", "codex"}) {
		t.Fatalf("saved: %+v", saved)
	}

	_, err = b.SetPart(ctx, "bea", wire.UserSettingsPartNameAuto, json.RawMessage(`{"order":["codex","claude"],"excluded":["claude"],"overrides":[]}`))
	must(t, err)
	_, _, err = b.PatchAuto(ctx, "bea", json.RawMessage(`{"weights":{"codex":null}}`), 1)
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("stale patch: %v", err)
	}
	for _, patch := range []string{
		`{"selectionMode":"random"}`, `{"weights":{"auto":2}}`, `{"weights":{"codex":2.5}}`,
		`{"weights":{"codex":-1}}`, `{"weights":{"codex":101}}`,
	} {
		_, _, err := b.PatchAuto(ctx, "bea", json.RawMessage(patch), 2)
		if !errors.Is(err, ErrInvalid) {
			t.Fatalf("invalid patch %s: %v", patch, err)
		}
	}
	_, saved, err = b.PatchAuto(ctx, "bea", json.RawMessage(`{"weights":{"codex":null}}`), 2)
	must(t, err)
	if _, exists := saved.Weights["codex"]; exists || saved.Weights["unknown"] != 4 ||
		!slices.Equal(saved.Order, []string{"codex", "claude"}) || !slices.Equal(saved.Excluded, []string{"claude"}) ||
		saved.SelectionMode == nil || *saved.SelectionMode != wire.AutoSelectionModeWeighted {
		t.Fatalf("saved: %+v", saved)
	}
}

func TestAutoAllowanceChoiceSurvivesLegacyWrites(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	b := localBook(t, store.NewMemory())
	_, saved, err := b.PatchAuto(ctx, "bea", json.RawMessage(`{"allowanceContinuation":"off"}`), 0)
	must(t, err)
	if saved.AllowanceContinuation == nil || *saved.AllowanceContinuation != wire.AllowanceContinuationOff {
		t.Fatalf("explicit Off was lost: %+v", saved)
	}
	_, err = b.SetPart(ctx, "bea", wire.UserSettingsPartNameAuto, json.RawMessage(`{"order":["codex"],"excluded":[],"overrides":[]}`))
	must(t, err)
	_, saved, err = b.PatchAuto(ctx, "bea", json.RawMessage(`{"selectionMode":"weighted"}`), 2)
	must(t, err)
	if saved.AllowanceContinuation == nil || *saved.AllowanceContinuation != wire.AllowanceContinuationOff {
		t.Fatalf("legacy write removed Off: %+v", saved)
	}
	for _, patch := range []string{`{"allowanceContinuation":null}`, `{"allowanceContinuation":"unknown"}`} {
		_, _, err := b.PatchAuto(ctx, "bea", json.RawMessage(patch), 3)
		if !errors.Is(err, ErrInvalid) {
			t.Fatalf("invalid patch %s: %v", patch, err)
		}
	}
}
