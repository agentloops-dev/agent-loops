package agentsd

import (
	"strings"
	"testing"
)

// Goals and lanes were removed (#10063). A client from before the removal is told so when it
// asks for the goal strip or the lane board.
func TestRemovedPlanningMethodsAreRefusedClearly(t *testing.T) {
	t.Parallel()

	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	for i, method := range removedPlanningMethods {
		if e := c.callError(t, i+1, method, map[string]any{"project": "p"}); !strings.HasPrefix(e.Message, "Goals and lanes were removed.") {
			t.Fatalf("%s: %q", method, e.Message)
		}
	}
}
