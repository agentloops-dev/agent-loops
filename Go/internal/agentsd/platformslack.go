package agentsd

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/slack-go/slack"

	"github.com/agentloops-dev/agent-loops/Go/internal/slackmcp"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func (d *Daemon) registerSlackPlatformTools() {
	On(d, wire.CallConnectionsSlackPlatformPrepare, func(ctx context.Context, _ *Client, _ wire.Empty) (wire.PlatformWebhookSetup, error) {
		ask := d.askControl.Load()
		if ask == nil || !d.controlHas(wire.CapConnectorsSlackPlatform1) {
			return wire.PlatformWebhookSetup{}, invalid("This machine needs control-plane Slack connector setup.")
		}
		var setup wire.PlatformWebhookSetup
		raw, err := (*ask)(ctx, wire.CallConnectorsSlackPlatformPrepare.Name, wire.Empty{})
		if err == nil {
			err = json.Unmarshal(raw, &setup)
		}
		return setup, err
	})
	On(d, wire.CallConnectionsSlackPlatformVerify, func(ctx context.Context, _ *Client, request wire.SlackPlatformVerify) (wire.PlatformWebhookRoute, error) {
		return d.verifySlackPlatform(ctx, &request)
	})
}

func (d *Daemon) verifySlackPlatform(ctx context.Context, request *wire.SlackPlatformVerify) (wire.PlatformWebhookRoute, error) {
	var route wire.PlatformWebhookRoute
	ask := d.askControl.Load()
	if ask == nil || !d.controlHas(wire.CapConnectorsSlackPlatform1) {
		return route, invalid("This machine needs control-plane Slack connector setup.")
	}
	if !wire.ValidProjectID(request.ProjectId) || len(d.foldersInProject(request.ProjectId)) == 0 {
		return route, invalid("This machine has no folder in the selected project.")
	}
	if !secretNamePattern.MatchString(request.BotTokenSecret) || !secretNamePattern.MatchString(request.SigningSecret) ||
		request.BotTokenSecret == request.SigningSecret {
		return route, invalid("Give separate local secret names for the bot token and signing secret.")
	}
	secrets := d.secrets()
	token, signing := secrets[request.BotTokenSecret], secrets[request.SigningSecret]
	if token == "" || signing == "" {
		return route, invalid("This machine needs the Slack bot token and signing secret.")
	}
	// Prove the administrator's authority before contacting the provider.
	work, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if _, err := (*ask)(work, wire.CallConnectorsSlackPlatformPrepare.Name, wire.Empty{}); err != nil {
		return route, err
	}
	client := slack.New(token, slack.OptionHTTPClient(&http.Client{Timeout: 10 * time.Second}))
	channel, err := slackmcp.VerifyPlatformChannel(work, client, request.Channel)
	if err != nil {
		return route, err
	}
	raw, err := (*ask)(work, wire.CallConnectorsSlackPlatformRegister.Name, wire.SlackPlatformRegister{
		ProjectId: request.ProjectId, Hook: request.Hook, WebhookSecret: signing,
		App: channel.App, Workspace: channel.Workspace, Bot: channel.Bot, Channel: channel.Channel,
		BotTokenSecret: &request.BotTokenSecret,
	})
	if err != nil {
		return route, err
	}
	if err := json.Unmarshal(raw, &route); err != nil || route.TopicId == "" {
		return wire.PlatformWebhookRoute{}, invalid("The control plane did not return the verified Slack topic.")
	}
	d.goJob("sync project Slack workflows", func() { d.syncProjectWorkflowChanges(true) })
	return route, nil
}
