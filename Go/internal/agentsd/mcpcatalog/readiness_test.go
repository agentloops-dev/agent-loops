package mcpcatalog

import (
	"encoding/json"
	"net/url"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/azureboardsmcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/azuredevopsmcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/betterstackmcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/bitbucketmcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/emailmcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/forgejomcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/githubmcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/gitlabmcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/googlechatmcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/jiramcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/linearmcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/projectforgeevents"
	"github.com/agentloops-dev/agent-loops/Go/internal/sentrymcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/slackmcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/whatsappmcp"
)

// The catalogue's 16 entries are ready for project event delivery (#10230, T040): each one
// can be found (discovery), reached (transport), signed in to (authorisation) and resumed
// (cursor). A new entry fails here until it says how it does each.

// readiness is what one entry must show. events is the server's own event names, nil for an
// entry that is tools only. polled is the projectforgeevents kind when a project subscription
// polls it with a cursor of its own; "" when another path (signed webhook, mailbox, Pub/Sub,
// or the server's own poll) carries it.
type readiness struct {
	id     string
	events func() []string
	polled string
	// remote is an official remote server with no events of ours.
	remote bool
}

var readinessTable = []readiness{
	{id: "agents/github", events: githubmcp.EventNames},
	{id: "agents/gitlab", events: gitlabmcp.EventNames, polled: "gitlab"},
	{id: "agents/forgejo", events: forgejomcp.EventNames, polled: "forgejo"},
	{id: "agents/bitbucket", events: bitbucketmcp.EventNames, polled: "bitbucket"},
	{id: "agents/azuredevops", events: azuredevopsmcp.EventNames, polled: "azuredevops"},
	{id: "agents/azureboards", events: azureboardsmcp.EventNames, polled: "azureboards"},
	{id: "agents/linear", events: linearmcp.EventNames, polled: "linear"},
	{id: "agents/jira", events: jiramcp.EventNames, polled: "jira"},
	{id: "agents/email", events: emailmcp.EventNames},
	{id: "agents/slack", events: slackmcp.EventNames},
	{id: "agents/googlechat", events: googlechatmcp.EventNames},
	{id: "agents/whatsapp", events: whatsappmcp.EventNames},
	{id: "agents/sentry", events: sentrymcp.EventNames},
	{id: "agents/betterstack", events: betterstackmcp.EventNames},
	{id: "io.github.getsentry/sentry-mcp", remote: true},
	{id: "com.betterstack/mcp", remote: true},
}

type rawEntry struct {
	Server struct {
		Name    string `json:"name"`
		Remotes []struct {
			Type    string `json:"type"`
			URL     string `json:"url"`
			Headers []any  `json:"headers"`
		} `json:"remotes"`
	} `json:"server"`
}

func rawEntries(t *testing.T) []rawEntry {
	t.Helper()
	var file struct {
		Servers []rawEntry `json:"servers"`
	}
	if err := json.Unmarshal(agentsFile, &file); err != nil {
		t.Fatal(err)
	}
	return file.Servers
}

func TestEveryCatalogEntryHasAReadinessRow(t *testing.T) {
	entries := rawEntries(t)
	if len(entries) != len(readinessTable) {
		t.Fatalf("the catalogue has %d entries, the readiness table %d", len(entries), len(readinessTable))
	}
	seen := map[string]bool{}
	for _, row := range readinessTable {
		seen[row.id] = true
	}
	for _, e := range entries {
		if !seen[e.Server.Name] {
			t.Errorf("%s has no readiness row", e.Server.Name)
		}
	}
}

func TestCatalogEntriesAreReadyForProjectEvents(t *testing.T) {
	remotes := map[string]rawEntry{}
	for _, e := range rawEntries(t) {
		remotes[e.Server.Name] = e
	}
	for _, row := range readinessTable {
		t.Run(row.id, func(t *testing.T) {
			if row.remote {
				checkRemote(t, row.id, remotes[row.id])
				return
			}
			o, ok := OursByID(row.id)
			if !ok {
				t.Fatalf("%s is not in the catalogue", row.id)
			}
			built := checkTransport(t, o)
			checkDiscovery(t, o, row.events())
			checkAuthorisation(t, o, len(built.Variables))
			if row.polled != "" {
				checkCursor(t, o, row.polled)
			}
		})
	}
}

