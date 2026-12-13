package controlplane

import (
	"context"
	"encoding/json"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/machinesmap"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

const mapPageLimit = 25
const mapPeerRead = "machines/mapLatest"
const mapPeerTimeout = 2 * time.Second

func (m *Methods) machinesMap(ctx context.Context, from Caller, params json.RawMessage) (wire.MachineMapPage, error) {
	var query wire.MachineMapQuery
	if len(params) != 0 && json.Unmarshal(params, &query) != nil {
		return wire.MachineMapPage{}, fail(invalidParams, "Invalid Machines map query.")
	}
	owner := m.callerPerson(from)
	if !m.canReadMachinesMap(from, owner) {
		return wire.MachineMapPage{}, fail(notPermitted, "This client cannot read the Machines map.")
	}
	now := m.s.now()
	limit := 20
	if query.Limit != nil {
		limit = int(min(mapPageLimit, max(1, *query.Limit)))
	}
	filters := deref(query.Filters)
	filters.Cursor, filters.Limit = nil, nil
	filter, _ := json.Marshal(filters)
	// Include the caller and copy so a cursor from another connection scope restarts.
	scope := m.s.copyID + ":" + owner + ":" + from.Client + ":" + string(filter)
	scope = machinesmap.Revision(scope, &wire.MachineMapPage{}, nil).Revision
	machineOffset := mapOffset(query.MachineCursor, scope+"m", now)
	clientOffset := mapOffset(query.ClientCursor, scope+"c", now)
	first := machineOffset == 0 && clientOffset == 0
	wantMachines := first || query.MachineCursor != nil
	wantClients := first || query.ClientCursor != nil
	page := wire.MachineMapPage{AsOf: wire.DateOf(now)}
	if first {
		page.Control = &wire.MachineMapControl{ID: m.s.copyID, Name: m.s.cfg.Name, State: "online"}
	}
	var machines, clients int
	if wantMachines {
		facts, err := m.visibleMachineFacts(ctx, from, filters.Project)
		if err != nil {
			return wire.MachineMapPage{}, err
		}
		match := newMachineFilter(filters)
		shown := facts[:0]
		for i := range facts {
			if match.matches(facts[i], "") {
				shown = append(shown, facts[i])
			}
		}
		sortMachines(shown, deref(filters.Sort))
		machines = len(shown)
		machineOffset = min(machineOffset, machines)
		page.Machines = m.mapMachineRows(ctx, owner, shown[machineOffset:min(machines, machineOffset+limit)])
	}
	if wantClients {
		connected := m.mapClients(from)
		clients = len(connected)
		clientOffset = min(clientOffset, clients)
		page.Clients = connected[clientOffset:min(clients, clientOffset+limit)]
	}
	if !m.canReadMachinesMap(from, owner) {
		return wire.MachineMapPage{}, fail(notPermitted, "This client cannot read the Machines map.")
	}
	for {
		page.NextMachineCursor = nextMapCursor(scope+"m", machineOffset+len(page.Machines), machines, now)
		page.NextClientCursor = nextMapCursor(scope+"c", clientOffset+len(page.Clients), clients, now)
		response := machinesmap.Revision(scope, &page, query.IfRevision)
		raw, err := json.Marshal(response)
		if err == nil && len(raw) <= machinesmap.PageBytes {
			return response, nil
		}
		switch {
		case len(page.Machines) > 1:
			page.Machines = page.Machines[:len(page.Machines)-1]
		case len(page.Clients) > 1:
			page.Clients = page.Clients[:len(page.Clients)-1]
		default:
			return wire.MachineMapPage{}, fail(storeUnavailable, "A Machines map row exceeds the page size limit.")
		}
	}
}

func (m *Methods) canReadMachinesMap(from Caller, owner string) bool {
	person := m.records.Person(owner)
	client := m.records.Client(from.Client)
	return from.Client != "" && client != nil && !keyExpired(client.Expires, m.s.now()) && m.s.PersonOf(from.Client) == owner &&
		!m.s.suspended(owner) && (person == nil || !person.IsRemoved())
}

func (m *Methods) mapClients(from Caller) []wire.ClientRecord {
	rows := make([]wire.ClientRecord, 0)
	for _, id := range m.router.Connections() {
		if client := m.records.Client(id); client != nil && m.s.PersonOf(id) == m.callerPerson(from) {
			rows = append(rows, clientOnWire(*client))
		}
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].ID < rows[j].ID })
	return rows
}

