package agentsd

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/agentloops-dev/agent-loops/Go/internal/machinelock"
	"github.com/agentloops-dev/agent-loops/Go/internal/userconnector"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// The owner's user connector tools, offered to the owner's interactive sessions on a project
// machine that is not the leader (#10247, spec 10129-connector-levels, "Project leader machine").
// Each connector with a current grant is one MCP server of the session at
// /mcp/user-connector/<connector>. A call goes through callUserConnector, so the leader runs it
// sealed. The list is read from the grants at each tools/list: a tool no current grant names is
// not listed, and the list says why when it is empty. A workflow session gets none.
//
// A timed-out write has an unknown outcome. The server keeps the call's ID and refuses the same
// tool with the same arguments again, so a model that retries does not send it under a new key.

const (
	userConnectorMCPPath = "/mcp/user-connector/"
	// userConnectorHubPath is the one server for connectors granted after the session started
	// (#10306): a runtime fixes its server list at start, so a new connector cannot get a server of
	// its own. Its tools are named <connector>__<tool>.
	userConnectorHubPath = "/mcp/user-connector-hub"
	userConnectorHubName = "user-connectors"
	// userConnectorUnknownMost is how many unknown calls a session's server keeps.
	userConnectorUnknownMost = 64
	// userConnectorGrantsWait bounds the read of the grants when a session starts.
	userConnectorGrantsWait = 3 * time.Second
)

// userConnectorWatchEvery is how often a server's event stream reads the grants to see whether the
// offer changed (#10306). A test sets it shorter.
var userConnectorWatchEvery = 15 * time.Second

// ignoresListChanged is the runtimes that were checked and do not act on tools/list_changed
// (#10309, 2026-12-23): Grok opens no event stream and keeps the tools it listed at the start, so a
// tool approved or withdrawn later reaches it only in a new session. Claude and OpenCode list again at
// once; Codex is not checked yet (its account was out of credit).
var ignoresListChanged = map[string]bool{"grok": true}

// userConnectorStaleNote is what such a runtime's model reads, in the description of the status tool.
const userConnectorStaleNote = "This runtime lists the tools of a server once, when the session starts. An approval given or withdrawn after the start shows here only in a new session, so start one when a tool you expect is missing."

// userConnectorTools is one connector's server for one session, or, with hub set, the session's
// one server for the connectors that have no server of their own.
type userConnectorTools struct {
	daemon    *Daemon
	agent     wire.UUID
	project   string
	connector string

	// hub: this is the server for connectors granted after the session started; fixed is the
	// connectors that have their own server.
	hub   bool
	fixed map[string]bool
	// stale: the runtime does not list again on tools/list_changed (ignoresListChanged).
	stale bool

	mu      sync.Mutex
	unknown map[string]string              // digest of tool and arguments → the call ID that has no answer
	each    map[string]*userConnectorTools // hub: the call state of each connector
	listed  userConnectorListed
}

// userConnectorOffer is what the grants allow this session of this person now.
type userConnectorOffer struct {
	scope wire.ProjectDeliveryScope
	tools []string
	// grants are the IDs of the grants that name the tools, and key digests them with their
	// revisions: a list read for one key is read for the same grants.
	grants []string
	key    string
	// why is the reason there are no tools; empty when there are some.
	why string
}

// userConnectorOffered reads the grants and says what the person's sessions may call of connector.
func (d *Daemon) userConnectorOffered(ctx context.Context, project, connector string) userConnectorOffer {
	state, pinned := d.heldLock()
	me := d.ownHostID()
	if !pinned || state == nil || me == "" {
		return userConnectorOffer{why: "This machine has no lock to check the owner's approval against."}
	}
	grants, err := d.userGrants(ctx, project)
	if err != nil || grants.Scope == nil {
		return userConnectorOffer{why: "The owner's approvals could not be read from the control plane."}
	}
	return offeredFromGrants(state, &grants, me, state.Person, connector, time.Now())
}

