package agentsd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/lineage"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// #2352: the setting is the folder's .agents/folder.json; off is no key.
func TestAFoldersPRCostCommentIsItsFile(t *testing.T) {
	t.Parallel()

	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	dir := folder(t, c, 1)
	folder := store.FolderURL(dir)
	if e := c.callError(t, 2, "folders/setPRCostComment", map[string]any{"folder": folder, "prCostComment": "all"}); !strings.HasPrefix(e.Message, "The cost on pull requests is off, tokens or cost") {
		t.Fatal(e.Message)
	}
	var s wire.FolderSummary
	mustUnmarshal(t, c.call(t, 3, "folders/setPRCostComment", map[string]any{"folder": folder, "prCostComment": "cost"}), &s)
	if s.Folder.PrCostComment == nil || *s.Folder.PrCostComment != wire.PRCostCommentCost || d.prCostCommentOf(dir) != wire.PRCostCommentCost {
		t.Fatalf("%+v", s.Folder.PrCostComment)
	}
	b, _ := os.ReadFile(filepath.Join(dir, ".agents", "folder.json"))
	if !strings.Contains(string(b), `"prCostComment" : "cost"`) {
		t.Fatalf("%s", b)
	}
	s = wire.FolderSummary{}
	mustUnmarshal(t, c.call(t, 4, "folders/setPRCostComment", map[string]any{"folder": folder, "prCostComment": "off"}), &s)
	b, _ = os.ReadFile(filepath.Join(dir, ".agents", "folder.json"))
	if s.Folder.PrCostComment != nil || strings.Contains(string(b), "prCostComment") {
		t.Fatalf("%+v %s", s.Folder.PrCostComment, b)
	}
}

type fakeCommenter struct {
	mu    sync.Mutex
	posts []string
	ids   []string
	fail  bool
}

func (f *fakeCommenter) comment(_ context.Context, r prCommentRecord, body string) (string, error) { //nolint:gocritic // hugeParam: the function is used as a value of this type
	f.mu.Lock()
	defer f.mu.Unlock()
	f.posts = append(f.posts, body)
	f.ids = append(f.ids, r.ID)
	if f.fail {
		f.fail = false
		return "", errors.New("forge unavailable")
	}
	return "77", nil
}

// #2352: a merge posts one comment with the PR's cost and its issue's; more cost later
// edits that comment; tokens only says no cost; off says nothing.
func TestAMergedPRSaysWhatItCost(t *testing.T) {
	root := t.TempDir()
	fake := &fakeCommenter{}
	setFor(t, &prCommenter, fake.comment)
	setFor(t, &prCommentAfter, time.Hour)
	d, c := start(t, root)
	dir := folder(t, c, 1)
	setRepos(d, map[string]forgeRepo{dir: {"github", "alexec/agents"}})
	c.call(t, 2, "folders/setPRCostComment", map[string]any{"folder": store.FolderURL(dir), "prCostComment": "cost"})
	branch := "agents/7-fix"
	a := seeded(t, d, dir, func(a *wire.Agent) {
		a.Worktree = &wire.AgentWorktree{Name: "7-fix", Branch: &branch, Folder: store.FolderURL(dir)}
		a.Labels = []wire.SessionLabel{{Value: "#7", Owner: wire.SessionLabelOwnerPerson}}
	})
	d.noteLineage(nil, a)
	d.bankSessionCost(a.ID, wire.Cost{Amount: 1, Currency: "USD"})
	event := func(name string) wire.Event {
		return wire.Event{Name: name, Details: map[string]string{"payload": `{"pr":{"number":10,"branch":"agents/7-fix",` +
			`"title":"Fix it","url":"https://github.com/alexec/Agents/pull/10","fixes":["#7"]}}`}}
	}
	d.lineageEvent(event("pr.opened"))
	// Up 2: half on the issue, half on the PR.
	d.bankSessionCost(a.ID, wire.Cost{Amount: 3, Currency: "USD"})
	d.bankTurnUsage(a.ID, wire.TurnUsage{TotalTokens: 12_500, InputTokens: 12_000, OutputTokens: 500})
	d.lineageEvent(event("checks.failed"))
	d.lineageEvent(event("pr.merged"))
	d.lineageSettle(2 * time.Second)
	before, err := os.ReadFile(d.lineagePath())
	if err != nil {
		t.Fatal(err)
	}
	fake.fail = true
	d.flushPRComments()
	after, err := os.ReadFile(d.lineagePath())
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("failed comment write changed the lineage log: %v", err)
	}
	d.commentMu.Lock()
	retryScheduled := d.commentTimer != nil
	d.commentMu.Unlock()
	if !retryScheduled {
		t.Fatal("failed comment write did not schedule a retry")
	}
	// The pending write survives a restart with no new merge or cost event.
	d.Shutdown()
	d, c = start(t, root)
	d.flushPRComments()

	if len(fake.posts) != 2 || fake.ids[0] != "" || fake.ids[1] != "" || fake.posts[0] != fake.posts[1] {
		t.Fatalf("%q %q", fake.posts, fake.ids)
	}
	fake.posts, fake.ids = fake.posts[1:], fake.ids[1:]
	body := fake.posts[0]
	for _, want := range []string{prCommentMark, "| Cost | $3.00 |", "| Tokens | 12.0k in, 500 out |", "| Sessions | 1 |",
		"| Failed CI rounds | 1 |", "With the work on #7."} {
		if !strings.Contains(body, want) {
			t.Fatalf("no %q in\n%s", want, body)
		}
	}

	// Nothing new: no edit.
	d.flushPRComments()
	if len(fake.posts) != 1 {
		t.Fatalf("%d posts", len(fake.posts))
	}
	// More cost on the issue after the merge edits the same comment.
	add := wire.LineageCost{Cost: map[string]float64{"USD": 1}}
	d.bankWork(&a, add)
	d.lineageSettle(2 * time.Second)
	fake.fail = true
	d.flushPRComments()
	d.flushPRComments()
	if len(fake.posts) != 3 || fake.ids[1] != "77" || fake.ids[2] != "77" ||
		fake.posts[1] != fake.posts[2] || !strings.Contains(fake.posts[2], "| Cost | $4.00 |") {
		t.Fatalf("%q %q", fake.posts, fake.ids)
	}
	// Tokens only: no cost.
	c.call(t, 3, "folders/setPRCostComment", map[string]any{"folder": store.FolderURL(dir), "prCostComment": "tokens"})
	d.bankWork(&a, add)
	d.lineageSettle(2 * time.Second)
	d.flushPRComments()
	if len(fake.posts) != 4 || strings.Contains(fake.posts[3], "| Cost |") {
		t.Fatalf("%q", fake.posts)
	}
	// Off: nothing more.
	c.call(t, 4, "folders/setPRCostComment", map[string]any{"folder": store.FolderURL(dir), "prCostComment": "off"})
	d.bankWork(&a, add)
	d.lineageSettle(2 * time.Second)
	d.flushPRComments()
	if len(fake.posts) != 4 {
		t.Fatalf("%q", fake.posts)
	}
}

