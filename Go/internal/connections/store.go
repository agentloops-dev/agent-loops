// Package connections is the person's sign-ins to tools such as GitHub (#1335), Linear
// (#1343), GitLab (#1630), one mailbox (#1780), Forgejo (#3752), Bitbucket (#3785) and Azure
// DevOps (#3802): one connection per provider, kept by the host. The host signs in (GitHub's
// and GitLab's device flow, Linear's authorization code with PKCE, a GitLab, Forgejo, Bitbucket
// or Azure DevOps token, or an IMAP app password),
// keeps the tokens and refreshes them; a server that uses one (the github server) only reads it.
//
// Secrets are not configuration (#1035): a connection is kept in this Mac's Keychain, one
// generic-password item per provider under a service of the root's own, or on Linux in
// ~/.agents-secrets/connections.json (0600, in a 0700 folder). Never in ~/.agents, a URL, a
// log or an error: an error says what failed, in words, and holds no token.
package connections

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
)

// GitHub is the first provider (#1335). Linear is in linear.go, GitLab in gitlab.go, Email in
// email.go, Atlassian in atlassian.go, Forgejo in forgejo.go, Bitbucket in bitbucket.go, Azure DevOps in azuredevops.go.
const GitHub = "github"

// Providers is every provider a store is asked about when it lists.
var Providers = []string{GitHub, Linear, GitLab, Email, Atlassian, Forgejo, Bitbucket, AzureDevOps}

// Connection is one provider's sign-in. Access and Refresh are secrets: they leave the
// store only to the host's refresh and to a server's Authorization header.
type Connection struct {
	Provider string `json:"provider"`
	// Login is the account's name on the provider, such as alexec.
	Login string `json:"login,omitempty"`
	// Workspace is the part of the provider the token reaches, such as a Linear workspace.
	Workspace string `json:"workspace,omitempty"`
	// URL is the provider's root when it is not the usual one: a self-managed GitLab's.
	URL string `json:"url,omitempty"`
	// Resource is the provider's id for what the token reaches: an Atlassian site's cloud id,
	// for api.atlassian.com/ex/jira/<id> (#3304), or an Azure DevOps organization (#3802).
	Resource string `json:"resource,omitempty"`
	// User is the name a token is sent with when it is not a bearer token: the Atlassian
	// account's email, with a Jira Cloud API token (Basic).
	User             string    `json:"user,omitempty"`
	Access           string    `json:"access,omitempty"`
	Refresh          string    `json:"refresh,omitempty"`
	AccessExpiresAt  time.Time `json:"accessExpiresAt,omitzero"`
	RefreshExpiresAt time.Time `json:"refreshExpiresAt,omitzero"`
	ConnectedAt      time.Time `json:"connectedAt"`
	// SignInAgain is set when the provider refused the refresh: the tokens are gone, the
	// row stays and says "Sign in again".
	SignInAgain bool `json:"signInAgain,omitempty"`
}

// Usable is a connection with an access token that has not ended at now.
func (c *Connection) Usable(now time.Time) bool {
	return !c.SignInAgain && c.Access != "" && (c.AccessExpiresAt.IsZero() || now.Before(c.AccessExpiresAt))
}

// The store's limits (#6743). It is a secret store: one record per provider, until the person
// disconnects it, so it has no age. The server, the account and the site stay with the token:
// they say where it is sent, and an older build reads them here (Alex, 2026-11-24). Over a limit
// a Put is refused, and what was kept stays.
const (
	// MaxConnections is how many connections the Linux file keeps. The Keychain has one for
	// each provider the app knows.
	MaxConnections = 16
	// MaxConnectionBytes is the largest connection, as JSON.
	MaxConnectionBytes = 64 << 10
	// maxSecurityLine is the longest line `security -i` reads. It cuts a longer one, and keeps
	// the cut value over the old item, so a longer one is never sent: a larger connection goes
	// in parts (#7098).
	maxSecurityLine = 4095
)

// ErrTooLarge is a connection over the largest size.
var ErrTooLarge = errors.New("this connection is too large for this machine to keep, so nothing was changed")

// ErrFull is a new connection over the count.
var ErrFull = fmt.Errorf("this machine has %d connections already. Disconnect one first", MaxConnections)

// Store keeps connections, one per provider.
type Store interface {
	// Get is the provider's connection; ok is false when there is none.
	Get(provider string) (c Connection, ok bool, err error)
	Put(c Connection) error
	Delete(provider string) error
}

// List is every provider's connection that the store has.
func List(s Store) ([]Connection, error) {
	var out []Connection
	for _, p := range Providers {
		c, ok, err := s.Get(p)
		if err != nil {
			return out, err
		}
		if ok {
			out = append(out, c)
		}
	}
	return out, nil
}