// offeredFromGrants is the tools of connector that a current grant of the owner names for this
// person's sessions, with a reason when there are none.
func offeredFromGrants(state *machinelock.State, grants *wire.UserConnectorGrants, me, person, connector string, now time.Time) userConnectorOffer {
	out := userConnectorOffer{scope: *grants.Scope}
	if grants.Leader == nil {
		out.why = "The project leader machine is away, so the tools of " + connector + " are not available now."
		return out
	}
	if grants.Leader.Machine == me {
		out.why = "This machine is the project leader: it runs the tools of " + connector + " itself."
		return out
	}
	for i := range grants.Grants {
		g := &grants.Grants[i]
		if g.Connector != connector || g.Scope != *grants.Scope || g.Leader.Machine != grants.Leader.Machine ||
			g.Owner != person || !contains(g.Callers, person) || userconnector.CheckGrant(state, g, now) != nil {
			continue
		}
		out.grants = append(out.grants, g.ID)
		out.key += g.ID + "@" + g.Revision + ";"
		for _, op := range g.Operations {
			if !slices.Contains(out.tools, op) {
				out.tools = append(out.tools, op)
			}
		}
	}
	slices.Sort(out.tools)
	if len(out.tools) == 0 {
		out.why = "The owner has not approved tools of " + connector + " for your sessions through the project leader."
	}
	return out
}

// userConnectorServersFor is the servers for an interactive session's user connectors: one for
// each connector a current grant of this person names, none for a workflow session. taken is the
// names the session already has.
func (d *Daemon) userConnectorServersFor(a *wire.Agent, port int, token string, taken map[string]bool) []sdk.McpServer {
	if a == nil || a.StartedByWorkflow != nil || len(a.ProjectRunReceipts) != 0 {
		return nil
	}
	project, _, _ := d.folderProject(folderPath(a))
	state, pinned := d.heldLock()
	if project == "" || !pinned || state == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(d.ctx, userConnectorGrantsWait)
	defer cancel()
	grants, err := d.userGrants(ctx, project)
	if err != nil || grants.Scope == nil {
		return nil
	}
	var names []string
	for i := range grants.Grants {
		g := &grants.Grants[i]
		if g.Owner == state.Person && contains(g.Callers, state.Person) && !taken[g.Connector] && !slices.Contains(names, g.Connector) {
			names = append(names, g.Connector)
		}
	}
	slices.Sort(names)
	var servers []sdk.McpServer
	d.appMu.Lock()
	grant := d.appTokens[token]
	if grant != nil && grant.userConnectors == nil {
		grant.userConnectors = map[string]*userConnectorTools{}
	}
	for _, name := range names {
		if grant == nil {
			break
		}
		grant.userConnectors[name] = &userConnectorTools{daemon: d, agent: a.ID, project: project, connector: name, unknown: map[string]string{}, stale: ignoresListChanged[a.RuntimeID]}
		servers = append(servers, sdk.McpServer{Http: &sdk.McpServerHttpInline{Name: name, Type: "http",
			Url:     "http://127.0.0.1:" + strconv.Itoa(port) + userConnectorMCPPath + name,
			Headers: []sdk.HttpHeader{{Name: "Authorization", Value: "Bearer " + token}}}})
	}
	if grant != nil {
		// One more server for a connector granted after this session started (#10306).
		if !taken[userConnectorHubName] {
			fixed := map[string]bool{}
			for _, name := range names {
				fixed[name] = true
			}
			grant.userConnectorHub = &userConnectorTools{daemon: d, agent: a.ID, project: project, hub: true, fixed: fixed, stale: ignoresListChanged[a.RuntimeID],
				unknown: map[string]string{}, each: map[string]*userConnectorTools{}}
			servers = append(servers, sdk.McpServer{Http: &sdk.McpServerHttpInline{Name: userConnectorHubName, Type: "http",
				Url:     "http://127.0.0.1:" + strconv.Itoa(port) + userConnectorHubPath,
				Headers: []sdk.HttpHeader{{Name: "Authorization", Value: "Bearer " + token}}}})
		}
	}
	d.appMu.Unlock()
	return servers
}

