package agentsd

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/capacity"
	"github.com/shirou/gopsutil/v4/load"
	"github.com/shirou/gopsutil/v4/mem"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Capacity (#4578, epic #4584): the machine's level, ok, near or full, from its load per
// core, its memory pressure and its swap. CPU percent is a bad input: 100% busy with a short
// run queue is a healthy machine, and on 2026-10-04 load 113 to 146 on 10 cores made builds
// 10× slower (#236). The level rises at once, and falls only after two looks under the line
// (as the disk's has a margin, #195), and to ok only under capacity.OkLoad (#6953), so it does
// not flap. machine.busy is raised when it
// rises from ok, and machine.ok when it comes back to ok.

// The lines, from the spike (#4583): 14 days of this Mac's builds ran at the same throughput
// with two or three at once, so near is about two builds' load and full about three. Memory
// pressure warn and swap are reported but give no level: on a 16 GB Mac the kernel said warn
// for minutes with 41% free and load 0.3 per core, and macOS keeps swap used long after the
// pressure has gone (47% used with nothing running). Critical pressure still gives full.
const (
	capacityNearLoad = capacity.NearLoad
	capacityFullLoad = capacity.FullLoad
	capacityEvery    = 15 * time.Second
)

// capacitySample is one look at the machine.
type capacitySample struct {
	// load1 and load5 are the load averages per core.
	load1, load5 float64
	// pressure is "" when the kernel does not say.
	pressure wire.MemoryPressure
	swap     float64
	// reserve is the load per core kept free for the control plane on this machine, 0 when it
	// runs elsewhere; and control is then the kernel's pressure, as the control plane reads
	// it (#6613).
	reserve float64
	control *capacity.Pressure
}

// controlHereEnv is set for a host whose machine also runs the control plane (#6613): by
// `agentsd install --control`'s drop-in on Linux, and by the Mac app's launcher.
const controlHereEnv = "AGENTS_CONTROL_HERE"

// withControl is s as a machine with both roles has it: one core's load is the control
// plane's, and its pressure counts.
func (s capacitySample) withControl(cores int, p capacity.Pressure) capacitySample {
	s.reserve, s.control = 1/float64(max(1, cores)), &p
	return s
}

// capacitySampler is the look; a test puts a fake here with setCapacitySampler. It is an
// atomic pointer because a test sets it while another test's daemon still looks (#5329).
var capacitySampler atomic.Pointer[func(context.Context) capacitySample]

func init() { setCapacitySampler(sampleCapacity) }

// setCapacitySampler puts f as the look and returns the one it replaced.
func setCapacitySampler(f func(context.Context) capacitySample) (was func(context.Context) capacitySample) {
	if old := capacitySampler.Swap(&f); old != nil {
		return *old
	}
	return nil
}

// sampleCapacity reads the load with gopsutil (getloadavg on a Mac, /proc/loadavg on
// Linux), swap with gopsutil, and the kernel's pressure (kernelPressure). A read that fails
// reads as nothing there: 0, or no pressure.
func sampleCapacity(ctx context.Context) capacitySample {
	var s capacitySample
	cores := float64(max(1, goruntime.NumCPU()))
	if a, err := load.AvgWithContext(ctx); err == nil {
		s.load1, s.load5 = a.Load1/cores, a.Load5/cores
	}
	if m, err := mem.SwapMemoryWithContext(ctx); err == nil && m.Total > 0 {
		s.swap = m.UsedPercent
	}
	s.pressure = kernelPressure()
	return s
}

// capacityTarget is the level one look gives, and the signal that gave it ("" for ok):
// the worst of load and critical memory pressure, load first. On a machine with both roles
// it is the higher of that, with one core's load kept free, and the control plane's own
// level, so Auto, the leases and the helper starts all make room for it (#6613).
func capacityTarget(s capacitySample) (wire.CapacityLevel, string) {
	level, signal := hostTarget(s)
	if s.control != nil {
		if c, why := capacity.ControlTarget(s.load1, *s.control); capacity.Higher(level, c) != level {
			return c, why
		}
	}
	return level, signal
}

func hostTarget(s capacitySample) (wire.CapacityLevel, string) {
	switch {
	case s.load1 > capacityFullLoad-s.reserve:
		return wire.CapacityLevelFull, "load"
	case s.pressure == wire.MemoryPressureCritical:
		return wire.CapacityLevelFull, "memory_pressure"
	case s.load1 > capacityNearLoad-s.reserve:
		return wire.CapacityLevelNear, "load"
	}
	return wire.CapacityLevelOk, ""
}

// okOnlyUnderOkLoad is target for a machine that was near or full: a look with no signal
// over its line but its load at or over capacity.OkLoad is still near (#6953), so the machine
// is ok again only after two looks under 1.5 per core, not 2.0.
func okOnlyUnderOkLoad(was, target wire.CapacityLevel, s capacitySample) wire.CapacityLevel {
	if was != wire.CapacityLevelOk && target == wire.CapacityLevelOk && s.load1 >= capacity.OkLoad-s.reserve {
		return wire.CapacityLevelNear
	}
	return target
}

// lookSignals is every signal over its near line in one look (#8191), the one that gave the
// level (signal) first: the load, critical memory pressure and, on a machine with both roles,
// the control plane's disk and memory pressure.
func lookSignals(s capacitySample, signal string) []string {
	var all []string
	add := func(sig string) {
		if sig != "" && !slices.Contains(all, sig) {
			all = append(all, sig)
		}
	}
	add(signal)
	if s.load1 > capacityNearLoad-s.reserve {
		add("load")
	}
	if s.pressure == wire.MemoryPressureCritical {
		add("memory_pressure")
	}
	if s.control != nil {
		if s.control.IO > capacity.NearIO {
			add("pressure_io")
		}
		if s.control.Memory > capacity.NearMemory {
			add("pressure_memory")
		}
	}
	return all
}

// levelSignals are the signals that hold level after a look: none at ok; this look's when its
// own signal gave the level; else the ones before, while the level waits to fall (#6596, #8191).
func levelSignals(level, target wire.CapacityLevel, signals, was []string) []string {
	switch {
	case capacity.Rank(level) == 0:
		return nil
	case len(signals) > 0 && capacity.Rank(target) == capacity.Rank(level):
		return signals
	case len(was) == 0:
		return []string{"load"}
	}
	return was
}

// capacityReasons are the signals as the rows say them, each reason once (#8191).
func capacityReasons(signals []string) []wire.CapacityReason {
	var rs []wire.CapacityReason
	for _, sig := range signals {
		if r := capacityReason(sig); r != nil && !slices.Contains(rs, *r) {
			rs = append(rs, *r)
		}
	}
	return rs
}

// capacityReason is a signal as the rows say it: cpu for the load, memory for its pressure, disk for its disk pressure (#7300).
func capacityReason(signal string) *wire.CapacityReason {
	var r wire.CapacityReason
	switch signal {
	case "load":
		r = wire.CapacityReasonCpu
	case "memory_pressure", "pressure_memory":
		r = wire.CapacityReasonMemory
	case "pressure_io":
		r = wire.CapacityReasonDisk
	default:
		return nil
	}
	return &r
}

// capacityBook is the level and the last look, for machine/usage and for the leases and
// starts that follow it (#4579, #4580).
type capacityBook struct {
	capSampleAt time.Time
	capMu       sync.Mutex
	capLevel    wire.CapacityLevel
	capSample   capacitySample
	capSampled  bool
	// capBelow is how many looks in a row were under capLevel, and capLastBelow the
	// higher target of them.
	capBelow     int
	capLastBelow wire.CapacityLevel
	// capSignals are the signals that hold capLevel, the one that set it first ("load",
	// "memory_pressure"; none at ok), kept while the level waits to fall (#6596, #8191).
	capSignals []string
	// What machine/capacity last told the control plane (#5374).
	capSent capacitySent
}

// capacityLevel is the machine's level now: ok before the first look.
func (d *Daemon) capacityLevel() wire.CapacityLevel {
	d.capMu.Lock()
	defer d.capMu.Unlock()
	if d.capLevel == "" {
		return wire.CapacityLevelOk
	}
	return d.capLevel
}

// withCapacity is u with the last look and the level, when there was a look.
func (d *Daemon) withCapacity(u wire.MachineUsage) wire.MachineUsage {
	d.capMu.Lock()
	defer d.capMu.Unlock()
	if !d.capSampled {
		return u
	}
	s := d.capSample
	level := d.capLevel
	u.LoadPerCore, u.LoadPerCore5, u.SwapUsedPercent, u.Capacity = &s.load1, &s.load5, &s.swap, &level
	if s.pressure != "" {
		p := s.pressure
		u.MemoryPressure = &p
	}
	return u
}

// checkCapacity looks once, moves the level and raises its events.
func (d *Daemon) checkCapacity(ctx context.Context) {
	s := d.sampleNow(ctx)
	target, signal := capacityTarget(s)
	d.capMu.Lock()
	was := d.capLevel
	if was == "" {
		was = wire.CapacityLevelOk
	}
	target = okOnlyUnderOkLoad(was, target, s)
	level, lastBelow, below := capacity.Next(was, target, d.capLastBelow, d.capBelow)
	d.capLevel, d.capLastBelow, d.capBelow = level, lastBelow, below
	wasSignals := d.capSignals
	d.capSignals = levelSignals(level, target, lookSignals(s, signal), wasSignals)
	signalMoved := !slices.Equal(d.capSignals, wasSignals)
	d.capSample, d.capSampled, d.capSampleAt = s, true, time.Now()
	d.capMu.Unlock()
	d.sendCapacitySoon(level, s.load5)
	// The compute line is served one grant a look while the level is ok (#4579).
	d.serveCapacityLine()
	// While the machine is ok, each look lets the helper queues move (#4580).
	if level == wire.CapacityLevelOk {
		d.goAfterTurn("helper queue", d.startQueuesAfterLook)
	}
	if level == was {
		// The same level for other reasons (#6596, #8191): the rows say the new ones.
		if signalMoved {
			state := d.capacityState()
			d.goJob("capacity/changed", func() { Broadcast(d, wire.NotifyCapacityChanged, state) })
		}
		return
	}
	log.Printf("capacity: %s (was %s; load %.2f per core, memory pressure %s, swap %.0f%%)",
		level, was, s.load1, pressureWords(s.pressure), s.swap)
	// The rows say the level with no page open (#4748), and a compute line's reason moves.
	state := d.capacityState()
	d.goJob("capacity/changed", func() { Broadcast(d, wire.NotifyCapacityChanged, state) })
	d.capacityWaitMoved()
	switch {
	case was == wire.CapacityLevelOk:
		d.raiseMachineBusy(level, signal, s)
	case level == wire.CapacityLevelOk:
		d.raiseMachineOK(was, s)
	}
}

func pressureWords(p wire.MemoryPressure) string {
	if p == "" {
		return "unknown"
	}
	return string(p)
}

func capacityDetails(s capacitySample) map[string]string {
	return map[string]string{"load_per_core": fmt.Sprintf("%.2f", s.load1), "memory_pressure": string(s.pressure),
		"swap_used_percent": fmt.Sprintf("%.0f", s.swap)}
}

// signalWords is the signal for a sentence: "load 2.4 per core".
func signalWords(signal string, s capacitySample) string {
	switch signal {
	case "memory_pressure":
		return "memory pressure " + string(s.pressure)
	case "pressure_memory":
		return fmt.Sprintf("memory pressure %.0f%%", s.control.Memory)
	case "pressure_io":
		return fmt.Sprintf("disk pressure %.0f%%", s.control.IO)
	}
	return fmt.Sprintf("load %.1f per core", s.load1)
}

// raiseMachineBusy and raiseMachineOK are machine.busy and machine.ok.
func (d *Daemon) raiseMachineBusy(level wire.CapacityLevel, signal string, s capacitySample) {
	words := "near capacity"
	if level == wire.CapacityLevelFull {
		words = "at capacity"
	}
	details := capacityDetails(s)
	details["level"], details["signal"] = string(level), signal
	d.raise(wire.EventDraft{Name: "machine.busy", At: now(), Scope: macScope(),
		Sentence: sentenceMachine() + " is " + words + ": " + signalWords(signal, s) + ".", Details: details})
}

func (d *Daemon) raiseMachineOK(was wire.CapacityLevel, s capacitySample) {
	details := capacityDetails(s)
	details["was"] = string(was)
	d.raise(wire.EventDraft{Name: "machine.ok", At: now(), Scope: macScope(),
		Sentence: fmt.Sprintf("%s has capacity again: load %.1f per core.", sentenceMachine(), s.load1), Details: details})
}

// sentenceMachine is thisMachine at the start of a sentence: "This Mac" or "This server".
func sentenceMachine() string {
	m := thisMachine()
	return strings.ToUpper(m[:1]) + m[1:]
}

// capacityOverrideFile is a walk's load (#4748): while <root>/capacity-override holds a
// number, each look reads it as the load per core, so a scratch set-up can be shown near or
// at capacity without loading the Mac it runs on. Never written by the app; a real root has none.
const capacityOverrideFile = "capacity-override"

// sampleNow is a look: the walk's load when its root sets one, the machine's otherwise.
func (d *Daemon) sampleNow(ctx context.Context) capacitySample {
	s := d.sampleMachine(ctx)
	if d.startOpts().controlHere {
		s = s.withControl(goruntime.NumCPU(), capacity.ReadPressure())
	}
	return s
}

func (d *Daemon) sampleMachine(ctx context.Context) capacitySample {
	if d.Store != nil {
		if v, ok := overriddenLoad(d.Store.Loc.Root); ok {
			return capacitySample{load1: v, load5: v}
		}
	}
	return (*capacitySampler.Load())(ctx)
}

// overriddenLoad is the walk's load from root, if it set one.
func overriddenLoad(root string) (float64, bool) {
	b, err := os.ReadFile(filepath.Join(root, capacityOverrideFile))
	if err != nil {
		return 0, false
	}
	v, err := strconv.ParseFloat(strings.TrimSpace(string(b)), 64)
	return v, err == nil
}

// watchCapacity looks once now and every 15 s after.
func (d *Daemon) watchCapacity() {
	d.checkCapacity(d.ctx)
	d.goLoop("capacity", func(ctx context.Context) {
		t := time.NewTicker(capacityEvery)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				d.checkCapacity(ctx)
			}
		}
	})
}

