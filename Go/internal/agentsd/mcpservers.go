package agentsd

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// The person's and the folder's MCP servers, as SessionServers hands them to a session on
// the Swift host: <home>/.agents/mcp.json and <folder>/.agents/mcp.json, read afresh each
// session; ${NAME} filled from <home>/.agents-secrets/secrets.env, a server still missing
// one left out (an http one's flagged ${NAME} goes through agentsd, secretproxy.go); a
// folder's server only once the person approved it as it stands
// (<root>/mcp-approvals.json), every entry there at the first start approved. The app's
// own server goes first, then the folder's, then the person's; the first of a name wins.

type mcpEntry struct {
	name   string
	server sdk.McpServer
	raw    json.RawMessage
	kind   wire.MCPTransportName
	hosted bool
	// flagged is the ${NAME}s with Ask before use an http server's url and headers keep
	// unfilled: agentsd fills them on each request (secretproxy.go, #4120).
	flagged []string
}

type mcpBook struct {
	mcpMu        sync.Mutex
	mcpApprovals map[string]json.RawMessage // the file, kept whole
	mcpLoaded    bool
}

// personalHome is StoreLocations.personalHome: the home AGENTS_PERSONAL_HOME named at the
// start, or the person's home on a server.
func (d *Daemon) personalHome() string {
	if h := d.startOpts().namedHome; h != "" {
		return h
	}
	return d.PersonalHome
}

// errNoPersonalHome refuses a write under the personal home when there is none (a scratch
// root): a path joined to "" is relative, the daemon's working folder (#5815).
var errNoPersonalHome = errors.New("this machine has no personal home")

// orderedKeys is the keys of a JSON object in the file's own order.
func orderedKeys(raw json.RawMessage) []string {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return nil
	}
	var keys []string
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return keys
		}
		k, _ := t.(string)
		keys = append(keys, k)
		var skip json.RawMessage
		if dec.Decode(&skip) != nil {
			return keys
		}
	}
	return keys
}

// readMCPFile is PersonalDotAgents.parseServers: every server, or the file's problem.
func readMCPFile(path string) ([]mcpEntry, string) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) || err == nil && strings.TrimSpace(string(b)) == "" {
		return nil, ""
	}
	if err != nil || !json.Valid(b) {
		return nil, "mcp.json is not valid JSON."
	}
	var top map[string]json.RawMessage
	if json.Unmarshal(b, &top) != nil {
		return nil, "mcp.json should hold one object, with the servers under \"mcpServers\"."
	}
	servers, ok := top["mcpServers"]
	if !ok {
		return nil, ""
	}
	var each map[string]json.RawMessage
	if json.Unmarshal(servers, &each) != nil {
		return nil, "mcp.json should hold one object, with the servers under \"mcpServers\"."
	}
	var out []mcpEntry
	for _, name := range orderedKeys(servers) {
		raw := each[name]
		var e mcpFileServer
		if json.Unmarshal(raw, &e) != nil {
			return nil, "The server “" + name + "” is not written as a server."
		}
		entry := mcpEntry{name: name, raw: raw, hosted: e.Hosted != nil && *e.Hosted}
		if problem := mcpFileEntryServer(&entry, e); problem != "" {
			return nil, problem
		}
		out = append(out, entry)
	}
	return out, ""
}

// mcpFileServer is one server as mcp.json writes it.
type mcpFileServer struct {
	Command *string           `json:"command"`
	Args    []string          `json:"args"`
	Env     map[string]string `json:"env"`
	URL     *string           `json:"url"`
	Headers map[string]string `json:"headers"`
	Type    *string           `json:"type"`
	Hosted  *bool             `json:"hosted"`
}

// mcpFileEntryServer sets the entry's server and kind from e. It gives the problem when e
// is not a server.
func mcpFileEntryServer(entry *mcpEntry, e mcpFileServer) string {
	name := entry.name
	switch {
	case e.Command != nil:
		args := e.Args
		if args == nil {
			args = []string{}
		}
		entry.server = sdk.McpServer{Stdio: &sdk.McpServerStdio{Name: name, Command: *e.Command, Args: args, Env: mcpEnvVars(e.Env)}}
		entry.kind = wire.MCPTransportNameStdio
	case e.Hosted != nil && *e.Hosted:
		return "The server “" + name + "” is hosted but has no command: only a local server can be hosted."
	case e.URL != nil:
		headers := mcpHTTPHeaders(e.Headers)
		kind := "http"
		if e.Type != nil {
			kind = *e.Type
		}
		switch kind {
		case "http", "streamable-http", "streamableHttp":
			entry.server = sdk.McpServer{Http: &sdk.McpServerHttpInline{Name: name, Type: "http", Url: *e.URL, Headers: headers}}
			entry.kind = wire.MCPTransportNameHttp
		case "sse":
			entry.server = sdk.McpServer{Sse: &sdk.McpServerSseInline{Name: name, Type: "sse", Url: *e.URL, Headers: headers}}
			entry.kind = wire.MCPTransportNameSse
		default:
			return "The server “" + name + "” has a type that is not http or sse."
		}
	default:
		return "The server “" + name + "” has neither a command nor a url."
	}
	return ""
}

