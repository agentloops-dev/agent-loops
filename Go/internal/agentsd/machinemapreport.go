package agentsd

import (
	"context"
	"net/http"
	"net/http/httptrace"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/machinesmap"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

const (
	mapWindow           = 20 * time.Second
	mapWindowSlack      = time.Second
	mapDestinationLimit = 32
	mapCounterMax       = 1<<53 - 1
)

type mapTrafficWindow struct {
	index   map[string]int
	traffic wire.MachineMapTraffic
}

func newMapTrafficWindow() mapTrafficWindow {
	return mapTrafficWindow{
		index: make(map[string]int),
		traffic: wire.MachineMapTraffic{
			Calls: wire.MachineMapCoverageComplete,
			Bytes: wire.MachineMapCoverageUnavailable,
			// The pinned collector has no bounded macOS socket read and
			// reads whole namespace socket tables on Linux.
			Sockets:      wire.MachineMapCoverageUnavailable,
			Destinations: make([]wire.MachineMapDestination, 0),
		},
	}
}

func (w *mapTrafficWindow) call(dest wire.MachineMapDestination) {
	key := dest.Kind + ":" + dest.Address
	row, found := w.index[key]
	if !found {
		if len(w.index) == mapDestinationLimit {
			w.traffic.Truncated = true
			if w.traffic.Other == nil {
				w.traffic.Other = &wire.MachineMapOther{Calls: new(int64(0))}
			}
			incrementMapCalls(w.traffic.Other.Calls)
			return
		}
		row = len(w.traffic.Destinations)
		w.index[key] = row
		dest.Calls = new(int64(0))
		w.traffic.Destinations = append(w.traffic.Destinations, dest)
	}
	incrementMapCalls(w.traffic.Destinations[row].Calls)
}

func incrementMapCalls(n *int64) {
	if *n < mapCounterMax {
		*n = *n + 1
	}
}

type mapCallTransport struct {
	base   http.RoundTripper
	record func(wire.MachineMapDestination)
}

func (t mapCallTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	dest := wire.MachineMapDestination{Kind: "hostname", Address: req.URL.Hostname()}
	if _, err := netip.ParseAddr(dest.Address); err == nil {
		dest.Kind = "ip"
	}
	if machinesmap.NormalizeDestination(&dest) {
		// GetConn runs at connection acquisition for pooled requests and retries.
		// The client's redirect loop calls RoundTrip with the new authority.
		trace := &httptrace.ClientTrace{GetConn: func(string) { t.record(dest) }}
		req = req.WithContext(httptrace.WithClientTrace(req.Context(), trace))
	}
	return t.base.RoundTrip(req)
}

func (d *Daemon) recordMapCall(dest wire.MachineMapDestination) {
	d.mapMu.Lock()
	defer d.mapMu.Unlock()
	if !d.mapStart.IsZero() {
		d.mapTraffic.call(dest)
	}
}

// SetMachineMapLink is called synchronously when the uplink changes. Its ask
// can send only on that connection.
func (d *Daemon) SetMachineMapLink(ask askControl) {
	d.mapMu.Lock()
	defer d.mapMu.Unlock()
	d.mapLink = ask
	d.clearMachineMapLocked()
}

func (d *Daemon) clearMachineMap() {
	d.mapMu.Lock()
	defer d.mapMu.Unlock()
	d.clearMachineMapLocked()
}

func (d *Daemon) clearMachineMapLocked() {
	d.mapStart = time.Time{}
	d.mapTraffic = mapTrafficWindow{}
	d.mapReport.Store(nil)
}

func (d *Daemon) watchMachineMap(ctx context.Context) {
	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			at := time.Now()
			report, ask := d.completeMachineMap(at)
			if ask != nil && time.Since(at) <= mapWindowSlack && d.controlHas(wire.CapMachinesMap1) {
				sendCtx, cancel := context.WithTimeout(ctx, mapWindowSlack)
				_, _ = ask(sendCtx, wire.CallMachineMapReport.Name, report)
				cancel()
			}
		}
	}
}

func (d *Daemon) completeMachineMap(at time.Time) (wire.MachineMapReport, askControl) {
	d.mapMu.Lock()
	defer d.mapMu.Unlock()
	if d.suspension() != nil || d.joinedControl.Load() && d.mapLink == nil {
		return wire.MachineMapReport{}, nil
	}
	start := d.mapStart
	elapsed := at.Sub(start)
	wall := at.Round(0).Sub(start.Round(0))
	// Some monotonic clocks stop during sleep. Check wall time as well.
	clockChanged := wall-elapsed > mapWindowSlack || elapsed-wall > mapWindowSlack
	if !start.IsZero() && elapsed < mapWindow && !clockChanged {
		return wire.MachineMapReport{}, nil
	}
	traffic := d.mapTraffic.traffic
	d.mapStart, d.mapTraffic = at, newMapTrafficWindow()
	if start.IsZero() || elapsed < mapWindow || elapsed > mapWindow+mapWindowSlack || clockChanged {
		d.mapReport.Store(nil)
		return wire.MachineMapReport{}, nil
	}
	d.mapSeq++
	slices.SortFunc(traffic.Destinations, func(a, b wire.MachineMapDestination) int {
		return strings.Compare(a.Kind+":"+a.Address, b.Kind+":"+b.Address)
	})
	report := wire.MachineMapReport{
		Seq: d.mapSeq, IntervalStart: wire.DateOf(start), IntervalEnd: wire.DateOf(at),
		ElapsedMs: elapsed.Milliseconds(), Activity: d.machineMapActivity(at), Traffic: &traffic,
	}
	d.mapReport.Store(&machinesmap.Latest{Report: report, Received: at})
	return report, d.mapLink
}

func (d *Daemon) machineMapActivity(at time.Time) *wire.MachineMapActivity {
	// The ACP registry records calls seen in a turn, including calls that
	// have finished. It cannot supply an active-call count.
	activity := &wire.MachineMapActivity{ObservedAt: wire.DateOf(at)}
	var working, waiting, builds int64
	if d.Store != nil {
		agents := d.Store.LiveAgents()
		for i := range agents {
			a := &agents[i]
			switch Group(a) {
			case "running":
				working++
			case "waiting":
				waiting++
			case "needsAttention":
				if a.State != wire.AgentStateStopped {
					waiting++
				}
			}
		}
		activity.Working, activity.Waiting = &working, &waiting
	}
	d.leaseMu.Lock()
	defer d.leaseMu.Unlock()
	if d.book != nil {
		if build := d.book.Entries["build"]; build != nil {
			for _, lease := range build.Leases {
				if lease.ExpiresAt.Time().After(at) {
					builds++
				}
			}
		}
		activity.BuildLeases = &builds
	}
	return activity
}
