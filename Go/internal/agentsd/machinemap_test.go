package agentsd

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/machinesmap"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func TestMachineMapDirectLocalRead(t *testing.T) {
	t.Parallel()
	d, _ := start(t, t.TempDir())
	must(t, (&controllink.Membership{Host: "mac", Name: "Test Mac"}).Save(d.Store.Loc.Root))
	w, listed := newWindow(t)
	d.SetLocalClients(wire.MachineClients{Clients: []wire.MachineClient{listed}})
	now := time.Now()
	d.mapReport.Store(&machinesmap.Latest{Received: now, Report: wire.MachineMapReport{
		Seq: 1, IntervalStart: wire.DateOf(now.Add(-20 * time.Second)), IntervalEnd: wire.DateOf(now), ElapsedMs: 20000,
		Activity: &wire.MachineMapActivity{ObservedAt: wire.DateOf(now), Working: new(int64(0))},
	}})
	c, r, reply := prove(t, serveLocal(t, d, RoleWindow), w)
	if reply.OK == nil {
		t.Fatalf("the paired window was refused: %+v", reply)
	}
	must(t, c.SetDeadline(now.Add(5*time.Second)))
	must(t, errOnly(c.Write([]byte(`{"jsonrpc":"2.0","id":7,"method":"machine/map","params":{}}`+"\n"))))
	for {
		line, err := r.ReadString('\n')
		must(t, err)
		var answer struct {
			ID     int
			Result wire.MachineMapPage
		}
		must(t, json.Unmarshal([]byte(line), &answer))
		if answer.ID != 7 {
			continue
		}
		rows := answer.Result.Machines
		if len(rows) != 1 || rows[0].ID != "mac" || rows[0].ReportState != wire.MachineMapReportStateCurrent ||
			rows[0].Report == nil || rows[0].Report.Activity.Working == nil {
			t.Fatalf("unexpected local map: %+v", answer.Result)
		}
		break
	}
}
