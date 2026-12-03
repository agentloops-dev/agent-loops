package controlplane

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func TestWorkingSetupRuntimesKeepsOneThatIsOut(t *testing.T) {
	t.Parallel()
	out := true
	list := []wire.RuntimeStatus{
		{Runtime: wire.Runtime{ID: "claude"}, Availability: wire.RuntimeAvailability{Available: &wire.RuntimeAvailabilityAvailable{Path: "/c"}}, IsOut: &out},
		{Runtime: wire.Runtime{ID: "codex"}, Availability: wire.RuntimeAvailability{Missing: &wire.RuntimeAvailabilityMissing{}}},
		{Runtime: wire.Runtime{ID: "grok"}, Availability: wire.RuntimeAvailability{NeedsSignIn: &wire.RuntimeAvailabilityNeedsSignIn{}}},
		{Runtime: wire.Runtime{ID: "copilot"}, Availability: wire.RuntimeAvailability{Available: &wire.RuntimeAvailabilityAvailable{Path: "/p"}}},
		{Runtime: wire.Runtime{ID: "opencode"}, Availability: wire.RuntimeAvailability{Available: &wire.RuntimeAvailabilityAvailable{Path: "/o"}}},
	}
	if got := strings.Join(workingSetupRuntimes(list), ","); got != "claude,grok,opencode" {
		t.Fatalf("working = %s", got)
	}
	if got := workingSetupRuntimes(nil); len(got) != 0 {
		t.Fatalf("none = %v", got)
	}
}

func TestAnEmptyRuntimeListIsSent(t *testing.T) {
	t.Parallel()
	raw, err := json.Marshal(wire.MachineSetupWork{Runtimes: []string{}})
	if err != nil || !strings.Contains(string(raw), `"runtimes":[]`) {
		t.Fatalf("empty list: %s %v", raw, err)
	}
	raw, err = json.Marshal(wire.MachineSetupWork{})
	if err != nil || strings.Contains(string(raw), "runtimes") {
		t.Fatalf("absent list: %s %v", raw, err)
	}
}

func TestSetupRuntimesUsesTheMacsWorkingSet(t *testing.T) {
	t.Parallel()
	p := startPlane(t, store.NewMemory(), controllink.NewPrivateKey())
	ctx := context.Background()
	owner := p.s.localOwner()
	must(t, p.s.records.SaveHost(ctx, records.MachineRecord{ID: "box", Name: "Box", Platform: "Linux arm64", Owner: &owner}))
	must(t, p.s.records.SaveHost(ctx, records.MachineRecord{ID: "mac", Name: "Mac", Platform: "macOS arm64", Owner: &owner}))
	p.s.localRuntimes = func(string) []string { return []string{"grok"} }
	if got := strings.Join(p.s.setupRuntimes("box"), ","); got != "grok" {
		t.Fatalf("remote = %s", got)
	}
	if got := strings.Join(p.s.setupRuntimes("mac"), ","); got != "claude,codex" {
		t.Fatalf("mac = %s", got)
	}
	p.s.localRuntimes = func(string) []string { return []string{} }
	if got := p.s.setupRuntimes("box"); len(got) != 0 {
		t.Fatalf("remote with nothing working = %v", got)
	}
}

func TestSetupWorkInstallsTheRuntimesAMacHas(t *testing.T) {
	t.Parallel()
	p := startPlane(t, store.NewMemory(), controllink.NewPrivateKey())
	var dropCodex atomic.Bool
	// machine/setupWork asks on channel 0. The host answers there, not on an opened channel.
	p.asked = func(_, method string, _ json.RawMessage) (any, bool) {
		if method != wire.CallRuntimesList.Name {
			return nil, false
		}
		out := true
		list := []wire.RuntimeStatus{
			{Runtime: wire.Runtime{ID: "claude"}, Availability: wire.RuntimeAvailability{Available: &wire.RuntimeAvailabilityAvailable{Path: "/c"}}, IsOut: &out},
			{Runtime: wire.Runtime{ID: "grok"}, Availability: wire.RuntimeAvailability{NeedsSignIn: &wire.RuntimeAvailabilityNeedsSignIn{}}},
		}
		if !dropCodex.Load() {
			list = append(list, wire.RuntimeStatus{Runtime: wire.Runtime{ID: "codex"}, Availability: wire.RuntimeAvailability{Available: &wire.RuntimeAvailabilityAvailable{Path: "/x"}}})
		}
		return list, true
	}
	hello := fakeHello("grok-mac")
	hello.Platform = "macOS arm64"
	mac := p.hostSaying(hello, nil)
	linux := p.host("grok-linux")
	ctx := context.Background()
	remote, err := p.s.setupWork(ctx, linux.member.Host)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(remote.Runtimes, ","); got != "claude,codex,grok" {
		t.Fatalf("remote = %s, mac platform %q", got, p.s.hostPlatform(mac.member.Host))
	}
	onMac, err := p.s.setupWork(ctx, mac.member.Host)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(onMac.Runtimes, ","); got != "claude,codex" {
		t.Fatalf("mac = %s", got)
	}
	dropCodex.Store(true)
	cached, err := p.s.setupWork(ctx, linux.member.Host)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(cached.Runtimes, ","); got != "claude,codex,grok" {
		t.Fatalf("cached = %s", got)
	}
	p.s.setupRuntimesCache.put(p.s.ownerOf(linux.member.Host), nil, time.Time{})
	fresh, err := p.s.setupWork(ctx, linux.member.Host)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(fresh.Runtimes, ","); got != "claude,grok" {
		t.Fatalf("after the cache = %s", got)
	}
}

