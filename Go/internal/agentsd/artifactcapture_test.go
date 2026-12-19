package agentsd

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/blobstore"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func TestDocumentOutboxReplaysInOrderWithTheAcknowledgedParent(t *testing.T) {
	t.Parallel()
	d, _ := start(t, t.TempDir())
	defer d.Shutdown()
	rootPath := t.TempDir()
	root, err := os.OpenRoot(rootPath)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	const path = ".agents/artifacts/plan/plan.md"
	if err := root.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	doc := documentCheckout{root: rootPath, ask: wire.ArtifactDocumentAsk{Folder: store.FolderURL(rootPath),
		Topic: "project", ID: "plan", Mode: "owned", Path: path}}
	d.documents.Lock()
	defer d.documents.Unlock()
	for _, text := range []string{"one", "two", "two"} {
		if err := root.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := d.queueDocument(root, &doc, documentCursor{}, "checkpoint", "unknown"); err != nil {
			t.Fatal(err)
		}
	}
	// Drop the in-memory cursor before replay. The receipts and requests are on disk.
	d.documents.cursors = nil
	d.SetControlCapabilities(func() []string { return []string{wire.CapArtifactsDocument1} })
	var seen []string
	head := ""
	d.SetControlAsk(func(_ context.Context, method string, params any) (json.RawMessage, error) {
		if method != wire.CallArtifactsDocument.Name {
			return nil, fmt.Errorf("unexpected call: %s", method)
		}
		ask := params.(wire.ArtifactDocumentAsk)
		if deref(ask.Head) != head {
			return nil, fmt.Errorf("parent = %q, want %q", deref(ask.Head), head)
		}
		seen = append(seen, string(ask.Layer.Data))
		head += "head"
		return json.Marshal(wire.ArtifactDocumentState{Head: head, Content: string(blobstore.Of(ask.Layer.Data))})
	})
	if err := d.flushDocumentOutbox(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(seen, []string{"one", "two"}) {
		t.Fatalf("replayed %v", seen)
	}
	if files, err := listDocumentFiles(d.documentOutbox()); err != nil || len(files) != 0 {
		t.Fatalf("outbox: %v %v", files, err)
	}
}

func TestDocumentCheckoutKeepsAnEditMadeDuringSync(t *testing.T) {
	t.Parallel()
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	const name = "plan.md"
	if err := root.WriteFile(name, []byte("one"), 0o644); err != nil {
		t.Fatal(err)
	}
	before, err := root.Stat(name)
	if err != nil {
		t.Fatal(err)
	}
	if err := root.WriteFile(name, []byte("edited while syncing"), 0o644); err != nil {
		t.Fatal(err)
	}
	state := wire.ArtifactDocumentState{Layer: &wire.ArtifactLayer{Data: []byte("remote")}, Content: string(blobstore.Of([]byte("remote")))}
	if err := installDocument(root, name, before, string(blobstore.Of([]byte("one"))), &state); err == nil {
		t.Fatal("checkout replaced an edit")
	}
	data, err := root.ReadFile(name)
	if err != nil || string(data) != "edited while syncing" {
		t.Fatalf("working file = %q, %v", data, err)
	}
}

func TestTrackedRestoreRequiresACleanCheckoutOnTheSelectedBranch(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	runGit := func(args ...string) {
		t.Helper()
		if out, err := git(dir, args...); err != nil {
			t.Fatalf("git %v: %s: %v", args, out, err)
		}
	}
	runGit("init", "-b", "main")
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	const name = "plan.md"
	write := func(text string) {
		t.Helper()
		if err := root.WriteFile(name, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("clean")
	runGit("add", name)
	runGit("-c", "user.name=Test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false", "commit", "-m", "Add plan")
	doc := documentCheckout{root: dir, ask: wire.ArtifactDocumentAsk{Path: name, Branch: new("main")}}
	if !cleanTrackedCheckout(&doc) {
		t.Fatal("restore would skip a clean checkout")
	}
	write("uncommitted edits")
	if cleanTrackedCheckout(&doc) {
		t.Fatal("restore would replace uncommitted edits")
	}
	runGit("add", name)
	if cleanTrackedCheckout(&doc) {
		t.Fatal("restore would replace staged edits")
	}
	runGit("-c", "user.name=Test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false", "commit", "-m", "Save changes")
	runGit("switch", "-c", "draft")
	if cleanTrackedCheckout(&doc) {
		t.Fatal("restore would write to another branch")
	}
}
