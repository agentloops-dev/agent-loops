package controlplane

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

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

// A policy is refused over 64 KiB; one over it already can be changed to one no larger, and
// the kill switch is never refused for the size (#6772).
func TestAPolicyOverItsLargest(t *testing.T) {
	t.Parallel()
	// One time, so that each policy's dates are as long.
	now, by := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC), wire.AuditActor{User: "a"}
	var kept keptPolicy
	change := func(change func(*wire.OrgPolicy)) error {
		next, raw, err := nextPolicy(kept, now, by, func(_ time.Time, current *wire.OrgPolicy) (wire.OrgPolicy, error) {
			p := wire.OrgPolicy{}
			if current != nil {
				p = *current
			}
			change(&p)
			return p, nil
		})
		if err == nil {
			kept = keptPolicy{raw: raw, policy: &next}
		}
		return err
	}
	set := func(n int) error {
		return change(func(p *wire.OrgPolicy) { p.Sandbox = new(strings.Repeat("x", n)) })
	}
	must(t, set(1))
	room := mostPolicyBytes - len(kept.raw) + 1
	must(t, set(room))
	if len(kept.raw) != mostPolicyBytes {
		t.Fatal(len(kept.raw))
	}
	if err := set(room + 1); err == nil || !strings.Contains(err.Error(), "larger than 64 KiB") {
		t.Fatalf("%v", err)
	}
	must(t, change(func(p *wire.OrgPolicy) {
		p.StopAll = &wire.PolicyStopAll{On: true, By: by, At: wire.DateOf(now)}
	}))
	if len(kept.raw) <= mostPolicyBytes {
		t.Fatal(len(kept.raw))
	}
	must(t, set(room-1))
	if err := set(room); err == nil {
		t.Fatal("a policy over its largest grew")
	}
}
