// Package citimings is the build timing store (#5177, specs/5166-build-deploy-trends/spec.md,
// "Where the timings live" and "The data spike"): for each CI run attempt of a repository, its
// jobs and their steps, as plain files, bounded, keyed by the run's ci-run ref. Lineage keeps
// only the ci-run node and its links; this store keeps the series.
//
//   - One folder per repository, <root>/<forge>/<path>, and one file per UTC day the run was
//     made, <YYYY-MM-DD>.jsonl, one line per run attempt. Times are seconds from the run's made
//     time.
//   - Bounds (Sweep): KeepDays; at most MostRuns a repository, the oldest pull request runs
//     going first, then the oldest default-branch runs; the steps of a run on a branch other
//     than the default branch (and not a tag) for StepDays, after which its day file is written
//     once more without them.
//   - A run over mostLine is kept without its steps, or without its jobs.
//
// The package reads and writes files and works out figures (figures.go) and change points
// (changes.go). It asks no forge: the daemon fills it (agentsd/citimings.go).
package citimings

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
)

const (
	// KeepDays is how long a run is kept, as lineage's KeepEnded: a day file past it is deleted
	// whole.
	KeepDays = 90
	// StepDays is how long a run on a branch other than the default branch keeps its steps.
	StepDays = 14
	// MostRuns bounds the run attempts of one repository, as lineage's MostLinks.
	MostRuns = 20_000
	// mostLine bounds one run's line with its newline: a run with 100 jobs of 100 steps is far
	// under it. A run over it loses its steps, then its jobs (lineOf).
	mostLine = 4 << 20
)

// mostRuns is MostRuns; a test makes it small.
var mostRuns = MostRuns

// Step is one step of a job, as the forge says it.
type Step struct {
	Name       string  `json:"name"`
	Number     int     `json:"number"`
	Started    float64 `json:"started"`
	Ended      float64 `json:"ended"`
	Conclusion string  `json:"conclusion,omitempty"`
}

// Job is one job of a run attempt: made is when the forge made it (waiting for a runner from
// then), started is when a runner took it.
type Job struct {
	Name       string  `json:"name"`
	Made       float64 `json:"made"`
	Started    float64 `json:"started"`
	Ended      float64 `json:"ended"`
	Conclusion string  `json:"conclusion,omitempty"`
	// Runner is the job's first runner label, as xcode-27 or ubuntu-latest.
	Runner string `json:"runner,omitempty"`
	Steps  []Step `json:"steps,omitempty"`
}

// Run is one attempt of a CI run: a GitHub Actions workflow run.
type Run struct {
	// Ref is the run's ci-run node ref, as github:run:alexec/agents#123.
	Ref     string `json:"ref"`
	ID      int64  `json:"id"`
	Attempt int    `json:"attempt"`
	// Workflow is the workflow's file name, as ci.yml.
	Workflow string `json:"workflow"`
	Event    string `json:"event,omitempty"`
	Branch   string `json:"branch,omitempty"`
	HeadSHA  string `json:"headSha,omitempty"`
	// Default is a run on the repository's default branch; Tag a run on a tag.
	Default bool `json:"default,omitempty"`
	Tag     bool `json:"tag,omitempty"`
	// PR is the run's pull request number, 0 for none.
	PR  int    `json:"pr,omitempty"`
	URL string `json:"url,omitempty"`
	// Made is when the run was made, in Unix seconds; a re-run keeps it.
	Made int64 `json:"made"`
	// Started is the attempt's start, Ended its last job's end, in seconds from Made.
	Started    float64 `json:"started"`
	Ended      float64 `json:"ended"`
	Conclusion string  `json:"conclusion,omitempty"`
	Jobs       []Job   `json:"jobs"`
}

// MadeAt is when the run was made.
func (r *Run) MadeAt() time.Time { return time.Unix(r.Made, 0).UTC() }

// key is the run's line in its day file: one per ci-run ref and attempt.
func (r *Run) key() string { return fmt.Sprintf("%s\t%d", r.Ref, r.Attempt) }

