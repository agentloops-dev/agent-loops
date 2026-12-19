package agentsd

import (
	"bytes"
	"context"
	"encoding/json"
	"sort"
	"sync"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// machine/status (#691 US4, #1387), as DaemonCore+MachineStatus: whether this host is idle, what
// runs, and its next scheduled workflow, said on channel 0 when it changes (on the
// 15-second tick, and again when the uplink comes back), so a machine provider can stop
// an idle host and wake it for its next schedule.

const hostStatusTick = 15 * time.Second

type hostStatusBook struct {
	statusMu   sync.Mutex
	toldStatus []byte // what machine/status last said, as sent; nil to say it again
	statusTick sync.Once
}

// hostStatus is idle as a workspace's stop when idle counts it: no turn in flight, no agent
// waiting on a person, no permission asked and no terminal or folder shell open.
func (d *Daemon) hostStatus() wire.MachineStatus {
	running := []string{}
	list := d.Store.LiveAgents()
	for i := range list {
		a := &list[i]
		if a.State != wire.AgentStateStarting && a.State != wire.AgentStateRunning && a.State != wire.AgentStateWaitingOnUser {
			continue
		}
		name := a.RuntimeID
		if r := runtimeByID(a.RuntimeID); r != nil {
			name = r.Name
		}
		if a.Title != nil {
			name += " (" + *a.Title + ")"
		}
		running = append(running, name)
	}
	sort.Strings(running)
	d.mu.Lock()
	shells := len(d.shells)
	d.mu.Unlock()
	idle := len(running) == 0 && len(d.pendingPermissions()) == 0 && shells == 0
	schedule := d.nextScheduled()
	return wire.MachineStatus{Idle: idle, Running: running, Schedule: &schedule}
}

// nextScheduled is this host's next scheduled workflow, for the control plane's wake-up
// call (#1004): the soonest due of the ones that run here and could fire, as their pages say.
// It reads the workflows as the clock's last scan left them and works out only when each
// fires, not a whole summary (#7888): the clock scans the files on the same 15 seconds.
func (d *Daemon) nextScheduled() wire.MachineSchedule {
	d.workflowMu.Lock()
	defer d.workflowMu.Unlock()
	if d.workflowFiles == nil {
		d.scanLocked()
	}
	over := d.ceilingsLocked()
	var best *wire.Date
	var name string
	for folder, ws := range d.workflowFiles {
		for id, f := range ws {
			if folder != d.personalHome() && !d.listedHere(&f.wf) {
				continue
			}
			at := d.nextFireLocked(folder, id, f, over)
			if at != nil && (best == nil || *at < *best || *at == *best && f.wf.Name < name) {
				best, name = at, f.wf.Name
			}
		}
	}
	if best == nil {
		return wire.MachineSchedule{}
	}
	return wire.MachineSchedule{At: best, Workflow: &name}
}

// reviseHostStatus says machine/status when it has changed, to a control plane this host has.
func (d *Daemon) reviseHostStatus() {
	tell := d.tellControl.Load()
	if tell == nil {
		return
	}
	status := d.hostStatus()
	b, err := json.Marshal(status)
	if err != nil {
		return
	}
	d.statusMu.Lock()
	same := d.toldStatus != nil && bytes.Equal(d.toldStatus, b)
	if !same {
		d.toldStatus = b
	}
	d.statusMu.Unlock()
	if !same {
		(*tell)(wire.CallMachineStatus.Name, status)
	}
}

// startHostStatus says it now, then on the tick for the host's life.
func (d *Daemon) startHostStatus() {
	d.statusMu.Lock()
	d.toldStatus = nil
	d.statusMu.Unlock()
	d.reviseHostStatus()
	d.statusTick.Do(func() {
		d.goLoop("host status", func(ctx context.Context) {
			tick := time.NewTicker(hostStatusTick)
			defer tick.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-tick.C:
					d.reviseHostStatus()
				}
			}
		})
	})
}
