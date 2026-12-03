package agentsd

import (
	"fmt"
	"log"
	"path/filepath"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/diskjson"
	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Autopilot's activity log (#8185). The status (autopilot.go) is what is true now. The log is
// what each run decided: a start, a pause, a resume, or one skip when a run started nothing.
// A skip is kept only when its reason differs from the newest entry, so a reason that holds
// does not add a line every ten minutes. The file keeps the last autopilotLogRuns runs, and
// at most autopilotLogMost entries, because one run can pause many epics. Turning Autopilot
// off clears the status and leaves the log.

const (
	autopilotLogRuns = 200
	autopilotLogMost = 500
)

// autopilotLogRecord is one folder's log, newest entry first.
type autopilotLogRecord struct {
	Entries []wire.AutopilotLogEntry `json:"entries"`
	Updated wire.Date                `json:"updated"`
}

// autopilotPassState is the run a folder is in, and why each side started nothing.
type autopilotPassState struct {
	at        wire.Date
	leadQuiet string
	laneQuiet string
	laneSet   bool
}

func (d *Daemon) autopilotLogPath() string {
	return filepath.Join(d.Store.Loc.Root, "autopilot-log.json")
}

// openAutopilotLog opens the activity log. It evicts: the loop writes it again, and a folder
// that Autopilot has not touched for store.MaxAge drops out.
func (d *Daemon) openAutopilotLog() *store.JSONFile[autopilotLogRecord] {
	return smallFile(d, store.Spec{Name: "autopilot-log.json", Kind: "key-value", Scope: "machine",
		Bounds: store.Bounds{MaxRecordBytes: 512 << 10, MaxCount: 1000, MaxAge: store.MaxAge, Action: store.EvictOldest}},
		d.autopilotLogPath, func(r *autopilotLogRecord) *wire.Date { return &r.Updated })
}

// autopilotLog is the folder's activity, newest first. The mode does not hide it.
func (d *Daemon) autopilotLog(r wire.AutopilotRequest) (wire.AutopilotLog, error) {
	folder := store.FolderPath(r.Folder)
	if _, ok := d.summaryFor(folder); !ok {
		return wire.AutopilotLog{}, noSuchFolder(folder + " is not a folder.")
	}
	entries, err := d.autopilotLogFile.Read()
	if err != nil {
		return wire.AutopilotLog{}, &Error{Code: CodeInternal, Message: "Autopilot's activity could not be read: " + err.Error()}
	}
	out := wire.AutopilotLog{Entries: []wire.AutopilotLogEntry{}}
	if e, ok := entries[folder]; ok {
		out.Entries = append(out.Entries, e.Entries...)
		if e.Updated != 0 {
			u := e.Updated
			out.Updated = &u
		}
	}
	return out, nil
}

// autopilotBegin marks the start of one folder's pass. Pauses and starts in the pass share at.
// It also stamps the status, so a pass that notes no row still has a last-run time.
func (d *Daemon) autopilotBegin(folder string) wire.Date {
	// The store keeps a date to the millisecond. The stamp is that value, so a pause written
	// now still counts as this run when the log is read back.
	at := autopilotDiskDate(now())
	d.autopilotRunMu.Lock()
	if d.autopilotPass == nil {
		d.autopilotPass = map[string]autopilotPassState{}
	}
	d.autopilotPass[folder] = autopilotPassState{at: at}
	d.autopilotRunMu.Unlock()
	if err := d.autopilotFile.Update(func(m map[string]autopilotRecord) error {
		e := m[folder]
		e.LastRunAt = &at
		if e.Rows == nil {
			e.Rows = []wire.AutopilotRow{}
		}
		e.Updated = at
		m[folder] = e
		return nil
	}); err != nil {
		log.Printf("autopilot: %s: last run not stamped: %v", folder, err)
	}
	return at
}

// autopilotSetQuiet keeps why one side of the pass started nothing. An empty quiet means that
// side had nothing to say. lane is the lane side.
func (d *Daemon) autopilotSetQuiet(folder string, lane bool, quiet string) {
	d.autopilotRunMu.Lock()
	defer d.autopilotRunMu.Unlock()
	if d.autopilotPass == nil {
		d.autopilotPass = map[string]autopilotPassState{}
	}
	p := d.autopilotPass[folder]
	if p.at == 0 {
		p.at = now()
	}
	if lane {
		p.laneQuiet, p.laneSet = quiet, true
	} else {
		p.leadQuiet = quiet
	}
	d.autopilotPass[folder] = p
}

// autopilotFinish records one skip when the pass started nothing and logged nothing, and only
// when that reason differs from the newest entry. The lane's reason wins when it has one.
func (d *Daemon) autopilotFinish(folder string) {
	d.autopilotRunMu.Lock()
	p := d.autopilotPass[folder]
	delete(d.autopilotPass, folder)
	d.autopilotRunMu.Unlock()
	if p.at == 0 || d.autopilotLoggedSince(folder, p.at) {
		return
	}
	reason := p.leadQuiet
	if p.laneSet && p.laneQuiet != "" {
		reason = p.laneQuiet
	}
	if reason == "" {
		reason = "nothing is ready"
	}
	d.autopilotSkip(folder, p.at, reason)
}

// autopilotLeadQuiet is why a lead pass started nothing. A start, or a failed start, decides it.
// An open-PR limit names the count. An epic that is only paused still names its pause, so the
// next quiet pass does not add a second line for the same reason.
func autopilotLeadQuiet(outcomes []autopilotOutcome, started bool, failed string, room autopilotRoom) string {
	if started {
		return ""
	}
	if failed != "" {
		return failed
	}
	why := ""
	for _, o := range outcomes {
		if o.over || o.why == "" || o.why == "one lead a run" {
			continue
		}
		why = o.why
		break
	}
	if why == "" {
		for _, o := range outcomes {
			if o.over && o.why != "" {
				why = o.why
				break
			}
		}
	}
	return autopilotCountPRs(why, room)
}

// skipWait is wait with the open-PR count, for the activity line only. The status row stays
// "limit open-prs", with no count.
func (r autopilotRoom) skipWait() string {
	return autopilotCountPRs(r.wait(), r)
}

func autopilotCountPRs(why string, room autopilotRoom) string {
	if why == autopilotLimitPRs && room.prLimit > 0 && room.openPRs >= 0 {
		return fmt.Sprintf("%s (%d/%d)", autopilotLimitPRs, room.openPRs, room.prLimit)
	}
	return why
}

// autopilotRankReason is the rank a start acted on. Place 1, or none, is the top.
func autopilotRankReason(place int64) (string, *int64) {
	if place <= 1 {
		if place >= 1 {
			return "top of forge/next", autopilotI64(place)
		}
		return "top of forge/next", nil
	}
	return fmt.Sprintf("place %d in forge/next", place), autopilotI64(place)
}

func (d *Daemon) autopilotRecordStart(folder string, kind wire.AutopilotLogKind, ref string, role wire.AutopilotRowKind, id wire.UUID, place int64, machine string) {
	reason, rank := autopilotRankReason(place)
	e := wire.AutopilotLogEntry{
		Kind: kind, Reason: reason, Ref: autopilotStr(ref), Role: autopilotKind(role),
		Session: autopilotUUID(id), Place: rank,
	}
	if machine != "" {
		e.Machine = autopilotStr(machine)
	}
	d.autopilotRecord(folder, e)
}

// autopilotRecordRepair records a lane whose start was saved and whose note was not (#8113).
// It names no rank: the pass that started it is already gone.
func (d *Daemon) autopilotRecordRepair(folder, ref string, id wire.UUID) {
	if d.autopilotLoggedSession(folder, id) {
		return
	}
	role := wire.AutopilotRowKindLane
	d.autopilotRecord(folder, wire.AutopilotLogEntry{
		Kind: wire.AutopilotLogKindStartedLane, Ref: autopilotStr(ref), Role: &role, Session: autopilotUUID(id),
	})
}

func (d *Daemon) autopilotRecordPause(folder, ref string, kind wire.AutopilotRowKind, why string) {
	d.autopilotRecord(folder, wire.AutopilotLogEntry{
		Kind: wire.AutopilotLogKindPaused, Reason: why, Ref: autopilotStr(ref), Role: autopilotKind(kind),
	})
}

// autopilotRecordResume records a resume. at is the person resume's own time, so it is its own
// run; zero uses the pass that is underway.
func (d *Daemon) autopilotRecordResume(folder, ref string, kind wire.AutopilotRowKind, why string, at wire.Date) {
	e := wire.AutopilotLogEntry{
		Kind: wire.AutopilotLogKindResumed, Reason: why, Ref: autopilotStr(ref), Role: autopilotKind(kind),
	}
	if at != 0 {
		e.At, e.Run = at, at
	}
	d.autopilotRecord(folder, e)
}

func (d *Daemon) autopilotRecord(folder string, e wire.AutopilotLogEntry) {
	if d.autopilotLogFile == nil {
		return
	}
	if e.At == 0 {
		e.At = now()
	}
	e.At = autopilotDiskDate(e.At)
	if e.Run == 0 {
		e.Run = d.autopilotRunStamp(folder, e.At)
	}
	e.Run = autopilotDiskDate(e.Run)
	e.Reason = cutJSON(e.Reason, autopilotWhyBytes)
	if e.Ref != nil {
		e.Ref = autopilotStr(cutJSON(*e.Ref, autopilotRefBytes))
	}
	if e.Machine != nil {
		e.Machine = autopilotStr(cutJSON(*e.Machine, autopilotRefBytes))
	}
	err := d.autopilotLogFile.Update(func(m map[string]autopilotLogRecord) error {
		rec := m[folder]
		rec.Entries = autopilotTrimLog(append([]wire.AutopilotLogEntry{e}, rec.Entries...))
		rec.Updated = e.At
		m[folder] = rec
		return nil
	})
	if err != nil {
		log.Printf("autopilot: %s: activity not kept: %v", folder, err)
	}
}

// autopilotSkip records one skip for this run, unless the run already has an entry or the
// newest entry already gives this reason.
func (d *Daemon) autopilotSkip(folder string, run wire.Date, reason string) {
	if d.autopilotLogFile == nil {
		return
	}
	reason = cutJSON(reason, autopilotWhyBytes)
	at := autopilotDiskDate(now())
	run = autopilotDiskDate(run)
	err := d.autopilotLogFile.Update(func(m map[string]autopilotLogRecord) error {
		rec := m[folder]
		if autopilotRunHas(rec.Entries, run) {
			return nil
		}
		if len(rec.Entries) > 0 && rec.Entries[0].Reason == reason {
			return nil
		}
		e := wire.AutopilotLogEntry{At: at, Run: run, Kind: wire.AutopilotLogKindSkipped, Reason: reason}
		rec.Entries = autopilotTrimLog(append([]wire.AutopilotLogEntry{e}, rec.Entries...))
		rec.Updated = at
		m[folder] = rec
		return nil
	})
	if err != nil {
		log.Printf("autopilot: %s: activity not kept: %v", folder, err)
	}
}

func (d *Daemon) autopilotRunStamp(folder string, fallback wire.Date) wire.Date {
	d.autopilotRunMu.Lock()
	defer d.autopilotRunMu.Unlock()
	if p, ok := d.autopilotPass[folder]; ok && p.at != 0 {
		return p.at
	}
	return fallback
}

func (d *Daemon) autopilotLoggedSince(folder string, run wire.Date) bool {
	if d.autopilotLogFile == nil || run == 0 {
		return false
	}
	m, err := d.autopilotLogFile.Read()
	if err != nil {
		return false
	}
	return autopilotRunHas(m[folder].Entries, run)
}

func (d *Daemon) autopilotLoggedSession(folder string, id wire.UUID) bool {
	if d.autopilotLogFile == nil {
		return false
	}
	m, err := d.autopilotLogFile.Read()
	if err != nil {
		return false
	}
	for _, e := range m[folder].Entries {
		if e.Session != nil && *e.Session == id {
			return true
		}
	}
	return false
}

func autopilotRunHas(entries []wire.AutopilotLogEntry, run wire.Date) bool {
	for _, e := range entries {
		if e.Run == run {
			return true
		}
	}
	return false
}

// autopilotTrimLog keeps the newest autopilotLogRuns runs, and at most autopilotLogMost
// entries. entries is newest first. A run is one shared Run time.
func autopilotTrimLog(entries []wire.AutopilotLogEntry) []wire.AutopilotLogEntry {
	seen := map[wire.Date]bool{}
	runs := 0
	kept := make([]wire.AutopilotLogEntry, 0, len(entries))
	for _, e := range entries {
		if !seen[e.Run] {
			if runs == autopilotLogRuns {
				break
			}
			seen[e.Run] = true
			runs++
		}
		kept = append(kept, e)
		if len(kept) == autopilotLogMost {
			break
		}
	}
	return kept
}

// autopilotDiskDate is at as the store will read it back: milliseconds, half a millisecond up.
func autopilotDiskDate(at wire.Date) wire.Date {
	d, err := diskjson.ParseDate(diskjson.FormatDate(at))
	if err != nil {
		return at
	}
	return d
}

func autopilotStr(s string) *string { return &s }

func autopilotKind(k wire.AutopilotRowKind) *wire.AutopilotRowKind { return &k }

func autopilotUUID(id wire.UUID) *wire.UUID { return &id }

func autopilotI64(n int64) *int64 { return &n }
