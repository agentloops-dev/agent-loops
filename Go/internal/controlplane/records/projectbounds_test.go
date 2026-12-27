package records

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
)

// #7248: a project is made by a person, so one over its largest is refused.
func TestAProjectIsAtMostItsLargest(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	r := New(store.NewMemory())
	_, err := r.ChangeProject(ctx, "p1", func(*Project) (*Project, error) {
		return &Project{ID: "p1", Name: strings.Repeat("n", ProjectMostBytes)}, nil
	})
	var large *TooLargeError
	if !errors.As(err, &large) {
		t.Fatalf("a project over its largest was kept: %v", err)
	}
	if _, err := r.ChangeProject(ctx, "p1", func(*Project) (*Project, error) { return &Project{ID: "p1", Name: "ok"}, nil }); err != nil {
		t.Fatal(err)
	}
}
