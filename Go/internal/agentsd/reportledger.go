package agentsd

import (
	"context"
	"log"
	"maps"
	"path/filepath"
	"slices"
	"sort"

	"sync"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/boundmap"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Reports use UTC hours and days so machines in different time zones add up.
// The machine keeps hourly totals for 7 days and daily totals for 13 months.
// Each send replaces the whole of a period on the control plane (#1811).

// The hours are kept in memory and saved at most every reportSaveAfter, after a send and
// at shutdown, not on each usage update under costMu and timeMu (#2052).

const (
	reportHoursKept = 7 * 24
	reportDaysKept  = 400
	reportDayRows   = 200
	reportEvery     = time.Hour
	reportPatience  = 30 * time.Second
	// reportMostHours bounds one send: a host offline for a week sends its hours in turns.
	reportMostHours = 48
	reportSaveAfter = 30 * time.Second
)

type reportFile struct {
	Days       map[string]map[string]wire.UsageRollupRow `json:"days,omitempty"`
	UnsentDays map[string]int64                          `json:"unsentDays,omitempty"`
	// Hours is each UTC hour's rows, by reportKey.
	Hours map[string]map[string]wire.UsageRollupRow `json:"hours"`
	// Unsent is the hours that changed since the control plane last took them, each with
	// the change it was last at.
	Unsent map[string]int64 `json:"unsent,omitempty"`
	Seq    int64            `json:"seq,omitempty"`
	// EventsSeen is the last event log position counted into the hours (#2019).
	EventsSeen int64 `json:"eventsSeen,omitempty"`
}

type reportBook struct {
	reportMu   sync.Mutex
	report     *reportFile
	reportTick sync.Once
	// reportSave is the save to come of hours changed since the last one; nil when the
	// file holds them all.
	reportSave *time.Timer
	// reportClosed is set at shutdown: from then on a change is saved at once.
	reportClosed bool
	// reportSending keeps one send at a time.
	reportSending sync.Mutex
}

func (d *Daemon) reportPath() string { return filepath.Join(d.Store.Loc.Root, "report-hours.json") }

func utcHour(t time.Time) string { return t.UTC().Format("2006-01-02T15") }

// reportKey is a row's key: its folder, runtime and, for a workflow's agents, the workflow
// (#2019), and for an org account's turns its route (#999). The rows before keep their keys.
func reportKey(folder, runtime, workflow, route string) string {
	k := folder + "\t" + runtime
	if workflow != "" {
		k += "\t" + workflow
	}
	if route != "" {
		k += "\troute:" + route
	}
	return k
}

// routeTokensToday is an org account's tokens on this host since the start of today, as the
// runtime reported them: the limit tokens of its runtime's rows for its route, in the
// UTC hours since local midnight.
func (d *Daemon) routeTokensToday(runtime, route string, at time.Time) int64 {
	y, m, day := at.Date()
	since := utcHour(time.Date(y, m, day, 0, 0, 0, 0, at.Location()))
	d.reportMu.Lock()
	defer d.reportMu.Unlock()
	var sum int64
	for hour, rows := range d.reportLocked().Hours {
		if hour < since {
			continue
		}
		for _, row := range rows { //nolint:gocritic // rangeValCopy: a map value cannot be read by pointer
			if row.Runtime == runtime && row.Route != nil && *row.Route == route && row.LimitTokens != nil {
				sum += *row.LimitTokens
			}
		}
	}
	return sum
}

// reportRoute is the org route of an agent's account (#999), or "".
func reportRoute(a *wire.Agent) string {
	if a == nil {
		return ""
	}
	return orgRouteOf(a.AccountID)
}

// reportWorkflow is the workflow that started an agent, or "".
func reportWorkflow(a *wire.Agent) string {
	if a == nil || a.StartedByWorkflow == nil {
		return ""
	}
	return *a.StartedByWorkflow
}

// reportFolder is an agent's folder as the reports name it: its folder's name.
func reportFolder(a *wire.Agent) string {
	if a == nil {
		return ""
	}
	f := folderPath(a)
	if f == "" || f == "/" {
		return ""
	}
	return filepath.Base(f)
}

// reportProject is the project of an agent's folder now, or "" (#9460): a row keeps the
// project its folder was in when the row was added, as a charge does.
func reportProject(a *wire.Agent) string {
	if a == nil {
		return ""
	}
	return projectOfFolder(folderPath(a))
}

// rowForProject is add with the project it is for, when it has one.
func rowForProject(add wire.UsageRollupRow, project string) wire.UsageRollupRow { //nolint:gocritic // hugeParam: the body changes its own copy
	if project != "" {
		add.Project = &project
	}
	return add
}

func (d *Daemon) reportLocked() *reportFile {
	if d.report == nil {
		d.report = &reportFile{}
		readStore(d.reportPath(), d.report, "the reports start again from now")
		if d.report.Hours == nil {
			d.report.Hours = map[string]map[string]wire.UsageRollupRow{}
		}
		if d.report.Unsent == nil {
			d.report.Unsent = map[string]int64{}
		}
		boundReport(d.report)
		if d.report.UnsentDays == nil {
			d.report.UnsentDays = map[string]int64{}
		}
		if d.report.Days == nil {
			d.report.Days = map[string]map[string]wire.UsageRollupRow{}
			// Older files have only hours. Rebuild whole days, so a retry cannot
			// replace a full day on the control plane with a partial one.
			oldest := utcHour(time.Now().Add(-8 * 24 * time.Hour))[:10]
			for _, hour := range slices.Sorted(maps.Keys(d.report.Hours)) {
				if len(hour) != len("2006-01-02T15") {
					continue
				}
				day := hour[:10]
				if day <= oldest {
					continue
				}
				list := rows(d.report.Hours[hour])
				for i := range list {
					row := &list[i]
					addReportDay(d.report, day, row.Folder, row.Runtime, deref(row.Workflow), deref(row.Route), row)
				}
				if seq := d.report.Unsent[hour]; seq > d.report.UnsentDays[day] {
					d.report.UnsentDays[day] = seq
				}
			}
		}
		pruneReport(d.report, time.Now())
	}
	return d.report
}

func addRollupRow(r *wire.UsageRollupRow, o *wire.UsageRollupRow) {
	if r.Cost == nil {
		r.Cost = map[string]float64{}
	}
	for c, v := range o.Cost {
		boundmap.AddMoney(r.Cost, c, v)
	}
	r.InputTokens += o.InputTokens
	r.OutputTokens += o.OutputTokens
	// The tokens a limit counts (#998, FR-017), so the control plane adds what a machine does.
	if o.LimitTokens != nil {
		n := *o.LimitTokens
		if r.LimitTokens != nil {
			n += *r.LimitTokens
		}
		r.LimitTokens = &n
	}
	r.ThoughtTokens += o.ThoughtTokens
	r.CachedReadTokens += o.CachedReadTokens
	r.CachedWriteTokens += o.CachedWriteTokens
	r.Turns += o.Turns
	r.UnpricedTurns += o.UnpricedTurns
	r.EstimatedCost = addEstimated(r.EstimatedCost, o.EstimatedCost)
	r.EstimatedTurns = addCount(r.EstimatedTurns, o.EstimatedTurns)
	r.WorkingSeconds += o.WorkingSeconds
	r.WaitingSeconds += o.WaitingSeconds
	r.ToolSeconds = addSeconds(r.ToolSeconds, o.ToolSeconds)
	r.OthersSeconds = addSeconds(r.OthersSeconds, o.OthersSeconds)
	if o.Counts != nil {
		if r.Counts == nil {
			r.Counts = &wire.ReportCounts{}
		}
		addCounts(r.Counts, o.Counts)
	}
}

// pruneReport keeps the newest reportHoursKept hours, and only unsent hours still kept.
func pruneReport(r *reportFile, now time.Time) {
	oldest := utcHour(now.Add(-reportHoursKept * time.Hour))
	// A clock that was set ahead leaves hours that are never old.
	keepSince(r.Hours, oldest, reportHoursKept+1, utcHour(now))
	for h := range r.Unsent {
		if _, ok := r.Hours[h]; !ok {
			delete(r.Unsent, h)
		}
	}
	day := utcHour(now)[:10]
	keepSince(r.Days, reportDayCutoff(now), reportDaysKept, day)
	for k := range r.UnsentDays {
		if _, ok := r.Days[k]; !ok {
			delete(r.UnsentDays, k)
		}
	}
}

// addReport adds to an agent's folder and runtime in the UTC hour at holds.
func (d *Daemon) addReport(a *wire.Agent, runtime string, at time.Time, add wire.UsageRollupRow) { //nolint:gocritic // hugeParam: callers pass values that have no address
	d.reportMu.Lock()
	defer d.reportMu.Unlock()
	d.addReportLocked(reportFolder(a), runtime, reportWorkflow(a), reportRoute(a), utcHour(at), rowForProject(add, reportProject(a)))
	d.reportChangedLocked()
}

func (d *Daemon) addReportLocked(folder, runtime, workflow, route, hour string, add wire.UsageRollupRow) { //nolint:gocritic // hugeParam: the body takes the address of its own copy
	r := d.reportLocked()
	if r.Hours[hour] == nil {
		r.Hours[hour] = map[string]wire.UsageRollupRow{}
	}
	addReportRow(r.Hours[hour], folder, runtime, workflow, route, &add)
	r.Seq++
	r.Unsent[hour] = r.Seq
	day := hour[:10]
	addReportDay(r, day, folder, runtime, workflow, route, &add)
	r.UnsentDays[day] = r.Seq
}

// reportChangedLocked saves the hours within reportSaveAfter, or at once after shutdown.
func (d *Daemon) reportChangedLocked() {
	if d.reportClosed {
		d.saveReportLocked(time.Now())
		return
	}
	if d.reportSave == nil {
		d.reportSave = time.AfterFunc(reportSaveAfter, d.jobFunc("reportledger timer", d.flushReport))
	}
}

// flushReport saves the hours if any changed since the last save.
func (d *Daemon) flushReport() {
	d.reportMu.Lock()
	defer d.reportMu.Unlock()
	if d.reportSave != nil {
		d.saveReportLocked(time.Now())
	}
}

// closeReport saves what is unsaved at shutdown.
func (d *Daemon) closeReport() {
	d.lineageSettle(2 * time.Second)
	d.flushReport()
	d.reportMu.Lock()
	d.reportClosed = true
	d.reportMu.Unlock()
}

func (d *Daemon) saveReportLocked(now time.Time) {
	if d.reportSave != nil {
		d.reportSave.Stop()
		d.reportSave = nil
	}
	r := d.reportLocked()
	pruneReport(r, now)
	// store-bounds: kind=time series; count=569; size=4MiB a period; age=397d; applied=write (13 calendar months for days, 7 days for hours, excess rows go to "other")
	if err := writeStore(d.reportPath(), r); err != nil {
		log.Printf("report-hours.json: could not save: %v", err)
	}
}

// reportTime adds a turn's stretches to the hours they fell in: the agent, its tools and
// others are working; the person is waiting.
func (d *Daemon) reportTime(agent wire.UUID, runtime string, segments []timeSegment) {
	if len(segments) == 0 {
		return
	}
	a := d.Store.Agent(agent)
	folder, workflow, route, project := reportFolder(a), reportWorkflow(a), reportRoute(a), reportProject(a)
	// The turn's time on the work the session is on now (#2350).
	work := wire.LineageCost{Cost: map[string]float64{}}
	for _, s := range segments {
		if s.kind == "person" {
			work.WaitingSeconds += s.end.Sub(s.start).Seconds()
		} else {
			work.WorkingSeconds += s.end.Sub(s.start).Seconds()
		}
	}
	d.bankWork(a, work)
	d.reportMu.Lock()
	defer d.reportMu.Unlock()
	for _, s := range segments {
		from := s.start
		for from.Before(s.end) {
			next := from.UTC().Truncate(time.Hour).Add(time.Hour)
			if next.After(s.end) {
				next = s.end
			}
			var add wire.UsageRollupRow
			if s.kind == "person" {
				add.WaitingSeconds = next.Sub(from).Seconds()
				// The wait counts once, in the hour it began, by its whole length (#2019).
				if from.Equal(s.start) {
					add.Counts = waitCounts(s.end.Sub(s.start))
				}
			} else {
				add.WorkingSeconds = next.Sub(from).Seconds()
				// Which part of the working time it was (#10459): the agent's own is the rest.
				switch s.kind {
				case "tools":
					add.ToolSeconds = new(add.WorkingSeconds)
				case "others":
					add.OthersSeconds = new(add.WorkingSeconds)
				}
			}
			d.addReportLocked(folder, runtime, workflow, route, utcHour(from), rowForProject(add, project))
			from = next
		}
	}
	d.reportChangedLocked()
}

// rows is a period's rows in a steady order.
func rows(m map[string]wire.UsageRollupRow) []wire.UsageRollupRow {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]wire.UsageRollupRow, 0, len(keys))
	for _, k := range keys {
		row := m[k]
		// Sends encode these rows after releasing reportMu.
		row.Cost = maps.Clone(row.Cost)
		if row.Cost == nil {
			row.Cost = map[string]float64{}
		}
		if row.Counts != nil {
			row.Counts = new(*row.Counts)
		}
		out = append(out, row)
	}
	return out
}

