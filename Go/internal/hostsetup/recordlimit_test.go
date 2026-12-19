package hostsetup

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// A full queue makes room for a terminal report before discarding unsent progress.
func TestTheLimitsOfTheReports(t *testing.T) {
	t.Parallel()
	l := Layout{Root: t.TempDir()}
	rep, err := NewReporter(l.Root)
	must(t, err)
	step := wire.MachineSetupStepIDProjects
	whole := strings.Repeat("d", detailMost)
	rep.Say(step, wire.MachineSetupStateRunning, whole, "")
	rep.Say(step, wire.MachineSetupStateFailed, whole+"d", strings.Repeat("é", problemMost))
	rs := reports(t, l)
	if len(rs) != 2 || *rs[0].Detail != whole || len(*rs[1].Detail) > detailMost || len(*rs[1].Error) > problemMost ||
		!strings.HasSuffix(*rs[1].Error, "é…") {
		t.Fatalf("%d reports", len(rs))
	}
	// The worst a line can be, escaped.
	rep.Say(step, wire.MachineSetupStateFailed, strings.Repeat("\x01", detailMost), strings.Repeat("\x01", problemMost))
	data, err := os.ReadFile(filepath.Join(l.Root, ReportsFile))
	must(t, err)
	for _, line := range bytes.Split(data, []byte("\n")) {
		if len(line) > 40<<10 {
			t.Fatalf("a line of %d bytes", len(line))
		}
	}
	size := func() int64 {
		info, err := os.Stat(filepath.Join(l.Root, ReportsFile))
		must(t, err)
		return info.Size()
	}
	// Seed the nearly full queue without doing one disk sync per progress line.
	path := filepath.Join(l.Root, ReportsFile)
	progress := []byte(`{"step":"projects","state":"running","detail":"` + whole + `"}` + "\n")
	data = append(data, bytes.Repeat(progress, (reportsMost-len(data))/len(progress))...)
	must(t, os.WriteFile(path, data, 0o600)) // #nosec G703 -- path is inside t.TempDir.
	rep.Say(step, wire.MachineSetupStateDone, whole, "")
	if n := size(); n > reportsMost {
		t.Fatalf("%d bytes", n)
	}
	rs = reports(t, l)
	if rs[len(rs)-1].State != wire.MachineSetupStateDone || rs[1].State != wire.MachineSetupStateFailed {
		t.Fatal("a terminal report was lost")
	}
}

func TestTheLogOfASetupScriptStopsAtItsLargest(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	must(t, os.MkdirAll(filepath.Join(dir, ".agents"), 0o700))
	must(t, os.WriteFile(filepath.Join(dir, SetupScript), []byte("head -c 2000000 /dev/zero | tr '\\0' x | fold -w 1000\n"), 0o600))
	path := filepath.Join(dir, "setup.log")
	f, err := os.Create(path)
	must(t, err)
	_, err = RunScript(context.Background(), dir, "m", false, time.Minute, &scriptLog{file: f, left: scriptLogMost}, nil)
	must(t, err)
	must(t, f.Close())
	info, err := os.Stat(path)
	must(t, err)
	if info.Size() != scriptLogMost {
		t.Fatalf("%d bytes", info.Size())
	}
}

func TestTheSweepOfTheReportsAndTheScriptLogs(t *testing.T) {
	t.Parallel()
	root, now := t.TempDir(), time.Now()
	logs := filepath.Join(root, "logs")
	must(t, os.MkdirAll(logs, 0o700))
	put := func(path string, age time.Duration) {
		must(t, os.WriteFile(path, []byte("x"), 0o600))
		must(t, os.Chtimes(path, now.Add(-age), now.Add(-age)))
	}
	for i := range scriptLogsMost + 1 {
		put(filepath.Join(logs, "setup-"+strconv.Itoa(i)+".log"), time.Duration(i)*time.Second)
	}
	put(filepath.Join(logs, "setup-old.log"), scriptLogAge)
	put(filepath.Join(logs, "daemon.log"), scriptLogAge)
	path := filepath.Join(root, ReportsFile)
	put(path, reportsAge-time.Minute)
	Sweep(root, now)
	if data, _ := os.ReadFile(path); len(data) == 0 {
		t.Fatal("reports inside their age went")
	}
	put(path, reportsAge)
	Sweep(root, now)
	if data, err := os.ReadFile(path); err != nil || len(data) != 0 {
		t.Fatalf("%q %v", data, err)
	}
	left, _ := filepath.Glob(filepath.Join(logs, "*"))
	if len(left) != scriptLogsMost+1 {
		t.Fatalf("%d logs", len(left))
	}
	for _, gone := range []string{"setup-old.log", "setup-" + strconv.Itoa(scriptLogsMost) + ".log"} {
		if _, err := os.Stat(filepath.Join(logs, gone)); err == nil {
			t.Fatal(gone)
		}
	}
}

