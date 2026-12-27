package controlplane

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func tooLarge(t *testing.T, err error) {
	t.Helper()
	if err == nil || !strings.Contains(asRPC(err).Message, "too large") {
		t.Fatalf("%v", err)
	}
}

// The configuration in one record each is refused over its largest, and kept at it (#6773,
// #6777, #6778, #6779).
func TestConfigurationOverItsLargestIsRefused(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := store.NewMemory()
	p := startPlane(t, st, controllink.NewPrivateKey())
	s, owner := p.s, p.s.localOwner()
	// The most a person may allow fits: 50 domains and 50 organisations.
	domains, orgs := make([]string, 0, 50), make([]string, 0, 50)
	for n := range 50 {
		domains = append(domains, fmt.Sprintf("%02d.%s", n, strings.Repeat("a", 250)))
		orgs = append(orgs, fmt.Sprintf("%02d%s", n, strings.Repeat("b", 37)))
	}
	if _, err := s.signIns.configure(ctx, wire.SignInConfigure{Provider: "google", Domains: domains}, owner); err != nil {
		t.Fatal(err)
	}
	if _, err := s.signIns.configure(ctx, wire.SignInConfigure{Provider: "github", Organisations: orgs}, owner); err != nil {
		t.Fatal(err)
	}

	long := func(n int) wire.ReportViews {
		project := strings.Repeat("x", n)
		return wire.ReportViews{Views: []wire.ReportView{{ID: "v", Scope: wire.ReportScope{Kind: wire.ReportScopeKindMe, Project: &project}}}}
	}
	base, _ := records.Encode(long(0))
	if _, err := s.keepReportViews(ctx, owner, long(mostViewsBytes-len(base))); err != nil {
		t.Fatal(err)
	}
	_, err := s.keepReportViews(ctx, owner, long(mostViewsBytes-len(base)+1))
	tooLarge(t, err)
}