func (d *Daemon) serveUserConnectorMCP(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, userConnectorMCPPath)
	d.appMu.Lock()
	grant := d.appTokens[bearer(r.Header.Get("Authorization"))]
	var tools *userConnectorTools
	if grant != nil && r.URL.Path == userConnectorHubPath {
		tools = grant.userConnectorHub
	} else if grant != nil && strings.HasPrefix(r.URL.Path, userConnectorMCPPath) {
		tools = grant.userConnectors[name]
	}
	d.appMu.Unlock()
	// 404, not 401, which some clients take as a cue to start signing in.
	if tools == nil {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if r.Method == http.MethodGet && strings.Contains(r.Header.Get("Accept"), "text/event-stream") {
		d.streamUserConnectorChanges(w, r, tools)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "GET, POST")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, appBodyLimit))
	if err != nil {
		w.WriteHeader(http.StatusRequestEntityTooLarge)
		return
	}
	var m message
	if json.Unmarshal(body, &m) != nil {
		writeJSON(w, mcpFailure(nil, CodeParse, "not JSON"), "")
		return
	}
	if m.Method == "" || len(m.ID) == 0 || string(m.ID) == "null" {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	result, rerr := tools.handle(r.Context(), m.Method, m.Params)
	if rerr != nil {
		writeJSON(w, mcpFailure(m.ID, rerr.Code, rerr.Message), "")
		return
	}
	writeJSON(w, map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": result}, "")
}

func (u *userConnectorTools) handle(ctx context.Context, method string, params json.RawMessage) (any, *Error) {
	switch method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(params, &p) // no version, or a bad one, takes ours
		if p.ProtocolVersion == "" {
			p.ProtocolVersion = mcpProtocol
		}
		return map[string]any{"protocolVersion": p.ProtocolVersion, "capabilities": map[string]any{"tools": map[string]any{"listChanged": true}},
			"serverInfo": map[string]any{"name": u.serverName(), "version": "1"}}, nil
	case "ping":
		return map[string]any{}, nil
	case "tools/list":
		return u.list(ctx), nil
	case "tools/call":
		return u.call(ctx, params), nil
	}
	return nil, &Error{Code: CodeMethodNotFound, Message: "method not found: " + method}
}

func (u *userConnectorTools) serverName() string {
	if u.hub {
		return userConnectorHubName
	}
	return u.connector
}

// streamUserConnectorChanges keeps the server's event stream open and sends tools/list_changed
// each time the offer is not what it was, so a client lists the tools again (#10306): a grant
// given, taken back or changed, or the leader away, back or another machine.
func (d *Daemon) streamUserConnectorChanges(w http.ResponseWriter, r *http.Request, u *userConnectorTools) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	flusher, _ := w.(http.Flusher)
	if flusher != nil {
		flusher.Flush()
	}
	last := u.offerDigest(r.Context())
	tick := time.NewTicker(userConnectorWatchEvery)
	defer tick.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-d.ctx.Done():
			return
		case <-tick.C:
		}
		now := u.offerDigest(r.Context())
		if now == last {
			continue
		}
		last = now
		if _, err := io.WriteString(w, "event: message\ndata: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/tools/list_changed\"}\n\n"); err != nil {
			return
		}
		if flusher != nil {
			flusher.Flush()
		}
	}
}

// offerDigest is a string that differs when what the server lists differs.
func (u *userConnectorTools) offerDigest(ctx context.Context) string {
	var b strings.Builder
	if !u.hub {
		o := u.daemon.userConnectorOffered(ctx, u.project, u.connector)
		return strings.Join(o.tools, ",") + "|" + o.why
	}
	names, offers := u.hubOffers(ctx)
	for _, n := range names {
		b.WriteString(n + ":" + strings.Join(offers[n].tools, ",") + "|" + offers[n].why + ";")
	}
	return b.String()
}

// hubOffers is the connectors of this person that have a grant and no server of their own, with
// what each offers now.
func (u *userConnectorTools) hubOffers(ctx context.Context) ([]string, map[string]userConnectorOffer) {
	state, pinned := u.daemon.heldLock()
	me := u.daemon.ownHostID()
	if !pinned || state == nil || me == "" {
		return nil, nil
	}
	grants, err := u.daemon.userGrants(ctx, u.project)
	if err != nil || grants.Scope == nil {
		return nil, nil
	}
	var names []string
	offers := map[string]userConnectorOffer{}
	for i := range grants.Grants {
		g := &grants.Grants[i]
		if g.Owner != state.Person || !contains(g.Callers, state.Person) || u.fixed[g.Connector] || slices.Contains(names, g.Connector) {
			continue
		}
		names = append(names, g.Connector)
		offers[g.Connector] = offeredFromGrants(state, &grants, me, state.Person, g.Connector, time.Now())
	}
	slices.Sort(names)
	return names, offers
}

const userConnectorHubSep = "__"

// hubList lists the tools of the connectors that have no server of their own, as <connector>__<tool>.
func (u *userConnectorTools) hubList(ctx context.Context) map[string]any {
	names, offers := u.hubOffers(ctx)
	tools := []map[string]any{}
	for _, c := range names {
		offer := offers[c]
		schemas := map[string]userConnectorSchema{}
		if len(offer.tools) > 0 {
			schemas = u.child(c).schemas(ctx, &offer)
		}
		for _, name := range offer.tools {
			tools = append(tools, userConnectorToolEntry(c+userConnectorHubSep+name, name, c, schemas))
		}
	}
	if u.stale {
		tools = append(tools, u.statusTool(""))
	}
	return map[string]any{"tools": tools}
}

