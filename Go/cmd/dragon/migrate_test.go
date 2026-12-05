package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestReadHostsMovesLegacyPairingAndLockKey(t *testing.T) {
	base := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", base)
	legacy := filepath.Join(base, "loops")
	keys := filepath.Join(legacy, "lock-keys")
	if err := os.MkdirAll(keys, 0o700); err != nil {
		t.Fatal(err)
	}
	pairing := []byte(`{"default":"https://example.test","hosts":[{"url":"https://example.test","client":"C1"}]}`)
	if err := os.WriteFile(filepath.Join(legacy, "hosts.json"), pairing, 0o600); err != nil {
		t.Fatal(err)
	}
	key := bytes.Repeat([]byte{1}, 32)
	if err := os.WriteFile(filepath.Join(keys, "C1.key"), key, 0o600); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		h, err := readHosts()
		if err != nil || h.Default != "https://example.test" || len(h.Hosts) != 1 {
			t.Fatalf("readHosts: %+v, %v", h, err)
		}
		got, ok, err := (fileLockKeys{}).load("C1")
		if err != nil || !ok || !bytes.Equal(got, key) {
			t.Fatalf("load migrated key: found=%t, %v", ok, err)
		}
	}
	target, err := os.Readlink(legacy)
	if err != nil || target != "dragon" {
		t.Fatalf("old configuration directory: %q, %v", target, err)
	}
}
