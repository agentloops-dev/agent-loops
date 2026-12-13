package machinesmap

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func TestMachineMapRejectsInvalidReports(t *testing.T) {
	t.Parallel()
	now := time.Now()
	base := wire.MachineMapReport{
		Seq: 1, ElapsedMs: 20000,
		IntervalStart: wire.DateOf(now.Add(-20 * time.Second)), IntervalEnd: wire.DateOf(now),
	}
	cases := map[string]func(*wire.MachineMapReport){
		"oversized report": func(r *wire.MachineMapReport) {
			r.Traffic.Destinations[0].Address = strings.Repeat("x", ReportBytes)
		},
		"unsafe count": func(r *wire.MachineMapReport) {
			r.Traffic.Destinations[0].Calls = new(int64(1 << 53))
		},
		"negative count": func(r *wire.MachineMapReport) {
			r.Traffic.Destinations[0].Calls = new(int64(-1))
		},
		"URL in place of address": func(r *wire.MachineMapReport) {
			r.Traffic.Destinations[0].Address = "https://example.com/private"
		},
		"duplicate name": func(r *wire.MachineMapReport) {
			r.Traffic.Destinations = append(r.Traffic.Destinations, wire.MachineMapDestination{
				Kind: "hostname", Address: "Example.COM.", Calls: new(int64(0)),
			})
		},
		"too many destinations": func(r *wire.MachineMapReport) {
			r.Traffic.Destinations = make([]wire.MachineMapDestination, 33)
		},
		"interrupted interval": func(r *wire.MachineMapReport) {
			r.IntervalStart = wire.DateOf(now.Add(-time.Minute))
		},
		"socket metrics without coverage": func(r *wire.MachineMapReport) {
			r.Traffic.Destinations[0].SocketObserved = new(true)
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			r := base
			r.Traffic = &wire.MachineMapTraffic{
				Calls: wire.MachineMapCoverageComplete, Bytes: wire.MachineMapCoverageUnavailable,
				Sockets: wire.MachineMapCoverageUnavailable, Destinations: []wire.MachineMapDestination{
					{Kind: "hostname", Address: "example.com", Calls: new(int64(0))},
				},
			}
			mutate(&r)
			raw, err := json.Marshal(r)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := Decode(raw, now); err == nil {
				t.Fatalf("accepted %s", name)
			}
		})
	}
}
