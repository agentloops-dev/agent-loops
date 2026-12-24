package agentsd

import (
	"bytes"
	"context"
	"encoding/csv"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/spendreport"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// usage/project (#8772): the Cost report of a project's window reads only that project's
// rows of the report ledger (Alex, 2026-12-09: a project window never adds up across
// projects; #8952: the call sends the project).

func (d *Daemon) registerProjectUsage() {
	On(d, wire.CallUsageProject, func(_ context.Context, _ *Client, r wire.ProjectUsageRequest) (wire.ProjectUsage, error) {
		return d.projectUsage(&r, time.Now())
	})
}

// projectFolderNames is the folder names, as the report ledger keeps them, that a ledger
// row with no project (one from before #9460) counts by: the names of this machine's
// folders in project, archived ones too, that no folder outside it also has, with the
// names the client adds.
func (d *Daemon) projectFolderNames(project string, more []string) map[string]bool {
	names := map[string]bool{}
	for _, name := range more {
		if name != "" {
			names[name] = true
		}
	}
	if project == "" {
		return names
	}
	paths := d.folderPaths()
	for _, p := range d.Store.Folders() {
		paths = append(paths, store.FolderPath(p.Folder))
	}
	ours, others := map[string]bool{}, map[string]bool{}
	for _, path := range paths {
		if path == "" || path == "/" {
			continue
		}
		if projectOfFolder(path) == project {
			ours[filepath.Base(path)] = true
		} else {
			others[filepath.Base(path)] = true
		}
	}
	for name := range ours {
		if !others[name] {
			names[name] = true
		}
	}
	return names
}

// projectRowMatches is whether a ledger row is the project's (#9460). Its charge's project
// says first, as spend charged to another project is that project's; then the project the
// row was added for. Only a row with neither, from before #9460 or of a folder in no
// project, counts by its folder name.
func projectRowMatches(row *wire.UsageRollupRow, project string, names map[string]bool) bool {
	if c := row.Charge; c != nil && c.Project != "" {
		return c.Project == project
	}
	if p := deref(row.Project); p != "" {
		return p == project
	}
	return names[row.Folder]
}

func addProjectPeriod(p *wire.ProjectUsagePeriod, row *wire.UsageRollupRow) {
	if p.Cost == nil {
		p.Cost = map[string]float64{}
	}
	for currency, amount := range row.Cost {
		p.Cost[currency] += amount
	}
	p.InputTokens += row.InputTokens
	p.OutputTokens += row.OutputTokens
	p.ThoughtTokens += row.ThoughtTokens
	p.CachedReadTokens += row.CachedReadTokens
	p.CachedWriteTokens += row.CachedWriteTokens
	p.Turns += row.Turns
	p.UnpricedTurns += row.UnpricedTurns
	p.WorkingSeconds += row.WorkingSeconds
	// The kinds of time (#10459): tools, waiting on others and waiting for the person.
	p.ToolSeconds = addSeconds(p.ToolSeconds, row.ToolSeconds)
	p.OthersSeconds = addSeconds(p.OthersSeconds, row.OthersSeconds)
	if row.WaitingSeconds > 0 {
		p.WaitingSeconds = addSeconds(p.WaitingSeconds, new(row.WaitingSeconds))
	}
}

func addCost(to map[string]float64, cost map[string]float64) {
	for currency, amount := range cost {
		to[currency] += amount
	}
}

func spendTotals(m map[string]map[string]float64) []wire.SpendTotal {
	out := make([]wire.SpendTotal, 0, len(m))
	for _, key := range slices.Sorted(maps.Keys(m)) {
		out = append(out, wire.SpendTotal{Key: key, Cost: m[key]})
	}
	return out
}

// projectTally adds up one usage/project answer as it reads the ledger.
type projectTally struct {
	project           string
	names             map[string]bool
	folder, runtime   string
	out               wire.ProjectUsage
	folders, runtimes map[string]bool
	spend             spendreport.Breakdown
	byFolder          map[string]map[string]float64
	buf               bytes.Buffer
	export            *csv.Writer
}

func (t *projectTally) matches(row wire.UsageRollupRow) bool { //nolint:gocritic // hugeParam: the body takes the address of its own copy
	return projectRowMatches(&row, t.project, t.names)
}

// kept adds every kept day, for All time, its first day and the folders the filter offers.
func (t *projectTally) kept(days map[string]map[string]wire.UsageRollupRow) {
	for day, rows := range days {
		for _, row := range rows { //nolint:gocritic // rangeValCopy: a map value cannot be read by pointer
			if !t.matches(row) {
				continue
			}
			if row.Folder != "" {
				t.folders[row.Folder] = true
			}
			if (len(row.Cost) > 0 || row.Turns > 0 || row.InputTokens > 0) && (t.out.Since == nil || day < *t.out.Since) {
				t.out.Since = new(day)
			}
			addCost(t.out.AllTime, row.Cost)
		}
	}
}

// today adds the UTC hours from since: today since local midnight, by the Folder and Runtime
// filters, as the bars are (#9501).
func (t *projectTally) today(hours map[string]map[string]wire.UsageRollupRow, since string) {
	for hour, rows := range hours {
		if hour < since {
			continue
		}
		for _, row := range rows { //nolint:gocritic // rangeValCopy: the body passes the address of its own copy
			if t.matches(row) && t.filtered(&row) {
				addProjectPeriod(&t.out.Today, &row)
			}
		}
	}
}

// filtered is whether the row passes the Folder and Runtime filters.
func (t *projectTally) filtered(row *wire.UsageRollupRow) bool {
	return (t.folder == "" || row.Folder == t.folder) && (t.runtime == "" || row.Runtime == t.runtime)
}

// period adds one hour or day of the range, by the filters.
func (t *projectTally) period(at string, ledger map[string]wire.UsageRollupRow) {
	p := wire.ProjectUsagePeriod{At: at, Cost: map[string]float64{}}
	used := false
	for _, row := range rows(ledger) { //nolint:gocritic // rangeValCopy: the body passes the address of its own copy
		if !t.matches(row) {
			continue
		}
		t.runtimes[row.Runtime] = true
		if !t.filtered(&row) {
			continue
		}
		used = true
		addProjectPeriod(&p, &row)
		t.spend.Add(row.Runtime, t.project, row.Charge, row.Cost)
		if len(row.Cost) > 0 {
			if t.byFolder[row.Folder] == nil {
				t.byFolder[row.Folder] = map[string]float64{}
			}
			addCost(t.byFolder[row.Folder], row.Cost)
		}
		t.write(at, &row)
	}
	if used {
		t.out.Periods = append(t.out.Periods, p)
	}
}

// write is a row's lines of the CSV, one per currency, when it is asked for.
func (t *projectTally) write(at string, row *wire.UsageRollupRow) {
	if t.export == nil {
		return
	}
	var feature, epic string
	if c := row.Charge; c != nil {
		feature, epic = deref(c.Feature), deref(c.Epic)
	}
	for _, currency := range slices.Sorted(maps.Keys(row.Cost)) {
		_ = t.export.Write([]string{at, row.Folder, row.Runtime, feature, epic, currency,
			strconv.FormatFloat(row.Cost[currency], 'f', -1, 64)})
	}
}

func (t *projectTally) answer() wire.ProjectUsage {
	totals := t.spend.Totals()
	t.out.ByFolder, t.out.ByFeature, t.out.ByEpic = spendTotals(t.byFolder), totals.ByFeature, totals.ByEpic
	t.out.ByRuntime = totals.ByRuntime
	// Never null: the clients read both as lists.
	t.out.Folders = append([]string{}, slices.Sorted(maps.Keys(t.folders))...)
	t.out.Runtimes = append([]string{}, slices.Sorted(maps.Keys(t.runtimes))...)
	if t.export != nil {
		t.export.Flush()
		t.out.Csv = new(t.buf.String())
	}
	return t.out
}

func (d *Daemon) projectUsage(r *wire.ProjectUsageRequest, now time.Time) (wire.ProjectUsage, error) {
	first, hours, ok := spendreport.Span(r.Range, now)
	if !ok {
		return wire.ProjectUsage{}, Invalid("usage/project: unknown range.")
	}
	if r.Project == "" && len(r.Folders) == 0 {
		return wire.ProjectUsage{}, Invalid("usage/project: no project.")
	}
	t := &projectTally{project: r.Project, names: d.projectFolderNames(r.Project, r.Folders),
		folder: deref(r.Folder), runtime: deref(r.Runtime),
		out: wire.ProjectUsage{Range: r.Range, Periods: []wire.ProjectUsagePeriod{}, AllTime: map[string]float64{},
			Today: wire.ProjectUsagePeriod{Cost: map[string]float64{}}},
		folders: map[string]bool{}, runtimes: map[string]bool{}, spend: spendreport.New(),
		byFolder: map[string]map[string]float64{}}
	if r.ExportCSV != nil && *r.ExportCSV {
		t.export = csv.NewWriter(&t.buf)
		_ = t.export.Write([]string{"Period (UTC)", "Folder", "Runtime", "Feature", "Epic", "Currency", "Cost"})
	}
	since := utcHour(time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location()))
	d.lineageSettle(2 * time.Second)
	d.reportMu.Lock()
	defer d.reportMu.Unlock()
	f := d.reportLocked()
	t.kept(f.Days)
	t.today(f.Hours, since)
	periods, last := f.Days, now.UTC().Format(time.DateOnly)
	if hours {
		periods, last = f.Hours, utcHour(now)
	}
	for _, at := range slices.Sorted(maps.Keys(periods)) {
		if at >= first && at <= last {
			t.period(at, periods[at])
		}
	}
	return t.answer(), nil
}
