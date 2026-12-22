package agentsd

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/mcpcatalog"
	"github.com/agentloops-dev/agent-loops/Go/internal/betterstackmcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/projectforgeevents"
	"github.com/agentloops-dev/agent-loops/Go/internal/sentrymcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/slackmcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/whatsappmcp"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

const projectMCPApprovalPrefix = "project-connector:"

type projectMCPUse struct {
	project    string
	name       string
	kind       string
	digest     string
	revision   int64
	topic      wire.VerifiedEventTopicId
	space      string
	credential string
}

func (d *Daemon) projectMCPAllowed(use *projectMCPUse) bool {
	if !d.controlHas(wire.CapProjectsConnectors1) {
		return false
	}
	d.projectToolsMu.Lock()
	entries := d.projectToolsLocked()[use.project].Connectors
	d.projectToolsMu.Unlock()
	for i := range entries {
		entry := &entries[i]
		if entry.Name != use.name || projectMCPDigest(use.project, entry) != use.digest {
			continue
		}
		d.mcpMu.Lock()
		approved, _, _ := d.mcpApprovalsLocked()
		denied := d.mcpDeniedLocked()
		d.mcpMu.Unlock()
		key := projectMCPApprovalKey(use.project, use.name)
		return approved[key] == use.digest && denied[key] != use.digest
	}
	return false
}

func projectMCPApprovalKey(project, name string) string {
	return projectMCPApprovalPrefix + project + "|" + name
}

func projectMCPDigest(project string, connector *wire.ProjectConnector) string {
	return entryDigest(mustRaw(struct {
		Project string                 `json:"project"`
		Entry   *wire.ProjectConnector `json:"entry"`
	}{project, connector}))
}

func (d *Daemon) currentProjectMCP(project string) ([]wire.ProjectConnector, error) {
	ask := d.askControl.Load()
	if ask == nil || !d.controlHas(wire.CapProjectsConnectors1) {
		return nil, errors.New("the project connector configuration is unavailable")
	}
	ctx, cancel := context.WithTimeout(d.ctx, 5*time.Second)
	defer cancel()
	raw, err := (*ask)(ctx, wire.CallProjectsConnectors.Name, wire.ProjectScope{Project: &project})
	if err != nil {
		return nil, err
	}
	var answer wire.ProjectConnectors
	err = json.Unmarshal(raw, &answer)
	return answer.Connectors, err
}

func (d *Daemon) projectMCPEntries(folder string, secrets map[string]string, flagged func(string) bool) (entries []sessionEntry, names map[string]bool) {
	project, tools, _ := d.folderProject(folder)
	names = map[string]bool{}
	for i := range tools.Connectors {
		names[tools.Connectors[i].Name] = true
	}
	if len(names) == 0 {
		return nil, names
	}
	connectors, err := d.currentProjectMCP(project)
	if err != nil {
		return nil, names
	}
	d.mcpMu.Lock()
	approved, _, _ := d.mcpApprovalsLocked()
	denied := d.mcpDeniedLocked()
	d.mcpMu.Unlock()
	for i := range connectors {
		entry := &connectors[i]
		names[entry.Name] = true
		key, digest := projectMCPApprovalKey(project, entry.Name), projectMCPDigest(project, entry)
		if approved[key] != digest || denied[key] == digest {
			continue
		}
		ready, missing := projectConnectorMCP(entry, secrets, flagged)
		if len(missing) == 0 && ready.server.Stdio != nil {
			use := &projectMCPUse{project: project, name: entry.Name, kind: string(entry.Definition.Kind),
				digest: digest, revision: entry.Revision, credential: entry.Definition.UserSecret}
			if entry.TopicId != nil {
				use.topic = *entry.TopicId
			}
			if entry.Definition.Kind == "googlechat" || projectEventsOnly(use) {
				use.space = entry.Definition.Endpoint
			}
			if entry.Definition.Kind == "slack" {
				channel, _ := slackmcp.ParseProjectEndpoint(entry.Definition.Endpoint)
				use.space = channel.Channel
			}
			if entry.Definition.Kind == "whatsapp" {
				_, use.space, _ = whatsappmcp.ParseProjectEndpoint(entry.Definition.Endpoint)
			}
			entries = append(entries, sessionEntry{mcpEntry: ready, folder: &folder, cwd: folder, project: use})
		}
	}
	return entries, names
}

func projectEventsOnly(use *projectMCPUse) bool {
	_, forge := projectforgeevents.For(use.kind)
	return use.kind == "sentry" || use.kind == "betterstack" || forge
}

func projectConnectorActionIdentity(agent *wire.Agent, project string) (wire.ConnectorActionUse, error) {
	caller := wire.ConnectorActionUse{Kind: "session", ID: string(agent.ID)}
	for id, scope := range agent.ProjectRunReceipts {
		if scope.ProjectId != project {
			continue
		}
		if caller.Run != nil {
			return caller, errors.New("this session has more than one project run for the connector action")
		}
		caller.Kind, caller.Run = "workflow", new(id)
	}
	if agent.StartedByWorkflow != nil && caller.Run == nil {
		return caller, errors.New("this workflow has no project run grant")
	}
	return caller, nil
}

