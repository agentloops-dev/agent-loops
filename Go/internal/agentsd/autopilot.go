package agentsd

import (
	"cmp"
	"fmt"
	"log"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Autopilot's setting and its status (#5898, #10152). The setting is Folder.autopilot in the
// folder's record: off or a minimum priority, absent is off, with a label filter (any one of the
// labels, none for every issue). The status is what Autopilot did in the folder and why each
// issue waits: at most autopilotMostRows rows, kept in autopilot-status.json, one entry for each
// folder. The loop (autopilotrun.go, #5899) calls autopilotNoteRun. With the mode off the status
// has no rows.

const (
	autopilotMostRows  = 100
	autopilotRefBytes  = 200
	autopilotWhyBytes  = 200
	// autopilotMostLabels and autopilotLabelBytes bound the label filter, as the schema does.
	autopilotMostLabels = 20
	autopilotLabelBytes = 100
	autopilotSetByLeft = "this machine"
	autopilotPaused    = "autopilot.paused"
	autopilotResumed   = "autopilot.resumed"
	autopilotStarted   = "autopilot.started"
)

// autopilotRecord is one folder's status as kept.
type autopilotRecord struct {
	LastRunAt *wire.Date          `json:"lastRunAt,omitzero"`
	Rows      []wire.AutopilotRow `json:"rows"`
	Updated   wire.Date           `json:"updated"`
}

func (d *Daemon) autopilotPath() string {
	return filepath.Join(d.Store.Loc.Root, "autopilot-status.json")
}

// openAutopilot opens the status file, which evicts: it is a record of what the loop did, and the
// loop makes it again. An entry is a folder's whole status, at most 100 rows.
func (d *Daemon) openAutopilot() *store.JSONFile[autopilotRecord] {
	return smallFile(d, store.Spec{Name: "autopilot-status.json", Kind: "key-value", Scope: "machine",
		Bounds: store.Bounds{MaxRecordBytes: 64 << 10, MaxCount: 1000, MaxAge: store.MaxAge, Action: store.EvictOldest}},
		d.autopilotPath, func(r *autopilotRecord) *wire.Date { return &r.Updated })
}

// autopilotModeOf is the folder's mode: absent is off.
func autopilotModeOf(p *wire.Folder) wire.AutopilotMode {
	if p.Autopilot == nil {
		return wire.AutopilotModeOff
	}
	return normalizeAutopilotMode(p.Autopilot.Mode)
}

// autopilotStatus is what Autopilot did in the folder, the newest row first.
func (d *Daemon) autopilotStatus(r wire.AutopilotRequest) (wire.AutopilotStatus, error) {
	folder := store.FolderPath(r.Folder)
	if _, ok := d.summaryFor(folder); !ok {
		return wire.AutopilotStatus{}, noSuchFolder(folder + " is not a folder.")
	}
	p, i, _ := d.folderRecord(folder)
	st := wire.AutopilotStatus{Mode: wire.AutopilotModeOff, Rows: []wire.AutopilotRow{}}
	if i >= 0 {
		st.Mode = autopilotModeOf(&p)
		st.Labels = autopilotLabelsOf(&p)
	}
	if st.Mode == wire.AutopilotModeOff {
		return st, nil
	}
	entries, err := d.autopilotFile.Read()
	if err != nil {
		return wire.AutopilotStatus{}, &Error{Code: CodeInternal, Message: "Autopilot's status could not be read: " + err.Error()}
	}
	if e, ok := entries[folder]; ok {
		st.LastRunAt = e.LastRunAt
		st.Rows = append(st.Rows, d.autopilotRowsNotEnded(folder, e.Rows)...)
	}
	return st, nil
}

// A started row can stay in the file after its session is gone. Check the local store
// first and use the project count for lanes started on another machine.
func (d *Daemon) autopilotRowsNotEnded(folder string, rows []wire.AutopilotRow) []wire.AutopilotRow {
	out := make([]wire.AutopilotRow, 0, len(rows))
	remote := func() projectCount {
		d.countProject(folder)
		count, _ := d.projectCountOf(folder)
		return count
	}
	count := sync.OnceValue(remote)
	for _, r := range rows {
		// Older daemons left a waiting main row after CI recovered.
		if r.Ref == autopilotMainRef && r.State != wire.AutopilotRowStatePaused {
			continue
		}
		if r.State == wire.AutopilotRowStateStarted && r.Session != nil {
			if a := d.Store.Agent(*r.Session); a != nil {
				if sessionEnded(a) {
					continue
				}
			} else {
				c := count()
				active := func(a wire.Agent) bool { return a.ID == *r.Session && !sessionEnded(&a) }
				if !slices.ContainsFunc(c.helpers, active) && !slices.ContainsFunc(c.queued, active) {
					continue
				}
			}
		}
		out = append(out, r)
	}
	return out
}

// sessionEnded says a holds no place any more: it is not kept, it is archived, or it was asked
// to be archived.
func sessionEnded(a *wire.Agent) bool {
	return a == nil || a.State == wire.AgentStateArchived || a.ArchiveRequest != nil && a.ArchiveRequest.Requested != nil
}

func clientSetBy(c *Client) string {
	if c != nil {
		if a := c.actor(); a != nil {
			if a.UserName != nil && *a.UserName != "" {
				return *a.UserName
			}
			if a.User != "" {
				return a.User
			}
		}
	}
	return autopilotSetByLeft
}

func normalizeAutopilotMode(mode wire.AutopilotMode) wire.AutopilotMode {
	if mode == "on" {
		return wire.AutopilotModeLowest
	}
	return mode
}

// setAutopilot chooses what Autopilot starts in a folder. Off is no key. Enabling it for one
// folder of a project turns it off for the project's other folders on this machine.
func (d *Daemon) setAutopilot(c *Client, r wire.AutopilotSetRequest) (wire.AutopilotStatus, error) {
	folder := store.FolderPath(r.Folder)
	if _, ok := d.summaryFor(folder); !ok {
		return wire.AutopilotStatus{}, noSuchFolder(folder + " is not a folder.")
	}
	r.Mode = normalizeAutopilotMode(r.Mode)
	labels, err := autopilotLabelList(r.Labels)
	if err != nil {
		return wire.AutopilotStatus{}, err
	}
	switch r.Mode {
	case wire.AutopilotModeOff, wire.AutopilotModeUrgent, wire.AutopilotModeHigh, wire.AutopilotModeMedium,
		wire.AutopilotModeNone, wire.AutopilotModeLow, wire.AutopilotModeLowest:
	default:
		return wire.AutopilotStatus{}, Invalid("Autopilot mode %q must be off or a minimum priority (urgent, high, medium, none, low, lowest).", r.Mode)
	}
	var others []string
	if r.Mode != wire.AutopilotModeOff {
		others = d.autopilotSiblings(folder)
	}
	setBy, at := clientSetBy(c), now()
	if err := d.editRecord(folder, func(p *wire.Folder) {
		if r.Mode == wire.AutopilotModeOff {
			p.Autopilot = nil
		} else {
			if r.Labels == nil && p.Autopilot != nil {
				labels = p.Autopilot.Labels
			}
			p.Autopilot = &wire.FolderAutopilot{Mode: r.Mode, SetBy: cutJSON(setBy, 200), SetAt: at, Labels: labels}
		}
	}); err != nil {
		return wire.AutopilotStatus{}, err
	}
	if r.Mode == wire.AutopilotModeOff {
		d.autopilotForget(folder)
	}
	for _, o := range others {
		if err := d.editRecord(o, func(p *wire.Folder) { p.Autopilot = nil }); err != nil {
			log.Printf("autopilot: %s could not be turned off: %v", o, err)
			continue
		}
		d.autopilotForget(o)
		if _, err := d.sendFolder(o); err != nil {
			log.Printf("autopilot: %s: %v", o, err)
		}
	}
	if _, err := d.sendFolder(folder); err != nil {
		return wire.AutopilotStatus{}, err
	}
	return d.autopilotStatus(wire.AutopilotRequest{Folder: r.Folder})
}

// autopilotLabelList is the label filter as kept: trimmed, without empty names or a second copy
// of a name in another case, at most autopilotMostLabels of at most autopilotLabelBytes each.
func autopilotLabelList(in []string) ([]string, error) {
	var out []string
	for _, l := range in {
		l = strings.TrimSpace(l)
		switch {
		case l == "" || slices.ContainsFunc(out, func(o string) bool { return strings.EqualFold(o, l) }):
			continue
		case len(l) > autopilotLabelBytes:
			return nil, Invalid("An Autopilot label has at most %d bytes.", autopilotLabelBytes)
		}
		out = append(out, l)
	}
	if len(out) > autopilotMostLabels {
		return nil, Invalid("Autopilot takes at most %d labels.", autopilotMostLabels)
	}
	return out, nil
}

// autopilotSiblings is the other folders of the folder's project on this machine that have
// Autopilot on.
func (d *Daemon) autopilotSiblings(folder string) []string {
	id, _, _ := d.folderProject(folder)
	if id == "" {
		return nil
	}
	var out []string
	for _, p := range d.Store.Folders() {
		f := store.FolderPath(p.Folder)
		if f == folder || p.Autopilot == nil || p.Autopilot.Mode == wire.AutopilotModeOff {
			continue
		}
		if other, _, _ := d.folderProject(f); other == id {
			out = append(out, f)
		}
	}
	slices.Sort(out)
	return out
}

// resumeAutopilot drops the paused row of ref in the folder, raises autopilot.resumed with the
// reason that was cleared, and wakes the loop. A ref that is not paused is left as it is.
func (d *Daemon) resumeAutopilot(r wire.AutopilotResumeRequest) (wire.AutopilotStatus, error) {
	folder := store.FolderPath(r.Folder)
	if _, ok := d.summaryFor(folder); !ok {
		return wire.AutopilotStatus{}, noSuchFolder(folder + " is not a folder.")
	}
	cleared, err := d.autopilotClearPause(folder, r.Ref)
	if err != nil {
		return wire.AutopilotStatus{}, &Error{Code: CodeInternal, Message: "Autopilot's status could not be written: " + err.Error()}
	}
	if cleared != nil {
		at := now()
		// A person resumed it. The reason stays empty, so the line names the item and not the old pause.
		d.autopilotRecordResume(folder, cleared.Ref, cleared.Kind, "", at)
		d.autopilotHear(&wire.Event{Name: "forge.changed"})
	}
	return d.autopilotStatus(wire.AutopilotRequest{Folder: r.Folder})
}

// autopilotClearPause removes the paused row and raises the resume event once.
func (d *Daemon) autopilotClearPause(folder, ref string) (*wire.AutopilotRow, error) {
	var cleared *wire.AutopilotRow
	err := d.autopilotFile.Update(func(m map[string]autopilotRecord) error {
		e := m[folder]
		for i, row := range e.Rows {
			if row.Ref == ref && row.State == wire.AutopilotRowStatePaused {
				cleared = &row
				e.Rows = slices.Delete(e.Rows, i, i+1)
				e.Updated = now()
				m[folder] = e
				break
			}
		}
		return nil
	})
	if err == nil && cleared != nil {
		d.raise(autopilotDraft(autopilotResumed, folder, "resumed", ref, map[string]string{"ref": ref, "reason": cleared.Reason}, now()))
	}
	return cleared, err
}

// autopilotForget drops the folder's status rows. The activity log stays: turning Autopilot off
// does not forget what it did (#8185).
func (d *Daemon) autopilotForget(folder string) {
	if err := d.autopilotFile.Update(func(m map[string]autopilotRecord) error {
		delete(m, folder)
		return nil
	}); err != nil {
		log.Printf("autopilot: %s: status not cleared: %v", folder, err)
	}
}

// autopilotNote records one row of the folder's status, as autopilotNoteRows does.
func (d *Daemon) autopilotNote(folder string, row wire.AutopilotRow) error { //nolint:gocritic // hugeParam: the row is passed on
	return d.autopilotNoteRows(folder, []wire.AutopilotRow{row}, false)
}

// autopilotNoteRun records the rows of one run's issues, and drops the waiting rows of issues the
// run did not see (taken, closed or no longer labelled) and the rows of older daemons' leads.
func (d *Daemon) autopilotNoteRun(folder string, rows []wire.AutopilotRow) error {
	return d.autopilotNoteRows(folder, rows, true)
}

// autopilotNoteRows records rows of the folder's status: a row is by its ref, so a new one for a
// ref replaces the old. A row's time, since, stays while its state and reason stay. It raises
// autopilot.started when a row starts a session, autopilot.paused when one becomes paused and
// autopilot.resumed when one stops being paused. With sweep, a waiting row that rows does not
// name, and a lead's row (#10152), are dropped. The status keeps the newest 100 rows.
func (d *Daemon) autopilotNoteRows(folder string, rows []wire.AutopilotRow, sweep bool) error {
	at := now()
	type change struct {
		row wire.AutopilotRow
		was *wire.AutopilotRow
	}
	changes := make([]change, 0, len(rows))
	err := d.autopilotFile.Update(func(m map[string]autopilotRecord) error {
		e := m[folder]
		named := make(map[string]bool, len(rows))
		for i := range rows {
			rows[i].Ref = cutJSON(rows[i].Ref, autopilotRefBytes)
			rows[i].Reason = cutJSON(rows[i].Reason, autopilotWhyBytes)
			named[rows[i].Ref] = true
		}
		old := map[string]wire.AutopilotRow{}
		kept := make([]wire.AutopilotRow, 0, len(e.Rows)+len(rows))
		for _, r := range e.Rows {
			switch {
			case named[r.Ref]:
				old[r.Ref] = r
			case sweep && r.Ref != autopilotMainRef && (r.Kind == wire.AutopilotRowKindLead || r.State == wire.AutopilotRowStateWaiting):
			default:
				kept = append(kept, r)
			}
		}
		changes = changes[:0]
		for _, row := range rows { //nolint:gocritic // rangeValCopy: the body changes its own copy
			c := change{row: row}
			if was, ok := old[row.Ref]; ok {
				c.was = &was
			}
			if c.was != nil && c.was.State == row.State && c.was.Reason == row.Reason {
				c.row.Since = c.was.Since
			} else {
				c.row.Since = at
			}
			kept = append(kept, c.row)
			changes = append(changes, c)
		}
		slices.SortStableFunc(kept, func(a, b wire.AutopilotRow) int { return cmp.Compare(b.Since, a.Since) })
		if len(kept) > autopilotMostRows {
			kept = kept[:autopilotMostRows]
		}
		m[folder] = autopilotRecord{LastRunAt: &at, Rows: kept, Updated: at}
		return nil
	})
	if err != nil {
		return err
	}
	for i := range changes {
		d.autopilotRaiseChange(folder, &changes[i].row, changes[i].was, at)
	}
	return nil
}

// autopilotRaiseChange raises autopilot.started, autopilot.paused or autopilot.resumed when the
// row's state changed from was (nil for a new row) that way.
func (d *Daemon) autopilotRaiseChange(folder string, row, was *wire.AutopilotRow, at wire.Date) {
	switch {
	case row.State == wire.AutopilotRowStateStarted && (was == nil || was.State != wire.AutopilotRowStateStarted):
		session := ""
		if row.Session != nil {
			session = string(*row.Session)
		}
		d.raise(autopilotDraft(autopilotStarted, folder, "started", row.Ref, map[string]string{"ref": row.Ref, "session": session}, at))
	case row.State == wire.AutopilotRowStatePaused && (was == nil || was.State != wire.AutopilotRowStatePaused):
		d.raise(autopilotDraft(autopilotPaused, folder, "paused: "+row.Reason, row.Ref, map[string]string{"ref": row.Ref, "reason": row.Reason}, at))
	case was != nil && was.State == wire.AutopilotRowStatePaused && row.State != wire.AutopilotRowStatePaused:
		d.raise(autopilotDraft(autopilotResumed, folder, "resumed", row.Ref, map[string]string{"ref": row.Ref, "reason": was.Reason}, at))
	}
}

func autopilotDraft(name, folder, what, ref string, details map[string]string, at wire.Date) wire.EventDraft {
	return wire.EventDraft{Name: name, At: at, Scope: folderScope(folder), Details: details,
		Sentence: fmt.Sprintf("Autopilot %s for %s.", what, ref)}
}