// #2352: a folder with the setting off says nothing on a merge.
func TestAMergeSaysNothingWhenOff(t *testing.T) {
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	fake := &fakeCommenter{}
	setFor(t, &prCommenter, fake.comment)
	dir := folder(t, c, 1)
	setRepos(d, map[string]forgeRepo{dir: {"github", "alexec/agents"}})
	d.lineageEvent(wire.Event{Name: "pr.merged", Details: map[string]string{"payload": `{"pr":{"url":"https://github.com/alexec/Agents/pull/3"}}`}})
	d.lineageSettle(2 * time.Second)
	d.flushPRComments()
	if len(fake.posts) != 0 {
		t.Fatalf("%q", fake.posts)
	}
}

func TestCostCommentWords(t *testing.T) {
	t.Parallel()

	for _, c := range []struct{ got, want string }{
		{tokenWords(950), "950"}, {tokenWords(1_260_000), "1.3M"},
		{durationWords(45), "45s"}, {durationWords(725), "12m"}, {durationWords(3900), "1h 5m"},
		{amountsWords(map[string]float64{"USD": 1.5, "EUR": 2}), "2.00 EUR + $1.50"},
		{shortRef("github:issue:alexec/agents#7", "github:issue:alexec/agents#10"), "#7"},
		{shortRef("github:issue:alexec/other#7", "github:issue:alexec/agents#10"), "alexec/other#7"},
	} {
		if c.got != c.want {
			t.Errorf("%q, not %q", c.got, c.want)
		}
	}
}

// #2976: a flush of many dirty PRs over a full ledger reads the graph's links once, not
// once per PR.
func BenchmarkFlushPRComments(b *testing.B) {
	d, c := start(b, b.TempDir())
	defer d.Shutdown()
	fake := &fakeCommenter{}
	was, wasAfter := prCommenter, prCommentAfter
	prCommenter, prCommentAfter = fake.comment, time.Hour
	defer func() { prCommenter, prCommentAfter = was, wasAfter }()
	dir := folder(b, c, 1)
	c.call(b, 2, "folders/setPRCostComment", map[string]any{"folder": store.FolderURL(dir), "prCostComment": "cost"})

	repo := forgeRepo{"github", "alexec/agents"}
	d.workMu.Lock()
	f := d.costLedgerLocked()
	for i := range costNodesKept {
		n := wire.LineageNode{Kind: lineage.KindIssue, Ref: fmt.Sprintf("github:issue:alexec/agents#%d", i)}
		f.Nodes[costKey(n)] = wire.LineageCostNode{Node: n, Banked: blankLineageCost()}
	}
	d.workMu.Unlock()
	const prs = 50
	d.commentMu.Lock()
	pf := d.prCommentsLocked()
	for i := range prs {
		pr := repo.pr(100_000 + i)
		pf.PRs[pr.Ref] = &prCommentRecord{Folder: dir, Forge: repo.forge, Path: repo.path, Number: 100_000 + i, MergedAt: nowFunc()}
	}
	d.commentMu.Unlock()

	b.ReportAllocs()
	for b.Loop() {
		d.commentMu.Lock()
		for ref := range pf.PRs {
			d.commentDirty[ref] = true
		}
		d.commentMu.Unlock()
		d.flushPRComments()
	}
}