// pullRequest is a run that is neither on the default branch nor on a tag: the first to go.
func (r *Run) pullRequest() bool { return !r.Default && !r.Tag }

func (r *Run) hasSteps() bool {
	for i := range r.Jobs {
		if len(r.Jobs[i].Steps) > 0 {
			return true
		}
	}
	return false
}

// Store is the timing store under Root. Safe for use by several goroutines.
type Store struct {
	Root string
	mu   sync.Mutex
}

// Repo is a repository as lineage refs name it: forge github, path owner/repo, lower case.
type Repo struct{ Forge, Path string }

func (r Repo) String() string { return r.Forge + ":" + r.Path }

// ParseRepo is a repository from its string form, forge:path.
func ParseRepo(s string) (Repo, error) {
	forge, path, ok := strings.Cut(strings.ToLower(strings.TrimSpace(s)), ":")
	r := Repo{forge, strings.Trim(path, "/")}
	if !ok || r.dirOK() != nil {
		return Repo{}, fmt.Errorf("not a repository: %q", s)
	}
	return r, nil
}

// dirOK refuses a repository whose folder would be outside the store.
func (r Repo) dirOK() error {
	parts := append([]string{r.Forge}, strings.Split(r.Path, "/")...)
	if r.Path == "" || len(parts) > 6 {
		return errors.New("no path")
	}
	for _, p := range parts {
		if p == "" || p == "." || p == ".." || strings.ContainsAny(p, `\`+"\x00") {
			return fmt.Errorf("bad part %q", p)
		}
	}
	return nil
}

func (s *Store) dir(r Repo) (string, error) {
	if err := r.dirOK(); err != nil {
		return "", err
	}
	return filepath.Join(append([]string{s.Root, r.Forge}, strings.Split(r.Path, "/")...)...), nil
}

func dayOf(t time.Time) string { return t.UTC().Format(time.DateOnly) }

// Put keeps runs, each in place of the line of the same ref and attempt. A run over mostLine is
// kept with less (lineOf); it is no error, so that one run does not stop a reader at it for ever.
func (s *Store) Put(r Repo, runs ...Run) error {
	dir, err := s.dir(r)
	if err != nil {
		return err
	}
	byDay := map[string][]Run{}
	for i := range runs {
		run := &runs[i]
		if run.Ref == "" || run.Attempt < 1 {
			return fmt.Errorf("a run with no ref or attempt: %d", run.ID)
		}
		day := dayOf(run.MadeAt())
		byDay[day] = append(byDay[day], *run)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for day, put := range byDay {
		path := filepath.Join(dir, day+".jsonl")
		kept, err := readDay(path)
		if err != nil {
			return err
		}
		at := map[string]int{}
		for i := range kept {
			at[kept[i].key()] = i
		}
		for j := range put {
			run := &put[j]
			if i, ok := at[run.key()]; ok {
				kept[i] = *run
			} else {
				at[run.key()] = len(kept)
				kept = append(kept, *run)
			}
		}
		if err := writeDay(path, kept); err != nil {
			return err
		}
	}
	return nil
}

// Has says whether the store has the attempt of ref, made on made's day.
func (s *Store) Has(r Repo, ref string, attempt int, made time.Time) bool {
	dir, err := s.dir(r)
	if err != nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	runs, _ := readDay(filepath.Join(dir, dayOf(made)+".jsonl"))
	return slices.ContainsFunc(runs, func(k Run) bool { return k.Ref == ref && k.Attempt == attempt })
}

// HasRun says the store has a line for the run ref, made at made, at any attempt: for a forge
// whose run list does not say the attempt.
func (s *Store) HasRun(r Repo, ref string, made time.Time) bool {
	dir, err := s.dir(r)
	if err != nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	runs, _ := readDay(filepath.Join(dir, dayOf(made)+".jsonl"))
	return slices.ContainsFunc(runs, func(k Run) bool { return k.Ref == ref })
}

// Runs is every run attempt made in [from, to), oldest first.
func (s *Store) Runs(r Repo, from, to time.Time) ([]Run, error) {
	dir, err := s.dir(r)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	days, err := dayFiles(dir)
	if err != nil {
		return nil, err
	}
	var out []Run
	for _, day := range days {
		if day < dayOf(from) || day > dayOf(to) {
			continue
		}
		runs, err := readDay(filepath.Join(dir, day+".jsonl"))
		if err != nil {
			return nil, err
		}
		for j := range runs {
			if t := runs[j].MadeAt(); !t.Before(from) && t.Before(to) {
				out = append(out, runs[j])
			}
		}
	}
	sortRuns(out)
	return out, nil
}

// Find is the attempts of ref, oldest attempt first, looking from the newest day back.
func (s *Store) Find(r Repo, ref string) ([]Run, error) {
	dir, err := s.dir(r)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	days, err := dayFiles(dir)
	if err != nil {
		return nil, err
	}
	for i := len(days) - 1; i >= 0; i-- {
		runs, err := readDay(filepath.Join(dir, days[i]+".jsonl"))
		if err != nil {
			return nil, err
		}
		var found []Run
		for j := range runs {
			if runs[j].Ref == ref {
				found = append(found, runs[j])
			}
		}
		if len(found) > 0 {
			sort.Slice(found, func(a, b int) bool { return found[a].Attempt < found[b].Attempt })
			return found, nil
		}
	}
	return nil, nil
}

// Repos is every repository the store has a folder for.
func (s *Store) Repos() []Repo {
	var out []Repo
	forges, _ := os.ReadDir(s.Root)
	for _, f := range forges {
		if !f.IsDir() {
			continue
		}
		base := filepath.Join(s.Root, f.Name())
		_ = filepath.WalkDir(base, func(p string, e os.DirEntry, err error) error {
			if err != nil || e.IsDir() || !strings.HasSuffix(p, ".jsonl") {
				return nil
			}
			rel, _ := filepath.Rel(base, filepath.Dir(p))
			r := Repo{f.Name(), filepath.ToSlash(rel)}
			if !slices.Contains(out, r) {
				out = append(out, r)
			}
			return filepath.SkipDir
		})
	}
	return out
}

// Sweep applies the bounds to r's runs at now. It says the days it changed or removed.
func (s *Store) Sweep(r Repo, now time.Time) ([]string, error) {
	dir, err := s.dir(r)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return SweepDays(fileDays(dir), now)
}

// Days is the day files of one repository's copy, wherever they are kept: the machine's
// folder, or the control plane's objects (#5232), so both apply the same bounds.
type Days interface {
	// List is every day kept, oldest first.
	List() ([]string, error)
	// Read is a day's runs; none when it is gone.
	Read(day string) ([]Run, error)
	// Write keeps a day's runs in place of what it had.
	Write(day string, runs []Run) error
	// Remove deletes a day.
	Remove(day string) error
}

// SweepDays applies the bounds at now: a day past KeepDays goes whole; a day past StepDays
// loses its pull request runs' steps; past MostRuns, the oldest pull request runs go first,
// then the oldest runs of any kind. It says the days it changed or removed.
func SweepDays(d Days, now time.Time) ([]string, error) {
	kept, changed, total, err := boundEachDay(d, now)
	if err != nil || total <= mostRuns {
		return changed, err
	}
	return dropOldestRuns(d, kept, changed, total-mostRuns)
}

// heldDay is a day SweepDays keeps: how many runs it has, how many of them are pull request
// runs, and whether it was removed for the bound on runs.
type heldDay struct {
	day     string
	n       int
	pr      int
	removed bool
}

// boundEachDay removes each day past KeepDays and takes the steps off each day past StepDays.
// It says the days it keeps, the days it changed or removed, and how many runs it keeps.
func boundEachDay(d Days, now time.Time) ([]heldDay, []string, int, error) {
	days, err := d.List()
	if err != nil {
		return nil, nil, 0, err
	}
	oldest, stepsFrom := dayOf(now.AddDate(0, 0, -KeepDays)), dayOf(now.AddDate(0, 0, -StepDays))
	var kept []heldDay
	var changed []string
	total := 0
	for _, day := range days {
		if day < oldest {
			if err := d.Remove(day); err != nil {
				return kept, changed, total, err
			}
			changed = append(changed, day)
			continue
		}
		runs, err := d.Read(day)
		if err != nil {
			return kept, changed, total, err
		}
		if stripped, ok := stripSteps(day, stepsFrom, runs); ok {
			if err := d.Write(day, stripped); err != nil {
				return kept, changed, total, err
			}
			changed = append(changed, day)
		}
		kept = append(kept, heldDay{day: day, n: len(runs), pr: pullRequestRuns(runs)})
		total += len(runs)
	}
	return kept, changed, total, nil
}

// dropOldestRuns drops over runs from the kept days: the oldest pull request runs first, then
// the oldest runs of any kind. It says changed with the days it changed or removed.
func dropOldestRuns(d Days, kept []heldDay, changed []string, over int) ([]string, error) {
	for _, onlyPRs := range []bool{true, false} {
		for i := range kept {
			if over == 0 {
				return changed, nil
			}
			if kept[i].removed || onlyPRs && kept[i].pr == 0 {
				continue
			}
			runs, err := d.Read(kept[i].day)
			if err != nil {
				return changed, err
			}
			var left []Run
			left, over = dropOldest(runs, onlyPRs, over)
			if !slices.Contains(changed, kept[i].day) {
				changed = append(changed, kept[i].day)
			}
			if err := keepDayRuns(d, &kept[i], left); err != nil {
				return changed, err
			}
		}
	}
	return changed, nil
}

// dropOldest is runs without the oldest over of them (only pull request runs when onlyPRs),
// and how many more are still to drop.
func dropOldest(runs []Run, onlyPRs bool, over int) ([]Run, int) {
	sortRuns(runs)
	var left []Run
	for i := range runs {
		if over > 0 && (!onlyPRs || runs[i].pullRequest()) {
			over--
			continue
		}
		left = append(left, runs[i])
	}
	return left, over
}

// keepDayRuns writes left as h's day, or removes the day when nothing is left.
func keepDayRuns(d Days, h *heldDay, left []Run) error {
	if len(left) == 0 {
		h.removed = true
		return d.Remove(h.day)
	}
	h.pr = pullRequestRuns(left)
	return d.Write(h.day, left)
}

// pullRequestRuns is how many of runs are pull request runs.
func pullRequestRuns(runs []Run) int {
	n := 0
	for i := range runs {
		if runs[i].pullRequest() {
			n++
		}
	}
	return n
}

// BoundDay is a day's runs as the bounds at now keep them: none past KeepDays, and no steps
// on its pull request runs past StepDays. A copy applies it to each day it is sent.
func BoundDay(day string, runs []Run, now time.Time) []Run {
	if day < dayOf(now.AddDate(0, 0, -KeepDays)) {
		return nil
	}
	if stripped, ok := stripSteps(day, dayOf(now.AddDate(0, 0, -StepDays)), runs); ok {
		return stripped
	}
	return runs
}

// stripSteps is runs without their pull request runs' steps, when day is before stepsFrom and
// one of them has steps.
func stripSteps(day, stepsFrom string, runs []Run) ([]Run, bool) {
	if day >= stepsFrom || !slices.ContainsFunc(runs, func(run Run) bool { return run.pullRequest() && run.hasSteps() }) {
		return runs, false
	}
	for i := range runs {
		if runs[i].pullRequest() {
			runs[i] = withoutSteps(&runs[i])
		}
	}
	return runs, true
}

// withoutSteps is run without its jobs' steps; the caller's jobs are left as they are.
func withoutSteps(run *Run) Run {
	out := *run
	out.Jobs = slices.Clone(run.Jobs)
	for j := range out.Jobs {
		out.Jobs[j].Steps = nil
	}
	return out
}

// DayOK says day is a UTC day as the store names its files, YYYY-MM-DD.
func DayOK(day string) bool {
	t, err := time.Parse(time.DateOnly, day)
	return err == nil && t.Format(time.DateOnly) == day
}

// DayOf is the UTC day a run made at t is kept under.
func DayOf(t time.Time) string { return dayOf(t) }

// fileDays is a repository's folder as Days. The caller holds the store's lock.
type fileDays string

func (f fileDays) List() ([]string, error) { return dayFiles(string(f)) }
func (f fileDays) Read(day string) ([]Run, error) {
	return readDay(filepath.Join(string(f), day+".jsonl"))
}
func (f fileDays) Write(day string, runs []Run) error {
	return writeDay(filepath.Join(string(f), day+".jsonl"), runs)
}
func (f fileDays) Remove(day string) error {
	if err := os.Remove(filepath.Join(string(f), day+".jsonl")); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// DayList is every day r has a file for, oldest first.
func (s *Store) DayList(r Repo) ([]string, error) {
	dir, err := s.dir(r)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return dayFiles(dir)
}

// Day is r's runs made on day; none when it has no file.
func (s *Store) Day(r Repo, day string) ([]Run, error) {
	dir, err := s.dir(r)
	if err != nil {
		return nil, err
	}
	if !DayOK(day) {
		return nil, fmt.Errorf("not a day: %q", day)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	runs, err := readDay(filepath.Join(dir, day+".jsonl"))
	sortRuns(runs)
	return runs, err
}

func sortRuns(runs []Run) {
	sort.SliceStable(runs, func(a, b int) bool {
		if runs[a].Made != runs[b].Made {
			return runs[a].Made < runs[b].Made
		}
		if runs[a].ID != runs[b].ID {
			return runs[a].ID < runs[b].ID
		}
		return runs[a].Attempt < runs[b].Attempt
	})
}

// dayFiles is the days dir has a file for, oldest first.
func dayFiles(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var days []string
	for _, e := range entries {
		day, ok := strings.CutSuffix(e.Name(), ".jsonl")
		if _, err := time.Parse(time.DateOnly, day); ok && err == nil && !e.IsDir() {
			days = append(days, day)
		}
	}
	sort.Strings(days)
	return days, nil
}

// readDay is a day file's runs. A line that cannot be read is skipped: one bad line does not
// lose the day. A line over mostLine, from before Put bounded one, is read, and the next write
// bounds it.
func readDay(path string) ([]Run, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var runs []Run
	for line := range bytes.Lines(b) {
		var run Run
		if json.Unmarshal(line, &run) == nil && run.Ref != "" {
			runs = append(runs, run)
		}
	}
	return runs, nil
}

// lineOf is run's line, at most mostLine: without its steps when they do not fit, else without
// its jobs, so the run keeps its times and is not read from the forge again. It is nil when the
// run does not fit even so.
func lineOf(run *Run) ([]byte, error) {
	bare := *run
	bare.Jobs = []Job{}
	tries := []Run{*run, withoutSteps(run), bare}
	for i := range tries {
		line, err := json.Marshal(&tries[i])
		if err != nil {
			return nil, err
		}
		if len(line) < mostLine {
			return append(line, '\n'), nil
		}
	}
	return nil, nil
}

func writeDay(path string, runs []Run) error {
	sortRuns(runs)
	var b bytes.Buffer
	for i := range runs {
		line, err := lineOf(&runs[i])
		if err != nil {
			return err
		}
		if line == nil {
			log.Printf("build timings: run %d is over %d bytes and is left out", runs[i].ID, mostLine)
		}
		b.Write(line)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	// store-bounds: kind=time series; count=20_000 a repository; size=4MiB a run; age=90d; applied=on the sweep, and a run over its size is kept with less (#7190, #7352)
	return store.WriteAtomically(path, b.Bytes(), 0o644)
}
