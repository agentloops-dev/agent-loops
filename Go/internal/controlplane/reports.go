package controlplane

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/audit"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/spendreport"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Reports (#1811): usage, cost and time by person, folder, machine and runtime, added up
// here from what each machine sends each hour (usage/rollup). One object per machine and
// UTC hour, under v1/usage/hours/<hour>/<host>.json, kept 7 days; and per machine and UTC
// day, under v1/usage/days/<day>/<host>.json, kept 13 months. A machine sends the whole of a
// period, so a send replaces the one before: only that machine writes its objects.
//
// The person is the machine's owner (#994): each machine is one user's.

const (
	// store-bounds: kind=time series; count=200_000 hours of all machines; size=1MiB a record; age=7d; applied=on write (a larger period is not kept), the hourly sweep deletes the oldest past the count and those past the age
	usageHoursPrefix = "v1/usage/hours/"
	// store-bounds: kind=time series; count=100_000 days of all machines; size=1MiB a record; age=397d; applied=on write (13 calendar months, a larger period is not kept), the hourly sweep deletes the oldest past the count and those past the age
	usageDaysPrefix = "v1/usage/days/"
	usageHoursKept  = 7 * 24 * time.Hour
	usageHourLayout = "2006-01-02T15"
	usageDayLayout  = "2006-01-02"
	// mostRollupRows bounds one period of one machine: folders × runtimes.
	mostRollupRows = 1000
	// mostRollupPeriods bounds one send.
	mostRollupPeriods = 200
)

// storedUsage is one machine's period as the store keeps it.
type storedUsage struct {
	Rows []wire.UsageRollupRow `json:"rows"`
	At   records.Stamp         `json:"at"`
}

func usageKey(prefix, at, host string) string {
	return prefix + at + "/" + strings.ToLower(host) + ".json"
}

// keepRollup is usage/rollup: each period checked, bounded and written over the last.
func (s *Service) keepRollup(ctx context.Context, host string, rollup wire.UsageRollup, now time.Time) error {
	if s.records.Host(host) == nil {
		return fail(noSuchHost, "No machine is called %s.", host)
	}
	if len(rollup.Hours)+len(rollup.Days) > mostRollupPeriods {
		return fail(invalidParams, "Send at most %d hours and days at a time.", mostRollupPeriods)
	}
	if err := s.keepWork(ctx, host, rollup.Work, now); err != nil {
		return err
	}
	type period struct {
		prefix, layout string
		oldest         string
		list           []wire.UsageRollupPeriod
	}
	for _, p := range []period{{usageHoursPrefix, usageHourLayout, now.Add(-usageHoursKept).UTC().Format(usageHourLayout), rollup.Hours}, {usageDaysPrefix, usageDayLayout, usageDayCutoff(now), rollup.Days}} {
		for _, at := range p.list {
			t, err := time.Parse(p.layout, at.At)
			if err != nil {
				return fail(invalidParams, "%q is not a UTC hour or day.", at.At)
			}
			// Too old to keep, or more than a day ahead of this clock: let go.
			if at.At < p.oldest || t.After(now.Add(24*time.Hour)) {
				continue
			}
			if len(at.Rows) > mostRollupRows {
				return fail(invalidParams, "At most %d folders and runtimes in one period.", mostRollupRows)
			}
			data, err := records.Encode(storedUsage{Rows: at.Rows, At: records.At(now)})
			if err != nil {
				return err
			}
			// A period over its largest size is not kept, and the others sent are (#7248).
			if len(data) > usageBytes {
				s.log(fmt.Sprintf("usage: the period %s of machine %s is %d bytes, over %d, and is not kept", at.At, host, len(data), usageBytes))
				continue
			}
			// Only this machine writes its own period.
			if _, err := s.cfg.Store.Put(ctx, usageKey(p.prefix, at.At, host), data, store.Always); err != nil {
				return err
			}
		}
	}
	return nil
}

// sweepUsage deletes hours older than 7 days and days older than 13 months, at most most.
func sweepUsage(ctx context.Context, s store.Store, now time.Time, most int) (int, error) {
	return sweepUsageTo(ctx, s, now, most, usageHoursMost, usageDaysMost)
}

// sweepUsageTo is sweepUsage with at most hours and days kept of all machines.
func sweepUsageTo(ctx context.Context, s store.Store, now time.Time, most, hours, days int) (int, error) {
	n := 0
	for _, p := range []struct {
		prefix string
		oldest string
		most   int
	}{{usageHoursPrefix, now.Add(-usageHoursKept).UTC().Format(usageHourLayout), hours},
		{usageDaysPrefix, usageDayCutoff(now), days}} {
		keys, err := s.List(ctx, p.prefix)
		if err != nil {
			return n, err
		}
		// Keys sort by period: past the most, the oldest go whatever their age (#7248).
		over := len(keys) - p.most
		for i, k := range keys {
			if n >= most {
				return n, nil
			}
			at, _, _ := strings.Cut(strings.TrimPrefix(k.Key, p.prefix), "/")
			if at >= p.oldest && i >= over {
				continue
			}
			if err := s.Delete(ctx, k.Key); err != nil {
				return n, err
			}
			n++
		}
	}
	return n, nil
}

func usageDayCutoff(now time.Time) string {
	return now.UTC().AddDate(0, -13, 0).Format(usageDayLayout)
}

// reportSpan is a range's unit and its first period.
func reportSpan(r wire.ReportRange, now time.Time) (prefix, first string, ok bool) {
	first, hours, ok := spendreport.Span(r, now)
	if !ok {
		return "", "", false
	}
	if hours {
		return usageHoursPrefix, first, true
	}
	return usageDaysPrefix, first, true
}

// report is the range's rows, oldest first, of the people keep says (reports_scope.go), with
// the seat prices spread over them (#5524).
func (s *Service) report(ctx context.Context, r wire.ReportRange, keep func(person string) bool, seats map[string]float64, now time.Time) ([]wire.ReportRow, error) {
	prefix, first, ok := reportSpan(r, now)
	if !ok {
		return nil, fail(invalidParams, "Say a range: day, week, month or threeMonths.")
	}
	rows, err := s.reportFrom(ctx, prefix, first, keep)
	if err != nil {
		return nil, err
	}
	return s.withSeats(ctx, rows, prefix, first, keep, seats, now)
}

// monthSpentUSD is what the people keep says spent this calendar month, UTC, in US
// dollars, seats too (#5524): the budget's figure, so the page need not ask for the month's
// rows (#2057).
func (s *Service) monthSpentUSD(ctx context.Context, keep func(person string) bool, seats map[string]float64, now time.Time) (float64, error) {
	first := now.UTC().Format("2006-01") + "-01"
	rows, err := s.reportFrom(ctx, usageDaysPrefix, first, keep)
	if err != nil {
		return 0, err
	}
	if rows, err = s.withSeats(ctx, rows, usageDaysPrefix, first, keep, seats, now); err != nil {
		return 0, err
	}
	spent := 0.0
	for i := range rows {
		row := &rows[i]
		spent += row.Cost["USD"]
	}
	return spent, nil
}

// reportFrom is the rows under prefix from the period first on, oldest first.
func (s *Service) reportFrom(ctx context.Context, prefix, first string, keep func(person string) bool) ([]wire.ReportRow, error) {
	return s.reportBetween(ctx, prefix, first, "", keep)
}

// reportBetween reads periods from first up to, but excluding, end. An empty end is open.
func (s *Service) reportBetween(ctx context.Context, prefix, first, end string, keep func(person string) bool) ([]wire.ReportRow, error) {
	keys, err := s.cfg.Store.List(ctx, prefix)
	if err != nil {
		return nil, fail(storeUnavailable, "The reports could not be read: %v", err)
	}
	// The keys of the range and the people kept, then their objects, read once each.
	read, meta := s.reportKeys(keys, prefix, first, end, keep)
	objects, err := s.storeReads.read(ctx, s.cfg.Store, prefix, keys, read)
	if err != nil {
		return nil, fail(storeUnavailable, "The reports could not be read: %v", err)
	}
	projectOf := s.reportProjects(ctx)
	out := []wire.ReportRow{}
	for i, data := range objects {
		if data == nil {
			continue
		}
		var stored storedUsage
		if json.Unmarshal(data, &stored) != nil {
			continue
		}
		out = s.appendReportRows(out, stored, &meta[i], projectOf[strings.ToLower(meta[i].host.ID)])
	}
	sortReportRows(out)
	return out, nil
}

// reportWanted is what a report object's key says: its period, its machine and the
// machine's person.
type reportWanted struct {
	at     string
	person string
	host   records.MachineRecord
}

// reportKeys is the keys under prefix from the period first on whose people keep says, and
// what each says.
func (s *Service) reportKeys(keys []store.Key, prefix, first, end string, keep func(person string) bool) ([]store.Key, []reportWanted) {
	hosts := map[string]records.MachineRecord{}
	hostsList := s.records.Hosts()
	for i := range hostsList {
		h := &hostsList[i]
		hosts[strings.ToLower(h.ID)] = *h
	}
	var read []store.Key
	var meta []reportWanted
	for _, k := range keys {
		at, file, _ := strings.Cut(strings.TrimPrefix(k.Key, prefix), "/")
		if at < first || end != "" && at >= end {
			continue
		}
		// A machine's compute spend (#5525) is its own object, of the same machine.
		hostKey, _, _ := strings.Cut(strings.TrimSuffix(file, ".json"), computeSuffix)
		host, known := hosts[hostKey]
		if !known {
			// A machine removed since: its person is not known, so only an admin sees it.
			host = records.MachineRecord{ID: strings.ToUpper(hostKey), Name: strings.ToUpper(hostKey)}
		}
		person := ""
		if known {
			person = s.ownerOf(host.ID)
		}
		if !keep(person) {
			continue
		}
		read = append(read, k)
		meta = append(meta, reportWanted{at: at, person: person, host: host})
	}
	return read, meta
}

// appendReportRows adds to out a report row for each row of one stored object, with what its
// key says; projects is its machine's folders' projects.
func (s *Service) appendReportRows(out []wire.ReportRow, stored storedUsage, w *reportWanted, projects map[string]*records.Project) []wire.ReportRow {
	at, person, host := w.at, w.person, w.host
	// As the audit names them (actorFor).
	name := s.personName(person)
	if person != "" && person == s.localOwner() {
		name = audit.LocalOwnerName
	}
	for i := range stored.Rows {
		row := &stored.Rows[i]
		cost := row.Cost
		if cost == nil {
			cost = map[string]float64{}
		}
		out = append(out, wire.ReportRow{At: at, Person: person, PersonName: name, Host: wire.MachineRef(host.ID),
			HostName: host.Name, Folder: row.Folder, Runtime: row.Runtime, Cost: cost,
			InputTokens: row.InputTokens, OutputTokens: row.OutputTokens, ThoughtTokens: row.ThoughtTokens,
			CachedReadTokens: row.CachedReadTokens, CachedWriteTokens: row.CachedWriteTokens, Turns: row.Turns,
			UnpricedTurns: row.UnpricedTurns, WorkingSeconds: row.WorkingSeconds, WaitingSeconds: row.WaitingSeconds,
			Workflow: row.Workflow, Counts: row.Counts, Charge: row.Charge, EstimatedCost: row.EstimatedCost,
			EstimatedTurns: row.EstimatedTurns, LimitTokens: row.LimitTokens})
		report := &out[len(out)-1]
		if row.Charge == nil {
			if p := projects[row.Folder]; p != nil {
				report.Project, report.ProjectName = &p.ID, &p.Name
			}
		} else if row.Charge.Project != "" {
			report.Project = &row.Charge.Project
			if p := s.records.Project(row.Charge.Project); p != nil {
				report.ProjectName = &p.Name
			}
		}
	}
	return out
}

// sortReportRows puts the rows in order: by period, machine, folder and runtime, keeping the
// order of rows equal in all of them.
func sortReportRows(out []wire.ReportRow) {
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.At != b.At {
			return a.At < b.At
		}
		if a.HostName != b.HostName {
			return a.HostName < b.HostName
		}
		if a.Folder != b.Folder {
			return a.Folder < b.Folder
		}
		return a.Runtime < b.Runtime
	})
}

