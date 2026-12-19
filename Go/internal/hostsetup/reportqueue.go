package hostsetup

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

const setupStateFile = "setup-state.json"

type queuedReport struct {
	wire.MachineSetupReport
	At            time.Time  `json:"recordedAt"`
	NextAttemptAt *time.Time `json:"nextAttemptAt,omitempty"`
}

// DecodeReport reads a queued line and converts its on-disk retry time to a wire date.
func DecodeReport(line []byte) (wire.MachineSetupReport, error) {
	var entry queuedReport
	if err := json.Unmarshal(line, &entry); err != nil {
		return wire.MachineSetupReport{}, err
	}
	report := entry.MachineSetupReport
	if report.State == wire.MachineSetupStateWaiting && entry.NextAttemptAt != nil {
		report.NextAttemptAt = new(wire.DateOf(*entry.NextAttemptAt))
	}
	return report, nil
}

type setupState struct {
	Steps     map[wire.MachineSetupStepID]queuedReport `json:"steps"`
	Installer *installCheckpoint                       `json:"installer,omitempty"`
}

// The installer and the daemon can write from different processes. The lock covers
// local reads and writes only. A slow network call cannot hold up the installer.
func withReportLock(root string, work func() error) error {
	if err := os.MkdirAll(root, 0o700); err != nil {
		return err
	}
	// store-bounds: not a store: empty advisory lock file.
	lock, err := os.OpenFile(filepath.Join(root, ReportsFile+".lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	for {
		err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX)
		if err != syscall.EINTR {
			break
		}
	}
	if err != nil {
		return err
	}
	return work()
}

func readSetupState(root string) (setupState, error) {
	state := setupState{Steps: map[wire.MachineSetupStepID]queuedReport{}}
	data, err := os.ReadFile(filepath.Join(root, setupStateFile))
	if errors.Is(err, os.ErrNotExist) {
		return state, nil
	}
	if err != nil {
		return setupState{}, err
	}
	err = json.Unmarshal(data, &state)
	if state.Steps == nil {
		state.Steps = map[wire.MachineSetupStepID]queuedReport{}
	}
	return state, err
}

// ReadyForSchedule checks the local steps before a machine starts shared scheduled work.
// A machine with no set-up record can run.
func ReadyForSchedule(root string) bool {
	state, err := readSetupState(root)
	if err != nil || state.Installer != nil && !state.Installer.Finished {
		return false
	}
	for id := range state.Steps {
		if state.Steps[id].State != wire.MachineSetupStateDone {
			return false
		}
	}
	return true
}

func saveSetupState(root string, state setupState) error {
	data, err := json.Marshal(state)
	if err != nil {
		return err
	}
	if len(data) > 64<<10 {
		return errors.New("set-up state exceeds 64 KiB")
	}
	// store-bounds: kind=document; count=1; size=64KiB; age=90d; applied=on write and hourly sweep
	return store.WriteAtomically(filepath.Join(root, setupStateFile), data, 0o600)
}

func setupAttempt(attempt *int64) int64 {
	if attempt == nil {
		return 0
	}
	return *attempt
}

func recordReport(root string, said *wire.MachineSetupReport, next *time.Time) error {
	report := *said // The attempt is set on this copy, not the caller's.
	file := filepath.Join(root, ReportsFile)
	state, err := readSetupState(root)
	if err != nil {
		return err
	}
	// The report is written first. Recover the last transition if the process stopped
	// before it could write the state file.
	data, err := os.ReadFile(file)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if stateInfo, err := os.Stat(filepath.Join(root, setupStateFile)); err != nil || reportFileNewer(file, stateInfo.ModTime()) {
		recoverSetupState(state.Steps, data)
	}
	previous := state.Steps[report.Step]
	attempt := max(1, setupAttempt(previous.Attempt))
	if report.State == wire.MachineSetupStateRunning &&
		(previous.State == wire.MachineSetupStateDone || previous.State == wire.MachineSetupStateFailed) {
		attempt++
	}
	attempt = max(attempt, setupAttempt(report.Attempt))
	report.Attempt = &attempt
	before, _ := json.Marshal(previous.MachineSetupReport)
	after, _ := json.Marshal(report)
	if next == nil && previous.NextAttemptAt == nil && bytes.Equal(before, after) {
		return saveSetupState(root, state)
	}
	entry := queuedReport{MachineSetupReport: report, At: time.Now().UTC(), NextAttemptAt: next}
	line, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	// Bounds apply to encoded JSON. Preserve the full words in the report queue.
	entry.Detail = stateWords(entry.Detail)
	entry.Error = stateWords(entry.Error)
	state.Steps[report.Step] = entry
	if err := appendReport(file, data, append(line, '\n'), report.Step); err != nil {
		return err
	}
	return saveSetupState(root, state)
}

