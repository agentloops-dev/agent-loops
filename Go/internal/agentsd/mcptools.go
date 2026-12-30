package agentsd

import (
	"context"
	"encoding/json"
	"log"
	"path/filepath"
	"slices"
	"sort"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/acp"
	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/agentsettings"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Allow, Ask or Off for each tool of a connector (#4099). The levels are the connectorTools
// setting (agentsettings.go): yours for a connector of yours, and the folder's
// .agents/folder.json for one of the folder's. A folder's level comes before yours
// (agentsettings.ToolLevel). A connector's tools are what its last health check's
// tools/list gave (mcphealth.go), with whether each writes from its annotations.
//
// What enforces them: an Off tool is in the runtime's own deny list where it has one
// (Claude's disallowedTools, Copilot's --deny-tool, OpenCode's tools), and a permission
// request for a tool is answered by its level before any card (Permission): Allow allows
// it, Off refuses it with where the level comes from named in the chat, and Ask shows the
// card.

// toolSettings is the settings for a destination's connectors: yours, and the folder's for
// a folder. The edited one is the one a person changes there.
func (d *Daemon) toolSettings(folder string) (pair agentsettings.Pair, edited *wire.AgentSettings) {
	yours := d.yourSettings()
	pair.Yours = &yours
	if folder == "" {
		return pair, pair.Yours
	}
	f := d.folderSettings(folder)
	pair.Folder = &f
	return pair, pair.Folder
}

// checkedTools is a connector's tools as its last answered check found them, and the
// failure of its last check when it did not answer.
func (d *Daemon) checkedTools(folder *string, name string) ([]mcpToolInfo, string, bool) {
	d.healthMu.Lock()
	defer d.healthMu.Unlock()
	r, ok := d.results[healthID(folder, name)]
	if !ok {
		return nil, "", false
	}
	if r.check != wire.MCPCheckStateAnswered {
		return nil, r.err, false
	}
	return r.tools, "", true
}

func destinationFolder(dest wire.SkillDestination) string {
	if dest.Kind == wire.SkillDestinationKindFolder && dest.Folder != nil {
		return filepath.Clean(*dest.Folder)
	}
	return ""
}

// mcpTools is mcp/tools: a connector's tools with their levels, as the destination's layer
// sees them.
func (d *Daemon) mcpTools(dest wire.SkillDestination, name string) (wire.MCPToolsAnswer, error) {
	if err := d.requireMCPFolder(dest); err != nil {
		return wire.MCPToolsAnswer{}, mcpRefusal(err)
	}
	folder := destinationFolder(dest)
	pair, edited := d.toolSettings(folder)
	answer := wire.MCPToolsAnswer{Name: name, Tools: []wire.MCPToolRow{}}
	if rule, ok := edited.ConnectorTools[name]; ok && rule.Writes != nil {
		w := *rule.Writes
		answer.Writes = &w
	}
	var at *string
	if folder != "" {
		at = &folder
	}
	tools, failure, ok := d.checkedTools(at, name)
	if !ok {
		problem := "Its tools show once a check of it has answered."
		if failure != "" {
			problem = "Its tools show once it answers a check. " + failure
		}
		answer.Problem = &problem
		return answer, nil
	}
	for _, t := range tools {
		level, _ := agentsettings.ToolLevel(pair, name, t.name, t.writes)
		row := wire.MCPToolRow{Name: t.name, Writes: t.writes, Level: level}
		if t.title != "" && t.title != t.name {
			title := t.title
			row.Title = &title
		}
		if rule, ok := edited.ConnectorTools[name]; ok {
			if v, ok := rule.Tools[t.name]; ok {
				row.Own = &v
			}
		}
		answer.Tools = append(answer.Tools, row)
	}
	return answer, nil
}

// withToolLevel is settings with one level set, or cleared when level is nil: a tool's own,
// or the writes switch when tool is nil. A connector left with nothing set is taken out.
func withToolLevel(rules wire.AgentSettings, name string, tool *string, level *wire.ConnectorToolLevel) wire.AgentSettings { //nolint:gocritic // hugeParam: the body changes its own copy
	all := map[string]wire.ConnectorToolRule{}
	for k, v := range rules.ConnectorTools {
		all[k] = v
	}
	rule := all[name]
	if tool == nil {
		rule.Writes = level
	} else {
		tools := map[string]wire.ConnectorToolLevel{}
		for k, v := range rule.Tools {
			tools[k] = v
		}
		if level == nil {
			delete(tools, *tool)
		} else {
			tools[*tool] = *level
		}
		rule.Tools = tools
		if len(tools) == 0 {
			rule.Tools = nil
		}
	}
	if rule.Writes == nil && len(rule.Tools) == 0 {
		delete(all, name)
	} else {
		all[name] = rule
	}
	rules.ConnectorTools = all
	if len(all) == 0 {
		rules.ConnectorTools = nil
	}
	return rules
}

// mcpSetToolLevel is mcp/setToolLevel: the level written to the destination's settings, by
// the person's own clients only (an agent never loosens its own tools).
func (d *Daemon) mcpSetToolLevel(c *Client, r wire.MCPSetToolLevelRequest) (wire.MCPToolsAnswer, error) {
	if err := settingsCallerRefusal(c); err != nil {
		return wire.MCPToolsAnswer{}, err
	}
	if err := d.requireMCPFolder(r.Destination); err != nil {
		return wire.MCPToolsAnswer{}, mcpRefusal(err)
	}
	if r.Name == "" || (r.Tool != nil && *r.Tool == "") {
		return wire.MCPToolsAnswer{}, Invalid("a connector and a tool need a name")
	}
	if folder := destinationFolder(r.Destination); folder != "" {
		next := withToolLevel(d.folderSettings(folder), r.Name, r.Tool, r.Level)
		if err := d.setFolderSettings(&wire.SetFolderAgentSettingsRequest{Folder: store.FolderURL(folder), Settings: next}); err != nil {
			return wire.MCPToolsAnswer{}, err
		}
	} else if err := d.saveYourSettings(withToolLevel(cloneSettings(d.yourSettings()), r.Name, r.Tool, r.Level)); err != nil {
		return wire.MCPToolsAnswer{}, err
	}
	return d.mcpTools(r.Destination, r.Name)
}

func (d *Daemon) registerMCPTools() {
	On(d, wire.CallMCPTools, func(_ context.Context, _ *Client, r wire.MCPToolsRequest) (wire.MCPToolsAnswer, error) {
		return d.mcpTools(r.Destination, r.Name)
	})
	On(d, wire.CallMCPSetToolLevel, func(_ context.Context, c *Client, r wire.MCPSetToolLevelRequest) (wire.MCPToolsAnswer, error) {
		return d.mcpSetToolLevel(c, r)
	})
}

// MARK: a session's tools

// sessionTool is one tool of a connector a session is given, with its level.
type sessionTool struct {
	server, tool string
	level        wire.ConnectorToolLevel
	from         agentsettings.From
}

// sessionToolLevels is every tool a session in folder is given that the rule or its
// default sets, by connector: each checked tool with its level, and each tool the settings
// name that no check has seen yet (a tool not checked counts as one that writes).
func (d *Daemon) sessionToolLevels(folder string, agent wire.UUID) []sessionTool {
	pair, _ := d.toolSettings(folder)
	var out []sessionTool
	list := d.sessionEntries(folder, agent)
	for j := range list {
		e := &list[j]
		tools, _, _ := d.checkedTools(e.folder, e.name)
		seen := map[string]bool{}
		for _, t := range tools {
			seen[t.name] = true
			level, from := agentsettings.ToolLevel(pair, e.name, t.name, t.writes)
			out = append(out, sessionTool{server: e.name, tool: t.name, level: level, from: from})
		}
		var named []string
		for _, s := range []*wire.AgentSettings{pair.Folder, pair.Yours} {
			if s == nil {
				continue
			}
			for t := range s.ConnectorTools[e.name].Tools {
				if !seen[t] {
					seen[t] = true
					named = append(named, t)
				}
			}
		}
		sort.Strings(named)
		for _, t := range named {
			level, from := agentsettings.ToolLevel(pair, e.name, t, true)
			out = append(out, sessionTool{server: e.name, tool: t, level: level, from: from})
		}
	}
	return out
}

// offTools is the tools a session may never use, as server and tool.
func (d *Daemon) offTools(a *wire.Agent) [][2]string {
	var out [][2]string
	for _, t := range d.sessionToolLevels(folderPath(a), a.ID) {
		if t.level == wire.ConnectorToolLevelOff {
			out = append(out, [2]string{t.server, t.tool})
		}
	}
	return out
}

// withToolLevels gives the runtime its Off tools in its own form, where it has one: Claude's
// disallowedTools on session/new (mcp__<server>__<tool>), Copilot's --deny-tool
// (<server>(<tool>)) and OpenCode's tools switched off in its configuration
// (<server>_<tool>). The others are refused when they ask (Permission).
func withToolLevels(l acp.Launch, meta map[string]any, runtimeID string, off [][2]string) (acp.Launch, map[string]any) { //nolint:gocritic // hugeParam: the body changes its own copy
	if len(off) == 0 {
		return l, meta
	}
	switch runtimeID {
	case "claude":
		code, _ := meta["claudeCode"].(map[string]any)
		options, _ := code["options"].(map[string]any)
		var denied []string
		if v, ok := options["disallowedTools"].([]string); ok {
			denied = slices.Clone(v)
		}
		for _, t := range off {
			denied = append(denied, "mcp__"+t[0]+"__"+t[1])
		}
		meta = mergeMeta(meta, map[string]any{"claudeCode": map[string]any{"options": map[string]any{"disallowedTools": denied}}})
	case "copilot":
		args := slices.Clone(l.Args)
		for _, t := range off {
			args = append(args, "--deny-tool", t[0]+"("+t[1]+")")
		}
		l.Args = args
	case "opencode":
		const key = "OPENCODE_CONFIG_CONTENT"
		config := map[string]any{}
		for _, kv := range l.Env {
			if v, ok := cutEnv(kv, key); ok {
				if err := json.Unmarshal([]byte(v), &config); err != nil {
					log.Printf("tool levels: %s is not JSON: %v", key, err)
					return l, meta
				}
			}
		}
		tools, _ := config["tools"].(map[string]any)
		merged := map[string]any{}
		for k, v := range tools {
			merged[k] = v
		}
		for _, t := range off {
			merged[t[0]+"_"+t[1]] = false
		}
		config["tools"] = merged
		b, _ := json.Marshal(config)
		l.Env = append(without(l.Env, key), key+"="+string(b))
	}
	return l, meta
}

func cutEnv(kv, key string) (string, bool) {
	if len(kv) > len(key) && kv[:len(key)] == key && kv[len(key)] == '=' {
		return kv[len(key)+1:], true
	}
	return "", false
}

// toolLevelAnswer is a permission request answered by its tool's level: the option to
// choose and true for Allow and Off, false for Ask (or a call to no connector's tool).
func (l *live) toolLevelAnswer(req wire.PermissionRequest) (string, bool) { //nolint:gocritic // hugeParam: the body takes the address of its own copy
	d := l.d
	a := d.Store.Agent(l.id)
	if a == nil {
		return "", false
	}
	tools := d.sessionToolLevels(folderPath(a), l.id)
	if len(tools) == 0 {
		return "", false
	}
	var servers []string
	for _, t := range tools {
		if !slices.Contains(servers, t.server) {
			servers = append(servers, t.server)
		}
	}
	var hit *sessionTool
	for _, c := range shapeCandidates(&req.ToolCall, servers) {
		for i := range tools {
			if tools[i].server == c.server && tools[i].tool == c.tool {
				hit = &tools[i]
				break
			}
		}
		if hit != nil {
			break
		}
	}
	if hit == nil {
		return "", false
	}
	pick := func(kinds ...wire.PermissionOptionKind) string {
		for _, kind := range kinds {
			for _, o := range req.Options {
				if o.Kind == kind {
					return o.OptionID
				}
			}
		}
		return ""
	}
	switch hit.level {
	case wire.ConnectorToolLevelAllow:
		if option := pick(wire.PermissionOptionKindAllowOnce, wire.PermissionOptionKindAllowAlways); option != "" {
			return option, true
		}
	case wire.ConnectorToolLevelOff:
		option := pick(wire.PermissionOptionKindRejectOnce, wire.PermissionOptionKindRejectAlways)
		d.record(l.id, runtimeNote(toolOffWords(hit.server, hit.tool, hit.from)))
		return option, true
	case wire.ConnectorToolLevelAsk:
		// Nothing to do for these.
	}
	return "", false
}

// toolOffWords says which tool is off and where to change it.
func toolOffWords(server, tool string, from agentsettings.From) string {
	where := "Connectors in Settings"
	if from == agentsettings.FromFolder {
		where = "the folder's Connectors"
	}
	return "The tool " + tool + " of " + server + " is Off. Change it in " + where + "."
}