// mcpEnvVars is the env map as variables, sorted by name. It is never nil.
func mcpEnvVars(m map[string]string) []sdk.EnvVariable {
	env := make([]sdk.EnvVariable, 0, len(m))
	for _, k := range slices.Sorted(maps.Keys(m)) {
		env = append(env, sdk.EnvVariable{Name: k, Value: m[k]})
	}
	return env
}

// mcpHTTPHeaders is the headers map as headers, sorted by name. It is never nil.
func mcpHTTPHeaders(m map[string]string) []sdk.HttpHeader {
	headers := make([]sdk.HttpHeader, 0, len(m))
	for _, k := range slices.Sorted(maps.Keys(m)) {
		headers = append(headers, sdk.HttpHeader{Name: k, Value: m[k]})
	}
	return headers
}

// secrets is every secret with Ask before use off: secrets.env's NAME=value lines, and the
// sealed store's over them (#4176).
func (d *Daemon) secrets() map[string]string {
	out := map[string]string{}
	home := d.personalHome()
	if home == "" {
		return out
	}
	if b, err := os.ReadFile(filepath.Join(home, ".agents-secrets", "secrets.env")); err == nil {
		name := regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
		for _, line := range strings.Split(string(b), "\n") {
			if strings.HasPrefix(line, "#") {
				continue
			}
			if k, v, ok := strings.Cut(line, "="); ok && name.MatchString(k) {
				out[k] = v
			}
		}
	}
	maps.Copy(out, d.plainStoreSecrets(home))
	return out
}

var secretRef = regexp.MustCompile(`\$\{([^}]*)\}`)

// fill is SecretsEnv.filled: every ${NAME} filled, or the names missing.
func fill(text string, secrets map[string]string, missing *[]string) string {
	return secretRef.ReplaceAllStringFunc(text, func(m string) string {
		n := m[2 : len(m)-1]
		if v, ok := secrets[n]; ok {
			return v
		}
		*missing = append(*missing, n)
		return m
	})
}

// filledServerFlagged is filledServer, an http server's ${NAME} that flagged says has Ask
// before use kept as it is (#4120), and those names. A stdio or sse server with one is
// missing it.
func filledServerFlagged(s sdk.McpServer, secrets map[string]string, flagged func(string) bool) (out sdk.McpServer, missing, names []string) {
	if s.Http != nil && flagged != nil {
		flaggedNames(s.Http.Url, flagged, &names)
		for _, h := range s.Http.Headers {
			flaggedNames(h.Value, flagged, &names)
		}
		if len(names) > 0 {
			secrets = maps.Clone(secrets)
			for _, n := range names {
				secrets[n] = "${" + n + "}"
			}
		}
	}
	out, missing = filledServer(s, secrets)
	return out, missing, names
}

func filledServer(s sdk.McpServer, secrets map[string]string) (sdk.McpServer, []string) {
	var missing []string
	switch {
	case s.Stdio != nil:
		c := *s.Stdio
		c.Command = fill(c.Command, secrets, &missing)
		args := make([]string, len(c.Args))
		for i, a := range c.Args {
			args[i] = fill(a, secrets, &missing)
		}
		c.Args = args
		env := make([]sdk.EnvVariable, len(c.Env))
		for i, e := range c.Env {
			env[i] = sdk.EnvVariable{Name: e.Name, Value: fill(e.Value, secrets, &missing)}
		}
		c.Env = env
		return sdk.McpServer{Stdio: &c}, missing
	case s.Http != nil:
		h := *s.Http
		h.Url = fill(h.Url, secrets, &missing)
		hs := make([]sdk.HttpHeader, len(h.Headers))
		for i, x := range h.Headers {
			hs[i] = sdk.HttpHeader{Name: x.Name, Value: fill(x.Value, secrets, &missing)}
		}
		h.Headers = hs
		return sdk.McpServer{Http: &h}, missing
	case s.Sse != nil:
		h := *s.Sse
		h.Url = fill(h.Url, secrets, &missing)
		hs := make([]sdk.HttpHeader, len(h.Headers))
		for i, x := range h.Headers {
			hs[i] = sdk.HttpHeader{Name: x.Name, Value: fill(x.Value, secrets, &missing)}
		}
		h.Headers = hs
		return sdk.McpServer{Sse: &h}, missing
	}
	return s, nil
}

