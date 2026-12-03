package agentsd

import (
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/lineage"
)

func TestSplitPlanningBodyShowsNoProseTwice(t *testing.T) {
	for _, tc := range []struct {
		name, kind, body, description, document string
	}{
		{
			name: "goal", kind: lineage.KindGoal,
			body:        "\n# Ship work\n\nA lead line.\n\n## Intended outcome\n\nPeople can deliver\nwork.\n\n## Success criteria\n\n- One.\n- Two.\n",
			description: "People can deliver\nwork.",
			document:    "A lead line.\n\n## Success criteria\n\n- One.\n- Two.",
		},
		{
			name: "lane with a link and a level-3 heading in the rationale", kind: lineage.KindLane,
			body:        "# Orphans\n\n## Rationale\n\nGive orphans a lead.\n\n### Why\n\n[Epic #4208](https://example.com/4208)\n",
			description: "Give orphans a lead.\n\n### Why\n\n[Epic #4208](https://example.com/4208)",
		},
		{
			name: "setext title and a code block keep their lines", kind: lineage.KindLane,
			body:        "Orphans\n=======\n\n## Rationale\nText.\n\n## Notes\n\n    ## not a heading\n",
			description: "Text.",
			document:    "## Notes\n\n    ## not a heading",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := splitPlanningBody(tc.body, tc.kind)
			if got.description != tc.description || got.document != tc.document {
				t.Fatalf("split = %q / %q, want %q / %q", got.description, got.document, tc.description, tc.document)
			}
		})
	}
}
