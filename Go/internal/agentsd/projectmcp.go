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
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

const projectMCPApprovalPrefix = "project-connector:"

type projectMCPUse struct {
	project  string
	name     string
	digest   string
	revision int64
	topic    wire.VerifiedEventTopicId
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
		ready, missing := projectEmailMCP(entry, secrets, flagged)
		if len(missing) == 0 && ready.server.Stdio != nil {
			use := &projectMCPUse{project: project, name: entry.Name, digest: digest, revision: entry.Revision}
			if entry.TopicId != nil {
				use.topic = *entry.TopicId
			}
			entries = append(entries, sessionEntry{mcpEntry: ready, folder: &folder, cwd: folder, project: use})
		}
	}
	return entries, names
}

func projectEmailMCP(entry *wire.ProjectConnector, secrets map[string]string, flagged func(string) bool) (mcpEntry, []string) {
	if string(entry.Definition.Kind) != "email" {
		return mcpEntry{}, nil
	}
	settings := entry.Definition
	var missing []string
	for _, name := range []string{settings.UserSecret, settings.PasswordSecret} {
		if strings.TrimSpace(secrets[name]) == "" || (flagged != nil && flagged(name)) {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		return mcpEntry{}, missing
	}
	return mcpEntry{name: entry.Name, hosted: true, kind: wire.MCPTransportNameStdio,
		raw: mustRaw(map[string]string{"user": "${" + settings.UserSecret + "}", "password": "${" + settings.PasswordSecret + "}"}),
		server: sdk.McpServer{Stdio: &sdk.McpServerStdio{
			Name: entry.Name, Command: "email-mcp", Args: []string{},
			Env: []sdk.EnvVariable{
				{Name: "EMAIL_IMAP_URL", Value: settings.Endpoint},
				{Name: "EMAIL_USER", Value: secrets[settings.UserSecret]},
				{Name: "EMAIL_PASSWORD", Value: secrets[settings.PasswordSecret]},
			},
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
			server, missing := projectEmailMCP(entry, secrets, nil)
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
