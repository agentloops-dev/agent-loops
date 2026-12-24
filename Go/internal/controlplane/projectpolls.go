package controlplane

import (
	"sync"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// projectPolls is what this copy holds of the project connector routes' live state
// (#10378): the project waits of the machines held here. The poll standby and the wanted
// polls of the old bus are gone (#10420).
type projectPolls struct {
	mu sync.Mutex
	// projectWaits is each machine's project event waits, as its last subscribe sent them.
	projectWaits map[string][]wire.ProjectEventWait
}