// ErrUnreadable is a kept connection that does not read: nothing is written over it.
var ErrUnreadable = errors.New("the connection could not be read")

// MARK: Where the store is

// EnvName is the variable the host sets for every process it starts, so a server (the
// github server) reads the host's store and not the real one's on a scratch root. Its value
// is a Locator: where the store is, never a secret.
const EnvName = "AGENTS_CONNECTIONS"

// Locator says where a store is: "keychain:<service>" or "file:<path>".
type Locator string

// ForHost is the store of the host at root, for the person whose home is personalHome:
// the Keychain on a Mac, ~/.agents-secrets on Linux.
func ForHost(root, personalHome string) Locator {
	if runtime.GOOS == "darwin" {
		return Locator("keychain:" + KeychainService(root))
	}
	return Locator("file:" + filepath.Join(personalHome, ".agents-secrets", FileName))
}

// FromEnv is the host's store as EnvName says, or the ordinary host's when it is not set.
func FromEnv() Locator {
	if l := os.Getenv(EnvName); l != "" {
		return Locator(l)
	}
	home, _ := os.UserHomeDir()
	root := os.Getenv("AGENTS_ROOT")
	if root == "" {
		root = store.StandardRoot(home)
	}
	personal := os.Getenv("AGENTS_PERSONAL_HOME")
	if personal == "" {
		personal = home
	}
	return ForHost(root, personal)
}

// Open is the store l names.
func Open(l Locator) (Store, error) {
	switch kind, where, _ := strings.Cut(string(l), ":"); kind {
	case "keychain":
		return &Keychain{Service: where}, nil
	case "file":
		return &File{Path: where}, nil
	}
	return nil, fmt.Errorf("%s is not a place for connections", EnvName)
}

// KeychainService is the root's own service: the first four bytes of
// the root path's SHA-256, so a scratch root never reads or writes the real one's items.
func KeychainService(root string) string {
	sum := sha256.Sum256([]byte(filepath.Clean(root)))
	return "agents.connection." + hex.EncodeToString(sum[:4])
}

// MARK: Linux: a file

// FileName is the file in ~/.agents-secrets.
const FileName = "connections.json"

// File is the Linux store: one JSON file of every connection, mode 0600. A write reads the
// file, changes one connection and writes it again, under a lock on its folder (#5809): every
// host of one person on a Linux machine has the same file, and each Open is a new File, so
// the mutex alone let two writes at the same time lose one connection.
type File struct {
	Path string
	mu   sync.Mutex
}

// change runs edit on the file's connections and writes them when edit says so, under the
// mutex and a lock on the file's folder. The folder, not a file beside the store, so the
// folder holds only the store (a lock file would stay there, with nothing in it).
func (f *File) change(edit func(all map[string]Connection) (bool, error)) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	dir := filepath.Dir(f.Path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	_ = os.Chmod(dir, 0o700)
	lock, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := flock(lock, syscall.LOCK_EX); err != nil {
		return err
	}
	defer flock(lock, syscall.LOCK_UN) //nolint:errcheck // Close unlocks it too.
	all, err := f.read()
	if err != nil {
		return err
	}
	if write, err := edit(all); err != nil || !write {
		return err
	}
	return f.write(all)
}

func flock(f *os.File, how int) error {
	for {
		err := syscall.Flock(int(f.Fd()), how)
		if err != syscall.EINTR {
			return err
		}
	}
}

func (f *File) read() (map[string]Connection, error) {
	b, err := os.ReadFile(f.Path)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]Connection{}, nil
	}
	all := map[string]Connection{}
	if err != nil || json.Unmarshal(b, &all) != nil {
		return nil, ErrUnreadable
	}
	return all, nil
}

// write is change's: the folder is made and locked first.
func (f *File) write(all map[string]Connection) error {
	b, err := json.MarshalIndent(all, "", "  ")
	if err != nil {
		return err
	}
	// store-bounds: kind=secret; count=16; size=64KiB a record; age=until-deleted; applied=on write (a new connection over them is refused)
	return store.WriteAtomically(f.Path, b, 0o600)
}

func (f *File) Get(provider string) (Connection, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	all, err := f.read()
	if err != nil {
		return Connection{}, false, err
	}
	c, ok := all[provider]
	return c, ok, nil
}

