package hosted

import (
	"context"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
)

// A copy started for an account keeps release files in the service's folder (#8835).
func TestACopyKeepsTheServiceReleaseFolder(t *testing.T) {
	dir := t.TempDir()
	s, err := New(context.Background(), Config{
		Store: store.NewMemory(), Keeper: testKeeper, Domain: domain, ReleaseFolder: dir,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Stop)
	cfg := s.copyConfig("abcde", &limitedStore{}, controllink.NewPrivateKey(), &agentsCap{})
	if cfg.ReleaseFolder != dir {
		t.Fatalf("ReleaseFolder = %q, want %q", cfg.ReleaseFolder, dir)
	}
}