// reportProjects is each machine's folders' projects, by machine and folder name, as the
// machines last reported them (projects/joined, #2670): a report row names its folder by
// its name. Two folders of one name on one machine in different projects name neither.
// Nothing when the store cannot say: the rows still add up, in no project.
func (s *Service) reportProjects(ctx context.Context) map[string]map[string]*records.Project {
	joined, err := s.joinedFolders(ctx)
	if err != nil {
		return nil
	}
	out := map[string]map[string]*records.Project{}
	for host, folders := range joined {
		ids := map[string]string{}
		for _, f := range folders {
			if id, seen := ids[f.Name]; !seen {
				ids[f.Name] = f.Project
			} else if id != f.Project {
				ids[f.Name] = ""
			}
		}
		names := map[string]*records.Project{}
		for name, id := range ids {
			if p := s.records.Project(id); id != "" && p != nil {
				names[name] = p
			}
		}
		out[strings.ToLower(host)] = names
	}
	return out
}

// reportMethod answers reports/usage, reports/export, reports/value (#2351), reports/nodes
// (#3118), reports/changes (#6350) and reports/statement (#5526) for a scope (#1804), and the scopes and their policy. With no scope, a member sees
// their own machines and an admin every person's.
func (m *Methods) reportMethod(ctx context.Context, method string, params json.RawMessage, from Caller) (any, error) {
	user := m.s.actorFor(from.Client).User
	switch method {
	case "reports/scopes":
		return m.s.reportScopes(ctx, user)
	case "reports/costCentres", "reports/setCostCentres":
		return m.costCentresMethod(ctx, method, params, user)
	case "reports/views", "reports/saveView", "reports/deleteView":
		return m.viewMethod(ctx, method, params, user)
	case "reports/policy", "reports/setPolicy":
		if !m.s.isAdmin(user) {
			return nil, fail(notPermitted, "Only an admin can see or change the report policy.")
		}
		if method == "reports/policy" {
			return m.s.reportPolicy(ctx)
		}
		policy, err := require[wire.ReportPolicy](params, "ReportPolicy")
		if err != nil {
			return nil, err
		}
		return m.s.setReportPolicy(ctx, policy)
	case wire.CallReportsSendStoreSizes.Name:
		request, err := require[wire.ClientStoreSizes](params, "ClientStoreSizes")
		if err != nil {
			return nil, err
		}
		return wire.Empty{}, m.s.sendStoreSizes(ctx, user, request, time.Now())
	case wire.CallReportsStoreSizes.Name:
		request, err := require[wire.StoreSizesQuery](params, "StoreSizesQuery")
		if err != nil {
			return nil, err
		}
		return m.s.storeSizes(ctx, request, user)
	case wire.CallReportsOutput.Name:
		request, err := require[wire.OutputQuery](params, "OutputQuery")
		if err != nil {
			return nil, err
		}
		return m.s.outputReport(ctx, request, user, time.Now())
	case "reports/changes":
		request, err := require[wire.ReportChangesQuery](params, "ReportChangesQuery")
		if err != nil {
			return nil, err
		}
		return m.s.changesReport(ctx, request, user)
	case "reports/statement":
		request, err := require[wire.ReportStatementQuery](params, "ReportStatementQuery")
		if err != nil {
			return nil, err
		}
		return m.s.statementReport(ctx, request, user, time.Now())
	case "reports/nodes":
		request, err := require[wire.ReportNodesQuery](params, "ReportNodesQuery")
		if err != nil {
			return nil, err
		}
		return m.s.nodesReport(ctx, &request, user)
	}
	request, err := require[wire.ReportQuery](params, "ReportQuery")
	if err != nil {
		return nil, err
	}
	if method == "reports/value" {
		return m.s.valueReport(ctx, request.Range, request.Scope, user, time.Now())
	}
	report, err := m.s.scopedReport(ctx, request.Range, request.Scope, user)
	if err != nil {
		return nil, err
	}
	if method == "reports/usage" {
		return report, nil
	}
	rows := report.Rows
	format := wire.ReportFormatCsv
	if request.Format != nil {
		format = *request.Format
	}
	switch format {
	case wire.ReportFormatCsv:
		return wire.ReportExport{Text: reportCSV(rows), Count: int64(len(rows)), Format: format}, nil
	case wire.ReportFormatJsonl:
		var b bytes.Buffer
		for i := range rows {
			r := &rows[i]
			line, err := json.Marshal(*r)
			if err != nil {
				continue
			}
			b.Write(line)
			b.WriteByte('\n')
		}
		return wire.ReportExport{Text: b.String(), Count: int64(len(rows)), Format: format}, nil
	}
	return nil, fail(invalidParams, "Export as csv or jsonl.")
}

