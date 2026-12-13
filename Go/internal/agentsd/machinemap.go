package agentsd

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/machinesmap"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

type localMachineMap struct {
	mapReport atomic.Pointer[machinesmap.Latest]

	mapMu      sync.Mutex
	mapLink    askControl
	mapStart   time.Time
	mapSeq     int64
	mapTraffic mapTrafficWindow
}

func (d *Daemon) registerMachineMap() {
	On(d, wire.CallMachineMap, d.readLocalMachineMap)
}

// The direct path is for an authenticated local window of the machine's owner.
func (d *Daemon) readLocalMachineMap(_ context.Context, c *Client, q wire.MachineMapQuery) (wire.MachineMapPage, error) {
	conn, ok := c.conn.(*sockConn)
	if !ok || !conn.local || c.Role != RoleControl {
		return wire.MachineMapPage{}, &Error{Code: CodeNotPermitted, Message: "The Machines map requires an authorized local window."}
	}
	d.localMu.Lock()
	client := d.localConns[conn]
	_, allowed := d.localClients[strings.ToUpper(client)]
	d.localMu.Unlock()
	if client == "" || !allowed || d.suspension() != nil {
		return wire.MachineMapPage{}, &Error{Code: CodeNotPermitted, Message: "The Machines map requires an authorized local window."}
	}
	now := time.Now()
	id, name := d.ownHostID(), d.ownName()
	page := wire.MachineMapPage{AsOf: wire.DateOf(now)}
	if id != "" && d.localMapMatches(q.Filters, id, name) {
		row := wire.MachineMapRow{ID: wire.MachineRef(id), Name: name, State: "online", ReportState: wire.MachineMapReportStateWaiting}
		if latest := d.mapReport.Load(); latest != nil {
			latest.Apply(&row, now)
		}
		d.capMu.Lock()
		if d.capSampled && now.Sub(d.capSampleAt) < machinesmap.ExpireAfter {
			row.Capacity = new(d.capLevel)
			row.LoadPerCore5 = new(d.capSample.load5)
			row.CapacityAt = new(wire.DateOf(d.capSampleAt))
			row.CapacityReasons = capacityReasons(d.capSignals)
		}
		d.capMu.Unlock()
		page.Machines = []wire.MachineMapRow{row}
	}
	return machinesmap.Revision("local:"+id+":"+client, &page, q.IfRevision), nil
}

func (d *Daemon) localMapMatches(f *wire.MachineListQuery, id, name string) bool {
	if f == nil {
		return true
	}
	if f.Project != nil && len(d.projectFolders(*f.Project)) == 0 || f.State != nil && *f.State != "online" {
		return false
	}
	// The direct path has no control-plane inventory metadata. Let the plane answer
	// filters that need it.
	if f.Group != nil || f.Environment != nil || f.Provider != nil || f.Os != nil || f.Arch != nil || f.Version != nil || len(f.Labels) != 0 {
		return false
	}
	if f.Query == nil {
		return true
	}
	query := strings.ToLower(strings.TrimSpace(*f.Query))
	return strings.Contains(strings.ToLower(id), query) || strings.Contains(strings.ToLower(name), query)
}
