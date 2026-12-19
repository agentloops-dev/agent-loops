package providers

import (
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

type retryMakeProvider struct {
	Provider
	make  func() (CarriedCreate, error)
	list  func() ([]MachineInfo, error)
	calls int
}

func (p *retryMakeProvider) CreateCarried(string, any, *string) (CarriedCreate, error) {
	p.calls++
	return p.make()
}

func (p *retryMakeProvider) List() ([]MachineInfo, error) { return p.list() }

func TestCreateRetriesWithAndWithoutWorkspace(t *testing.T) {
	for _, tc := range []struct {
		name  string
		known bool
		makes int
		lists int
	}{
		{name: "before acceptance", makes: 2},
		{name: "with a workspace ID", known: true, makes: 1, lists: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				checkCreateRetry(t, tc.known, tc.makes, tc.lists)
			})
		})
	}
}

func checkCreateRetry(t *testing.T, known bool, wantMakes, wantLists int) {
	t.Helper()
	h := newHarness(t)
	id := h.add()
	workspace := MachineInfo{ID: "made-id", Name: "machine-1"}
	transient := &ProviderFailure{Words: "Provider unavailable", Code: RetryCreate}
	lists := 0
	p := &retryMakeProvider{Provider: h.provider}
	p.make = func() (CarriedCreate, error) {
		if p.calls > 1 {
			return CarriedCreate{Made: &workspace, Runs: true}, nil
		}
		if known {
			return CarriedCreate{Made: &workspace, Runs: true}, transient
		}
		return CarriedCreate{}, transient
	}
	p.list = func() ([]MachineInfo, error) {
		lists++
		if lists == 1 {
			return []MachineInfo{{ID: "other-id", Name: workspace.Name}}, nil
		}
		return []MachineInfo{workspace}, nil
	}
	h.providers.connections[id] = p
	say := h.providers.hooks.SetupStep
	var due *wire.Date
	h.providers.hooks.SetupStep = func(host string, report wire.MachineSetupReport) {
		switch report.State {
		case wire.MachineSetupStateWaiting:
			due = report.NextAttemptAt
			if due == nil || !due.Time().After(time.Now()) {
				t.Fatalf("waiting retry time = %v", due)
			}
		case wire.MachineSetupStateRunning:
			if report.NextAttemptAt != nil || due == nil || time.Since(due.Time()).Abs() > time.Microsecond {
				t.Fatalf("resumed at %v after scheduled retry %v, report: %+v", time.Now(), due, report)
			}
		case wire.MachineSetupStateNeedsYou, wire.MachineSetupStateDone, wire.MachineSetupStateFailed:
		}
		say(host, report)
	}
	out, err := h.providers.makeWithRetry(id, workspace.Name, "h-made", "Asking", nil, nil)
	if err != nil || out.Made == nil || out.Made.ID != workspace.ID || !out.Runs {
		t.Fatalf("create = %#v, %v", out, err)
	}
	if p.calls != wantMakes || lists != wantLists {
		t.Fatalf("create calls = %d, list calls = %d", p.calls, lists)
	}
	if got := h.madeSteps(); len(got) < 2 || got[0] != "h-made create waiting" || got[1] != "h-made create running" {
		t.Fatalf("setup steps = %v", got)
	}
}

func TestCreateRetryStopsAtDeadlineOrRefusal(t *testing.T) {
	for _, code := range []string{"", RetryCreate} {
		t.Run("code="+code, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newHarness(t)
				id := h.add()
				p := &retryMakeProvider{Provider: h.provider, make: func() (CarriedCreate, error) {
					return CarriedCreate{}, &ProviderFailure{Words: "Provider refused the request", Code: code}
				}}
				h.providers.connections[id] = p
				start := time.Now()
				_, err := h.providers.makeWithRetry(id, "machine-1", "h-made", "Asking", nil, nil)
				if err == nil || !strings.Contains(err.Error(), "Provider refused the request") {
					t.Fatalf("error = %v", err)
				}
				elapsed := time.Since(start)
				if code == "" && (p.calls != 1 || elapsed != 0) {
					t.Fatalf("validation failure made %d calls in %s", p.calls, elapsed)
				}
				if code != "" && elapsed != createRetryWindow {
					t.Fatalf("retry lasted %s", elapsed)
				}
			})
		})
	}
}
