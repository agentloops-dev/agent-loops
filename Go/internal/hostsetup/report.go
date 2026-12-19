// Package hostsetup is `agentsd install --join` (#5356, epic #5353): the one installer that
// sets a machine up. It runs steps 3 to 6 of the machine set-up spec on the machine (install
// Agents, compare digits, install runtimes, send and prepare projects, 5 and 6 together) and
// says each step as it starts, goes on and ends. It is safe to run again: it does only what
// is missing.
//
// It says each step by appending a line to <root>/setup-reports.jsonl. The host, once it has
// joined, sends each line to the control plane as machine/setupStep (agentsd's
// setupforward.go), so a step said before the host had joined is said when it has.
package hostsetup

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// ReportsFile is the file the installer says its steps in, in the host's root.
const ReportsFile = "setup-reports.jsonl"

// The report limit makes room for new reports by removing acknowledged lines and progress.
const (
	detailMost  = 2 << 10
	problemMost = 4 << 10
	digitsMost  = 256
	reportsMost = 2 << 20
	reportsAge  = 90 * 24 * time.Hour
)

// The limits of the set-up scripts' logs, setup-<project>.log.
const (
	scriptLogMost  = 1 << 20
	scriptLogsMost = 100
	scriptLogAge   = 7 * 24 * time.Hour
	// userLogAge is the age of the person's setup.sh's log (#7155), user-setup.log.
	userLogAge = 90 * 24 * time.Hour
)

// cut is s in at most n bytes.
func cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n-len("…")], "") + "…"
}

// scriptLog keeps the first scriptLogMost bytes written to it.
type scriptLog struct {
	file *os.File
	left int
}

func (l *scriptLog) Write(p []byte) (int, error) {
	n := min(len(p), l.left)
	l.left -= n
	if n > 0 {
		if _, err := l.file.Write(p[:n]); err != nil {
			return 0, err
		}
	}
	return len(p), nil
}

// Sweep removes expired reports, step state and script logs.
func Sweep(root string, now time.Time) {
	if err := sweepReports(root, now); err != nil {
		log.Printf("retention: set-up: %v", err)
	}
	paths, _ := filepath.Glob(filepath.Join(root, "logs", "setup-*.log")) // the pattern is a good one
	type aged struct {
		path string
		at   time.Time
	}
	var logs []aged
	for _, p := range paths {
		if info, err := os.Lstat(p); err == nil && info.Mode().IsRegular() {
			logs = append(logs, aged{p, info.ModTime()})
		}
	}
	slices.SortFunc(logs, func(a, b aged) int { return b.at.Compare(a.at) })
	user := filepath.Join(root, "logs", UserScriptLog)
	if info, err := os.Lstat(user); err == nil && info.Mode().IsRegular() && now.Sub(info.ModTime()) >= userLogAge {
		if err := os.Remove(user); err != nil {
			log.Printf("retention: %s: %v", UserScriptLog, err)
		}
	}
	for i, l := range logs {
		if i >= scriptLogsMost || now.Sub(l.at) >= scriptLogAge {
			if err := os.Remove(l.path); err != nil {
				log.Printf("retention: %s: %v", filepath.Base(l.path), err)
			}
		}
	}
}

// Reporter appends steps to the reports file. It is safe for several goroutines (steps 5 and
// 6 run together).
type Reporter struct {
	root string
	ctx  context.Context
}

// NewReporter opens the existing report queue for an installer run.
func NewReporter(root string) (*Reporter, error) {
	r := &Reporter{root: root}
	return r, withReportLock(root, func() error {
		// store-bounds: not a store: opens the existing report queue without writing.
		f, err := os.OpenFile(filepath.Join(root, ReportsFile), os.O_APPEND|os.O_WRONLY|os.O_CREATE, 0o600)
		if err != nil {
			return err
		}
		return f.Close()
	})
}

func moreReports(ctx context.Context, root string) *Reporter {
	return &Reporter{root: root, ctx: ctx}
}

// MoreReports goes on saying steps after those said already, for a step the host runs itself
// (your set-up, #7155): the host sends each to the control plane as it sends the installer's.
func MoreReports(ctx context.Context, root string) *Reporter { return moreReports(ctx, root) }

// SayScript is Say for a step that runs a script (#7155), with the script's hash.
func (r *Reporter) SayScript(step wire.MachineSetupStepID, state wire.MachineSetupState, detail, problem, hash string) {
	report := wire.MachineSetupReport{Step: step, State: state}
	detail, problem = cut(detail, detailMost), cut(problem, problemMost)
	if detail != "" {
		report.Detail = &detail
	}
	if problem != "" {
		report.Error = &problem
	}
	if hash != "" {
		report.Hash = &hash
	}
	r.say(&report)
}

// Say records one step's state. The same words said twice in a row are said once.
func (r *Reporter) Say(step wire.MachineSetupStepID, state wire.MachineSetupState, detail, problem string) {
	report := wire.MachineSetupReport{Step: step, State: state}
	detail, problem = cut(detail, detailMost), cut(problem, problemMost)
	if detail != "" {
		report.Detail = &detail
	}
	if problem != "" {
		report.Error = &problem
	}
	r.say(&report)
}

func (r *Reporter) projectsDone(detail string, pool bool) {
	report := wire.MachineSetupReport{Step: wire.MachineSetupStepIDProjects, State: wire.MachineSetupStateDone,
		Detail: new(cut(detail, detailMost))}
	if pool {
		report.FromPool = &pool
	}
	r.say(&report)
}

// ranRuntimes says step 5 is done. warned is a step that installed some runtimes and not
// others (#8307); it is said either way, so a retry that installs them all clears it.
func (r *Reporter) ranRuntimes(detail string, warned bool) {
	r.say(&wire.MachineSetupReport{Step: wire.MachineSetupStepIDRuntimes, State: wire.MachineSetupStateDone,
		Detail: new(cut(detail, detailMost)), Warning: &warned})
}

// Compared says step 4 is done with the digits this machine shows for its join code (#5359,
// #5765): the control plane compares them with the ones it made for a machine it made.
func (r *Reporter) Compared(detail, digits string) {
	detail, digits = cut(detail, detailMost), cut(digits, digitsMost)
	report := wire.MachineSetupReport{Step: wire.MachineSetupStepIDCompare, State: wire.MachineSetupStateDone, Detail: &detail}
	if digits != "" {
		report.Code = &digits
	}
	r.say(&report)
}

func (r *Reporter) say(report *wire.MachineSetupReport) {
	r.sayAt(report, nil)
}

func (r *Reporter) sayAt(report *wire.MachineSetupReport, next *time.Time) {
	if r.ctx != nil && r.ctx.Err() != nil {
		return
	}
	if err := withReportLock(r.root, func() error { return recordReport(r.root, report, next) }); err != nil {
		log.Printf("setup: step %s could not be kept: %v", report.Step, err)
	}
}
