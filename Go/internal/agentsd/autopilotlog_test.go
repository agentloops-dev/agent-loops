package agentsd

import (
	"fmt"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func TestAutopilotTrimLog(t *testing.T) {
	t.Parallel()
	entries := make([]wire.AutopilotLogEntry, 0, autopilotLogRuns+5)
	for i := autopilotLogRuns + 5; i >= 1; i-- {
		entries = append(entries, wire.AutopilotLogEntry{Run: wire.Date(i), At: wire.Date(i), Kind: wire.AutopilotLogKindSkipped, Reason: "r"})
	}
	kept := autopilotTrimLog(entries)
	if len(kept) != autopilotLogRuns || kept[0].Run != wire.Date(autopilotLogRuns+5) || kept[len(kept)-1].Run != 6 {
		t.Fatalf("kept %d from %v to %v", len(kept), kept[0].Run, kept[len(kept)-1].Run)
	}
	burst := make([]wire.AutopilotLogEntry, 0, autopilotLogMost+10)
	for i := range autopilotLogMost + 10 {
		burst = append(burst, wire.AutopilotLogEntry{Run: 1, At: wire.Date(autopilotLogMost + 10 - i), Kind: wire.AutopilotLogKindPaused, Reason: "p"})
	}
	if got := autopilotTrimLog(burst); len(got) != autopilotLogMost || got[0].At != wire.Date(autopilotLogMost+10) {
		t.Fatalf("burst %d, first %v", len(got), got[0].At)
	}
}

func TestAutopilotSkipWaitCountsOpenPRs(t *testing.T) {
	t.Parallel()
	room := autopilotRoom{openPRs: 7, prLimit: 7}
	if got := room.skipWait(); got != "limit open-prs (7/7)" {
		t.Fatalf("%q", got)
	}
	if got := room.wait(); got != autopilotLimitPRs {
		t.Fatalf("status row %q", got)
	}
	near := autopilotRoom{capacity: wire.CapacityLevelNear}
	if got := near.skipWait(); got != "capacity near" {
		t.Fatalf("%q", got)
	}
}

func TestAutopilotRankReason(t *testing.T) {
	t.Parallel()
	if reason, place := autopilotRankReason(1); reason != "top of forge/next" || place == nil || *place != 1 {
		t.Fatalf("%q %v", reason, place)
	}
	if reason, place := autopilotRankReason(4); reason != "place 4 in forge/next" || place == nil || *place != 4 {
		t.Fatalf("%q %v", reason, place)
	}
	if _, place := autopilotRankReason(0); place != nil {
		t.Fatal(place)
	}
}

// The log keeps the last runs, records a skip only when its reason changes, keeps a pause from
// adding a skip in the same run, and stays when Autopilot is turned off (#8185).
func TestAutopilotLogDecisions(t *testing.T) {
	t.Parallel()

	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	dir := folder(t, c, 1)
	url := store.FolderURL(dir)

	d.autopilotBegin(dir)
	d.autopilotSetQuiet(dir, true, "capacity near")
	d.autopilotFinish(dir)
	d.autopilotBegin(dir)
	d.autopilotSetQuiet(dir, true, "capacity near")
	d.autopilotFinish(dir)

	var got wire.AutopilotLog
	mustUnmarshal(t, c.call(t, 2, "autopilot/log", map[string]any{"folder": url}), &got)
	if len(got.Entries) != 1 || got.Entries[0].Kind != wire.AutopilotLogKindSkipped || got.Entries[0].Reason != "capacity near" {
		t.Fatalf("%+v", got.Entries)
	}

	d.autopilotBegin(dir)
	d.autopilotSetQuiet(dir, false, "on hold")
	d.autopilotSetQuiet(dir, true, "limit open-prs (7/7)")
	d.autopilotFinish(dir)
	mustUnmarshal(t, c.call(t, 3, "autopilot/log", map[string]any{"folder": url}), &got)
	if len(got.Entries) != 2 || got.Entries[0].Reason != "limit open-prs (7/7)" {
		t.Fatalf("%+v", got.Entries)
	}

	d.autopilotBegin(dir)
	d.autopilotPause(dir, "#9", wire.AutopilotRowKindLead, "over budget", nil)
	d.autopilotSetQuiet(dir, true, "capacity full")
	d.autopilotFinish(dir)
	mustUnmarshal(t, c.call(t, 4, "autopilot/log", map[string]any{"folder": url}), &got)
	if len(got.Entries) != 3 || got.Entries[0].Kind != wire.AutopilotLogKindPaused || got.Entries[0].Reason != "over budget" {
		t.Fatalf("%+v", got.Entries)
	}

	// Recent stamps: the store drops a record whose time is past its age, so a year-2001 run would vanish.
	start := now()
	for i := 1; i <= autopilotLogRuns+1; i++ {
		at := start - wire.Date(autopilotLogRuns+2-i)
		d.autopilotRecord(dir, wire.AutopilotLogEntry{
			At: at, Run: at, Kind: wire.AutopilotLogKindSkipped, Reason: fmt.Sprintf("run %d", i),
		})
	}
	mustUnmarshal(t, c.call(t, 5, "autopilot/log", map[string]any{"folder": url}), &got)
	first := ""
	if len(got.Entries) > 0 {
		first = got.Entries[0].Reason
	}
	if len(got.Entries) != autopilotLogRuns || first != fmt.Sprintf("run %d", autopilotLogRuns+1) {
		t.Fatalf("%d entries, first %q", len(got.Entries), first)
	}
	if got.Entries[len(got.Entries)-1].Reason == "run 1" {
		t.Fatal("the oldest run was kept")
	}

	var st wire.AutopilotStatus
	mustUnmarshal(t, c.call(t, 6, "autopilot/set", map[string]any{"folder": url, "mode": "off"}), &st)
	mustUnmarshal(t, c.call(t, 7, "autopilot/log", map[string]any{"folder": url}), &got)
	if len(got.Entries) != autopilotLogRuns {
		t.Fatalf("off cleared the log: %d", len(got.Entries))
	}

	d.autopilotPause(dir, "#4", wire.AutopilotRowKindLane, "main red", nil)
	var resumed wire.AutopilotStatus
	mustUnmarshal(t, c.call(t, 8, "autopilot/resume", map[string]any{"folder": url, "ref": "#4"}), &resumed)
	mustUnmarshal(t, c.call(t, 9, "autopilot/log", map[string]any{"folder": url}), &got)
	if got.Entries[0].Kind != wire.AutopilotLogKindResumed || got.Entries[0].Reason != "" || got.Entries[0].Ref == nil || *got.Entries[0].Ref != "#4" {
		t.Fatalf("%+v", got.Entries[0])
	}
}
