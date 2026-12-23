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
	// userConnectorUnknownMost is how many unknown calls a session's server keeps.
	userConnectorUnknownMost = 64
	// userConnectorGrantsWait bounds the read of the grants when a session starts.
	userConnectorGrantsWait = 3 * time.Second
)

// userConnectorServer is one connector's server for one session.
type userConnectorTools struct {
	daemon    *Daemon
	agent     wire.UUID
	project   string
	connector string

	mu      sync.Mutex
	unknown map[string]string // digest of tool and arguments → the call ID that has no answer
}

// userConnectorOffer is what the grants allow this session of this person now.
type userConnectorOffer struct {
	scope wire.ProjectDeliveryScope
	tools []string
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
		grant.userConnectors[name] = &userConnectorTools{daemon: d, agent: a.ID, project: project, connector: name, unknown: map[string]string{}}
		servers = append(servers, sdk.McpServer{Http: &sdk.McpServerHttpInline{Name: name, Type: "http",
			Url:     "http://127.0.0.1:" + strconv.Itoa(port) + userConnectorMCPPath + name,
			Headers: []sdk.HttpHeader{{Name: "Authorization", Value: "Bearer " + token}}}})
	}
	d.appMu.Unlock()
	return servers
}

func (d *Daemon) serveUserConnectorMCP(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, userConnectorMCPPath)
	d.appMu.Lock()
	grant := d.appTokens[bearer(r.Header.Get("Authorization"))]
	var tools *userConnectorTools
	if grant != nil {
		tools = grant.userConnectors[name]
	}
	d.appMu.Unlock()
	// 404, not 401, which some clients take as a cue to start signing in.
	if tools == nil {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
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
		return map[string]any{"protocolVersion": p.ProtocolVersion, "capabilities": map[string]any{"tools": map[string]any{"listChanged": false}},
			"serverInfo": map[string]any{"name": u.connector, "version": "1"}}, nil
	case "ping":
		return map[string]any{}, nil
	case "tools/list":
		return u.list(ctx), nil
	case "tools/call":
		return u.call(ctx, params), nil
	}
	return nil, &Error{Code: CodeMethodNotFound, Message: "method not found: " + method}
}

// list is the tools a current grant names. With none, it lists one status tool that says why.
func (u *userConnectorTools) list(ctx context.Context) map[string]any {
	offer := u.daemon.userConnectorOffered(ctx, u.project, u.connector)
	schema := map[string]any{"type": "object", "additionalProperties": true}
	tools := []map[string]any{}
	for _, name := range offer.tools {
		tools = append(tools, map[string]any{"name": name, "inputSchema": schema,
			"description": "The " + name + " tool of the owner's " + u.connector + " connector, run for you by the project leader machine with the owner's approval. Give the arguments the connector's own tool takes."})
	}
	if len(tools) == 0 {
		tools = append(tools, map[string]any{"name": userConnectorStatusTool, "inputSchema": map[string]any{"type": "object"},
			"description": "Not available now. " + offer.why})
	}
	return map[string]any{"tools": tools}
}

const userConnectorStatusTool = "status"

func (u *userConnectorTools) call(ctx context.Context, params json.RawMessage) map[string]any {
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
