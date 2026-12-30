package agentsd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/agentloops-dev/agent-loops/Go/internal/slackmcp"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// slackLeaderRead is the leader's reader for a project's Slack reads (#10631): it answers
// read_messages in the project's channel with this machine's own bot token, named by the
// connector's secret. A machine without that token says it has no credential: no other
// machine's token is borrowed, and none is sent to the caller.
func (d *Daemon) slackLeaderRead(ctx context.Context, operation string, arguments json.RawMessage) (json.RawMessage, error) {
	if operation != slackmcp.ProjectReadMessages {
		return nil, errors.New("this Slack read is unavailable")
	}
	scope, _ := ctx.Value(platformScopeKey{}).(platformScope)
	entries, err := d.currentProjectMCP(scope.project)
	if err != nil {
		return nil, err
	}
	index := slices.IndexFunc(entries, func(entry wire.ProjectConnector) bool {
		return entry.Name == scope.connector && entry.Definition.Kind == slackmcp.Provider
	})
	if index < 0 {
		return nil, errors.New("the project has no such Slack connector")
	}
	definition := &entries[index].Definition
	channel, ok := slackmcp.ParseProjectEndpoint(definition.Endpoint)
	if !ok {
		return nil, errors.New("the project's Slack channel is unavailable")
	}
	token := strings.TrimSpace(d.secrets()[definition.UserSecret])
	if token == "" || d.secretIsSealed("", definition.UserSecret) {
		return nil, fmt.Errorf("%w: this machine has no Slack bot token for the project", ErrNoPlatformCredential)
	}
	workspace := &slackmcp.Workspace{BotToken: token, APIURL: d.platformReads.slackAPI, Project: &channel}
	return slackmcp.ReadProjectMessages(ctx, workspace, arguments)
}

// slackProjectRead answers a session's Slack read_messages through the project's leader, on any
// machine of the project, without starting the local server (#10631). ok is false for any other
// call, and for a read that is not at the Allow level, which take their usual path.
func (d *Daemon) slackProjectRead(r *http.Request, server *hostedServer, call *message) (json.RawMessage, *Error, bool) {
	return d.platformProjectRead(r, server, call, slackmcp.Provider, "Slack channel")
}
