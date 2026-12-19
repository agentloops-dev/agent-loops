package agentsd

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/artifacts"
	"github.com/agentloops-dev/agent-loops/Go/internal/blobstore"
	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

const (
	attachTopic = "rollout"
	attachPath  = ".agents/artifacts/rollback-notes/Rollback notes.md"
)

type attachFixture struct {
	d        *Daemon
	folder   string
	worktree string
	agent    wire.Agent
	head     string
	diverged bool
	refuse   bool
	asks     int
}

func (f *attachFixture) attachment() wire.Attachment {
	uri := artifacts.NameRef(attachTopic, "rollback-notes").String()
	name := "Rollback notes.md"
	return wire.Attachment{ID: store.NewUUID(), DisplayName: name, Block: wire.ContentBlock{Type: "resource_link", URI: &uri, Name: &name}}
}

// newAttachFixture is a joined folder in Git, a live session in a linked worktree
// of it, and a control plane with one owned document.
func newAttachFixture(t *testing.T) *attachFixture {
	t.Helper()
	d, _ := start(t, t.TempDir())
	t.Cleanup(d.Shutdown)
	folder := t.TempDir()
	runGit := func(dir string, args ...string) {
		t.Helper()
		if out, err := git(dir, args...); err != nil {
			t.Fatalf("git %v: %s: %v", args, out, err)
		}
	}
	runGit(folder, "init", "-b", "main")
	must(t, os.MkdirAll(filepath.Join(folder, ".agents"), 0o750))
	must(t, os.WriteFile(filepath.Join(folder, ".agents", "folder.json"), []byte(`{"project":"`+attachTopic+`"}`), 0o600))
	must(t, os.WriteFile(filepath.Join(folder, "README.md"), []byte("hello"), 0o600))
	runGit(folder, "add", "README.md")
	runGit(folder, "-c", "user.name=Test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false", "commit", "-m", "Start")
	worktree := filepath.Join(t.TempDir(), "lane")
	runGit(folder, "worktree", "add", "-b", "lane", worktree)
	must(t, d.Store.SaveFolders([]wire.Folder{{Folder: store.FolderURL(folder), AddedAt: now()}}))
	agent := wire.Agent{ID: store.NewUUID(), RuntimeID: "claude", Cwd: store.FolderURL(worktree), State: wire.AgentStateFinished,
		EndedReason: reason(wire.EndedReasonEndTurn), CreatedAt: now(), LastActivityAt: now(),
		Worktree: &wire.AgentWorktree{Name: "lane", Root: store.FolderURL(worktree), Folder: store.FolderURL(folder)}}
	must(t, d.Store.Save(agent))
	f := &attachFixture{d: d, folder: folder, worktree: worktree, agent: agent, head: "notes v1"}
	d.documents.Lock()
	d.documents.inventories = map[string]documentInventory{folder: {topic: attachTopic,
		bindings: []documentBinding{{ID: "rollback-notes", Path: attachPath, Mode: artifacts.Owned}}}}
	d.documents.Unlock()
	d.SetControlCapabilities(func() []string { return []string{wire.CapArtifactsDocument1} })
	d.SetControlAsk(func(_ context.Context, method string, params any) (json.RawMessage, error) {
		if method != wire.CallArtifactsDocument.Name {
			return nil, fmt.Errorf("unexpected call: %s", method)
		}
		f.asks++
		if f.refuse {
			return nil, &controllink.AskError{Code: CodeNotPermitted, Message: "no access"}
		}
		ask := params.(wire.ArtifactDocumentAsk)
		if ask.Folder != store.FolderURL(folder) || ask.Topic != attachTopic || ask.Path != attachPath || ask.Mode != artifacts.Owned {
			return nil, fmt.Errorf("unexpected ask: %+v", ask)
		}
		content := string(blobstore.Of([]byte(f.head)))
		state := wire.ArtifactDocumentState{Head: "sha256:head", Content: content, Diverged: f.diverged}
		if !f.diverged && deref(ask.KnownContent) != content {
			state.Layer = &wire.ArtifactLayer{Digest: content, Data: []byte(f.head)}
		}
		return json.Marshal(state)
	})
	return f
}