func (f *File) Put(c Connection) error { //nolint:gocritic // hugeParam: the Store interface sets this signature
	b, err := json.Marshal(c)
	if err != nil {
		return err
	}
	if len(b) > MaxConnectionBytes {
		return ErrTooLarge
	}
	return f.change(func(all map[string]Connection) (bool, error) {
		if _, ok := all[c.Provider]; !ok && len(all) >= MaxConnections {
			return false, ErrFull
		}
		all[c.Provider] = c
		return true, nil
	})
}

func (f *File) Delete(provider string) error {
	return f.change(func(all map[string]Connection) (bool, error) {
		if _, ok := all[provider]; !ok {
			return false, nil
		}
		delete(all, provider)
		return true, nil
	})
}

// MARK: macOS: the Keychain

// Keychain is the Mac's store: one generic-password item per provider (the account), under
// Service. The items are made, read and deleted by /usr/bin/security for this host alone, so
// macOS asks nobody (an item made by another program would make it ask, #1035). The secret
// goes to security on its stdin (`security -i`), never in its arguments, where ps shows it.
// A connection too long for one line of security -i is kept in parts (#7098, partsMark).
type Keychain struct {
	Service string
	// Security is the security tool; /usr/bin/security when empty.
	Security string
	mu       sync.Mutex
}

// keychainNotFound is security's exit for no such item.
const keychainNotFound = 44

func (k *Keychain) tool() string {
	if k.Security != "" {
		return k.Security
	}
	return "/usr/bin/security"
}

// run is security with args (and stdin), ten seconds at most: a call waiting on a prompt
// nobody answers must not hang (#207). Its output is never put in an error.
func (k *Keychain) run(stdin string, args ...string) ([]byte, int, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, k.tool(), args...)
	cmd.Stdin = strings.NewReader(stdin)
	var out bytes.Buffer
	cmd.Stdout = &out
	err := cmd.Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return nil, exit.ExitCode(), err
	}
	return out.Bytes(), 0, err
}

func (k *Keychain) Get(provider string) (Connection, bool, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.get(provider)
}

func (k *Keychain) get(provider string) (Connection, bool, error) {
	it, err := k.read(provider)
	if err != nil {
		return Connection{}, false, err
	}
	value := it.value
	switch {
	case it.parts > 0:
		if value, err = k.readParts(provider, it.slot, it.parts); err != nil {
			return Connection{}, false, err
		}
	case value == "":
		return Connection{}, false, nil
	}
	raw, err := base64.StdEncoding.DecodeString(value)
	var c Connection
	if err != nil || json.Unmarshal(raw, &c) != nil {
		return Connection{}, false, ErrUnreadable
	}
	return c, true, nil
}

func (k *Keychain) Put(c Connection) error { //nolint:gocritic // hugeParam: the Store interface sets this signature
	if !plainWord(k.Service) || !plainWord(c.Provider) {
		return errors.New("a connection's service and provider are plain words")
	}
	// One item for each provider the app knows is the Keychain's count.
	if c.Provider != GitHubBot && c.Provider != GitHubPlatform && !slices.Contains(Providers, c.Provider) {
		return fmt.Errorf("the Keychain keeps no connection to %s", c.Provider)
	}
	b, err := json.Marshal(c)
	if err != nil {
		return err
	}
	if len(b) > MaxConnectionBytes {
		return ErrTooLarge
	}
	value := base64.StdEncoding.EncodeToString(b)
	k.mu.Lock()
	defer k.mu.Unlock()
	kept, _ := k.read(c.Provider) // the parts in use now, if any
	if line := k.addLine(c.Provider, c.Provider, value); len(line) <= maxSecurityLine {
		// It fits in one item, as an older build keeps it and reads it.
		if err := k.add(line); err != nil {
			return err
		}
	} else {
		// Too long for one line (#7098): the parts go in the slot not in use, and are read back
		// whole before the provider's item names them. Until then the old item and its parts stay.
		slot := partSlots[0]
		if kept.slot == slot {
			slot = partSlots[1]
		}
		var lines strings.Builder
		n := 0
		for rest := value; rest != ""; n++ {
			part := rest[:min(len(rest), partChars)]
			rest = rest[len(part):]
			lines.WriteString(k.addLine(c.Provider, partAccount(c.Provider, slot, n+1), part))
		}
		if err := k.add(lines.String()); err != nil {
			return err
		}
		if got, err := k.readParts(c.Provider, slot, n); err != nil || got != value {
			k.deleteParts(c.Provider, slot, n)
			return errors.New("the Keychain did not keep the connection")
		}
		if err := k.add(k.addLine(c.Provider, c.Provider, fmt.Sprintf("%s.%s.%d", partsMark, slot, n))); err != nil {
			return err
		}
	}
	// security -i goes on after a failed command: read it back to be sure.
	got, ok, err := k.get(c.Provider)
	if err != nil || !ok || got.Access != c.Access || got.Refresh != c.Refresh || got.SignInAgain != c.SignInAgain {
		return errors.New("the Keychain did not keep the connection")
	}
	// The parts no longer named go, also ones an earlier write left.
	now, _ := k.read(c.Provider)
	for _, slot := range partSlots {
		if slot != now.slot {
			k.deleteParts(c.Provider, slot, 0)
		}
	}
	return nil
}

