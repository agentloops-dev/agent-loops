package controlplane

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// withKeeper is a control plane with a local keeper for secrets.
func withKeeper(key []byte) func(*Config) {
	return func(c *Config) { c.SecretKeeper = "base64key://" + base64.URLEncoding.EncodeToString(key) }
}

// newKeeperKey is a fresh key for withKeeper.
func newKeeperKey() []byte {
	key := make([]byte, 32)
	rand.Read(key)
	return key
}

// storeHolds says whether any object under v1/ holds a value: as it is, in base64 or in hex.
func storeHolds(t *testing.T, st store.Store, value string) bool {
	t.Helper()
	keys, err := st.List(t.Context(), "v1/")
	if err != nil {
		t.Fatal(err)
	}
	forms := [][]byte{[]byte(value), []byte(base64.StdEncoding.EncodeToString([]byte(value))),
		[]byte(base64.RawURLEncoding.EncodeToString([]byte(value))), []byte(hex.EncodeToString([]byte(value)))}
	for _, k := range keys {
		object, _ := st.Get(t.Context(), k.Key)
		if object == nil {
			continue
		}
		for _, f := range forms {
			if bytes.Contains(object.Data, f) {
				t.Logf("%s holds it", k.Key)
				return true
			}
		}
	}
	return false
}

// sealForMissing is what a client does on control/sealingWanted: sealing/work, open its
// own copy of each item, seal it to each recipient missing, sealing/add.
func sealForMissing(t *testing.T, s *controllink.Session, member *controllink.ClientMembership) int {
	t.Helper()
	var work wire.SealingWork
	must(t, json.Unmarshal(call(t, s, "", "sealing/work", nil), &work))
	me := controllink.ClientRecipient(member.Client)
	add := wire.SealingAdd{Items: []wire.SealingAddItem{}}
	for _, item := range work.Items {
		next := wire.SealingAddItem{Item: item.Item, ID: item.ID, Version: item.Version, Values: map[string]map[string]wire.SealedEnvelope{}}
		for field, e := range item.Mine {
			info, ad := controllink.UserSecretPurpose, controllink.UserSecretAD(deref(item.User), me, item.ID, item.Version)
			plain, err := controllink.Open(member.Private, info, ad, e)
			if err != nil {
				t.Fatalf("%s's own copy does not open: %v", item.ID, err)
			}
			for _, r := range item.Missing {
				ad := controllink.UserSecretAD(deref(item.User), r.ID, item.ID, item.Version)
				sealed, err := controllink.Seal(r.PublicKey, info, ad, plain)
				if err != nil {
					t.Fatal(err)
				}
				if next.Values[r.ID] == nil {
					next.Values[r.ID] = map[string]wire.SealedEnvelope{}
				}
				next.Values[r.ID][field] = sealed
			}
		}
		add.Items = append(add.Items, next)
	}
	call(t, s, "", "sealing/add", add)
	return len(work.Items)
}