func reportFileNewer(file string, earlier time.Time) bool {
	info, err := os.Stat(file)
	return err == nil && !info.ModTime().Before(earlier)
}

func stateWords(words *string) *string {
	if words == nil {
		return nil
	}
	encoded, _ := json.Marshal(*words)
	if len(encoded) <= 400 {
		return words
	}
	return new(cut(*words, 64))
}

func recoverSetupState(state map[wire.MachineSetupStepID]queuedReport, data []byte) {
	for line := range bytes.SplitSeq(data, []byte("\n")) {
		var entry queuedReport
		if json.Unmarshal(line, &entry) != nil || entry.Step == "" {
			continue
		}
		before := state[entry.Step]
		legacy := entry.At.IsZero() && before.At.IsZero()
		if !entry.At.After(before.At) && !legacy {
			continue
		}
		entry.Detail, entry.Error = stateWords(entry.Detail), stateWords(entry.Error)
		state[entry.Step] = entry
	}
}

func appendReport(file string, data, line []byte, step wire.MachineSetupStepID) error {
	whole := data[:bytes.LastIndexByte(data, '\n')+1]
	if len(whole)+len(line) > reportsMost || len(whole) != len(data) {
		offset := reportOffset(file, len(whole))
		kept := compactReports(whole[offset:], len(line), step, reportsMost)
		if len(kept)+len(line) > reportsMost {
			return errors.New("set-up reports exceed 2 MiB after compaction")
		}
		return replaceReports(file, append(kept, line...))
	}
	// store-bounds: kind=log; size=2MiB; age=90d; applied=on write and hourly sweep
	f, err := os.OpenFile(file, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := f.Write(line); err != nil {
		return err
	}
	if store.SyncWrites {
		return f.Sync()
	}
	return nil
}

// compactReports keeps the latest unsent line for each step. Older running
// lines go first, then older states of the same step. Retained lines stay in order.
func compactReports(data []byte, incoming int, step wire.MachineSetupStepID, limit int) []byte {
	type line struct {
		data    []byte
		step    wire.MachineSetupStepID
		running bool
	}
	var lines []line
	latest := map[wire.MachineSetupStepID]int{}
	total := incoming
	for raw := range bytes.SplitAfterSeq(data, []byte("\n")) {
		var header struct {
			Step  wire.MachineSetupStepID `json:"step"`
			State wire.MachineSetupState  `json:"state"`
		}
		if json.Unmarshal(raw, &header) != nil || header.Step == "" {
			continue
		}
		latest[header.Step] = len(lines)
		lines = append(lines, line{data: raw, step: header.Step, running: header.State == wire.MachineSetupStateRunning})
		total += len(raw)
	}
	if step != "" {
		latest[step] = len(lines)
	}
	for _, running := range []bool{true, false} {
		for i, item := range lines {
			if total <= limit {
				break
			}
			if item.running == running && latest[item.step] != i {
				total -= len(item.data)
				lines[i].data = nil
			}
		}
	}
	kept := make([]byte, 0, total)
	for _, item := range lines {
		kept = append(kept, item.data...)
	}
	return kept
}

func expireReports(data []byte, cutoff time.Time) []byte {
	var kept []byte
	for raw := range bytes.SplitAfterSeq(data, []byte("\n")) {
		var entry struct {
			At time.Time `json:"recordedAt"`
		}
		if json.Unmarshal(raw, &entry) == nil && !entry.At.IsZero() && !entry.At.After(cutoff) {
			continue
		}
		kept = append(kept, raw...)
	}
	return kept
}

func reportOffset(file string, size int) int {
	data, err := os.ReadFile(file + ".sent")
	offset, parseErr := strconv.Atoi(string(data))
	if err != nil || parseErr != nil || offset < 0 || offset > size {
		return 0
	}
	return offset
}

func saveReportOffset(file string, offset int) error {
	// store-bounds: kind=key-value; count=1; size=20B; age=until-deleted; applied=on write
	return store.WriteAtomically(file+".sent", []byte(strconv.Itoa(offset)), 0o600)
}

func replaceReports(file string, data []byte) error {
	// Reset first. A stop between the writes can replay accepted reports, but cannot
	// move the offset past a report that has not been accepted.
	if err := saveReportOffset(file, 0); err != nil {
		return err
	}
	// store-bounds: not a store: compacts the existing report queue.
	return store.WriteAtomically(file, data, 0o600)
}

func sweepReports(root string, now time.Time) error {
	file := filepath.Join(root, ReportsFile)
	if _, err := os.Stat(file); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return withReportLock(root, func() error {
		info, err := os.Stat(file)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		cutoff := now.Add(-reportsAge)
		if err := sweepSetupState(root, data, cutoff); err != nil {
			return err
		}
		if !info.ModTime().After(cutoff) && len(data) > 0 {
			return replaceReports(file, nil)
		}
		offset := reportOffset(file, len(data))
		kept := expireReports(data[offset:], cutoff)
		if len(kept) != len(data)-offset {
			return replaceReports(file, kept)
		}
		return nil
	})
}

func sweepSetupState(root string, data []byte, cutoff time.Time) error {
	state, err := readSetupState(root)
	if err != nil {
		return err
	}
	recoverSetupState(state.Steps, data)
	latest := time.Time{}
	for id := range state.Steps {
		if at := state.Steps[id].At; at.After(latest) {
			latest = at
		}
	}
	if state.Installer == nil && !latest.IsZero() && !latest.After(cutoff) {
		if err := os.Remove(filepath.Join(root, setupStateFile)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	} else if len(state.Steps) > 0 {
		if err := saveSetupState(root, state); err != nil {
			return err
		}
	}
	return nil
}

// ReportBatch is a snapshot of the report queue. The file identity ties its offset
// to this copy. An append preserves that identity, and compaction changes it.
type ReportBatch struct {
	Data   []byte
	Offset int
	info   os.FileInfo
}

// ReadReportBatch reads a snapshot without holding a lock during delivery.
func ReadReportBatch(file string) (ReportBatch, error) {
	var batch ReportBatch
	err := withReportLock(filepath.Dir(file), func() error {
		var err error
		batch.info, err = os.Stat(file)
		if err != nil {
			return err
		}
		batch.Data, err = os.ReadFile(file)
		batch.Offset = reportOffset(file, len(batch.Data))
		return err
	})
	return batch, err
}

// Accept records the offset the control plane took. If the file was compacted while
// it answered, the next snapshot can replay a report with the same attempt.
func (b ReportBatch) Accept(file string, offset int) error {
	if offset <= b.Offset {
		return nil
	}
	return withReportLock(filepath.Dir(file), func() error {
		info, err := os.Stat(file)
		if err != nil {
			return err
		}
		if !os.SameFile(b.info, info) || reportOffset(file, int(info.Size())) >= offset {
			return nil
		}
		if offset > len(b.Data) {
			return fmt.Errorf("report offset %d exceeds the snapshot", offset)
		}
		return saveReportOffset(file, offset)
	})
}