func TestAttachChecksOutAnOwnedDocumentInALinkedWorktree(t *testing.T) {
	t.Parallel()
	f := newAttachFixture(t)
	attachments, lines, err := f.d.attachAgentDocuments(context.Background(), &f.agent, []wire.Attachment{f.attachment()})
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(f.worktree, attachPath))
	if err != nil || string(data) != "notes v1" {
		t.Fatalf("checkout = %q, %v", data, err)
	}
	if want := "Attached document: " + attachPath; len(lines) != 1 || lines[0] != want {
		t.Fatalf("lines = %q", lines)
	}
	if uri := deref(attachments[0].Block.URI); !strings.HasPrefix(uri, "file://") || !strings.HasSuffix(uri, "Rollback%20notes.md") {
		t.Fatalf("attachment uri = %q", uri)
	}
	// The worktree shares the folder's exclude file.
	exclude, err := os.ReadFile(filepath.Join(f.folder, ".git", "info", "exclude"))
	if err != nil || !strings.Contains(string(exclude), "/.agents/artifacts/") {
		t.Fatalf("exclude = %q, %v", exclude, err)
	}
	if status, _ := git(f.worktree, "status", "--porcelain"); status != "" {
		t.Fatalf("git sees the document: %q", status)
	}
	// The capture loop now keeps this checkout in step, as the same artifact.
	f.d.documents.Lock()
	docs := f.d.boundDocuments(f.folder, f.worktree)
	f.d.documents.Unlock()
	if len(docs) != 1 || docs[0].ask.ID != "rollback-notes" || docs[0].root != f.worktree {
		t.Fatalf("bound documents = %+v", docs)
	}
	f.d.documents.Lock()
	_, initialized, err := f.d.documentCursor(docs[0].key())
	f.d.documents.Unlock()
	if err != nil || !initialized {
		t.Fatalf("no capture base: %v", err)
	}
	if brief := f.d.briefFor(&f.agent); !strings.Contains(brief, "Attached document: "+attachPath) {
		t.Fatal("the Brief does not name the attached document")
	}
	// A writer gets no Brief, so no attachment line.
	writer := f.agent
	writer.Purpose = &wire.AgentPurpose{}
	if brief := f.d.briefFor(&writer); brief != "" {
		t.Fatalf("writer brief = %q", brief)
	}
}

func TestAttachAgainKeepsTheSessionsEdits(t *testing.T) {
	t.Parallel()
	f := newAttachFixture(t)
	if _, _, err := f.d.attachAgentDocuments(context.Background(), &f.agent, []wire.Attachment{f.attachment()}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(f.worktree, attachPath)
	must(t, os.WriteFile(path, []byte("edited by the session"), 0o600))
	f.head = "notes v2"
	if _, _, err := f.d.attachAgentDocuments(context.Background(), &f.agent, []wire.Attachment{f.attachment()}); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(path); string(data) != "edited by the session" {
		t.Fatalf("a second attach replaced the session's edits: %q", data)
	}
	if docs := f.d.sessionDocumentsOf(f.agent.ID); len(docs) != 1 {
		t.Fatalf("session documents = %+v", docs)
	}
}

func TestAttachRefusesWithoutASafeCheckout(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		setup func(*attachFixture)
		want  string
	}{
		{"access lost", func(f *attachFixture) { f.refuse = true }, "no access"},
		{"competing versions", func(f *attachFixture) { f.diverged = true }, "competing versions"},
		{"a different local file", func(f *attachFixture) {
			path := filepath.Join(f.worktree, attachPath)
			must(t, os.MkdirAll(filepath.Dir(path), 0o750))
			must(t, os.WriteFile(path, []byte("someone else's notes"), 0o600))
		}, "A different file"},
		{"denied inventory", func(f *attachFixture) {
			f.d.documents.Lock()
			inventory := f.d.documents.inventories[f.folder]
			inventory.denied = true
			f.d.documents.inventories[f.folder] = inventory
			f.d.documents.Unlock()
		}, "no access"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newAttachFixture(t)
			tc.setup(f)
			before, _ := os.ReadFile(filepath.Join(f.worktree, attachPath))
			_, _, err := f.d.attachAgentDocuments(context.Background(), &f.agent, []wire.Attachment{f.attachment()})
			if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "Retry or remove it.") {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
			after, _ := os.ReadFile(filepath.Join(f.worktree, attachPath))
			if !bytes.Equal(before, after) {
				t.Fatalf("the working file changed: %q to %q", before, after)
			}
			if docs := f.d.sessionDocumentsOf(f.agent.ID); len(docs) != 0 {
				t.Fatalf("a refused attach was kept: %+v", docs)
			}
			if brief := f.d.briefFor(&f.agent); strings.Contains(brief, "Attached document") {
				t.Fatal("the Brief names a document that is not there")
			}
		})
	}
}

func TestOwnedDocumentListFollowsAccess(t *testing.T) {
	t.Parallel()
	f := newAttachFixture(t)
	list := f.d.ownedDocumentList(wire.OwnedDocumentsAsk{Folder: store.FolderURL(f.worktree)})
	if len(list.Documents) != 1 || list.Documents[0].Title != "Rollback notes.md" ||
		list.Documents[0].Ref != "agents:artifact:rollout#rollback-notes" {
		t.Fatalf("list = %+v", list)
	}
	f.d.documents.Lock()
	inventory := f.d.documents.inventories[f.folder]
	inventory.denied = true
	f.d.documents.inventories[f.folder] = inventory
	f.d.documents.Unlock()
	if list := f.d.ownedDocumentList(wire.OwnedDocumentsAsk{Folder: store.FolderURL(f.folder)}); len(list.Documents) != 0 {
		t.Fatalf("list after access loss = %+v", list)
	}
}