// rollupLocked sends whole periods, including days whose hours have aged out.
func (d *Daemon) rollupLocked() (wire.UsageRollup, map[string]int64, map[string]int64) {
	r := d.reportLocked()
	pruneReport(r, time.Now())
	hours, sentHours := reportPeriods(r.Hours, r.Unsent)
	days, sentDays := reportPeriods(r.Days, r.UnsentDays)
	return wire.UsageRollup{Hours: hours, Days: days}, sentHours, sentDays
}

func reportPeriods(periods map[string]map[string]wire.UsageRollupRow, unsent map[string]int64) ([]wire.UsageRollupPeriod, map[string]int64) {
	keys := slices.Sorted(maps.Keys(unsent))
	out := make([]wire.UsageRollupPeriod, 0, min(len(keys), reportMostHours))
	sent := map[string]int64{}
	for _, key := range keys[:min(len(keys), reportMostHours)] {
		out = append(out, wire.UsageRollupPeriod{At: key, Rows: rows(periods[key])})
		sent[key] = unsent[key]
	}
	return out, sent
}

func reportDayCutoff(now time.Time) string {
	return now.UTC().AddDate(0, -13, 0).Format(time.DateOnly)
}

func addReportDay(r *reportFile, day, folder, runtime, workflow, route string, add *wire.UsageRollupRow) {
	if r.Days[day] == nil {
		r.Days[day] = map[string]wire.UsageRollupRow{}
	}
	addReportPeriodRow(r.Days[day], folder, runtime, workflow, route, add, reportDayRows, reportDayRows)
}

