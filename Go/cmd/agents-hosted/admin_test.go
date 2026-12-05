package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/hosted"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// The admin verbs (#2152) reach the hosted package, and a wrong one says how to use it.
func TestAdminVerbs(t *testing.T) {
	a := hosted.Admin{Store: store.NewMemory(), Domain: "hosted.test"}
	ctx := context.Background()
	var out bytes.Buffer
	if err := runAdmin(ctx, a, []string{"invite", "3"}, &out); err != nil || !strings.HasPrefix(out.String(), "https://hosted.test/?invite=") {
		t.Fatal(out.String(), err)
	}
	backups := t.TempDir() + "/2026-11-01"
	for _, args := range [][]string{{"backup", "--keep", "2", backups}, {"backup", "--keep=2", backups}, {"backup", backups}, {"allow", "ana"}, {"admit", "bo"}, {"disallow", "bo"}, {"waitlist"}, {"accounts"}, {"unblock", "7"}} {
		if err := runAdmin(ctx, a, args, &out); err != nil {
			t.Fatal(args, err)
		}
	}
	for _, args := range [][]string{{"nothing"}, {"allow"}, {"suspend", "abcdefghij"}, {"unblock", "x"}, {"invite", "-1"}, {"backup", "--keep", "-1", "d"}, {"backup", "--keep", "0", "d"}, {"backup", "--keep", "91", "d"}, {"backup", "--keep=x", "d"}, {"backup", "--keep"}, {"backup", "--keep", "2"}} {
		if err := runAdmin(ctx, a, args, &out); !errors.Is(err, errUsage) {
			t.Fatal(args, err)
		}
	}
	if err := runAdmin(ctx, a, []string{"suspend", "abcdefghij", "spam"}, &out); err == nil || errors.Is(err, errUsage) {
		t.Fatal("suspended an account that is not there:", err)
	}
	if err := runAdmin(ctx, a, []string{"block", "nobody-known"}, &out); err == nil {
		t.Fatal("blocked a login nobody has")
	}
}

// A store that permits listing and panics on any other operation.
type listingOnly struct {
	store.Store
	list func(context.Context, string) ([]store.Key, error)
}

func (s listingOnly) List(ctx context.Context, prefix string) ([]store.Key, error) {
	return s.list(ctx, prefix)
}

func TestAdminStoreSizes(t *testing.T) {
	ctx := context.Background()
	memory := store.NewMemory()
	keys := map[string]int{
		"hosted/v1/usage/abcdefghij.json":         2,
		"hosted/v1/accounts/abcdefghij.json":      3,
		"hosted/v1/allow/login.json":              4,
		"hosted/v1/blocked/github:42.json":        5,
		"hosted/v1/blocked/email/email.json":      6,
		"hosted/v1/emails/email.json":             7,
		"hosted/v1/gone/abcdefghij.json":          8,
		"hosted/v1/invites/invite.json":           9,
		"hosted/v1/stripe/evt_1.json":             10,
		"hosted/v1/waiting/github:42.json":        11,
		"hosted/v1/waitlist/first.json":           12,
		"accounts/abcdefghij/v1/store-sizes.json": 100,
	}
	for key, size := range keys {
		if _, err := memory.Put(ctx, key, make([]byte, size), store.Always); err != nil {
			t.Fatal(err)
		}
	}
	parent := t.TempDir()
	copyDir := filepath.Join(parent, "2026-11-01", "abcdefghij")
	if err := os.MkdirAll(copyDir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"account.json", "records.jsonl"} {
		if err := os.WriteFile(filepath.Join(copyDir, name), []byte("data"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	a := hosted.Admin{Store: listingOnly{list: memory.List}}
	var out bytes.Buffer
	if err := runAdmin(ctx, a, []string{"store-sizes", parent}, &out); err != nil {
		t.Fatal(err)
	}
	var page wire.StoreSizes
	if err := json.Unmarshal(out.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	want := map[string]int64{
		"hosted.account-usage": 2, "hosted.accounts": 3, "hosted.allowed": 4,
		"hosted.blocked": 5, "hosted.blocked-emails": 6, "hosted.emails": 7,
		"hosted.gone": 8, "hosted.invites": 9, "hosted.stripe-events": 10,
		"hosted.waiting": 11, "hosted.waitlist": 12, "hosted.backups": 8,
	}
	for _, row := range page.Stores {
		size, ok := want[row.ID]
		if !ok || row.Bytes == nil || *row.Bytes != size || row.Records == nil || *row.Records != 1 {
			t.Errorf("unexpected store measurement: %+v", row)
		}
		delete(want, row.ID)
	}
	if len(want) != 0 || strings.Contains(out.String(), "abcdefghij") {
		t.Fatalf("missing measurements %v or output contains an account ID", want)
	}
}
