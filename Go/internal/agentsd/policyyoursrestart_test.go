package agentsd

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// memPersonKey is a person key store in memory: the Keychain's place in these tests, so no
// test reads or writes a real Keychain item (#8841).
type memPersonKey struct {
	mu    sync.Mutex
	key   []byte
	saves int
}

func (m *memPersonKey) Load() ([]byte, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.key, m.key != nil, nil
}

func (m *memPersonKey) Save(key []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.key = append([]byte(nil), key...)
	m.saves++
	return nil
}

func (m *memPersonKey) saved() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.saves
}

// TestYourLayerStaysTrustedAfterARestart (#8841): the host signs your layer with the key in
// its store (the Keychain on a Mac), stops, and starts again on the same root. The new host
// checks the layer with that same key from its first read, so the layer stays trusted, no
// second key is made, and no person-key file appears in the root.
func TestYourLayerStaysTrustedAfterARestart(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	keys := &memPersonKey{}
	setup := Setup{PersonKey: keys, SettingsDir: t.TempDir()}

	first, _ := startSetUp(t, context.Background(), root, setup)
	five := int64(5)
	if err := first.editYoursLocked(func(r *wire.PolicyRules) error {
		r.Workflows = &wire.PolicyWorkflows{MostOn: &five}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	first.Shutdown()

	again, _ := startSetUp(t, context.Background(), root, setup)
	rules := again.yourPolicyRules()
	if rules.Workflows == nil || rules.Workflows.MostOn == nil || *rules.Workflows.MostOn != 5 {
		t.Fatalf("after the restart, your layer's rules are %+v, want workflows.mostOn 5", rules)
	}
	again.yoursMu.Lock()
	untrusted, now := again.yoursUntrusted, again.yoursNow
	again.yoursMu.Unlock()
	if untrusted || now == nil {
		t.Fatalf("after the restart, the layer is untrusted (%v) or not kept (%v)", untrusted, now == nil)
	}
	if n := keys.saved(); n != 1 {
		t.Fatalf("the store saved %d keys, want the 1 the first save made", n)
	}
	assertNoPersonKeyFile(t, root)
}

// TestAReadMakesNoPersonKey (#8841): a host whose store has no key reads a layer this
// machine keeps. The check fails, as it must with no key, but it makes no key: none in the
// store and no person-key file in the root. Only a save makes the key.
func TestAReadMakesNoPersonKey(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	settings := t.TempDir()

	first, _ := startSetUp(t, context.Background(), root, Setup{PersonKey: &memPersonKey{}, SettingsDir: settings})
	first.WarmYourPolicy() // the first-start move saves revision 1, signed by that store's key
	first.Shutdown()

	empty := &memPersonKey{}
	again, _ := startSetUp(t, context.Background(), root, Setup{PersonKey: empty, SettingsDir: settings})
	again.WarmYourPolicy()
	again.yoursMu.Lock()
	untrusted := again.yoursUntrusted
	again.yoursMu.Unlock()
	if !untrusted {
		t.Fatal("a layer checked with no key was trusted")
	}
	if n := empty.saved(); n != 0 {
		t.Fatalf("a read saved %d keys, want none", n)
	}
	assertNoPersonKeyFile(t, root)
}

func assertNoPersonKeyFile(t *testing.T, root string) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(root, controllink.PersonKeyFileName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the root has a %s file (stat: %v)", controllink.PersonKeyFileName, err)
	}
}