// capacityHold is why the machine holds an agent's helper start now, or "" while it is ok
// (#4580): "this Mac is near capacity (load 2.4 per core)". A look under the line that has
// not brought the level down yet still holds it.
func (d *Daemon) capacityHold() string {
	d.capMu.Lock()
	level, s := d.capLevel, d.capSample
	d.capMu.Unlock()
	if capacity.Rank(level) == 0 {
		return ""
	}
	words := "near capacity"
	if level == wire.CapacityLevelFull {
		words = "at capacity"
	}
	_, signal := capacityTarget(s)
	what := signalWords(signal, s)
	if signal == "" {
		what += ", coming down"
	}
	return thisMachine() + " is " + words + " (" + what + ")"
}

// capacityLevelWords is a level as a sentence's subject and verb, "this Mac is near capacity", or
// "" at ok.
func capacityLevelWords(level wire.CapacityLevel) string {
	switch level {
	case wire.CapacityLevelNear:
		return thisMachine() + " is near capacity"
	case wire.CapacityLevelFull:
		return thisMachine() + " is at capacity"
	case wire.CapacityLevelOk:
		// Nothing to do for these.
	}
	return ""
}

// capacityState is capacity/state and capacity/changed (#4748): the level now, and what set
// it (#6596).
func (d *Daemon) capacityState() wire.CapacityState {
	level := d.capacityLevel()
	d.capMu.Lock()
	signals := d.capSignals
	d.capMu.Unlock()
	st := wire.CapacityState{Level: level}
	if capacity.Rank(level) > 0 {
		if rs := capacityReasons(signals); len(rs) > 0 {
			st.Reason, st.Reasons = &rs[0], rs
		}
	}
	if w := capacityLevelWords(level); w != "" {
		st.Words = &w
	}
	return st
}
