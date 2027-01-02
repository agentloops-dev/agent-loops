package agentsd

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func diskNotices(t *testing.T, c *conn, id int) []wire.Need {
	t.Helper()
	var pending wire.AttentionPending
	if err := json.Unmarshal(c.call(t, id, "attention/pending", nil), &pending); err != nil {
		t.Fatal(err)
	}
	var out []wire.Need
	for i := range pending.Needs {
		n := &pending.Needs[i]
		if n.Kind == wire.NeedKindNotice && n.ID.Notice != nil && strings.HasPrefix(*n.ID.Notice, diskNoticePrefix) {
			out = append(out, *n)
		}
	}
	return out
}

// A volume that becomes critical is one notice of the machine's (#3682), with no chat, and
// it is taken back when the volume climbs back.
func TestACriticalDiskIsOneNoticeUntilItClimbsBack(t *testing.T) {
	t.Parallel()

	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	alarm := wire.DiskAlarm{Reading: wire.DiskReading{Volume: "Macintosh HD", Mount: "/", FreeBytes: 1_500_000_000, TotalBytes: 100e9},
		Level: wire.DiskLevelCritical, Threshold: 2e9}
	d.postDiskNotice(&alarm)
	d.postDiskNotice(&alarm)
	got := diskNotices(t, c, 1)
	if len(got) != 1 || got[0].AgentID != nil || *got[0].ID.Notice != "disk:/" || got[0].Headline.H2 != diskNoticeTitle ||
		got[0].Headline.H3 != "Macintosh HD has 1.5 GB free. Agents stop when it is full." {
		t.Fatalf("%+v", got)
	}
	// Not taken from the person's bucket, and not a Needs you row.
	if n := d.waitingCount(); n != 0 {
		t.Fatalf("waiting %d", n)
	}
	d.withdrawDiskNotice("/")
	if got := diskNotices(t, c, 2); len(got) != 0 {
		t.Fatalf("still posted: %+v", got)
	}
	// Critical again: a new notice.
	d.postDiskNotice(&alarm)
	if got := diskNotices(t, c, 3); len(got) != 1 {
		t.Fatalf("%+v", got)
	}
}

// A test's daemon reads a disk with room (#6390): the Mac's own disk, however full, puts no
// notice in its Needs you. A test that names a full disk gets the notice from the disk check
// itself, and loses it when the disk has room again.
func TestATestDaemonReadsItsOwnDisk(t *testing.T) {
	t.Parallel()

	d, c := start(t, t.TempDir())
	d.checkDisk()
	if alarms := d.diskState().Alarms; len(alarms) != 0 {
		t.Fatalf("a test daemon's disk is low: %+v", alarms)
	}
	if got := diskNotices(t, c, 1); len(got) != 0 {
		t.Fatalf("a disk notice on a roomy disk: %+v", got)
	}

	diskFreeFor(t, 100_000_000)
	d.checkDisk()
	if got := diskNotices(t, c, 2); len(got) != 1 || got[0].Headline.H2 != diskNoticeTitle {
		t.Fatalf("no disk notice at 100 MB free: %+v", got)
	}

	testHooksOf(t).change(func(h *testHooks) { h.opts.diskFree = roomyDisk })
	d.checkDisk()
	if got := diskNotices(t, c, 3); len(got) != 0 {
		t.Fatalf("still posted with room: %+v", got)
	}
}

// A daemon a test makes with New, as a restart on the same root does, reads a disk with room
// too (#6497): a Mac whose own disk is low adds no machine.disk_low event to it. The same
// critical reading, given to a daemon as its own, is low.
func TestADaemonATestMakesWithNewReadsARoomyDisk(t *testing.T) {
	t.Parallel()

	critical := func(wire.DiskReading) int64 { return 100_000_000 }
	low, err := newWith(context.Background(), t.TempDir(), startOptions{diskFree: critical})
	if err != nil {
		t.Fatal(err)
	}
	defer low.Shutdown()
	low.checkDisk()
	if alarms := low.diskState().Alarms; len(alarms) == 0 || alarms[0].Level != wire.DiskLevelCritical {
		t.Fatalf("100 MB free is not critical: %+v", alarms)
	}

	d, err := New(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer d.Shutdown()
	free := d.startOpts().diskFree
	if free == nil {
		t.Fatal("a daemon made with New reads the Mac's own disk")
	}
	full := wire.DiskReading{FreeBytes: 100_000_000, TotalBytes: 500e9}
	if got := free(full); got != roomyDisk(full) {
		t.Fatalf("a critical disk reads %d free, not the roomy %d", got, roomyDisk(full))
	}
	d.checkDisk()
	if alarms := d.diskState().Alarms; len(alarms) != 0 {
		t.Fatalf("a daemon made with New has a low disk: %+v", alarms)
	}
	for _, e := range d.eventsPage(&wire.EventsListRequest{}).Events {
		if e.Name == "machine.disk_low" {
			t.Fatalf("a daemon made with New raised %+v", e)
		}
	}
}

// The notice of a critical disk stays while free space is between the low line and the ok
// line, and goes with machine.disk_ok at the ok line (#6953): the low line plus 10 points or
// 10 GB, the smaller (#10779).
func TestADiskNoticeClearsAtTheOKLine(t *testing.T) {
	t.Parallel()

	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	var total int64
	freeAt := func(free func(total int64) int64) {
		testHooksOf(t).change(func(h *testHooks) {
			h.opts.diskFree = func(r wire.DiskReading) int64 { total = r.TotalBytes; return free(r.TotalBytes) }
		})
		d.checkDisk()
	}
	freeAt(func(int64) int64 { return 1_000_000 })
	if got := diskNotices(t, c, 1); len(got) != 1 {
		t.Fatalf("no notice at 1 MB free: %+v", got)
	}
	lines := defaultDiskThresholds
	between := []func(int64) int64{
		func(n int64) int64 { return (lines.lowLine(n) + lines.okLine(n)) / 2 },
		func(n int64) int64 { return lines.lowLine(n) - 1 },
		func(n int64) int64 { return lines.okLine(n) - 1 },
		func(n int64) int64 { return lines.lowLine(n) + 1 },
	}
	for i, free := range between {
		freeAt(free)
		if got := diskNotices(t, c, 2+i); len(got) != 1 {
			t.Fatalf("step %d: notice gone at %d of %d bytes free: %+v", i, free(total), total, got)
		}
	}
	if n := len(raised(d, "machine.disk_ok")); n != 0 {
		t.Fatalf("%d machine.disk_ok under the ok line", n)
	}
	freeAt(lines.okLine)
	if got := diskNotices(t, c, 10); len(got) != 0 {
		t.Fatalf("still posted at the ok line, %d bytes free: %+v", lines.okLine(total), got)
	}
	ok := raised(d, "machine.disk_ok")
	want := strconv.FormatInt(freePercent(wire.DiskReading{FreeBytes: lines.okLine(total), TotalBytes: total}), 10)
	if len(ok) != 1 || ok[0].Details["free_percent"] != want {
		t.Fatalf("want free_percent %s: %+v", want, ok)
	}
	if low := raised(d, "machine.disk_low"); len(low) != 1 {
		t.Fatalf("%d machine.disk_low, want 1 (critical, then no new crossing)", len(low))
	}
}
