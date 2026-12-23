package agentsd

import (
	"context"
	"errors"
	"slices"

	"github.com/agentloops-dev/agent-loops/Go/internal/googlechatmcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/whatsappmcp"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

var projectChatProviders = []string{whatsappmcp.Provider, googlechatmcp.ProjectProvider}

func projectChatTrigger(trigger wire.WorkflowTrigger, provider string) (mcpTrigger, bool) {
	server, ok := serverTrigger(trigger)
	if !ok {
		return server, false
	}
	switch provider {
	case whatsappmcp.Provider:
		return server, server.event == whatsappmcp.MessageEvent && server.hears(provider)
	case googlechatmcp.ProjectProvider:
		return server, server.event == googlechatmcp.MessageEvent
	default:
		return server, false
	}
}

func (d *Daemon) selectProjectChatTrigger(folder, provider string, start *wire.ProjectWorkflowStart, event *wire.Event) (*wire.WorkflowTrigger, error) {
	d.workflowMu.Lock()
	file := d.fileLocked(folder, start.WorkflowId)
	if file == nil || file.scope == "user" || file.digest != start.WorkflowVersion || file.wf.Mode == wire.WorkflowModeTriggering {
		d.workflowMu.Unlock()
		return nil, errors.New("the project workflow version is unavailable")
	}
	triggers := file.wf.Triggers
	d.workflowMu.Unlock()
	for i := range triggers {
		trigger := &triggers[i]
		bus, narrowed, ok := triggerBus(*trigger)
		if !ok || event.Topic == nil || !slices.Contains(bus.topics, *event.Topic) || !bus.envelopeMatches(*event) {
			continue
		}
		server, ok := projectChatTrigger(*trigger, provider)
		if !ok || event.Name != server.event {
			continue
		}
		var match bool
		var err error
		switch provider {
		case whatsappmcp.Provider:
			match, err = d.projectWhatsAppFilter(start, server)
		case googlechatmcp.ProjectProvider:
			match = !narrowed && server.servers == nil
			if !match {
				match, err = d.projectGoogleChatFilter(start, server)
			}
		}
		if err != nil {
			return nil, err
		}
		if match {
			return trigger, nil
		}
	}
	return nil, nil
}

func (d *Daemon) projectGoogleChatFilter(start *wire.ProjectWorkflowStart, trigger mcpTrigger) (bool, error) {
	project := start.Scope.ProjectId
	entries, err := d.currentProjectMCP(project)
	if err != nil {
		return false, err
	}
	index := slices.IndexFunc(entries, func(entry wire.ProjectConnector) bool {
		return entry.Definition.Kind == googlechatmcp.Provider && entry.TopicId != nil && *entry.TopicId == start.Event.Source.TopicId
	})
	if index < 0 {
		return false, nil
	}
	entry := &entries[index]
	if !trigger.hears(entry.Name) && !trigger.hears(googlechatmcp.Provider) {
		return false, nil
	}
	use := projectMCPUse{project: project, name: entry.Name, digest: projectMCPDigest(project, entry)}
	if !d.projectMCPAllowed(&use) {
		return false, errors.New("the project's Google Chat connector has no local approval")
	}
	google := &googlechatmcp.Google{Account: func() (googlechatmcp.Account, error) {
		secret := entry.Definition.UserSecret
		if d.secretIsSealed("", secret) {
			return googlechatmcp.Account{}, errors.New("the project's Google Chat credential requires approval before use")
		}
		env := map[string]string{
			"GOOGLE_CHAT_CREDENTIALS":  d.secrets()[secret],
			"GOOGLE_CHAT_SUBSCRIPTION": deref(entry.Definition.Subscription),
		}
		return googlechatmcp.AccountFrom(func(name string) string { return env[name] })
	}}
	ctx, cancel := context.WithTimeout(d.ctx, mcpEventTimeout)
	defer cancel()
	return google.MatchProjectMessage(ctx, &start.Event.Occurrence, entry.Definition.Endpoint, mustRaw(trigger.arguments))
}
