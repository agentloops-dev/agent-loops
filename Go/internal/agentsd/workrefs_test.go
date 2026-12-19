package agentsd

import (
	"strings"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/lineage"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// withRefs gives a the person's work refs on provider's repo, by the old label words: #n is an
// issue and P#n a pull request (#9848 took the labels away; tests seed refs instead).
func withRefs(a *wire.Agent, provider, repo string, items ...string) {
	instance := publicRefInstance(provider)
	if instance == "" {
		instance = provider + ".example"
	}
	for _, item := range items {
		kind, id := "issue", strings.TrimPrefix(item, "#")
		if rest, ok := strings.CutPrefix(item, "P#"); ok {
			kind, id = "pullRequest", rest
		}
		a.WorksOn = append(a.WorksOn, wire.SessionWorkRef{Owner: wire.SessionLabelOwnerPerson, AddedAt: now(),
			Ref: wire.SessionRefInput{Key: wire.SessionRefKey{Provider: provider, Instance: instance, ScopeKind: "repository",
				ScopeID: repo, ItemKind: kind, ItemID: id}}})
	}
	revision := int64(1)
	a.RefsRevision = &revision
}

// worksOn links a to what each old label word names in its folder's repo, as the host linked a
// session's labels before #9848, from source: a test of lineage on a forge seeds its links so.
func worksOn(t *testing.T, d *Daemon, a *wire.Agent, source string, words ...string) {
	t.Helper()
	folder := folderPath(a)
	nodes := make([]wire.LineageNode, 0, len(words))
	for _, w := range words {
		n, ok := d.labelNode(folder, w)
		if !ok {
			t.Fatalf("%s names nothing in %s", w, folder)
		}
		nodes = append(nodes, n)
	}
	s := d.sessionNode(a.ID)
	d.lineageDo(func() {
		for _, n := range nodes {
			d.link(s, n, lineage.RelWorksOn, source)
			d.lineageReportsHealth(s, n)
			if n.Kind == lineage.KindIssue {
				d.resolveSoon(n)
			}
			if repo, number, ok := issueOfNode(n); ok {
				d.noteIssueParent(folder, repo, number)
			}
		}
	})
	d.lineageSettle(5 * time.Second)
}