// A connection whose line is longer than security -i reads is kept in parts (#7098): items
// <provider>.<slot>.1, .2, … each with a piece of the base64, and the provider's own item says
// "parts.<slot>.<count>". A write fills the slot not in use and then names it, so a write that
// stops halfway leaves the old connection whole. An older build reads such an item as
// unreadable ("parts." is not base64), never as another connection.
const (
	partsMark = "parts"
	// partChars is the base64 in one part: its line, with the service and account, stays far
	// under maxSecurityLine.
	partChars = 3072
	// maxParts bounds a read: MaxConnectionBytes as base64, in parts.
	maxParts = (MaxConnectionBytes*4/3)/partChars + 2
)

var partSlots = [2]string{"a", "b"}

func partAccount(provider, slot string, i int) string {
	return fmt.Sprintf("%s.%s.%d", provider, slot, i)
}

// addLine is one add-generic-password line for security -i. base64 and plain words have no
// space or quote, so the line needs no quoting in security's own shell.
func (k *Keychain) addLine(provider, account, value string) string {
	return fmt.Sprintf("add-generic-password -U -s %s -a %s -l %s -w %s\n",
		k.Service, account, "Agents-"+provider, value)
}

// add sends lines to security -i. A line over maxSecurityLine is never sent: security cuts it,
// and would keep the cut value over the old item.
func (k *Keychain) add(lines string) error {
	for line := range strings.Lines(lines) {
		if len(line) > maxSecurityLine {
			return ErrTooLarge
		}
	}
	if _, _, err := k.run(lines, "-i"); err != nil {
		return errors.New("the Keychain did not keep the connection")
	}
	return nil
}

// kept is what the provider's item holds: a connection's base64, or the slot and count of
// its parts.
type kept struct {
	value string
	slot  string
	parts int
}

// password is one item's value; ok is false when there is none.
func (k *Keychain) password(account string) (string, bool, error) {
	out, code, err := k.run("", "find-generic-password", "-s", k.Service, "-a", account, "-w")
	if code == keychainNotFound {
		return "", false, nil
	}
	if err != nil {
		return "", false, ErrUnreadable
	}
	return strings.TrimSpace(string(out)), true, nil
}

// read is the provider's item; a zero kept when there is none.
func (k *Keychain) read(provider string) (kept, error) {
	v, ok, err := k.password(provider)
	if err != nil || !ok {
		return kept{}, err
	}
	mark, rest, found := strings.Cut(v, ".")
	if !found || mark != partsMark {
		return kept{value: v}, nil
	}
	slot, count, _ := strings.Cut(rest, ".")
	var n int
	if _, err := fmt.Sscanf(count, "%d", &n); err != nil || n < 1 || n > maxParts || !slices.Contains(partSlots[:], slot) {
		return kept{}, ErrUnreadable
	}
	return kept{slot: slot, parts: n}, nil
}

// readParts is a slot's n parts, joined.
func (k *Keychain) readParts(provider, slot string, n int) (string, error) {
	var b strings.Builder
	for i := 1; i <= n; i++ {
		v, ok, err := k.password(partAccount(provider, slot, i))
		if err != nil || !ok {
			return "", ErrUnreadable
		}
		b.WriteString(v)
	}
	return b.String(), nil
}

// deleteParts deletes a slot's parts 1 to n, also past one that is not there; with n 0, from
// the first until one is not there (a write that stopped leaves its first parts only).
func (k *Keychain) deleteParts(provider, slot string, n int) {
	for i := 1; i <= max(n, maxParts); i++ {
		_, _, err := k.run("", "delete-generic-password", "-s", k.Service, "-a", partAccount(provider, slot, i))
		if err != nil && i > n {
			return
		}
	}
}

func (k *Keychain) Delete(provider string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	_, code, err := k.run("", "delete-generic-password", "-s", k.Service, "-a", provider)
	if err != nil && code != keychainNotFound {
		return errors.New("the Keychain did not delete the connection")
	}
	for _, slot := range partSlots {
		k.deleteParts(provider, slot, 0)
	}
	return nil
}

// plainWord is letters, digits, dot, dash and underscore only.
func plainWord(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '-' || r == '_') {
			return false
		}
	}
	return true
}