// sendReport sends the unsent hours, if this host has a control plane, until none are
// left or a send fails; a failed send is tried again on the next hour or reconnection.
func (d *Daemon) sendReport() {
	ask := d.askControl.Load()
	if ask == nil {
		return
	}
	d.reportSending.Lock()
	defer d.reportSending.Unlock()
	d.countReportEvents()
	// The cost banked on links so far, so it goes with the hours it is in (#2350).
	d.lineageSettle(5 * time.Second)
	for d.ctx.Err() == nil {
		d.reportMu.Lock()
		rollup, sent, sentDays := d.rollupLocked()
		d.reportMu.Unlock()
		work, workSent := d.unsentCost()
		if len(sent) == 0 && len(sentDays) == 0 && len(work) == 0 {
			return
		}
		if len(work) > 0 {
			rollup.Work = work
		}
		ctx, cancel := context.WithTimeout(d.ctx, reportPatience)
		_, err := (*ask)(ctx, wire.CallUsageRollup.Name, rollup)
		cancel()
		if err != nil {
			log.Printf("usage/rollup: not sent, tried again within the hour: %v", err)
			return
		}
		d.reportMu.Lock()
		r := d.reportLocked()
		for h, seq := range sent {
			// An hour that changed while it was on its way is sent again.
			if r.Unsent[h] == seq {
				delete(r.Unsent, h)
			}
		}
		for day, seq := range sentDays {
			if r.UnsentDays[day] == seq {
				delete(r.UnsentDays, day)
			}
		}
		d.saveReportLocked(time.Now())
		d.reportMu.Unlock()
		d.costSent(workSent)
	}
}

// startReports sends what is unsent now, and starts the hourly send once.
func (d *Daemon) startReports() {
	d.goJob("usage rollup", d.sendReport)
	// And the lineage changed since (#4275), on the same clock in case a send failed.
	d.goJob("lineage sync", d.sendLineage)
	// And the build timings changed since (#5232), the same way.
	d.goJob("build timings sync", d.sendCITimings)
	// What it has from a catalogue (#2019, M5), on the same clock.
	d.goJob("governance report", d.sendGovernanceReport)
	d.reportTick.Do(func() {
		d.goLoop("usage rollup clock", func(ctx context.Context) {
			tick := time.NewTicker(reportEvery)
			defer tick.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-tick.C:
					d.sendReport()
					d.sendGovernanceReport()
					d.sendLineage()
					d.sendCITimings()
					d.sendDeploys(false)
				}
			}
		})
	})
}
