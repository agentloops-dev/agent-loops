package agentsd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// The browser across a restart (#7992). A Chromium does not outlive the host (EndLeftover
// ends it at startup), and browserConnections is in memory, so after a restart a call by an
// agent that had a live browser would find nothing lost and start a replacement without a
// word. The ids of the agents with a live connection are kept in a small file; the host
// that starts again reads it, and the next browser call of each of those agents says the
// browser stopped, once, before it starts another.

// browserLiveMax is most agents the record holds: far above the agents a machine runs.
const browserLiveMax = 1000

type browserLiveRecord struct {
	Agents []wire.UUID `json:"agents"`
}

func (d *Daemon) browserLiveFile() string {
	return filepath.Join(d.Store.Loc.Root, "browser-live-agents.json")
}

// loadBrowserRestarted reads the agents whose browser the last host left, when this host
// starts. They are told on their next browser call.
func (d *Daemon) loadBrowserRestarted() {
	b, err := os.ReadFile(d.browserLiveFile())
	if err != nil {
		return
	}
	var rec browserLiveRecord
	if json.Unmarshal(b, &rec) != nil {
		return
	}
	d.browserMu.Lock()
	defer d.browserMu.Unlock()
	d.browserRestarted = map[wire.UUID]bool{}
	for i, a := range rec.Agents {
		if i >= browserLiveMax {
			break
		}
		d.browserRestarted[a] = true
	}
}

// takeBrowserRestarted is whether this agent's browser went with the last host, clearing
// the record so that it says so once.
func (d *Daemon) takeBrowserRestarted(agent wire.UUID) bool {
	d.browserMu.Lock()
	defer d.browserMu.Unlock()
	if !d.browserRestarted[agent] {
		return false
	}
	delete(d.browserRestarted, agent)
	d.saveBrowserLiveLocked()
	return true
}

// saveBrowserLiveLocked writes the agents told nothing yet and those with a live
// connection now. Under browserMu.
func (d *Daemon) saveBrowserLiveLocked() {
	ids := map[wire.UUID]bool{}
	for a := range d.browserRestarted {
		ids[a] = true
	}
	for a, c := range d.browserConnections {
		if c.Endpoint != "" {
			ids[a] = true
		}
	}
	file := d.browserLiveFile()
	if len(ids) == 0 {
		_ = os.Remove(file)
		return
	}
	rec := browserLiveRecord{}
	for a := range ids {
		rec.Agents = append(rec.Agents, a)
	}
	sort.Slice(rec.Agents, func(i, j int) bool { return rec.Agents[i] < rec.Agents[j] })
	if len(rec.Agents) > browserLiveMax {
		rec.Agents = rec.Agents[:browserLiveMax]
	}
	b, err := json.Marshal(rec)
	if err != nil {
		return
	}
	// store-bounds: kind=document; count=1; size=64KiB; age=until-deleted; applied=on write (at most 1000 agent ids)
	_ = store.WriteAtomically(file, b, 0o600)
}