// reportCSV is the rows as CSV, with a cost column for each currency that any row has.
func reportCSV(rows []wire.ReportRow) string {
	currencies := map[string]bool{}
	for j := range rows {
		r := &rows[j]
		for c := range r.Cost {
			currencies[c] = true
		}
	}
	codes := make([]string, 0, len(currencies))
	for c := range currencies {
		codes = append(codes, c)
	}
	sort.Strings(codes)
	header := make([]string, 0, 9+3*len(codes)+24)
	header = append(header, "at", "person", "personName", "host", "hostName", "folder", "project", "projectName", "runtime")
	for _, c := range codes {
		header = append(header, "cost"+c)
	}
	header = append(header, "inputTokens", "outputTokens", "thoughtTokens", "cachedReadTokens",
		"cachedWriteTokens", "turns", "unpricedTurns", "workingSeconds", "waitingSeconds",
		"workflow", "sessions", "failedSessions", "prsOpened", "prsMerged", "prsReverted", "mergeSeconds", "waits",
		"workflowRuns", "workflowFailures", "estimatedTurns")
	// The estimated and seat parts of each cost column (#5524), after the columns before them.
	for _, c := range codes {
		header = append(header, "estimatedCost"+c, "seatCost"+c)
	}
	header = append(header, "chargeMethod", "workNode", "epic", "feature")
	var b bytes.Buffer
	w := csv.NewWriter(&b)
	// A csv.Writer to a bytes.Buffer does not fail.
	_ = w.Write(header)
	i := func(n int64) string { return strconv.FormatInt(n, 10) }
	f := func(n float64) string { return strconv.FormatFloat(n, 'f', -1, 64) }
	for j := range rows {
		r := &rows[j]
		project, projectName := "", ""
		if r.Project != nil {
			project = *r.Project
		}
		if r.ProjectName != nil {
			projectName = *r.ProjectName
		}
		line := []string{r.At, r.Person, r.PersonName, string(r.Host), r.HostName, r.Folder, project, projectName, r.Runtime}
		for _, c := range codes {
			line = append(line, f(r.Cost[c]))
		}
		line = append(line, i(r.InputTokens), i(r.OutputTokens), i(r.ThoughtTokens), i(r.CachedReadTokens),
			i(r.CachedWriteTokens), i(r.Turns), i(r.UnpricedTurns), f(r.WorkingSeconds), f(r.WaitingSeconds))
		// What the agents did (#2019), blank from a machine before it.
		workflow := ""
		if r.Workflow != nil {
			workflow = *r.Workflow
		}
		line = append(line, workflow)
		if c := r.Counts; c != nil {
			line = append(line, i(c.Sessions), i(c.FailedSessions), i(c.PrsOpened), i(c.PrsMerged), i(c.PrsReverted),
				f(c.MergeSeconds), i(c.Waits), i(c.WorkflowRuns), i(c.WorkflowFailures))
		} else {
			line = append(line, "", "", "", "", "", "", "", "", "")
		}
		estimated := int64(0)
		if r.EstimatedTurns != nil {
			estimated = *r.EstimatedTurns
		}
		line = append(line, i(estimated))
		for _, c := range codes {
			line = append(line, f(r.EstimatedCost[c]), f(r.SeatCost[c]))
		}
		line = append(line, csvChargeFields(r.Charge)...)
		// A csv.Writer to a bytes.Buffer does not fail.
		_ = w.Write(line)
	}
	w.Flush()
	return b.String()
}

// csvChargeFields keeps the charge columns blank for older usage rows.
func csvChargeFields(charge *wire.ChargeWork) []string {
	fields := make([]string, 4)
	if charge == nil {
		return fields
	}
	fields[0] = string(charge.Method)
	if charge.Node != nil {
		fields[1] = charge.Node.Ref
	}
	if charge.Epic != nil {
		fields[2] = *charge.Epic
	}
	if charge.Feature != nil {
		fields[3] = *charge.Feature
	}
	return fields
}