// statusTool is the tool that says why nothing is offered and, for a runtime that does not list
// again, that a new approval needs a new session.
func (u *userConnectorTools) statusTool(why string) map[string]any {
	text := "Not available now. " + why
	if why == "" {
		text = "Connectors approved after this session started are not listed here."
	}
	if u.stale {
		text += " " + userConnectorStaleNote
	}
	return map[string]any{"name": userConnectorStatusTool, "inputSchema": map[string]any{"type": "object"}, "description": text}
}

// child is the call state of one connector of the hub.
func (u *userConnectorTools) child(connector string) *userConnectorTools {
	u.mu.Lock()
	defer u.mu.Unlock()
	child := u.each[connector]
	if child == nil {
		child = &userConnectorTools{daemon: u.daemon, agent: u.agent, project: u.project, connector: connector, unknown: map[string]string{}}
		u.each[connector] = child
	}
	return child
}

// userConnectorToolEntry is one tool of tools/list: the leader's description and schema when it
// gave them, else a permissive schema.
func userConnectorToolEntry(listed, name, connector string, schemas map[string]userConnectorSchema) map[string]any {
	sc, ok := schemas[name]
	if !ok {
		sc = userConnectorSchema{description: "The " + name + " tool of the owner's " + connector + " connector, run for you by the project leader machine with the owner's approval. Give the arguments the connector's own tool takes.",
			input: json.RawMessage(`{"type":"object","additionalProperties":true}`)}
	}
	tool := map[string]any{"name": listed, "inputSchema": sc.input, "description": sc.description}
	if sc.title != "" {
		tool["title"] = sc.title
	}
	return tool
}

// hubCall sends a call of <connector>__<tool> as that connector's own server would.
func (u *userConnectorTools) hubCall(ctx context.Context, params json.RawMessage) map[string]any {
	var p struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	_ = json.Unmarshal(params, &p)
	connector, tool, ok := strings.Cut(p.Name, userConnectorHubSep)
	if !ok || connector == "" || u.fixed[connector] {
		return toolReply("No tool is called "+p.Name+" here.", true)
	}
	child := u.child(connector)
	inner, _ := json.Marshal(map[string]any{"name": tool, "arguments": p.Arguments})
	return child.call(ctx, inner)
}

// list is the tools a current grant names, each with the description and input schema its own
// server gave the leader (#10305). A tool whose schema the leader did not give lists with a
// permissive one, so a leader that is slow or old costs the detail and not the tool. With no
// tool, it lists one status tool that says why.
func (u *userConnectorTools) list(ctx context.Context) map[string]any {
	if u.hub {
		return u.hubList(ctx)
	}
	offer := u.daemon.userConnectorOffered(ctx, u.project, u.connector)
	schemas := map[string]userConnectorSchema{}
	if len(offer.tools) > 0 {
		schemas = u.schemas(ctx, &offer)
	}
	tools := []map[string]any{}
	for _, name := range offer.tools {
		tools = append(tools, userConnectorToolEntry(name, name, u.connector, schemas))
	}
	if len(tools) == 0 {
		tools = append(tools, u.statusTool(offer.why))
	} else if u.stale {
		tools = append(tools, u.statusTool(""))
	}
	return map[string]any{"tools": tools}
}

const userConnectorStatusTool = "status"

const (
	// userConnectorListLife is how long a read tool list serves tools/list. The key holds the grants
	// and revisions, so a changed approval reads again at once.
	userConnectorListLife = 2 * time.Minute
	// userConnectorListWait bounds the leader's answer to a list call, so tools/list stays quick.
	userConnectorListWait = 10 * time.Second
	// The most a tool's description, title and schema keep. The text came from a server that the
	// owner runs, but it reaches a model, so it is bounded.
	userConnectorDescriptionMost = 2000
	userConnectorSchemaMost      = 64 << 10
)

// userConnectorSchema is what the leader's server said of one tool.
type userConnectorSchema struct {
	title, description string
	input              json.RawMessage
}

// userConnectorListed is a read tool list and what it was read for.
type userConnectorListed struct {
	key   string
	at    time.Time
	tools map[string]userConnectorSchema
}

