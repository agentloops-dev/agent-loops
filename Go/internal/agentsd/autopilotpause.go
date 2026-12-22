package agentsd

import (
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/citimings"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Autopilot stops itself when main goes bad (#5902). It starts nothing new, and says why in
// autopilot/status with autopilot.paused, while main is red for more than autopilotMainRedFor:
// the latest ci.yml runs on the default branch fail, as Fix main reads them. The folder's row
// "main" is paused; it resumes when main is green. The pause tells the person once, with a notice
// on a session of the folder. Epics, and their pause over budget, are gone (#10152).

const (
	autopilotMainRedFor = 60 * time.Minute
	autopilotMainRef    = "main"
	autopilotMainFlow   = "ci.yml"
	autopilotNoticeKey  = "autopilot:"
	// autopilotCILook is how far back the runs of main are read.
	autopilotCILook = 7 * 24 * time.Hour
)

// mainRedSince is when main went red: the end of the first of the failed runs of the default
// branch's workflow that run on until the newest one, which must itself be failed. A run that
// was cancelled or skipped says nothing; a re-run counts by its newest attempt. False when main
// is green, or no run is known.
func mainRedSince(runs []citimings.Run, workflow string) (time.Time, bool) {
	latest := map[string]citimings.Run{}
	for i := range runs {
		r := &runs[i]
		if !r.Default || r.Tag || r.Workflow != workflow || r.Event == "pull_request" {
			continue
		}
		switch r.Conclusion {
		case "success", "failure", "timed_out":
		default:
			continue
		}
		if o, ok := latest[r.Ref]; !ok || r.Attempt > o.Attempt {
			latest[r.Ref] = *r
		}
	}
	list := make([]citimings.Run, 0, len(latest))
	for _, r := range latest { //nolint:gocritic // rangeValCopy: a map value cannot be read by pointer
		list = append(list, r)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Made < list[j].Made })
	var since time.Time
	for i := len(list) - 1; i >= 0 && list[i].Conclusion != "success"; i-- {
		since = list[i].MadeAt().Add(time.Duration(list[i].Ended * float64(time.Second)))
	}
	return since, !since.IsZero()
}

// autopilotMainRed is how long the folder's main has been red, or false when it is green, is not
// read, or has been red for no more than autopilotMainRedFor.
func (d *Daemon) autopilotMainRed(folder string) (since time.Time, red bool) {
	r := d.folderRepo(folder)
	if r.path == "" || !ciReads(r.forge) {
		return time.Time{}, false
	}
	at := nowFunc()
	runs, err := d.ciTimings().Runs(citimings.Repo{Forge: r.forge, Path: strings.ToLower(r.path)}, at.Add(-autopilotCILook), at.Add(time.Hour))
	if err != nil {
		return time.Time{}, false
	}
	since, red = mainRedSince(runs, autopilotMainFlow)
	return since, red && at.Sub(since) > autopilotMainRedFor
}

// autopilotMainWords is the pause's reason for main.
func autopilotMainWords(since time.Time) string {
	return "main has been red since " + since.Local().Format("15:04") + ". Autopilot starts nothing until main is green."
}

// autopilotRowState is the state of the folder's row for ref, "" when it has none.
func (d *Daemon) autopilotRowState(folder, ref string) wire.AutopilotRowState {
	entries, err := d.autopilotFile.Read()
	if err != nil {
		return ""
	}
	for _, r := range entries[folder].Rows {
		if r.Ref == ref {
			return r.State
		}
	}
	return ""
}

// autopilotPause records a paused row. When the row was not paused it also tells the person, once,
// with a notice on the folder's newest session.
func (d *Daemon) autopilotPause(folder, ref, why string) {
	first := d.autopilotRowState(folder, ref) != wire.AutopilotRowStatePaused
	kind := wire.AutopilotRowKindLane
	if err := d.autopilotNote(folder, wire.AutopilotRow{Ref: ref, Kind: kind, State: wire.AutopilotRowStatePaused, Reason: why}); err != nil || !first {
		return
	}
	d.autopilotRecordPause(folder, ref, kind, why)
	if agent, ok := d.autopilotNoticeAgent(folder); ok {
		id := autopilotNoticeKey + folder + "\t" + ref
		d.attentionMu.Lock()
		d.notices = append(slices.DeleteFunc(d.notices, func(n postedNotice) bool { return n.id == id }),
			postedNotice{id: id, agentID: agent, raised: now(), h3: "Autopilot paused " + issueWords(ref) + ". " + why})
		d.attentionMu.Unlock()
		d.reconsider()
	}
}

// autopilotNoticeAgent is the session a notice goes on: the newest session of the folder that is
// not archived.
func (d *Daemon) autopilotNoticeAgent(folder string) (wire.UUID, bool) {
	var best *wire.Agent
	agents := d.Store.Agents()
	for i := range agents {
		a := &agents[i]
		if a.State == wire.AgentStateArchived || folderPath(a) != folder {
			continue
		}
		if best == nil || a.CreatedAt > best.CreatedAt {
			best = a
		}
	}
	if best == nil {
		return "", false
	}
	return best.ID, true
}