func projectConnectorMCP(entry *wire.ProjectConnector, secrets map[string]string, flagged func(string) bool) (mcpEntry, []string) {
	settings := entry.Definition
	var command string
	var values []sdk.EnvVariable
	var names map[string]string
	switch settings.Kind {
	case "email":
		command = "email-mcp"
		values = []sdk.EnvVariable{{Name: "EMAIL_IMAP_URL", Value: settings.Endpoint}}
		names = map[string]string{"EMAIL_USER": settings.UserSecret, "EMAIL_PASSWORD": settings.PasswordSecret}
	case "googlechat":
		command = "googlechat-mcp"
		values = []sdk.EnvVariable{
			{Name: "GOOGLE_CHAT_PROJECT_SPACE", Value: settings.Endpoint},
			{Name: "GOOGLE_CHAT_SUBSCRIPTION", Value: deref(settings.Subscription)},
		}
		names = map[string]string{"GOOGLE_CHAT_CREDENTIALS": settings.UserSecret}
	case "slack":
		if _, ok := slackmcp.ParseProjectEndpoint(settings.Endpoint); !ok {
			return mcpEntry{}, nil
		}
		command = "slack-mcp"
		values = []sdk.EnvVariable{{Name: "SLACK_PROJECT_ENDPOINT", Value: settings.Endpoint}}
		names = map[string]string{"SLACK_BOT_TOKEN": settings.UserSecret}
	case "sentry":
		organisation, _, ok := sentrymcp.ParseProjectEndpoint(settings.Endpoint)
		if !ok {
			return mcpEntry{}, nil
		}
		command = "sentry-mcp"
		values = []sdk.EnvVariable{{Name: "SENTRY_ORG", Value: organisation}}
		names = map[string]string{"SENTRY_AUTH_TOKEN": settings.UserSecret}
	case "betterstack":
		team, _, ok := betterstackmcp.ParseProjectEndpoint(settings.Endpoint)
		if !ok {
			return mcpEntry{}, nil
		}
		command = "betterstack-mcp"
		values = []sdk.EnvVariable{{Name: "BETTERSTACK_TEAM", Value: team}}
		names = map[string]string{"BETTERSTACK_API_TOKEN": settings.UserSecret}
	case "whatsapp":
		_, number, ok := whatsappmcp.ParseProjectEndpoint(settings.Endpoint)
		if !ok || number != secrets["WHATSAPP_PHONE_NUMBER_ID"] {
			return mcpEntry{}, []string{"WHATSAPP_PHONE_NUMBER_ID"}
		}
		command = "whatsapp-mcp"
		values = []sdk.EnvVariable{{Name: "WHATSAPP_PROJECT_ENDPOINT", Value: settings.Endpoint},
			{Name: "WHATSAPP_STORE_DIR", Value: whatsappmcp.DefaultStoreDir(func(name string) string { return secrets[name] })}}
		names = map[string]string{"WHATSAPP_TOKEN": settings.UserSecret}
	default:
		provider, ok := projectforgeevents.For(string(settings.Kind))
		if !ok || !provider.ValidScope(settings.Endpoint) || !provider.ValidSite(deref(settings.Server)) {
			return mcpEntry{}, nil
		}
		command = provider.Kind + "-mcp"
		names = map[string]string{provider.AuthEnv: settings.UserSecret}
		if provider.SiteEnv != "" && deref(settings.Server) != "" {
			values = []sdk.EnvVariable{{Name: provider.SiteEnv, Value: *settings.Server}}
		}
		if provider.IdentityEnv != "" && deref(settings.IdentitySecret) != "" {
			names[provider.IdentityEnv] = *settings.IdentitySecret
		}
		switch provider.Kind {
		case "azureboards":
			values = append(values, sdk.EnvVariable{Name: "AZURE_BOARDS_PROJECT", Value: settings.Endpoint})
		case "linear":
			workspace, _, _ := strings.Cut(settings.Endpoint, "/")
			values = append(values, sdk.EnvVariable{Name: "LINEAR_PROJECT_WORKSPACE", Value: workspace})
		}
	}
	raw := make(map[string]string, len(names))
	var missing []string
	for env, name := range names {
		if strings.TrimSpace(secrets[name]) == "" || (flagged != nil && flagged(name)) {
			missing = append(missing, name)
		} else {
			values = append(values, sdk.EnvVariable{Name: env, Value: secrets[name]})
			raw[env] = "${" + name + "}"
		}
	}
	if len(missing) > 0 {
		slices.Sort(missing)
		return mcpEntry{}, missing
	}
	slices.SortFunc(values, func(a, b sdk.EnvVariable) int { return strings.Compare(a.Name, b.Name) })
	return mcpEntry{name: entry.Name, hosted: true, kind: wire.MCPTransportNameStdio,
		raw: mustRaw(raw),
		server: sdk.McpServer{Stdio: &sdk.McpServerStdio{
			Name: entry.Name, Command: command, Args: []string{}, Env: values,
		}},
	}, nil
}