func TestNewInstallerKeepsReportsAndIncrementsTheAttempt(t *testing.T) {
	t.Parallel()
	l := Layout{Root: t.TempDir()}
	first, err := NewReporter(l.Root)
	must(t, err)
	step := wire.MachineSetupStepIDInstall
	first.Say(step, wire.MachineSetupStateDone, "Installed", "")
	second, err := NewReporter(l.Root)
	must(t, err)
	second.Say(step, wire.MachineSetupStateRunning, "Checking", "")
	rs := reports(t, l)
	if len(rs) != 2 || rs[0].Attempt == nil || *rs[0].Attempt != 1 || rs[1].Attempt == nil || *rs[1].Attempt != 2 {
		t.Fatalf("reports: %+v", rs)
	}
	state, err := readSetupState(l.Root)
	must(t, err)
	current := state.Steps[step]
	if current.State != wire.MachineSetupStateRunning || current.Detail == nil || *current.Detail != "Checking" {
		t.Fatalf("state: %+v", current)
	}
}

func TestInstallerResumesItsInterruptedStepFromDisk(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	rep, err := NewReporter(root)
	must(t, err)
	must(t, keepInstaller(root, &installCheckpoint{Name: "test", Digits: "123456", ControlOnly: true}))
	must(t, os.WriteFile(filepath.Join(root, "control-host.json"), []byte("{}"), 0o600))
	rep.Say(wire.MachineSetupStepIDInstall, wire.MachineSetupStateRunning, "Joining", "")
	busy, err := ResumeInstaller(t.Context(), root, t.TempDir(), &Deps{})
	must(t, err)
	if busy {
		t.Fatal("the interrupted installer still holds its lock")
	}
	state, err := readSetupState(root)
	must(t, err)
	if state.Installer == nil || !state.Installer.Finished {
		t.Fatal("the installer did not save its options for Try Again")
	}
	for _, step := range []wire.MachineSetupStepID{wire.MachineSetupStepIDInstall, wire.MachineSetupStepIDCompare,
		wire.MachineSetupStepIDRuntimes, wire.MachineSetupStepIDProjects} {
		r := state.Steps[step]
		if r.State != wire.MachineSetupStateDone || r.Attempt == nil || *r.Attempt != 1 {
			t.Fatalf("step %s: %+v", step, r)
		}
	}
}

func TestAReportBatchCannotAcknowledgeCompactedLines(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	rep, err := NewReporter(root)
	must(t, err)
	path := filepath.Join(root, ReportsFile)
	rep.Say(wire.MachineSetupStepIDInstall, wire.MachineSetupStateDone, "First", "")
	batch, err := ReadReportBatch(path)
	must(t, err)
	must(t, withReportLock(root, func() error { return replaceReports(path, nil) }))
	rep.Say(wire.MachineSetupStepIDCompare, wire.MachineSetupStateDone, "Second", "")
	must(t, batch.Accept(path, len(batch.Data)))
	current, err := ReadReportBatch(path)
	must(t, err)
	if current.Offset != 0 {
		t.Fatalf("the new report was marked sent: %d", current.Offset)
	}
}

func TestAFullTerminalReportQueueKeepsTheLatestStateForEachStep(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	rep, err := NewReporter(root)
	must(t, err)
	file := filepath.Join(root, ReportsFile)
	older := []byte(`{"step":"install","state":"failed","attempt":1,"detail":"` + strings.Repeat("x", detailMost) + `"}` + "\n")
	latest := []byte(`{"step":"install","state":"done","attempt":2}` + "\n" +
		`{"step":"runtimes","state":"needs-you","attempt":1}` + "\n")
	full := append(bytes.Repeat(older, (reportsMost-len(latest))/len(older)), latest...)
	must(t, os.WriteFile(file, full, 0o600)) // #nosec G703 -- path is inside t.TempDir.
	rep.Say(wire.MachineSetupStepIDProjects, wire.MachineSetupStateFailed, "Projects", strings.Repeat("é", problemMost/2))

	batch, err := ReadReportBatch(file)
	must(t, err)
	if len(batch.Data) > reportsMost || bytes.Count(batch.Data, older) >= bytes.Count(full, older) {
		t.Fatal("older attempts did not make room")
	}
	if !bytes.Contains(batch.Data, latest) || !bytes.Contains(batch.Data, []byte(`"step":"projects","state":"failed"`)) {
		t.Fatal("a step lost its latest state")
	}
}

func TestReportCompactionDropsRedundantProgressBeforeOlderTerminalStates(t *testing.T) {
	t.Parallel()
	failed := `{"step":"projects","state":"failed","attempt":1}` + "\n"
	progress := `{"step":"projects","state":"running","attempt":2}` + "\n"
	latest := `{"step":"runtimes","state":"running","attempt":1}` + "\n"
	kept := compactReports([]byte(failed+progress+latest), 10, wire.MachineSetupStepIDProjects, len(failed+latest)+10)
	if string(kept) != failed+latest {
		t.Fatalf("kept %s", kept)
	}
}