func mapOffset(cursor *string, scope string, now time.Time) int {
	if cursor == nil || len(*cursor) > 120 {
		return 0
	}
	key, rest, ok := strings.Cut(*cursor, ".")
	stamp, offset, hasOffset := strings.Cut(rest, ".")
	issued, err := strconv.ParseInt(stamp, 10, 64)
	if !ok || !hasOffset || key != scope || err != nil || issued > now.Unix() || now.Unix()-issued >= 600 {
		return 0
	}
	n, _ := pageOffset(&offset)
	return n
}

func nextMapCursor(scope string, offset, total int, now time.Time) *string {
	if offset >= total {
		return nil
	}
	// Five-minute buckets keep revisions usable across refreshes.
	issued := now.Unix() / 300 * 300
	return new(scope + "." + strconv.FormatInt(issued, 10) + "." + pageCursor(offset))
}

func (m *Methods) mapMachineRows(ctx context.Context, owner string, facts []machineFacts) []wire.MachineMapRow {
	hosts := make([]string, 0, len(facts))
	for i := range facts {
		fact := &facts[i]
		if fact.state == "online" && m.s.mapHostOwner(fact.record.ID) == owner {
			hosts = append(hosts, fact.record.ID)
		}
	}
	reports := m.s.remoteMapRows(ctx, owner, hosts)
	now := m.s.now()
	local := m.s.localMapRows(owner, hosts, now)
	rows := make([]wire.MachineMapRow, 0, len(facts))
	for i := range facts {
		fact := &facts[i]
		id := fact.record.ID
		row := wire.MachineMapRow{ReportState: wire.MachineMapReportStateOffline}
		state, _ := m.router.Described(id)["state"].(string)
		if state == "online" {
			row.ReportState = wire.MachineMapReportStateUnavailable
			report, found := local[id]
			if !found {
				report, found = reports[id]
				refreshMapRow(&report, now)
			}
			if found && m.s.mapHostOwner(id) == owner {
				row = report
			}
		} else if seen := m.router.LastSeen(id); !seen.IsZero() {
			row.LastSeen = new(wire.DateOf(seen))
		}
		row.ID, row.Name, row.State = wire.MachineRef(id), fact.record.Name, state
		rows = append(rows, row)
	}
	return rows
}

// remoteMapRows uses one ask per holder. All asks share the page deadline.
func (s *Service) remoteMapRows(ctx context.Context, owner string, hosts []string) map[string]wire.MachineMapRow {
	rows := make(map[string]wire.MachineMapRow, len(hosts))
	if s.mesh == nil {
		return rows
	}
	ctx, cancel := context.WithTimeout(ctx, mapPeerTimeout)
	defer cancel()
	batches := make(map[*peerLink][]string)
	for _, id := range hosts {
		if link := s.mesh.holderLink(ctx, id); link != nil {
			batches[link] = append(batches[link], id)
		}
	}
	var waits sync.WaitGroup
	var mu sync.Mutex
	for link, ids := range batches {
		waits.Go(func() {
			raw, ok := s.mesh.askPeer(ctx, link, "", mapPeerRead, mapPeerQuery{Owner: owner, Hosts: ids})
			var remote map[string]wire.MachineMapRow
			if !ok || len(raw) > machinesmap.PageBytes || json.Unmarshal(raw, &remote) != nil {
				return
			}
			for _, id := range ids {
				if row, found := remote[id]; found && s.mesh.holderLink(ctx, id) == link {
					mu.Lock()
					rows[id] = row
					mu.Unlock()
				}
			}
		})
	}
	waits.Wait()
	return rows
}

func refreshMapRow(row *wire.MachineMapRow, now time.Time) {
	if row.Report != nil && row.ReceivedAt != nil {
		latest := machinesmap.Latest{Report: *row.Report, Received: row.ReceivedAt.Time()}
		before := row.ReportState
		latest.Apply(row, now)
		if before == wire.MachineMapReportStateStale && row.ReportState == wire.MachineMapReportStateCurrent {
			row.ReportState = before
		}
	}
	if row.CapacityAt != nil && now.Sub(row.CapacityAt.Time()) >= capacityTrusted {
		row.Capacity, row.CapacityAt, row.LoadPerCore5, row.CapacityReasons = nil, nil, nil, nil
	}
}

type mapPeerQuery struct {
	Owner string   `json:"owner"`
	Hosts []string `json:"hosts"`
}

func (s *Service) mapReportsForPeer(raw json.RawMessage) (any, bool) {
	var p mapPeerQuery
	if json.Unmarshal(raw, &p) != nil || p.Owner == "" || len(p.Hosts) == 0 || len(p.Hosts) > mapPageLimit {
		return nil, false
	}
	return s.localMapRows(p.Owner, p.Hosts, s.now()), true
}