// canonicalEntry is OrderedJSON.canonicalJSON: keys sorted, nothing between.
func canonicalEntry(raw json.RawMessage) string {
	var v any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if dec.Decode(&v) != nil {
		return string(raw)
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v) // v was just decoded from JSON, so it encodes
	return strings.TrimSuffix(buf.String(), "\n")
}

// entryFields is the fields of mcpFileServer.
var entryFields = []string{"command", "args", "env", "url", "headers", "type", "hosted"}

// plainEntry says whether an entry gives each of its fields once. The reader of the file takes a
// field in any case, and more than once, so an entry that repeats one reads by its order.
func plainEntry(raw json.RawMessage) bool {
	seen := map[string]bool{}
	for _, key := range orderedKeys(raw) {
		for _, field := range entryFields {
			if !strings.EqualFold(key, field) {
				continue
			}
			if seen[field] {
				return false
			}
			seen[field] = true
		}
	}
	return true
}

// entryDigest is what an approval of an entry is kept by: the same however the entry is spaced
// and its keys are ordered. An entry that repeats a field is kept by the order it is written in.
func entryDigest(raw json.RawMessage) string {
	text := canonicalEntry(raw)
	if !plainEntry(raw) {
		var written bytes.Buffer
		_ = json.Compact(&written, raw) // raw is an entry of a file that was read as JSON
		text = "as written\n" + written.String()
	}
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

// approvalFolder is the folder a folder's approvals are kept under: a worktree's folder.
func approvalFolder(folder string) string {
	if i := strings.Index(folder, "/.agents/worktrees/"); i >= 0 {
		return folder[:i]
	}
	return folder
}

func mcpApprovalKey(folder, name string) string {
	return approvalFolder(folder) + "|.agents/mcp.json|" + name
}

func (d *Daemon) mcpApprovalsPath() string {
	return filepath.Join(d.Store.Loc.Root, "mcp-approvals.json")
}

// mcpApprovalsLocked is mcp-approvals.json, begun once: every folder entry there at the
// first start is approved as it stands.
func (d *Daemon) mcpApprovalsLocked() (approved map[string]string, begun, unreadable bool) {
	if !d.mcpLoaded {
		d.mcpLoaded = true
		d.mcpApprovals = map[string]json.RawMessage{}
		if b, err := os.ReadFile(d.mcpApprovalsPath()); err == nil {
			if json.Unmarshal(b, &d.mcpApprovals) != nil {
				d.mcpApprovals = nil
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			log.Printf("mcp: could not read %s: %v", d.mcpApprovalsPath(), err)
			d.mcpApprovals = nil
		}
		if d.mcpApprovals != nil {
			if _, ok := d.mcpApprovals["approvalsBegan"]; !ok {
				d.beginApprovedLocked()
			}
		}
	}
	if d.mcpApprovals == nil {
		return nil, true, true
	}
	return d.mcpPartLocked("approved"), true, false
}

// beginApprovedLocked approves every folder entry there now as it stands, the first time.
func (d *Daemon) beginApprovedLocked() {
	all := map[string]string{}
	for _, folder := range d.folderPaths() {
		entries, _ := readMCPFile(filepath.Join(folder, ".agents", "mcp.json"))
		for _, e := range entries {
			if err := keepApproval(all, nil, "", mcpApprovalKey(folder, e.name), entryDigest(e.raw)); err != nil {
				log.Printf("mcp: %s in %s waits for approval: %v", e.name, folder, err)
			}
		}
	}
	b, _ := json.Marshal(all)
	d.mcpApprovals["approved"] = b
	began, _ := json.Marshal(now())
	d.mcpApprovals["approvalsBegan"] = began
	if err := d.saveMCPApprovalsLocked(false); err != nil {
		log.Printf("mcp: could not keep %s: %v", d.mcpApprovalsPath(), err)
	}
}

// folderServers is folderContribution: approved entries, with secrets filled; the names
// waiting and those missing a secret.
func (d *Daemon) folderMCP(folder string, secrets map[string]string, flagged func(string) bool) (servers []mcpEntry, waiting, missing []string, problem string) {
	entries, problem := readMCPFile(filepath.Join(folder, ".agents", "mcp.json"))
	d.adoptSharedMCPFolder(folder)
	d.mcpMu.Lock()
	approved, _, _ := d.mcpApprovalsLocked()
	d.mcpMu.Unlock()
	for _, e := range entries {
		if approved == nil || approved[mcpApprovalKey(folder, e.name)] != entryDigest(e.raw) {
			waiting = append(waiting, e.name)
			continue
		}
		s, gone, names := filledServerFlagged(e.server, secrets, flagged)
		if len(gone) > 0 {
			missing = append(missing, e.name)
			log.Printf("session servers: %s left out: missing secret %s", e.name, strings.Join(gone, ", "))
			continue
		}
		e.server, e.flagged = s, names
		servers = append(servers, e)
	}
	return
}

// personalMCP is the person's own servers that may start here, with secrets filled, and those
// missing a secret. One that waits for approval is in neither.
func (d *Daemon) personalMCP(secrets map[string]string, flagged func(string) bool) (servers []mcpEntry, missing []string, problem string) {
	home := d.personalHome()
	if home == "" {
		return nil, nil, ""
	}
	entries, problem := readMCPFile(filepath.Join(home, ".agents", "mcp.json"))
	gate := d.personalGate()
	for _, e := range entries {
		if gate.waits(&e) {
			continue
		}
		s, gone, names := filledServerFlagged(e.server, secrets, flagged)
		if len(gone) > 0 {
			missing = append(missing, e.name)
			log.Printf("session servers: %s left out: missing secret %s", e.name, strings.Join(gone, ", "))
			continue
		}
		e.server, e.flagged = s, names
		servers = append(servers, e)
	}
	return
}

// sessionEntry is one server a session is given, with where its file is: folder is nil
// for the person's own.
type sessionEntry struct {
	mcpEntry
	folder  *string
	cwd     string
	project *projectMCPUse
}

// sessionMCP is the person's and the folder's servers a session is given, after the app's.
func (d *Daemon) sessionMCP(folder string) []sdk.McpServer {
	entries := d.sessionEntries(folder, "")
	out := make([]sdk.McpServer, 0, len(entries))
	for i := range entries {
		if entries[i].project == nil {
			out = append(out, entries[i].server)
		}
	}
	return out
}

// sessionEntries is sessionMCP's servers, signed in, with the file each came from. An
// agent's own secrets for this session only (#3548) fill its ${NAME} first. For an agent,
// an http server's ${NAME} with Ask before use stays for agentsd to fill (secretproxy.go);
// with no agent, its server is left out.
func (d *Daemon) sessionEntries(folder string, agent wire.UUID) []sessionEntry {
	record := d.Store.Agent(agent)
	projectRun := record != nil && record.StartedByWorkflow != nil && len(record.ProjectRunReceipts) != 0
	projectSecrets := d.secrets()
	var flagged func(string) bool
	if agent != "" {
		flagged = func(name string) bool { return d.secretIsSealed(agent, name) }
		// A value with Ask before use is never put in a server's command, args or env
		// (#8338): its copy here can have the flag off while the person's setting is on.
	}
	projectEntries, projectNames := d.projectMCPEntries(folder, projectSecrets, flagged)
	projectEntries = slices.DeleteFunc(projectEntries, func(entry sessionEntry) bool { return projectEventsOnly(entry.project) })
	if projectRun {
		return projectEntries
	}
	secrets := projectSecrets
	maps.Copy(secrets, d.sessionSecretValues(agent))
	if flagged != nil {
		for name := range secrets {
			if flagged(name) {
				delete(secrets, name)
			}
		}
	}
	folderEntries, _, _, _ := d.folderMCP(folder, secrets, flagged)
	personal, _, _ := d.personalMCP(secrets, flagged)
	var out []sessionEntry
	seen := map[string]bool{appServerName: true}
	f := folder
	for _, entry := range folderEntries {
		if !seen[entry.name] {
			seen[entry.name] = true
			out = append(out, sessionEntry{mcpEntry: entry, folder: &f, cwd: folder})
		}
	}
	for i := range projectEntries {
		entry := &projectEntries[i]
		if !seen[entry.name] {
			seen[entry.name] = true
			out = append(out, *entry)
		}
	}
	for _, entry := range personal {
		if !seen[entry.name] && !projectNames[entry.name] {
			seen[entry.name] = true
			out = append(out, sessionEntry{mcpEntry: entry, cwd: d.personalHome()})
		}
	}
	// A server that needs a sign-in is left out; the others keep their place.
	kept := out[:0]
	for _, e := range out { //nolint:gocritic // rangeValCopy: the body changes its own copy
		signed := d.withSignIns([]sdk.McpServer{e.server})
		if len(signed) == 0 {
			continue
		}
		e.server = signed[0]
		kept = append(kept, e)
	}
	return kept
}

// beginMCPApprovals is beginMCPApprovalsIfNeeded, at start-up.
func (d *Daemon) beginMCPApprovals() {
	d.mcpMu.Lock()
	d.mcpApprovalsLocked()
	d.mcpMu.Unlock()
}
