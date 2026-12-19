package agentsd

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Every runtime has a row on the server, and the user can mark a runtime available.

func TestAllowancesOnAServer(t *testing.T) {
	t.Parallel()

	fakeRuntimes(t)
	root := t.TempDir()
	d, c := start(t, root)
	defer d.Shutdown()
	var accounts []wire.RuntimeAccount
	mustUnmarshal(t, c.call(t, 1, "runtimes/accounts", nil), &accounts)
	if len(accounts) != len(catalog) || accounts[0].State != wire.RuntimeAccountStateUnknown {
		t.Fatalf("%+v", accounts)
	}
	var al wire.RuntimeAllowances
	mustUnmarshal(t, c.call(t, 2, "runtimes/allowances", nil), &al)
	if len(al.Rows) != len(catalog) || al.Rows[0].State.Status.Available == nil {
		t.Fatalf("%+v", al)
	}
	d.markOut("claude:sign-in", wire.AllowanceStateOutReasonAllowanceSpent, nil, wire.AllowanceStateSourceTypedFailure, nil)
	al = wire.RuntimeAllowances{}
	mustUnmarshal(t, c.call(t, 3, "runtimes/markAvailable", map[string]any{"credentialKey": "claude:sign-in"}), &al)
	for _, r := range al.Rows {
		if r.CredentialKey == "claude:sign-in" && r.State.Status.Available == nil {
			t.Fatalf("%+v", r)
		}
	}
}

// An allowance broadcast locates each runtime once, whatever the number of added accounts,
// starts one login shell a minute at most, and reads an account's sign-in file only when it
// changed (#2251).
func TestAllowancesLocateOnceAndReadSignInOnce(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	var shells atomic.Int64
	shellPath.Lock()
	oldShell := loginShellPath
	loginShellPath = func(string) []string { shells.Add(1); return []string{"/nowhere"} }
	shellPath.key = ""
	shellPath.Unlock()
	t.Cleanup(func() {
		shellPath.Lock()
		loginShellPath, shellPath.key = oldShell, ""
		shellPath.Unlock()
	})

	st, err := store.Open(t.TempDir())
	must(t, err)
	// Adding an account queues an allowance broadcast. Use a daemon with no jobs
	// so only the calls below can update the counts.
	d := &Daemon{Store: st, jobBook: jobBook{jobsDone: true}}
	located := make(map[string]int)
	d.opts.Store(&startOptions{
		namedHome: t.TempDir(),
		locate: func(r *runtimeDef) (string, []string, []string) {
			located[r.ID]++
			return locateMadeByATest(context.Background(), r)
		},
	})
	folders := make([]string, 0, 3)
	for _, name := range []string{"One", "Two", "Three"} {
		p, err := d.addAccount(wire.AddAccountRequest{RuntimeID: "claude", Name: name})
		must(t, err)
		folders = append(folders, accountFolder(&p))
		must(t, os.WriteFile(filepath.Join(accountFolder(&p), ".claude.json"), []byte(`{"oauthAccount":{"emailAddress":"a@example.com"}}`), 0o600))
	}

	d.runtimeAllowances()
	shells.Store(0)
	clear(located)
	reads := d.signIns.reads.Load()
	out := d.runtimeAllowances()
	for _, r := range catalog {
		if n := located[r.ID]; n != 1 {
			t.Fatalf("located %s %d times in one allowance pass, want 1", r.ID, n)
		}
	}
	if n := shells.Load(); n != 0 {
		t.Fatalf("%d login shells within a minute of the last", n)
	}
	if n := d.signIns.reads.Load() - reads; n != 0 {
		t.Fatalf("read %d unchanged sign-in files", n)
	}
	accounts := 0
	for _, r := range out.Rows {
		if r.AccountID != nil {
			accounts++
		}
	}
	if accounts != 3 {
		t.Fatalf("%d account rows: %+v", accounts, out.Rows)
	}

	// A changed file is read again, and says what it says now.
	must(t, os.WriteFile(filepath.Join(folders[0], ".claude.json"), []byte(`{"oauthAccount":{"emailAddress":"someone.else@example.com"}}`), 0o600))
	reads = d.signIns.reads.Load()
	for _, p := range d.accountProfiles() {
		if accountFolder(&p) == folders[0] && (p.SignedInAs == nil || *p.SignedInAs != "someone.else@example.com") {
			t.Fatalf("%+v", p)
		}
	}
	if n := d.signIns.reads.Load() - reads; n != 1 {
		t.Fatalf("read %d files for one change", n)
	}

	// After a minute, the login shell runs again, once.
	shellPath.Lock()
	shellPath.at = time.Now().Add(-shellPathTTL)
	shellPath.Unlock()
	searchPaths()
	searchPaths()
	if n := shells.Load(); n != 1 {
		t.Fatalf("%d login shells after a minute", n)
	}
}

// The sign-in cache is bounded: it never holds more than signInCacheSize files.
func TestSignInCacheBounded(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	var c signInCache
	for i := range signInCacheSize + 10 {
		path := filepath.Join(dir, strconv.Itoa(i))
		must(t, os.WriteFile(path, []byte("{}"), 0o600))
		c.read(path, func([]byte) signIn { return signIn{signedIn: true} })
		c.Lock()
		n := len(c.m)
		c.Unlock()
		if n > signInCacheSize {
			t.Fatalf("%d entries", n)
		}
	}
}
