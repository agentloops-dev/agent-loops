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

// A Mac refresh after paging reads the first page again and then each loaded page (#9663).
// The later pages use the order that the first page sorted. With no proxy to a host, the
// read asks the store for each host's lease once, not again when the holder answers.
func TestMachineMapRefreshOfLoadedPages(t *testing.T) {
	t.Parallel()
	for _, rows := range []int{20, 50} {
		t.Run(strconv.Itoa(rows), func(t *testing.T) {
			t.Parallel()
			shared, key := store.NewMemory(), controllink.NewPrivateKey()
			counted := &mapStoreReads{Store: shared}
			a, b := startCopy(t, shared, key), startCopy(t, counted, key)
			a.waitFor(func() bool { return len(a.s.mesh.peers()) == 1 && len(b.s.mesh.peers()) == 1 }, "the copies linked")
			hosts := make([]string, 0, rows)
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
			_, window := b.client("Map reader")

			refresh := func() (requests int, took time.Duration, reports int) {
				var cursor *string
				for first := true; first || cursor != nil; first = false {
					start := time.Now()
					var page wire.MachineMapPage
					must(t, json.Unmarshal(call(t, window, "", wire.CallMachinesMap.Name,
						wire.MachineMapQuery{MachineCursor: cursor}), &page))
					took += time.Since(start)
					requests++
					for _, row := range page.Machines {
						if row.Report != nil {
							reports++
						}
					}
					cursor = page.NextMachineCursor
				}
				return requests, took, reports
			}

			refresh() // Loads every page, as Show More does.
			reads, leases := counted.reads.Load(), counted.leases.Load()
			requests, took, reports := refresh()
			warmReads, warmLeases := counted.reads.Load()-reads, counted.leases.Load()-leases

			// A missing proxy sends the holder lookup to the lease in the store. The proxies
			// come back after, for Stop to close them.
			proxies := map[string]*proxyUplink{}
			b.s.mesh.mu.Lock()
			for _, host := range hosts {
				proxies[host] = b.s.mesh.proxies[host]
				delete(b.s.mesh.proxies, host)
			}
			b.s.mesh.mu.Unlock()
			reads, leases = counted.reads.Load(), counted.leases.Load()
			coldRequests, coldTook, coldReports := refresh()
			coldReads, coldLeases := counted.reads.Load()-reads, counted.leases.Load()-leases
			b.s.mesh.mu.Lock()
			for host, proxy := range proxies {
				if proxy != nil && b.s.mesh.proxies[host] == nil {
					b.s.mesh.proxies[host] = proxy
				}
			}
			b.s.mesh.mu.Unlock()

			t.Logf("%d rows: warm refresh %d requests, %v, %d store reads (%d leases), %d reports; "+
				"cold holder refresh %d requests, %v, %d store reads (%d leases), %d reports",
				rows, requests, took, warmReads, warmLeases, reports,
				coldRequests, coldTook, coldReads, coldLeases, coldReports)
			if reports != rows || coldReports != rows {
				t.Fatalf("refresh lost reports: warm %d, cold %d, want %d", reports, coldReports, rows)
			}
			if warmLeases != 0 {
				t.Fatalf("a warm refresh read %d leases", warmLeases)
			}
			if coldLeases > int64(rows) {
				t.Fatalf("a cold refresh read %d leases for %d hosts", coldLeases, rows)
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