func (d *Daemon) projectConnectorHealth(folder string) []wire.ProjectConnectorHealth {
	project, tools, _ := d.folderProject(folder)
	if len(tools.Connectors) == 0 {
		return nil
	}
	live := d.controlHas(wire.CapProjectsConnectors1)
	secrets := d.secrets()
	d.mcpMu.Lock()
	approved, _, _ := d.mcpApprovalsLocked()
	denied := d.mcpDeniedLocked()
	d.mcpMu.Unlock()
	out := make([]wire.ProjectConnectorHealth, 0, len(tools.Connectors))
	for i := range tools.Connectors {
		entry := &tools.Connectors[i]
		health := wire.ProjectConnectorHealth{Name: entry.Name}
		key, digest := projectMCPApprovalKey(project, entry.Name), projectMCPDigest(project, entry)
		switch {
		case !live:
			health.State = "offline"
		case denied[key] == digest:
			health.State = "denied"
		case approved[key] != digest:
			health.State = "waiting"
		case entry.Definition.Kind == "github":
			if _, err := d.projectGitHubCredential(); err != nil {
				health.State = "offline"
			} else {
				health.State = "ready"
			}
		default:
			server, missing := projectConnectorMCP(entry, secrets, nil)
			if len(missing) > 0 {
				health.State, health.MissingSecrets = "missingSecret", missing
			} else if server.server.Stdio == nil {
				health.State = "offline"
			} else {
				health.State = "ready"
			}
		}
		out = append(out, health)
	}
	return out
}

func (d *Daemon) projectConnectorApprovals(folder string) []wire.Approval {
	project, tools, _ := d.folderProject(folder)
	if len(tools.Connectors) == 0 {
		return nil
	}
	d.mcpMu.Lock()
	approved, _, _ := d.mcpApprovalsLocked()
	denied := d.mcpDeniedLocked()
	d.mcpMu.Unlock()
	var out []wire.Approval
	for i := range tools.Connectors {
		entry := &tools.Connectors[i]
		key, digest := projectMCPApprovalKey(project, entry.Name), projectMCPDigest(project, entry)
		if approved[key] == digest || denied[key] == digest {
			continue
		}
		out = append(out, wire.Approval{Kind: wire.ApprovalKindMcpServer, Key: projectMCPApprovalPrefix + entry.Name,
			Title: entry.Name, Digest: &digest, Line: "Project connector approval",
			Actions: []wire.ApprovalAction{wire.ApprovalActionApprove, wire.ApprovalActionDeny}})
	}
	return out
}

func (d *Daemon) findProjectConnector(folder, name string) (string, *wire.ProjectConnector, error) {
	project, _, _ := d.folderProject(folder)
	if project == "" {
		return "", nil, Invalid("This folder has no project.")
	}
	entries, err := d.currentProjectMCP(project)
	if err != nil {
		return "", nil, err
	}
	index := slices.IndexFunc(entries, func(entry wire.ProjectConnector) bool { return entry.Name == name })
	if index < 0 {
		return "", nil, Invalid("This project no longer has that connector.")
	}
	return project, &entries[index], nil
}

func (d *Daemon) readProjectConnectorApproval(folder, name string) (wire.GuardedChangeReading, error) {
	project, entry, err := d.findProjectConnector(folder, name)
	if err != nil {
		return wire.GuardedChangeReading{}, err
	}
	reading := entryReading("Project "+project, &mcpEntry{raw: mustRaw(entry)})
	reading.Digest = new(projectMCPDigest(project, entry))
	return reading, nil
}

func (d *Daemon) answerProjectConnector(folder, name, digest string, approve bool) (wire.FolderSummary, error) {
	project, entry, err := d.findProjectConnector(folder, name)
	if err != nil {
		return wire.FolderSummary{}, err
	}
	if digest != projectMCPDigest(project, entry) {
		return wire.FolderSummary{}, mcpRefusal(mcpcatalog.StaleDigest())
	}
	key := projectMCPApprovalKey(project, name)
	if approve {
		err = d.changeMCPApprovals(true, func(approved, _ map[string]string, gone map[string]wire.Date) error {
			return keepApproval(approved, gone, "", key, digest)
		})
	} else {
		err = d.keepDenied(key, digest)
	}
	if err != nil {
		return wire.FolderSummary{}, approvalNotKept(err)
	}
	for _, changed := range d.foldersInProject(project) {
		if changed != folder {
			_, _ = d.sendFolder(changed)
		}
	}
	return d.sendFolder(folder)
}
