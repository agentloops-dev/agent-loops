package agentsd

import (
	"crypto/ecdsa"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/machinelock"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func rawKey(k *ecdsa.PrivateKey) []byte {
	b, err := k.Bytes()
	if err != nil {
		panic(err)
	}
	return b
}

func memberOf(t *testing.T, state *machinelock.State, id string) machinelock.Member {
	t.Helper()
	list := state.Members(wire.LockEntryKindAddMachine)
	for i := range list {
		m := &list[i]
		if m.ID == id {
			return *m
		}
	}
	t.Fatalf("no machine %s in the lock", id)
	return machinelock.Member{}
}