func TestSetupWorkAddsTheRuntimesThePersonHasAccountsFor(t *testing.T) {
	t.Parallel()
	p := startPlane(t, store.NewMemory(), controllink.NewPrivateKey())
	p.asked = func(_, method string, _ json.RawMessage) (any, bool) {
		switch method {
		case wire.CallRuntimesList.Name:
			return []wire.RuntimeStatus{
				{Runtime: wire.Runtime{ID: "claude"}, Availability: wire.RuntimeAvailability{Available: &wire.RuntimeAvailabilityAvailable{Path: "/c"}}},
			}, true
		case wire.CallRuntimesAccountProfiles.Name:
			return []wire.AccountProfile{
				{RuntimeID: "claude", Name: "Work"},
				{RuntimeID: "codex", Name: "Personal"},
				{RuntimeID: "grok", Name: "Work"},
				{RuntimeID: "grok", Name: "Personal"},
				{RuntimeID: "copilot", Name: "Copilot"},
			}, true
		}
		return nil, false
	}
	hello := fakeHello("accounts-mac")
	hello.Platform = "macOS arm64"
	mac := p.hostSaying(hello, nil)
	linux := p.host("accounts-linux")
	ctx := context.Background()
	remote, err := p.s.setupWork(ctx, linux.member.Host)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(remote.Runtimes, ","); got != "claude,codex,grok" {
		t.Fatalf("remote = %s", got)
	}
	onMac, err := p.s.setupWork(ctx, mac.member.Host)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(onMac.Runtimes, ","); got != "claude,codex" {
		t.Fatalf("mac = %s", got)
	}
}

func TestSetupWorkAddsAccountRuntimesWhenNoMacAnswers(t *testing.T) {
	t.Parallel()
	p := startPlane(t, store.NewMemory(), controllink.NewPrivateKey())
	p.asked = func(_, method string, _ json.RawMessage) (any, bool) {
		if method == wire.CallRuntimesAccountProfiles.Name {
			return []wire.AccountProfile{{RuntimeID: "grok", Name: "Work"}}, true
		}
		return nil, false
	}
	linux := p.host("accounts-only-linux")
	work, err := p.s.setupWork(context.Background(), linux.member.Host)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(work.Runtimes, ","); got != "claude,codex,grok" {
		t.Fatalf("remote = %s", got)
	}
}

func TestSetupWorkSkipsTheAccountsOfAnotherPerson(t *testing.T) {
	t.Parallel()
	p := startPlane(t, store.NewMemory(), controllink.NewPrivateKey())
	var other string
	p.asked = func(host, method string, _ json.RawMessage) (any, bool) {
		switch method {
		case wire.CallRuntimesList.Name:
			return []wire.RuntimeStatus{
				{Runtime: wire.Runtime{ID: "claude"}, Availability: wire.RuntimeAvailability{Available: &wire.RuntimeAvailabilityAvailable{Path: "/c"}}},
			}, true
		case wire.CallRuntimesAccountProfiles.Name:
			if host == other {
				return []wire.AccountProfile{{RuntimeID: "grok", Name: "Theirs"}}, true
			}
			return []wire.AccountProfile{}, true
		}
		return nil, false
	}
	hello := fakeHello("mine-mac")
	hello.Platform = "macOS arm64"
	_ = p.hostSaying(hello, nil)
	box := p.host("mine-box")
	theirs := p.host("theirs-box")
	other = theirs.member.Host
	ctx := context.Background()
	record := p.s.records.Host(other)
	if record == nil {
		t.Fatal("the other person's host record is missing")
	}
	owner := "someone-else"
	record.Owner = &owner
	if err := p.s.records.SaveHost(ctx, *record); err != nil {
		t.Fatal(err)
	}
	work, err := p.s.setupWork(ctx, box.member.Host)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(work.Runtimes, ","); got != "claude" {
		t.Fatalf("remote = %s", got)
	}
}

func TestSetupWorkFallsBackToClaudeAndCodex(t *testing.T) {
	t.Parallel()
	p := startPlane(t, store.NewMemory(), controllink.NewPrivateKey())
	p.asked = func(_, method string, _ json.RawMessage) (any, bool) {
		if method == wire.CallRuntimesAccountProfiles.Name {
			return []wire.AccountProfile{}, true
		}
		return nil, false
	}
	linux := p.host("no-accounts-linux")
	work, err := p.s.setupWork(context.Background(), linux.member.Host)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(work.Runtimes, ","); got != "claude,codex" {
		t.Fatalf("remote = %s", got)
	}
}
