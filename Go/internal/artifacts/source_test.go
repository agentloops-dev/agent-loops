package artifacts

import (
	"context"
	"slices"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/blobstore"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
)

func TestTrackedDocumentBranchHeadsSurviveReplayAndRestore(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	ctx := context.Background()
	source := &Source{Folder: "repo", Path: "docs/plan.md", Mode: Tracked}
	p := Put{Topic: "project", ID: "plan", Kind: "document", Source: source, Branch: "main",
		Author: "unknown", Revision: "0123456789012345678901234567890123456789", Capture: "settled", CaptureID: "host/one", Layers: doc("one")}
	_, one, _ := mustPut(t, s, &p)
	p.Parents, p.CaptureID, p.Layers = []blobstore.Digest{one.Digest}, "host/two", doc("two")
	_, two, _ := mustPut(t, s, &p)
	p.Branch, p.Parents, p.CaptureID, p.Layers = "draft", nil, "host/three", doc("other branch")
	rec, three, diverged := mustPut(t, s, &p)
	if rec.DocumentHead("main").Head != two.Digest || rec.DocumentHead("draft").Head != three.Digest || diverged {
		t.Fatalf("branch heads: %+v", rec.Branches)
	}
	p.Branch, p.Parents, p.CaptureID, p.Layers = "main", []blobstore.Digest{one.Digest}, "host/two", doc("two")
	rec, replay, _ := mustPut(t, s, &p)
	if replay.Digest != two.Digest || rec.Versions != 3 {
		t.Fatalf("a replay appended version %d", rec.Versions)
	}
	p.CaptureID, p.Layers = "host/four", doc("offline")
	rec, four, diverged := mustPut(t, s, &p)
	if !diverged || len(rec.DocumentHead("main").Heads) != 2 {
		t.Fatalf("offline edit replaced a head: %+v", rec.Branches)
	}
	page, next, err := s.BranchVersions(ctx, "project", "plan", "main", 0, 2)
	if err != nil || len(page) != 2 || page[0].Digest != four.Digest || page[1].Digest != two.Digest ||
		page[1].Revision != p.Revision || next == 0 {
		t.Fatalf("main first page: %+v %d %v", page, next, err)
	}
	page, next, err = s.BranchVersions(ctx, "project", "plan", "main", next, 2)
	if err != nil || len(page) != 1 || page[0].Digest != one.Digest || next != 0 {
		t.Fatalf("main second page: %+v %d %v", page, next, err)
	}
	p.Source, p.Branch, p.CaptureID, p.Revision = nil, "", "", ""
	p.Parents = []blobstore.Digest{two.Digest, four.Digest}
	p.ResolutionBranch = "draft"
	if _, _, _, err := s.Put(ctx, p); !store.IsConflict(err) {
		t.Fatalf("resolution on another branch: %v", err)
	}
	p.ResolutionBranch = "main"
	rec, resolved, diverged := mustPut(t, s, &p)
	if diverged || !slices.Equal(resolved.Parents, p.Parents) || resolved.Branch != "main" || resolved.Restored {
		t.Fatalf("resolution: %+v %+v", rec, resolved)
	}
	if _, _, _, err := s.Put(ctx, p); !store.IsConflict(err) {
		t.Fatalf("stale resolution: %v", err)
	}
	name := NameRef("project", "plan")
	if _, _, err := s.RestoreBranch(ctx, name, VersionRef("project", three.Digest), resolved.Digest, "person:alex", "main"); err == nil {
		t.Fatal("restored a version from another branch")
	}
	_, restored, err := s.RestoreBranch(ctx, name, VersionRef("project", one.Digest), resolved.Digest, "person:alex", "main")
	if err != nil || !restored.Restored || restored.Parents[0] != resolved.Digest {
		t.Fatalf("restore: %+v %v", restored, err)
	}
	rec, restored, err = s.Get(ctx, VersionRef("project", restored.Digest))
	if err != nil || !restored.Restored || restored.Branch != "main" || rec.DocumentHead("draft").Head != three.Digest {
		t.Fatalf("restored history: %+v %+v %v", rec, restored, err)
	}
}
