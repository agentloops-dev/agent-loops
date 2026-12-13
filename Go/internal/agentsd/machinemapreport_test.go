package agentsd

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/machinesmap"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func TestMachineMapReportWindows(t *testing.T) {
	t.Parallel()
	d := Daemon{userSuspendState: userSuspendState{suspendRead: true}}
	d.joinedControl.Store(true)
	start := time.Now()
	d.completeMachineMap(start)
	if !d.mapStart.IsZero() {
		t.Fatal("started a window while disconnected")
	}
	d.SetMachineMapLink(func(context.Context, string, any) (json.RawMessage, error) { return nil, nil })
	d.completeMachineMap(start)
	for i := range 34 {
		d.recordMapCall(wire.MachineMapDestination{Kind: "hostname", Address: fmt.Sprintf("peer%d.example", i)})
	}
	end := start.Add(mapWindow)
	report, ask := d.completeMachineMap(end)
	if ask == nil || report.Seq != 1 || report.ElapsedMs != 20000 {
		t.Fatalf("unexpected completed window: %+v", report)
	}
	traffic := report.Traffic
	if len(traffic.Destinations) != 32 || traffic.Other == nil || *traffic.Other.Calls != 2 ||
		!traffic.Truncated || traffic.Bytes != wire.MachineMapCoverageUnavailable || traffic.Sockets != wire.MachineMapCoverageUnavailable {
		t.Fatalf("unexpected coverage or overflow: %+v", traffic)
	}
	raw, err := json.Marshal(report)
	must(t, err)
	_, err = machinesmap.Decode(raw, end)
	must(t, err)

	d.recordMapCall(wire.MachineMapDestination{Kind: "hostname", Address: "before-sleep.example"})
	late := end.Add(2 * mapWindow)
	if _, ask := d.completeMachineMap(late); ask != nil || d.mapReport.Load() != nil {
		t.Fatal("published an interrupted window")
	}
	report, _ = d.completeMachineMap(late.Add(mapWindow))
	if report.Seq != 2 || report.Traffic.Calls != wire.MachineMapCoverageComplete || len(report.Traffic.Destinations) != 0 {
		t.Fatalf("expected an empty measured window: %+v", report)
	}
	d.SetMachineMapLink(nil)
	if d.mapReport.Load() != nil {
		t.Fatal("kept report after disconnect")
	}
}

func TestMachineMapTransportCountsRedirectAndPooledCalls(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "http://second.example/final?private=query", http.StatusFound)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	var dialer net.Dialer
	base := &http.Transport{DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
		return dialer.DialContext(ctx, network, srv.Listener.Addr().String())
	}}
	defer base.CloseIdleConnections()
	d := Daemon{userSuspendState: userSuspendState{suspendRead: true}}
	start := time.Now()
	d.completeMachineMap(start)
	client := &http.Client{Transport: mapCallTransport{base: base, record: d.recordMapCall}}
	for _, path := range []string{"/redirect", "/final"} {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://User:Secret@FIRST.example"+path, nil)
		must(t, err)
		resp, err := client.Do(req)
		must(t, err)
		_, err = io.Copy(io.Discard, resp.Body)
		must(t, err)
		must(t, resp.Body.Close())
	}
	report, _ := d.completeMachineMap(start.Add(mapWindow))
	rows := report.Traffic.Destinations
	if len(rows) != 2 || rows[0].Address != "first.example" || *rows[0].Calls != 2 ||
		rows[1].Address != "second.example" || *rows[1].Calls != 1 {
		t.Fatalf("unexpected destinations: %+v", rows)
	}
}

func TestMachineMapActivityCountsLocalState(t *testing.T) {
	t.Parallel()
	s, err := store.Open(t.TempDir())
	must(t, err)
	at := time.Now()
	d := Daemon{Store: s}
	d.book = &leaseBook{Entries: make(map[wire.ResourceName]*leaseEntry)}
	empty := d.machineMapActivity(at)
	if empty.Working == nil || *empty.Working != 0 || empty.Waiting == nil || *empty.Waiting != 0 ||
		empty.BuildLeases == nil || *empty.BuildLeases != 0 || empty.ActiveTools != nil {
		t.Fatalf("unexpected gauges on an idle daemon: %+v", empty)
	}
	for i, state := range []wire.AgentState{wire.AgentStateRunning, wire.AgentStateWaitingOnUser, wire.AgentStateQueued} {
		must(t, s.Save(wire.Agent{ID: wire.UUID(fmt.Sprintf("10000000-0000-4000-8000-%012d", i)), State: state}))
	}
	d.book.Entries["build"] = &leaseEntry{Leases: []wire.Lease{
		{ExpiresAt: wire.DateOf(at.Add(time.Minute))},
		{ExpiresAt: wire.DateOf(at.Add(-time.Minute))},
	}, Line: []waiter{{}}}
	activity := d.machineMapActivity(at)
	if *activity.Working != 1 || *activity.Waiting != 2 || *activity.BuildLeases != 1 || activity.ActiveTools != nil {
		t.Fatalf("unexpected workload gauges: %+v", activity)
	}
}
