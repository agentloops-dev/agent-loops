package agentsd

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func TestParseDiskOverride(t *testing.T) {
	t.Parallel()

	//nolint:gocritic // mapKey: " 1.5 gb " has spaces on purpose: the parse trims them.
	for text, want := range map[string]int64{"500GB\n": 500 * gigabyte, " 1.5 gb ": 1_500_000_000, "1500000000": 1_500_000_000, "0": 0} {
		if got, ok := parseDiskOverride(text); !ok || got != want {
			t.Errorf("%q = %d %v, want %d", text, got, ok, want)
		}
	}
	for _, text := range []string{"", "lots", "-1", "-2GB", "GB"} {
		if got, ok := parseDiskOverride(text); ok {
			t.Errorf("%q = %d, want no override", text, got)
		}
	}
}

// A scratch root's disk-free-override says each volume's free space (#195, #4851), so a
// video never shows the real disk; a root that may not read it shows the real one.
func TestAScratchRootsDiskOverrideSaysTheFreeSpace(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "disk-free-override"), []byte("1GB\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	d, _ := start(t, root)
	d.checkDisk()
	if len(d.diskVolumes) == 0 || d.diskVolumes[0].Reading.FreeBytes == gigabyte {
		t.Fatalf("the override was read with DiskOverride off: %+v", d.diskVolumes)
	}

	d.DiskOverride = true
	d.checkDisk()
	if len(d.diskVolumes) == 0 {
		t.Fatal("no disk")
	}
	for _, v := range d.diskVolumes {
		if v.Reading.FreeBytes != gigabyte {
			t.Fatalf("free %d, want the override's 1 GB: %+v", v.Reading.FreeBytes, v)
		}
	}
	if len(d.diskState().Alarms) == 0 {
		t.Fatal("1 GB free is an alarm on any disk over 10 GB")
	}

	// More than the disk holds is a full disk's worth free, not more.
	if err := os.WriteFile(filepath.Join(root, "disk-free-override"), []byte("1000000GB"), 0o600); err != nil {
		t.Fatal(err)
	}
	d.checkDisk()
	for _, v := range d.diskVolumes {
		if v.Reading.FreeBytes != v.Reading.TotalBytes {
			t.Fatalf("free %d of %d", v.Reading.FreeBytes, v.Reading.TotalBytes)
		}
	}
	if n := len(d.diskState().Alarms); n != 0 {
		t.Fatalf("%d alarms on a free disk", n)
	}
}

func TestDiskStatusUsesCurrentFreeSpace(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name          string
		low, critical float64
	}{
		{"default", 10, 1},
		{"project override", 20, 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			d, c := start(t, root)
			d.DiskOverride = true
			if tc.name == "project override" {
				dir := folder(t, c, 1)
				must(t, setFolderConfig(dir, "diskSpace", map[string]float64{
					"lowPercent": tc.low, "criticalPercent": tc.critical,
				}))
			}
			d.checkDisk()
			total := d.diskVolumes[0].Reading.TotalBytes
			// The default lines are capped in GB; a folder's own percent is not (#10779).
			lines := diskThresholds{tc.low, tc.critical}
			low, critical := lines.lowLine(total), lines.criticalLine(total)
			previous := wire.DiskLevelOk
			for i, step := range []struct {
				free int64
				want wire.DiskLevel
			}{
				{total, wire.DiskLevelOk},
				{low + 1, wire.DiskLevelOk},
				{low, wire.DiskLevelOk},
				{low - 1, wire.DiskLevelLow},
				{critical - 1, wire.DiskLevelCritical},
				{critical, wire.DiskLevelLow},
				{low - 1, wire.DiskLevelLow},
				{low, wire.DiskLevelOk},
				{low + 1, wire.DiskLevelOk},
			} {
				must(t, os.WriteFile(filepath.Join(root, "disk-free-override"), fmt.Appendf(nil, "%d", step.free), 0o600))
				d.checkDisk()
				if previous != wire.DiskLevelOk && step.want == wire.DiskLevelOk {
					expectDiskClear(t, c)
				}
				var usage wire.MachineUsageState
				mustUnmarshal(t, c.call(t, 2+i*2, "machine/usage", nil), &usage)
				if len(usage.Disks) != 1 || usage.Disks[0].Level != step.want {
					t.Fatalf("at %d bytes free, machine/usage = %+v, want %s", step.free, usage.Disks, step.want)
				}
				var state wire.DiskState
				mustUnmarshal(t, c.call(t, 3+i*2, "disk/state", nil), &state)
				switch {
				case step.want == wire.DiskLevelOk:
					if len(state.Alarms) != 0 {
						t.Fatalf("at %d bytes free, disk/state = %+v, want no alarms", step.free, state.Alarms)
					}
				case len(state.Alarms) != 1 || state.Alarms[0].Level != step.want:
					t.Fatalf("at %d bytes free, disk/state = %+v, want %s", step.free, state.Alarms, step.want)
				}
				previous = step.want
			}
		})
	}
}

func expectDiskClear(t *testing.T, c *conn) {
	t.Helper()
	c.until(t, "disk/changed with no alarms", func(method string, params json.RawMessage) bool {
		if method != wire.NotifyDiskChanged.Name {
			return false
		}
		var update wire.DiskState
		mustUnmarshal(t, params, &update)
		if len(update.Alarms) != 0 {
			return false
		}
		if update.Alarms == nil {
			t.Fatalf("disk/changed must send an empty array when the last alarm clears: %s", params)
		}
		return true
	})
}