// checkRemote: tools only. The official remote is reached over HTTPS and signed in to with
// OAuth, so the entry holds no token, and its events are the separate agents entry's.
func checkRemote(t *testing.T, id string, e rawEntry) {
	t.Helper()
	if len(e.Server.Remotes) != 1 {
		t.Fatalf("remotes: %+v", e.Server.Remotes)
	}
	r := e.Server.Remotes[0]
	u, err := url.Parse(r.URL)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" {
		t.Fatalf("transport: %q", r.URL)
	}
	if r.Type != "streamable-http" {
		t.Fatalf("transport type: %q", r.Type)
	}
	if len(r.Headers) != 0 {
		t.Fatalf("authorisation is OAuth, not a header: %v", r.Headers)
	}
	if _, ok := OursByID(id); ok {
		t.Fatal("a remote entry is not one of ours")
	}
}

// checkTransport: a binary beside agentsd, run hosted, one copy per host.
func checkTransport(t *testing.T, o Ours) Built { //nolint:gocritic // hugeParam: a test helper
	t.Helper()
	if o.Command == "" || o.Command != filepath.Base(o.Command) || !strings.HasSuffix(o.Command, "-mcp") {
		t.Fatalf("transport: command %q", o.Command)
	}
	if got, ok := OursByCommand(o.Command); !ok || got.ID != o.ID {
		t.Fatalf("transport: %q does not find %s", o.Command, o.ID)
	}
	built := BuildOurs(o, func(string) bool { return false })
	if built.ChosenRun == "" || !strings.Contains(built.Entry.Stringified(), `"hosted"`) {
		t.Fatalf("transport: %+v", built)
	}
	return built
}

// checkDiscovery: the declared events are the server's own, in its order, each named once.
func checkDiscovery(t *testing.T, o Ours, server []string) { //nolint:gocritic // hugeParam: a test helper
	t.Helper()
	if !o.Declares.Tools && len(o.Declares.Events) == 0 {
		t.Fatal("discovery: it declares neither tools nor events")
	}
	if !reflect.DeepEqual(o.Declares.Events, server) {
		t.Fatalf("discovery: declares %v, the server %v", o.Declares.Events, server)
	}
	seen := map[string]bool{}
	for _, name := range o.Declares.Events {
		if name == "" || seen[name] {
			t.Fatalf("discovery: event %q is empty or listed twice", name)
		}
		seen[name] = true
	}
}

// checkAuthorisation: a secret is named and described, never given a value here; a
// connection (no secret) is read by the machine.
func checkAuthorisation(t *testing.T, o Ours, variables int) { //nolint:gocritic // hugeParam: a test helper
	t.Helper()
	for _, s := range o.Secrets {
		if s.Name != strings.ToUpper(s.Name) || strings.ContainsAny(s.Name, " -") || s.Description == "" {
			t.Fatalf("authorisation: secret %+v", s)
		}
	}
	if variables != len(o.Secrets) {
		t.Fatalf("authorisation: %d variables for %d secrets", variables, len(o.Secrets))
	}
}

// checkCursor: a polled provider takes exactly the events the entry declares, so each event
// keeps a cursor of its own, and names the credential the machine supplies.
func checkCursor(t *testing.T, o Ours, kind string) { //nolint:gocritic // hugeParam: a test helper
	t.Helper()
	p, ok := projectforgeevents.For(kind)
	if !ok {
		t.Fatalf("cursor: no project poll for %s", kind)
	}
	if !reflect.DeepEqual(p.EventNames(), o.Declares.Events) {
		t.Fatalf("cursor: the project poll takes %v, the entry declares %v", p.EventNames(), o.Declares.Events)
	}
	if p.AuthEnv == "" {
		t.Fatal("authorisation: the project poll names no credential")
	}
}
