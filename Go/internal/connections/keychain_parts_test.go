package connections

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeSecurity is a security tool in sh that keeps each item in a file of dir. Like the real
// one, -i reads at most maxSecurityLine bytes of a line and keeps the cut value, and goes on
// after a failed command. A file "fail" in dir makes every add of an account with that word
// in it fail.
const fakeSecurity = `#!/bin/sh
dir="$(dirname "$0")/items"
mkdir -p "$dir"
item() { echo "$dir/$1__$2"; }
case "$1" in
find-generic-password)
	f="$(item "$3" "$5")"; [ -f "$f" ] || exit 44; cat "$f"; echo ;;
delete-generic-password)
	f="$(item "$3" "$5")"; [ -f "$f" ] || exit 44; rm "$f" ;;
-i)
	while IFS= read -r line; do
		line="$(printf '%s' "$line" | cut -c1-4094)"
		set -- $line
		[ "$1" = add-generic-password ] || continue
		if [ -f "$dir/../fail" ] && printf '%s' "$6" | grep -q "$(cat "$dir/../fail")"; then continue; fi
		printf '%s' "${10}" > "$(item "$4" "$6")"
	done ;;
*) exit 2 ;;
esac
`

func fakeKeychain(t *testing.T) (*Keychain, string) {
	t.Helper()
	dir := t.TempDir()
	tool := filepath.Join(dir, "security")
	must(t, os.WriteFile(tool, []byte(fakeSecurity), 0o700)) //nolint:gosec // G306: the stand-in program must run
	return &Keychain{Service: "agents.connection.test", Security: tool}, dir
}

func items(t *testing.T, dir string) []string {
	t.Helper()
	es, _ := os.ReadDir(filepath.Join(dir, "items"))
	out := make([]string, 0, len(es))
	for _, e := range es {
		out = append(out, strings.TrimPrefix(e.Name(), "agents.connection.test__"))
	}
	return out
}

// A large token pair is kept in parts and read back whole (#7098), a short one goes back to
// one item, and nothing is left after a delete.
func TestTheKeychainKeepsALargeConnectionInParts(t *testing.T) {
	k, dir := fakeKeychain(t)
	c := Connection{Provider: Atlassian, Login: "x@example.com", Access: strings.Repeat("a", 7000),
		Refresh: strings.Repeat("r", 5000), ConnectedAt: time.Now().UTC().Truncate(time.Second)}
	must(t, k.Put(c))
	got, ok, err := k.Get(Atlassian)
	if err != nil || !ok || got.Access != c.Access || got.Refresh != c.Refresh || got.Login != c.Login {
		t.Fatalf("got %v %v", ok, err)
	}
	if v, _, _ := k.password(Atlassian); !strings.HasPrefix(v, "parts.a.") {
		t.Fatalf("the item says %.20q", v)
	}
	// A renewal fills the other slot and deletes the old one's parts.
	c.Access = strings.Repeat("b", 9000)
	must(t, k.Put(c))
	if got, _, _ = k.Get(Atlassian); got.Access != c.Access {
		t.Fatal("the renewal was not kept")
	}
	for _, name := range items(t, dir) {
		if strings.HasPrefix(name, "atlassian.a.") {
			t.Fatalf("an old part stayed: %v", items(t, dir))
		}
	}
	// A short one is one item again, as an older build reads it.
	short := c
	short.Access, short.Refresh = "x", "y"
	must(t, k.Put(short))
	if got := items(t, dir); len(got) != 1 || got[0] != Atlassian {
		t.Fatalf("items: %v", got)
	}
	must(t, k.Put(c))
	must(t, k.Delete(Atlassian))
	if got := items(t, dir); len(got) != 0 {
		t.Fatalf("left: %v", got)
	}
	if _, ok, err := k.Get(Atlassian); ok || err != nil {
		t.Fatalf("after delete: %v %v", ok, err)
	}
}

// A write whose parts are not all kept changes nothing: the old connection is read whole.
func TestAHalfKeptWriteLeavesTheOldConnection(t *testing.T) {
	for _, old := range []string{"short", "parts"} {
		t.Run(old, func(t *testing.T) {
			k, dir := fakeKeychain(t)
			c := Connection{Provider: Atlassian, Access: "x", Refresh: "y"}
			if old == "parts" {
				c.Access = strings.Repeat("a", 8000)
			}
			must(t, k.Put(c))
			slot := "b"
			if old == "short" {
				slot = "a"
			}
			must(t, os.WriteFile(filepath.Join(dir, "fail"), []byte("atlassian."+slot+".2"), 0o600))
			next := c
			next.Access = strings.Repeat("n", 8000)
			if err := k.Put(next); err == nil {
				t.Fatal("a half-kept write said it was kept")
			}
			if got, ok, err := k.Get(Atlassian); err != nil || !ok || got.Access != c.Access {
				t.Fatalf("the old one: %v %v", ok, err)
			}
			for _, name := range items(t, dir) {
				if strings.HasPrefix(name, "atlassian."+slot+".") {
					t.Fatalf("a part of the failed write stayed: %v", items(t, dir))
				}
			}
		})
	}
}

// Over the largest size nothing is sent; an item an older build cannot read is not read as
// another connection.
func TestTheKeychainRefusesOverTheLargestSize(t *testing.T) {
	k, dir := fakeKeychain(t)
	if err := k.Put(Connection{Provider: GitHub, Access: strings.Repeat("s", MaxConnectionBytes)}); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("err %v", err)
	}
	if got := items(t, dir); len(got) != 0 {
		t.Fatalf("items: %v", got)
	}
	must(t, os.MkdirAll(filepath.Join(dir, "items"), 0o700))
	must(t, os.WriteFile(filepath.Join(dir, "items", "agents.connection.test__github"), []byte("parts.c.9999"), 0o600))
	if _, _, err := k.Get(GitHub); !errors.Is(err, ErrUnreadable) {
		t.Fatalf("a bad parts item: %v", err)
	}
}
