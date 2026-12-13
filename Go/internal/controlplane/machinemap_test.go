package controlplane

import (
	"context"
	"encoding/json"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/flaky"
	"github.com/agentloops-dev/agent-loops/Go/internal/machinesmap"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func syntheticMapReport(end time.Time) wire.MachineMapReport {
	return wire.MachineMapReport{
		Seq: 1, IntervalStart: wire.DateOf(end.Add(-20 * time.Second)), IntervalEnd: wire.DateOf(end), ElapsedMs: 20000,
		Activity: &wire.MachineMapActivity{ObservedAt: wire.DateOf(end), Working: new(int64(0))},
		Traffic: &wire.MachineMapTraffic{Calls: wire.MachineMapCoverageComplete, Bytes: wire.MachineMapCoverageUnavailable,
			Sockets: wire.MachineMapCoverageUnavailable, Destinations: []wire.MachineMapDestination{
				{Kind: "hostname", Address: "Example.COM.", Calls: new(int64(2))},
			}},
	}
}

func sendMapReport(t *testing.T, box *fakeHost, report wire.MachineMapReport, accepted bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	raw, err := box.uplink.Ask(ctx, wire.CallMachineMapReport.Name, report)
	must(t, err)
	var reply wire.MachineMapAccepted
	must(t, json.Unmarshal(raw, &reply))
	if reply.Accepted != accepted {
		t.Fatalf("report acceptance = %t, want %t", reply.Accepted, accepted)
	}
}

func TestMachineMapReportLifecycle(t *testing.T) {
	flaky.UnderLoad(t, "#9666")
	t.Parallel()
	now := time.Now()
	var clock atomic.Pointer[time.Time]
	clock.Store(&now)
	p := startPlaneWith(t, store.NewMemory(), controllink.NewPrivateKey(), func(cfg *Config) {
		cfg.Now = func() time.Time { return *clock.Load() }
	})
	box := p.host("Map host")
	_, window := p.client("Map window")
	read := func(q wire.MachineMapQuery) wire.MachineMapPage {
		t.Helper()
		q.Filters = &wire.MachineListQuery{Query: new("Map host")}
		var page wire.MachineMapPage
		must(t, json.Unmarshal(call(t, window, "", wire.CallMachinesMap.Name, q), &page))
		return page
	}
	host := box.member.Host
	report := syntheticMapReport(now)
	sendMapReport(t, box, report, true)
	sendMapReport(t, box, report, false)
	bad := report
	bad.Seq++
	sendMapReport(t, box, bad, false)
	page := read(wire.MachineMapQuery{})
	if len(page.Machines) != 1 || page.Control == nil || len(page.Clients) != 1 {
		t.Fatalf("unexpected first page: %+v", page)
	}
	row := page.Machines[0]
	if row.ID != wire.MachineRef(host) || row.ReportState != wire.MachineMapReportStateCurrent || row.Report == nil ||
		row.Report.Traffic.Destinations[0].Address != "example.com" || row.Report.Activity.Working == nil {
		t.Fatalf("unexpected report: %+v", row)
	}
	callError(t, window, "", wire.CallMachineMapReport.Name, report)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := box.uplink.Ask(ctx, wire.CallMachineMapReport.Name, map[string]any{"machine": "other host"}); err == nil {
		t.Fatal("accepted a report with a machine selector")
	}
	if same := read(wire.MachineMapQuery{IfRevision: &page.Revision}); same.Unchanged == nil || !*same.Unchanged {
		t.Fatalf("same page returned as changed: %+v", same)
	}
	clock.Store(new(now.Add(machinesmap.StaleAfter)))
	stale := read(wire.MachineMapQuery{IfRevision: &page.Revision})
	if len(stale.Machines) != 1 || stale.Machines[0].ReportState != wire.MachineMapReportStateStale {
		t.Fatalf("stale page: %+v", stale)
	}
	clock.Store(new(now.Add(machinesmap.ExpireAfter)))
	expired := read(wire.MachineMapQuery{})
	if row := expired.Machines[0]; row.Report != nil || row.ReportState != wire.MachineMapReportStateExpired {
		t.Fatalf("expired report: %+v", row)
	}
	p.s.router.mu.Lock()
	generation := p.s.router.hosts[host].gen
	p.s.router.mu.Unlock()
	box.stop()
	p.waitFor(func() bool { return !p.s.router.Holds(host) }, "map host disconnected")
	if row := read(wire.MachineMapQuery{}).Machines[0]; row.Report != nil || row.Capacity != nil || row.ReportState != wire.MachineMapReportStateOffline {
		t.Fatalf("offline row: %+v", row)
	}

	// A replacement connection starts with an empty cache. Queued work from the
	// previous generation cannot populate it.
	replacement := &uplinkStandIn{closed: make(chan struct{})}
	t.Cleanup(replacement.Close)
	p.s.router.AttachHost(host, replacement)
	raw, err := json.Marshal(syntheticMapReport(*clock.Load()))
	must(t, err)
	if _, err := p.s.router.acceptMapReport(host, generation, raw); err == nil {
		t.Fatal("accepted a report from a replaced connection")
	}
	if row := read(wire.MachineMapQuery{}).Machines[0]; row.Report != nil {
		t.Fatalf("replacement uplink received the old report: %+v", row)
	}

}

func TestMachineMapReadsRemoteHolder(t *testing.T) {
	t.Parallel()
	a, b := twoCopies(t)
	first, second := a.host("Map One"), a.host("Map Two")
	for _, box := range []*fakeHost{first, second} {
		sendMapReport(t, box, syntheticMapReport(time.Now()), true)
		b.waitFor(func() bool { return b.s.router.Reaches(box.member.Host) && b.s.records.Host(box.member.Host) != nil }, "map host is visible on the other copy")
	}
	_, window := b.client("Map reader")
	var page wire.MachineMapPage
	must(t, json.Unmarshal(call(t, window, "", "machines/map", wire.MachineMapQuery{}), &page))
	if len(page.Machines) < 2 {
		t.Fatalf("missing remote hosts: %+v", page)
	}
	seen := map[wire.MachineRef]bool{}
	for _, row := range page.Machines {
		if row.Report != nil && row.ReportState == wire.MachineMapReportStateCurrent {
			seen[row.ID] = true
		}
	}
	if !seen[wire.MachineRef(first.member.Host)] || !seen[wire.MachineRef(second.member.Host)] {
		t.Fatalf("missing batched reports: %+v", page)
	}
	page = wire.MachineMapPage{}
	must(t, json.Unmarshal(call(t, window, "", "machines/map", wire.MachineMapQuery{Limit: new(int64(1))}), &page))
	if len(page.Machines) != 1 || page.NextMachineCursor == nil {
		t.Fatalf("missing next page: %+v", page)
	}
	var next wire.MachineMapPage
	must(t, json.Unmarshal(call(t, window, "", "machines/map", wire.MachineMapQuery{Limit: new(int64(1)), MachineCursor: page.NextMachineCursor}), &next))
	if next.Control != nil || len(next.Clients) != 0 || len(next.Machines) != 1 || next.Machines[0].ID == page.Machines[0].ID {
		t.Fatalf("unexpected next page: %+v", next)
	}
}

func TestMachineMapCacheCaps(t *testing.T) {
	t.Parallel()
	var cache latestMapReports
	now := time.Now()
	report := machinesmap.Latest{Received: now}
	for i := range mapReportsPerCopy {
		if !cache.replace(strconv.Itoa(i), strconv.Itoa(i/mapReportsPerOwner), report) {
			t.Fatalf("report %d refused before the cap", i)
		}
		if i == mapReportsPerOwner-1 && cache.replace("extra", "0", report) {
			t.Fatal("admitted a report beyond the owner cap")
		}
	}
	if cache.replace("extra", "new owner", report) {
		t.Fatal("admitted a report beyond the copy cap")
	}
	report.Received = now.Add(machinesmap.ExpireAfter)
	if !cache.replace("extra", "0", report) || len(cache.rows) != 1 {
		t.Fatal("expired reports blocked admission")
	}
}

func TestMachineMapHidesOtherOwnersReports(t *testing.T) {
	t.Parallel()
	p := startPlane(t, store.NewMemory(), controllink.NewPrivateKey())
	box := p.host("Owner's host")
	_, admin := p.client("Admin")
	other := p.invite(admin, "Another owner", wire.UserRoleMember)
	otherHost := p.machine(other, "Other host")
	sendMapReport(t, box, syntheticMapReport(time.Now()), true)
	sendMapReport(t, otherHost, syntheticMapReport(time.Now()), true)
	var page wire.MachineMapPage
	must(t, json.Unmarshal(call(t, other.window, "", "machines/map", wire.MachineMapQuery{}), &page))
	if len(page.Machines) != 1 || page.Machines[0].ID != wire.MachineRef(otherHost.member.Host) ||
		page.Machines[0].Report == nil {
		t.Fatalf("caller did not get only their host's report: %+v", page)
	}
	page = wire.MachineMapPage{}
	must(t, json.Unmarshal(call(t, admin, "", "machines/map", wire.MachineMapQuery{}), &page))
	for i := range page.Machines {
		if page.Machines[i].ID == wire.MachineRef(otherHost.member.Host) {
			t.Fatal("admin access exposed another owner's report")
		}
	}
}
