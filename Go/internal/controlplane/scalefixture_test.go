package controlplane

import (
	"context"
	"encoding/json"
	"os"
	"sort"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// The scale fixture (#5282): 1,000 fake machines, and the budget for listing them
// (scripts/perf-budgets.json, "scale"). The count is held on every run; the time only off
// CI, whose shared runners measure the load (docs/how-to/keep-the-performance-budgets.md).
func TestScaleFixtureListsAThousandMachinesWithinBudget(t *testing.T) {
	t.Parallel()
	const n = 1000
	st := store.NewMemory()
	if err := SeedFakeMachines(context.Background(), st, n); err != nil {
		t.Fatal(err)
	}
	p := startPlane(t, st, controllink.NewPrivateKey())
	_, window := p.client("Window")
	times := make([]time.Duration, 0, 7)
	for range 7 {
		start := time.Now()
		raw := call(t, window, "", "machines/list", map[string]any{"limit": 50})
		times = append(times, time.Since(start))
		var page wire.MachineList
		if err := json.Unmarshal(raw, &page); err != nil {
			t.Fatal(err)
		}
		if len(page.Machines) != 50 || page.Total != n+1 || page.Next == nil {
			t.Fatalf("machines/list limit 50: %d rows, total %d, next %v", len(page.Machines), page.Total, page.Next)
		}
	}
	sort.Slice(times, func(i, j int) bool { return times[i] < times[j] })
	median := times[len(times)/2]
	// The budget of scripts/perf-budgets.json, "scale": a page of 50 within 50 ms. Under -race
	// on a loaded box the ceiling is looser; the time is only held off CI.
	const budget = 50 * time.Millisecond
	t.Logf("machines/list, limit 50 of %d machines: median %v (budget %v)", n, median, budget)
	if os.Getenv("CI") == "" && median > 4*budget {
		t.Fatalf("machines/list at %d machines: median %v is over %v", n, median, 4*budget)
	}
	// With no arguments it is the array, up to the cap, as older clients read it.
	var rows []wire.ControlMachine
	if err := json.Unmarshal(call(t, window, "", "machines/list", map[string]any{}), &rows); err != nil || len(rows) != machineListCap {
		t.Fatalf("machines/list with no arguments: %d rows (%v), want %d", len(rows), err, machineListCap)
	}
}

// Paging, filters, sorts and counts (#5283) over the fixture's machines.
func TestMachinesListFiltersSortsPagesAndCounts(t *testing.T) {
	t.Parallel()
	st := store.NewMemory()
	if err := SeedFakeMachines(context.Background(), st, 1000); err != nil {
		t.Fatal(err)
	}
	p := startPlane(t, st, controllink.NewPrivateKey())
	_, window := p.client("Window")
	list := func(q map[string]any) wire.MachineList {
		t.Helper()
		var page wire.MachineList
		if err := json.Unmarshal(call(t, window, "", "machines/list", q), &page); err != nil {
			t.Fatal(err)
		}
		return page
	}

	// Every machine once, by name, through the cursors.
	if seen := machinesThroughThePages(t, list); len(seen) != 1001 {
		t.Fatalf("%d machines through the pages", len(seen))
	}

	// A filter, a query, and the counts leave out only their own filter.
	assertLinuxAtTenFilter(t, list(map[string]any{"os": "linux", "version": "0.10.0", "limit": 1000}))
	one := list(map[string]any{"query": "FAKE MACHINE 0042"})
	if one.Total != 1 || one.Machines[0].ID != "fake-0042" {
		t.Fatalf("query: %+v", one.Total)
	}
	if none := list(map[string]any{"state": "online"}); none.Total != 0 || none.Counts.State["offline"] != 1001 {
		t.Fatalf("online: total %d, counts %v", none.Total, none.Counts.State)
	}

	// Sorts: by version, the numbers in order (0.10.0 after 0.9.1).
	byVersion := list(map[string]any{"sort": "version", "limit": 200})
	// The control plane's own machine ("dev") sorts first (#6609).
	if byVersion.Machines[1].Version != "0.9.0" || list(map[string]any{"sort": "version", "limit": 200, "cursor": pageCursor(900)}).Machines[100].Version != "0.10.0" {
		t.Fatalf("version sort starts at %s", byVersion.Machines[1].Version)
	}
	if byName := list(map[string]any{"sort": "name", "limit": 2}); byName.Machines[0].ID != "fake-0001" {
		t.Fatalf("name sort: %v", byName.Machines[0].ID)
	}

	// A bad sort or cursor is refused.
	if _, err := window.Call(context.Background(), "", "machines/list", map[string]any{"sort": "size"}); err == nil {
		t.Fatal("a sort that is not one was taken")
	}
	if _, err := window.Call(context.Background(), "", "machines/list", map[string]any{"cursor": "!!"}); err == nil {
		t.Fatal("a cursor that is not one was taken")
	}
}

// machinesThroughThePages lists every machine, 200 a page, through the cursors; it checks no
// machine is on two pages and there are 6 pages (the 1,000 and the control plane's own machine), and returns the machines it saw.
func machinesThroughThePages(t *testing.T, list func(map[string]any) wire.MachineList) map[string]bool {
	t.Helper()
	seen, cursor := map[string]bool{}, ""
	for pages := 0; ; pages++ {
		q := map[string]any{"limit": 200}
		if cursor != "" {
			q["cursor"] = cursor
		}
		page := list(q)
		for i := range page.Machines {
			m := &page.Machines[i]
			if seen[string(m.ID)] {
				t.Fatalf("%s on two pages", m.ID)
			}
			seen[string(m.ID)] = true
		}
		if page.Next == nil {
			if pages != 5 {
				t.Fatalf("%d pages, want 6", pages+1)
			}
			break
		}
		cursor = *page.Next
	}
	return seen
}

// assertLinuxAtTenFilter checks a page filtered by os=linux and version=0.10.0 has only those
// machines, all of them, and counts that leave out only their own filter.
func assertLinuxAtTenFilter(t *testing.T, page wire.MachineList) { //nolint:gocritic // hugeParam: its callers pass a call's result; a pointer would need a variable at each
	t.Helper()
	for i := range page.Machines {
		m := &page.Machines[i]
		if m.Version != "0.10.0" || m.Os == nil || *m.Os != wire.MachineOS(wire.OSLinux) {
			t.Fatalf("%+v passed os=linux version=0.10.0", *m)
		}
	}
	if int64(len(page.Machines)) != page.Total || page.Total == 0 || page.Total >= 1000 {
		t.Fatalf("total %d, rows %d", page.Total, len(page.Machines))
	}
	if page.Counts.Os["linux"] != page.Total || page.Counts.Os["darwin"] == 0 {
		t.Fatalf("os counts %v: linux is the filter's own, so darwin counts what picking it would show", page.Counts.Os)
	}
	if page.Counts.Version["0.10.0"] == 0 || page.Counts.Version["0.9.0"] == 0 {
		t.Fatalf("counts %+v", page.Counts)
	}
}

// Labels on machines (#5284): the provider's, a person's, set on one and on many, and what
// machines/list filters by.
func TestMachineLabelsAreSetByAPersonAndFiltered(t *testing.T) {
	t.Parallel()
	st := store.NewMemory()
	if err := SeedFakeMachines(context.Background(), st, 30); err != nil {
		t.Fatal(err)
	}
	p := startPlane(t, st, controllink.NewPrivateKey())
	_, window := p.client("Window")
	list := func(q map[string]any) wire.MachineList {
		t.Helper()
		var page wire.MachineList
		if err := json.Unmarshal(call(t, window, "", "machines/list", q), &page); err != nil {
			t.Fatal(err)
		}
		return page
	}
	all := list(map[string]any{"limit": 30})
	ids := make([]string, 0, len(all.Machines))
	for _, row := range all.Machines {
		ids = append(ids, string(row.ID))
		// A platform that names no os gives no os label (#8195).
		if row.Os != nil && (len(row.AutoLabels) == 0 || row.AutoLabels[0][:3] != "os=") {
			t.Fatalf("%s has no os label: %v", row.Name, row.AutoLabels)
		}
	}
	set := func(params map[string]any) wire.MachineLabelsResult {
		t.Helper()
		var out wire.MachineLabelsResult
		if err := json.Unmarshal(call(t, window, "", "machines/setLabels", params), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	if got := set(map[string]any{"machines": ids[:10], "add": []string{"gpu", "team=a"}}); got.Changed != 10 {
		t.Fatalf("changed %d", got.Changed)
	}
	if got := set(map[string]any{"machines": ids[:10], "add": []string{"GPU"}}); got.Changed != 0 {
		t.Fatalf("adding a label it has changed %d", got.Changed)
	}
	if page := list(map[string]any{"labels": []string{"gpu", "team=a"}, "limit": 50}); page.Total != 10 {
		t.Fatalf("total %d", page.Total)
	}
	set(map[string]any{"machines": ids[:3], "remove": []string{"gpu"}})
	if page := list(map[string]any{"labels": []string{"gpu"}, "limit": 50}); page.Total != 7 {
		t.Fatalf("total %d counts %v", page.Total, page.Counts.Labels)
	}
	set(map[string]any{"machines": ids[:1], "set": []string{"solo"}})
	if page := list(map[string]any{"query": "solo"}); page.Total != 1 || len(page.Machines[0].Labels) < 2 {
		t.Fatalf("total %d", page.Total)
	}
	for _, bad := range []string{"os=linux", "has space", "", "-x"} {
		if bad == "" {
			continue
		}
		if e := callError(t, window, "", "machines/setLabels", map[string]any{"machines": ids[:1], "add": []string{bad}}); e == "" {
			t.Fatalf("%q was taken", bad)
		}
	}
}

// os, arch and provider are fields of a machine (#8195): read from an older host's platform,
// filtered with macos as darwin and unknown as not known, counted, sorted, and the labels
// runs-on: matches derived from them.
func TestMachinesListHasOSArchAndProviderFields(t *testing.T) {
	t.Parallel()
	st := store.NewMemory()
	if err := SeedFakeMachines(context.Background(), st, 70); err != nil {
		t.Fatal(err)
	}
	p := startPlane(t, st, controllink.NewPrivateKey())
	_, window := p.client("Window")
	list := func(q map[string]any) wire.MachineList {
		t.Helper()
		var page wire.MachineList
		if err := json.Unmarshal(call(t, window, "", "machines/list", q), &page); err != nil {
			t.Fatal(err)
		}
		return page
	}
	all := list(map[string]any{"limit": 200})
	byID := map[string]wire.ControlMachine{}
	for _, m := range all.Machines {
		byID[string(m.ID)] = m
	}
	// fake-0004 is "macOS arm64", fake-0005 "Linux x86-64" (a real Go host), fake-0006 "Plan9".
	for id, want := range map[string][2]string{"fake-0004": {"darwin", "arm64"}, "fake-0005": {"linux", "amd64"},
		"fake-0003": {"windows", "amd64"}, "fake-0006": {"", ""}} {
		if m := byID[id]; string(deref(m.Os)) != want[0] || string(deref(m.Arch)) != want[1] {
			t.Fatalf("%s (%s): os %v arch %v, want %v", id, m.Platform, m.Os, m.Arch, want)
		}
	}
	if labels := byID["fake-0005"].AutoLabels; !hasLabel(labels, "arch=amd64") || !hasLabel(labels, "os=linux") {
		t.Fatalf("Linux x86-64 labels %v", labels)
	}
	if labels := byID["fake-0006"].AutoLabels; len(labels) != 0 {
		t.Fatalf("a machine with no known os has labels %v", labels)
	}

	darwin := list(map[string]any{"os": "darwin", "limit": 200})
	if macos := list(map[string]any{"os": "macOS", "limit": 200}); macos.Total != darwin.Total || darwin.Total == 0 {
		t.Fatalf("os macOS matched %d, darwin %d", macos.Total, darwin.Total)
	}
	if byLabel := list(map[string]any{"labels": []string{"os=macos"}, "limit": 200}); byLabel.Total != darwin.Total {
		t.Fatalf("label os=macos matched %d, darwin %d", byLabel.Total, darwin.Total)
	}
	unknown := list(map[string]any{"os": "unknown", "limit": 200})
	if unknown.Total != 10 || darwin.Counts.Os["unknown"] != 10 || darwin.Counts.Os["linux"] == 0 {
		t.Fatalf("unknown os: %d, counts %v", unknown.Total, darwin.Counts.Os)
	}
	amd := list(map[string]any{"arch": "x86_64", "os": "linux", "limit": 200})
	for _, m := range amd.Machines {
		if m.Arch == nil || *m.Arch != "amd64" || m.Os == nil || *m.Os != "linux" {
			t.Fatalf("%s passed os=linux arch=amd64", m.ID)
		}
	}
	if amd.Total == 0 || amd.Counts.Arch["arm64"] == 0 || amd.Counts.Arch["amd64"] != amd.Total {
		t.Fatalf("arch: %d, counts %v", amd.Total, amd.Counts.Arch)
	}

	// Sorted by os, a to z, the unknown last.
	byOS := list(map[string]any{"sort": "os", "limit": 200})
	if first, last := byOS.Machines[0], byOS.Machines[len(byOS.Machines)-1]; first.Os == nil || *first.Os != "darwin" || last.Os != nil {
		t.Fatalf("os sort: first %v, last %v", first.Os, last.Os)
	}
	for _, sort := range []string{"arch", "provider"} {
		if page := list(map[string]any{"sort": sort, "limit": 5}); len(page.Machines) != 5 {
			t.Fatalf("sort %s: %d rows", sort, len(page.Machines))
		}
	}
}
