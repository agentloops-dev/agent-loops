package controlplane

import (
	"encoding/json"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/machinesmap"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

const (
	mapReportsPerOwner = 256
	mapReportsPerCopy  = 4096
)

// A router serves one organisation. Host IDs are unique there. A row also carries
// its owner so a transfer cannot make the previous owner's report visible.
type ownedMapReport struct {
	owner string
	machinesmap.Latest
}

// latestMapReports is guarded by Router.mu, with the uplink generation.
type latestMapReports struct {
	rows   map[string]ownedMapReport
	owners map[string]int
}

func (c *latestMapReports) delete(host string) {
	if row, ok := c.rows[host]; ok {
		delete(c.rows, host)
		c.owners[row.owner]--
		if c.owners[row.owner] == 0 {
			delete(c.owners, row.owner)
		}
	}
}

func (c *latestMapReports) expire(now time.Time) {
	for host, row := range c.rows {
		if now.Sub(row.Received) >= machinesmap.ExpireAfter {
			c.delete(host)
		}
	}
}

func (c *latestMapReports) replace(host, owner string, report machinesmap.Latest) bool {
	if old, ok := c.rows[host]; !ok || old.owner != owner {
		c.delete(host)
		if len(c.rows) >= mapReportsPerCopy || c.owners[owner] >= mapReportsPerOwner {
			c.expire(report.Received)
		}
		if len(c.rows) >= mapReportsPerCopy || c.owners[owner] >= mapReportsPerOwner {
			return false
		}
		if c.rows == nil {
			c.rows = make(map[string]ownedMapReport)
			c.owners = make(map[string]int)
		}
		c.owners[owner]++
	}
	c.rows[host] = ownedMapReport{owner: owner, Latest: report}
	return true
}

func (s *Service) mapHostOwner(host string) string {
	record := s.records.Host(host)
	if record == nil || record.ControlOnly() || keyExpired(record.Expires, s.now()) {
		return ""
	}
	owner := s.ownerOf(host)
	if person := s.records.Person(owner); s.suspended(owner) || person != nil && person.IsRemoved() {
		return ""
	}
	return owner
}

func (r *Router) acceptMapReport(host string, generation int64, raw json.RawMessage) (wire.MachineMapAccepted, error) {
	methods, ok := r.handler.(*Methods)
	if !ok {
		return wire.MachineMapAccepted{}, fail(notPermitted, "This uplink cannot report Machines map data.")
	}
	now := methods.s.now()
	report, err := machinesmap.Decode(raw, now)
	if err != nil {
		return wire.MachineMapAccepted{}, fail(invalidParams, "Invalid Machines map report.")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	uplink := r.hosts[host]
	owner := methods.s.mapHostOwner(host)
	if owner == "" || uplink == nil || !uplink.local || uplink.gen != generation || !r.states[host].online() {
		return wire.MachineMapAccepted{}, fail(notPermitted, "This uplink cannot report Machines map data.")
	}
	if report.Seq <= uplink.mapSeq || report.IntervalEnd <= uplink.mapEnd && uplink.mapSeq > 0 {
		return wire.MachineMapAccepted{}, nil
	}
	uplink.mapSeq, uplink.mapEnd = report.Seq, report.IntervalEnd
	accepted := r.mapReports.replace(host, owner, machinesmap.Latest{Report: report, Received: now})
	uplink.mapLimited = !accepted
	return wire.MachineMapAccepted{Accepted: accepted}, nil
}

func (s *Service) purgeMapReports(now time.Time) {
	r := s.router
	r.mu.Lock()
	defer r.mu.Unlock()
	r.mapReports.expire(now)
	for host, row := range r.mapReports.rows {
		if s.mapHostOwner(host) != row.owner {
			r.mapReports.delete(host)
		}
	}
}

// localMapRows reads a batch without asking a host or sending a request to a peer.
func (s *Service) localMapRows(owner string, hosts []string, now time.Time) map[string]wire.MachineMapRow {
	r := s.router
	r.mu.Lock()
	defer r.mu.Unlock()
	rows := make(map[string]wire.MachineMapRow, len(hosts))
	for _, host := range hosts {
		uplink := r.hosts[host]
		if uplink == nil || !uplink.local || !r.states[host].online() || s.mapHostOwner(host) != owner {
			continue
		}
		row := wire.MachineMapRow{ID: wire.MachineRef(host), State: "online", ReportState: wire.MachineMapReportStateUnsupported}
		if uplink.mapLimited {
			row.ReportState = wire.MachineMapReportStateCacheLimit
		} else if latest, ok := r.mapReports.rows[host]; ok && latest.owner == owner {
			latest.Apply(&row, now)
			if row.ReportState == wire.MachineMapReportStateExpired {
				r.mapReports.delete(host)
			}
		} else if uplink.mapSeq != 0 {
			row.ReportState = wire.MachineMapReportStateExpired
		} else if record := s.records.Host(host); record != nil && slicesContains(hostCapabilities(*record), wire.CapMachinesMapLocal1) {
			row.ReportState = wire.MachineMapReportStateWaiting
		}
		if uplink.mapSeq != 0 {
			if sample, ok := s.capacityOf(host); ok && !sample.at.Before(uplink.attachedAt) && now.Sub(sample.at) < capacityTrusted {
				row.Capacity, row.LoadPerCore5 = &sample.level, sample.load5
				row.CapacityAt = new(wire.DateOf(sample.at))
				row.CapacityReasons = sample.reasons
			}
		}
		rows[host] = row
	}
	return rows
}
