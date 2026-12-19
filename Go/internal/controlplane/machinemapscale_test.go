package controlplane

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// mapStoreReads counts one copy's reads of the store, and its reads of host leases.
type mapStoreReads struct {
	store.Store
	reads, leases atomic.Int64
}

func (r *mapStoreReads) Get(ctx context.Context, key string) (*store.Object, error) {
	r.reads.Add(1)
	if strings.HasPrefix(key, leasesPrefix) {
		r.leases.Add(1)
	}
	return r.Store.Get(ctx, key)
}

func (r *mapStoreReads) List(ctx context.Context, prefix string) ([]store.Key, error) {
	r.reads.Add(1)
	return r.Store.List(ctx, prefix)
}

// mapRefresh is what one refresh of every loaded page cost.
type mapRefresh struct {
	requests, reports int
	took              time.Duration
	reads, leases     int64
}

// startMapCopies starts two copies with rows reporting hosts at the first. The second
// copy, which reads the map, counts its store reads.
func startMapCopies(t *testing.T, rows int) (b *plane, counted *mapStoreReads, hosts []string) {
	t.Helper()
	shared, key := store.NewMemory(), controllink.NewPrivateKey()
	counted = &mapStoreReads{Store: shared}
	a, b := startCopy(t, shared, key), startCopy(t, counted, key)
	a.waitFor(func() bool { return len(a.s.mesh.peers()) == 1 && len(b.s.mesh.peers()) == 1 }, "the copies linked")
	for i := range rows {
		box := a.host("Map " + strconv.Itoa(i))
		sendMapReport(t, box, syntheticMapReport(time.Now()), true)
		hosts = append(hosts, box.member.Host)
	}
	b.waitFor(func() bool {
		for _, host := range hosts {
			if !b.s.router.Reaches(host) || b.s.records.Host(host) == nil {
				return false
			}
		}
		return true
	}, "every map host is visible at the reading copy")
	return b, counted, hosts
}

// refreshMap reads the first page and then each next page, as the Mac's refresh does.
func refreshMap(t *testing.T, window *controllink.Session, counted *mapStoreReads) mapRefresh {
	t.Helper()
	reads, leases := counted.reads.Load(), counted.leases.Load()
	var cost mapRefresh
	var cursor *string
	for first := true; first || cursor != nil; first = false {
		start := time.Now()
		var page wire.MachineMapPage
		must(t, json.Unmarshal(call(t, window, "", wire.CallMachinesMap.Name, wire.MachineMapQuery{MachineCursor: cursor}), &page))
		cost.took += time.Since(start)
		cost.requests++
		for i := range page.Machines {
			if page.Machines[i].Report != nil {
				cost.reports++
			}
		}
		cursor = page.NextMachineCursor
	}
	cost.reads, cost.leases = counted.reads.Load()-reads, counted.leases.Load()-leases
	return cost
}

// withoutProxies runs read with no proxy to the hosts, so the holder lookup goes to the
// lease in the store. The proxies come back after, for Stop to close them.
func withoutProxies(p *plane, hosts []string, read func() mapRefresh) mapRefresh {
	proxies := map[string]*proxyUplink{}
	p.s.mesh.mu.Lock()
	for _, host := range hosts {
		proxies[host] = p.s.mesh.proxies[host]
		delete(p.s.mesh.proxies, host)
	}
	p.s.mesh.mu.Unlock()
	defer func() {
		p.s.mesh.mu.Lock()
		defer p.s.mesh.mu.Unlock()
		for host, proxy := range proxies {
			if proxy != nil && p.s.mesh.proxies[host] == nil {
				p.s.mesh.proxies[host] = proxy
			}
		}
	}()
	return read()
}

// A Mac refresh after paging reads the first page again and then each loaded page (#9663).
// The later pages use the order that the first page sorted. With no proxy to a host, the
// read asks the store for each host's lease once, not again when the holder answers.
func TestMachineMapRefreshOfLoadedPages(t *testing.T) {
	t.Parallel()
	for _, rows := range []int{20, 50} {
		t.Run(strconv.Itoa(rows), func(t *testing.T) {
			t.Parallel()
			b, counted, hosts := startMapCopies(t, rows)
			_, window := b.client("Map reader")
			refreshMap(t, window, counted) // Loads every page, as Show More does.
			warm := refreshMap(t, window, counted)
			cold := withoutProxies(b, hosts, func() mapRefresh { return refreshMap(t, window, counted) })
			t.Logf("%d rows: warm refresh %+v; cold holder refresh %+v", rows, warm, cold)
			if warm.reports != rows || cold.reports != rows {
				t.Fatalf("refresh lost reports: warm %d, cold %d, want %d", warm.reports, cold.reports, rows)
			}
			if warm.leases != 0 {
				t.Fatalf("a warm refresh read %d leases", warm.leases)
			}
			if cold.leases > int64(rows) {
				t.Fatalf("a cold refresh read %d leases for %d hosts", cold.leases, rows)
			}
		})
	}
}

// A later page uses the first page's order but checks each row now: a machine that no
// longer matches the filters is left out, and the cursor goes on after it.
func TestMachineMapLaterPageChecksRowsAgain(t *testing.T) {
	t.Parallel()
	p := startPlane(t, store.NewMemory(), controllink.NewPrivateKey())
	boxes := []*fakeHost{p.host("Order A"), p.host("Order B"), p.host("Order C")}
	_, window := p.client("Order reader")
	read := func(cursor *string) wire.MachineMapPage {
		t.Helper()
		var page wire.MachineMapPage
		must(t, json.Unmarshal(call(t, window, "", wire.CallMachinesMap.Name, wire.MachineMapQuery{
			Limit: new(int64(1)), MachineCursor: cursor,
			Filters: &wire.MachineListQuery{Query: new("Order"), State: new("online")},
		}), &page))
		return page
	}
	first := read(nil)
	if len(first.Machines) != 1 || first.Machines[0].ID != wire.MachineRef(boxes[0].member.Host) || first.NextMachineCursor == nil {
		t.Fatalf("unexpected first page: %+v", first.Machines)
	}
	gone := boxes[1].member.Host
	boxes[1].stop()
	p.waitFor(func() bool { s, _ := p.s.router.State(gone); return !s.online() }, "Order B offline")
	next := read(first.NextMachineCursor)
	if len(next.Machines) != 0 || next.NextMachineCursor == nil {
		t.Fatalf("an offline machine was shown on a later page: %+v", next.Machines)
	}
	last := read(next.NextMachineCursor)
	if len(last.Machines) != 1 || last.Machines[0].ID != wire.MachineRef(boxes[2].member.Host) || last.NextMachineCursor != nil {
		t.Fatalf("unexpected last page: %+v", last.Machines)
	}
}
