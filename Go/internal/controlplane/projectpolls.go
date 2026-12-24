package controlplane

import (
	"sync"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// projectPolls is what this copy holds of the project connector routes' live state
// (#10378): the project waits of the machines held here, the polls each machine stands by
// on (#4731) and the polls each wants (#8311). It was part of the old event bus; the
// bus's subscriptions and publish path stay on eventBus until #10380 removes them. Its
// lock is taken after the bus lock, never before.
type projectPolls struct {
	mu sync.Mutex
	// projectWaits is each machine's project event waits, as its last subscribe sent them.
	projectWaits map[string][]wire.ProjectEventWait
	// standby is the polls each machine stands by on, and when it last asked.
	standby map[string]map[string]time.Time
	// wants is each machine's wanted polls, its own copy's and its peers'; told is what
	// each machine held here was last told of them.
	wants map[string]*busHostWants
	told  map[string]busTold
}
