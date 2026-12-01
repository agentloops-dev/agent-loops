package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
)

func TestPendingJoinMetadataAndCodeFile(t *testing.T) {
	t.Parallel()
	const seed = "1234567890abcdef1234567890abcdef"
	const another = "0123456789abcdef0123456789abcdef"
	tags := controllink.PendingJoinMarkerID(seed, 2) + "\nproduction\n" + controllink.PendingJoinMarkerID(another, 7)
	if attempt := latestJoinMarker(seed, tags); attempt != 2 {
		t.Fatalf("read attempt %d from the metadata", attempt)
	}
	path := filepath.Join(t.TempDir(), "control-join-code")
	if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := replaceJoinCode(path, "replacement"); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("code file permissions: %o", info.Mode().Perm())
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != "replacement" {
		t.Fatal("the replacement code was not written")
	}
}
