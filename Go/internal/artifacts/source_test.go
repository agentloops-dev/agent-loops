package artifacts

import (
	"context"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/blobstore"
)

func TestTrackedDocumentBranchHeadsSurviveReplayAndRestore(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	ctx := context.Background()
	source := &Source{Folder: "repo", Path: "docs/plan.md", Mode: Tracked}
	p := Put{Topic: "project", ID: "plan", Kind: "document", Source: source, Branch: "main",
		Author: "unknown", Capture: "settled", CaptureID: "host/one", Layers: doc("one")}
	_, one, _ := mustPut(t, s, p)
	p.Parents, p.CaptureID, p.Layers = []blobstore.Digest{one.Digest}, "host/two", doc("two")
	_, two, _ := mustPut(t, s, p)
	p.Branch, p.Parents, p.CaptureID, p.Layers = "draft", nil, "host/three", doc("other branch")
	rec, three, diverged := mustPut(t, s, p)
	if rec.DocumentHead("main").Head != two.Digest || rec.DocumentHead("draft").Head != three.Digest || diverged {
		t.Fatalf("branch heads: %+v", rec.Branches)
	}
	p.Branch, p.Parents, p.CaptureID, p.Layers = "main", []blobstore.Digest{one.Digest}, "host/two", doc("two")
	rec, replay, _ := mustPut(t, s, p)
	if replay.Digest != two.Digest || rec.Versions != 3 {
		t.Fatalf("a replay appended version %d", rec.Versions)
	}
	p.CaptureID, p.Layers = "host/four", doc("offline")
	rec, four, diverged := mustPut(t, s, p)
	if !diverged || len(rec.DocumentHead("main").Heads) != 2 {
		t.Fatalf("offline edit replaced a head: %+v", rec.Branches)
	}
	p.Source, p.Branch, p.CaptureID, p.Parents = nil, "", "", []blobstore.Digest{two.Digest, four.Digest}
	rec, resolved, diverged := mustPut(t, s, p)
	if diverged || len(resolved.Parents) != 2 {
		t.Fatalf("resolution: %+v %+v", rec, resolved)
	}
	_, restored, err := s.Restore(ctx, NameRef("project", "plan"), VersionRef("project", one.Digest), resolved.Digest, "person:alex")
	if err != nil || !restored.Restored || restored.Parents[0] != resolved.Digest {
		t.Fatalf("restore: %+v %v", restored, err)
	}
	rec, restored, err = s.Get(ctx, VersionRef("project", restored.Digest))
	if err != nil || !restored.Restored || restored.Branch != "main" || rec.DocumentHead("draft").Head != three.Digest {
		t.Fatalf("restored history: %+v %+v %v", rec, restored, err)
	}
}
