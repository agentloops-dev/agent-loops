package machinesmap

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Revision hashes visible content and scope after freshness and access checks.
func Revision(scope string, page *wire.MachineMapPage, ifRevision *string) wire.MachineMapPage {
	value := *page
	value.AsOf = 0
	raw, _ := json.Marshal(value)
	hash := sha256.New()
	hash.Write([]byte(scope))
	hash.Write(raw)
	page.Revision = hex.EncodeToString(hash.Sum(nil))
	if ifRevision != nil && *ifRevision == page.Revision {
		return wire.MachineMapPage{AsOf: page.AsOf, Revision: page.Revision, Unchanged: new(true)}
	}
	return *page
}
