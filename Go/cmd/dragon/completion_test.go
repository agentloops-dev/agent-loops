package main

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"
)

func TestCompletionScriptsForEachShell(t *testing.T) {
	for _, sh := range []string{"zsh", "bash", "fish"} {
		var b bytes.Buffer
		if err := run(context.Background(), []string{"completion", sh}, &b); err != nil {
			t.Fatalf("%s: %v", sh, err)
		}
		if !strings.Contains(b.String(), "dragon") {
			t.Errorf("%s script does not name dragon", sh)
		}
	}
	if err := run(context.Background(), []string{"completion", "tcsh"}, &bytes.Buffer{}); err == nil {
		t.Error("an unknown shell should fail")
	}
}

func TestCompletesNounsFromAPrefix(t *testing.T) {
	var b bytes.Buffer
	if err := run(context.Background(), []string{"__complete", "ses"}, &b); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(b.String(), "sessions\t") {
		t.Fatalf("ses completes to: %q", b.String())
	}
}

// The committed reference page must be what the tree makes now: run scripts/dragon-docs.sh gen.
func TestReferencePageIsFresh(t *testing.T) {
	var b bytes.Buffer
	if err := run(context.Background(), []string{"gen-docs"}, &b); err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("../../../docs/reference/dragon-commands.md")
	if err != nil {
		t.Fatal(err)
	}
	if b.String() != string(want) {
		t.Fatal("docs/reference/dragon-commands.md is stale: run scripts/dragon-docs.sh gen and commit it")
	}
}