// schemas reads the tools of the grants that the offer rests on from the leader, once for each
// grant, and keeps them for userConnectorListLife. It gives what it could read.
func (u *userConnectorTools) schemas(ctx context.Context, offer *userConnectorOffer) map[string]userConnectorSchema {
	key := offer.key
	u.mu.Lock()
	if u.listed.key == key && time.Since(u.listed.at) < userConnectorListLife {
		got := u.listed.tools
		u.mu.Unlock()
		return got
	}
	u.mu.Unlock()
	got := map[string]userConnectorSchema{}
	for _, id := range offer.grants {
		work, cancel := context.WithTimeout(ctx, userConnectorListWait)
		out, err := u.daemon.sealedUserCall(work, offer.scope, u.connector, string(u.agent), userCallWhat{list: true, grant: id}, nil)
		cancel()
		if err != nil || out.Status != wire.UserConnectorStatusOk || out.Result == nil {
			continue
		}
		for name, sc := range readUserConnectorSchemas(out.Result.Content, offer.tools) {
			got[name] = sc
		}
	}
	u.mu.Lock()
	u.listed = userConnectorListed{key: key, at: time.Now(), tools: got}
	u.mu.Unlock()
	return got
}

// readUserConnectorSchemas takes the tools of a leader's list that the offer names, with a
// description and an input schema that are objects of a bounded size. A tool it cannot read is left out.
func readUserConnectorSchemas(content json.RawMessage, offered []string) map[string]userConnectorSchema {
	var list struct {
		Tools []struct {
			Name        string          `json:"name"`
			Title       string          `json:"title"`
			Description string          `json:"description"`
			InputSchema json.RawMessage `json:"inputSchema"`
		} `json:"tools"`
	}
	out := map[string]userConnectorSchema{}
	if json.Unmarshal(content, &list) != nil {
		return out
	}
	for _, t := range list.Tools {
		var shape map[string]json.RawMessage
		if !slices.Contains(offered, t.Name) || len(t.InputSchema) > userConnectorSchemaMost || json.Unmarshal(t.InputSchema, &shape) != nil || shape == nil {
			continue
		}
		out[t.Name] = userConnectorSchema{title: clipRunes(t.Title, 200), description: clipRunes(t.Description, userConnectorDescriptionMost), input: t.InputSchema}
	}
	return out
}

func clipRunes(s string, most int) string {
	if r := []rune(s); len(r) > most {
		return string(r[:most])
	}
	return s
}

func (u *userConnectorTools) call(ctx context.Context, params json.RawMessage) map[string]any {
	if u.hub {
		return u.hubCall(ctx, params)
	}
	var p struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	_ = json.Unmarshal(params, &p) // bad params leave no name, which no tool has
	offer := u.daemon.userConnectorOffered(ctx, u.project, u.connector)
	if !slices.Contains(offer.tools, p.Name) {
		why := offer.why
		if why == "" {
			why = "The owner's approval does not name the tool " + p.Name + "."
		}
		return toolReply(why, true)
	}
	if len(p.Arguments) == 0 || string(p.Arguments) == "null" {
		p.Arguments = json.RawMessage(`{}`)
	}
	digest := sha256.Sum256([]byte(p.Name + "\x00" + string(p.Arguments)))
	key := hex.EncodeToString(digest[:])
	u.mu.Lock()
	earlier := u.unknown[key]
	u.mu.Unlock()
	if earlier != "" {
		return toolReply("This call already went as "+earlier+" and has no answer, so it may have made a change. It is not sent again. Check the result at the source first.", true)
	}
	out, err := u.daemon.callUserConnector(ctx, offer.scope, u.connector, string(u.agent), p.Name, p.Arguments, nil)
	if err != nil {
		return toolReply("The call did not go: "+err.Error(), true)
	}
	switch out.Status {
	case wire.UserConnectorStatusOk:
		return userConnectorResult(out)
	case wire.UserConnectorStatusUnknown:
		u.mu.Lock()
		if len(u.unknown) >= userConnectorUnknownMost {
			clear(u.unknown)
		}
		u.unknown[key] = out.Request
		u.mu.Unlock()
		return toolReply(out.Message+" (call "+out.Request+")", true)
	case wire.UserConnectorStatusUnavailable:
		// Nothing started: the leader or the approval refused, and the message says why.
	}
	msg := out.Message
	if msg == "" {
		msg = "The project leader could not run the call."
	}
	return toolReply(msg, true)
}

// userConnectorResult is the leader's tool result as the session's own: the tool's content and
// error mark as they came, or its text when it did not answer in MCP's shape.
func userConnectorResult(out *UserCallOutcome) map[string]any {
	if out.Result == nil {
		return toolReply("The tool returned nothing.", false)
	}
	var shaped map[string]any
	if json.Unmarshal(out.Result.Content, &shaped) == nil && shaped["content"] != nil {
		return shaped
	}
	return toolReply(string(out.Result.Content), false)
}
