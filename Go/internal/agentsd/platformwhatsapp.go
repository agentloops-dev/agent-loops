package agentsd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/whatsappmcp"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func (d *Daemon) registerWhatsAppPlatformTools() {
	On(d, wire.CallConnectionsWhatsAppPlatformPrepare, func(ctx context.Context, _ *Client, _ wire.Empty) (wire.PlatformWebhookSetup, error) {
		ask := d.askControl.Load()
		if ask == nil || !d.controlHas(wire.CapConnectorsWhatsappPlatform1) {
			return wire.PlatformWebhookSetup{}, invalid("This machine needs control-plane WhatsApp connector setup.")
		}
		var setup wire.PlatformWebhookSetup
		raw, err := (*ask)(ctx, wire.CallConnectorsWhatsAppPlatformPrepare.Name, wire.Empty{})
		if err == nil {
			err = json.Unmarshal(raw, &setup)
		}
		return setup, err
	})
	On(d, wire.CallConnectionsWhatsAppPlatformVerify, func(ctx context.Context, _ *Client, request wire.WhatsAppPlatformVerify) (wire.PlatformWebhookRoute, error) {
		return d.verifyWhatsAppPlatform(ctx, &request)
	})
}

func (d *Daemon) verifyWhatsAppPlatform(ctx context.Context, request *wire.WhatsAppPlatformVerify) (wire.PlatformWebhookRoute, error) {
	var route wire.PlatformWebhookRoute
	ask := d.askControl.Load()
	if ask == nil || !d.controlHas(wire.CapConnectorsWhatsappPlatform1) {
		return route, invalid("This machine needs control-plane WhatsApp connector setup.")
	}
	if !wire.ValidProjectID(request.ProjectId) || len(d.foldersInProject(request.ProjectId)) == 0 {
		return route, invalid("This machine has no folder in the selected project.")
	}
	if !secretNamePattern.MatchString(request.AccessTokenSecret) || !secretNamePattern.MatchString(request.AppSecretName) ||
		!secretNamePattern.MatchString(request.VerifyTokenSecret) || request.AccessTokenSecret == request.AppSecretName ||
		request.AccessTokenSecret == request.VerifyTokenSecret || request.AppSecretName == request.VerifyTokenSecret {
		return route, invalid("Give separate local secret names for the access token, App secret and verification token.")
	}
	secrets := d.secrets()
	token, appSecret, verifyToken := secrets[request.AccessTokenSecret], secrets[request.AppSecretName], secrets[request.VerifyTokenSecret]
	if token == "" || appSecret == "" || verifyToken == "" {
		return route, invalid("This machine needs the WhatsApp access token and webhook verification settings.")
	}
	if secrets["WHATSAPP_PHONE_NUMBER_ID"] != request.PhoneNumber {
		return route, invalid("Set WHATSAPP_PHONE_NUMBER_ID on this machine to the inbox that will keep the project's messages.")
	}
	if whatsappmcp.DefaultStoreDir(func(name string) string { return secrets[name] }) == "" {
		return route, invalid("This machine needs a local WhatsApp history directory.")
	}
	work, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if _, err := (*ask)(work, wire.CallConnectorsWhatsAppPlatformPrepare.Name, wire.Empty{}); err != nil {
		return route, err
	}
	meta := &whatsappmcp.Meta{HTTP: &http.Client{Timeout: 10 * time.Second},
		Account: func() (whatsappmcp.Account, error) {
			return whatsappmcp.Account{Token: token, PhoneNumberID: request.PhoneNumber, APIURL: whatsappmcp.DefaultAPIURL}, nil
		}}
	if err := meta.VerifyBusinessNumber(work, request.BusinessAccount); err != nil {
		return route, err
	}
	raw, err := (*ask)(work, wire.CallConnectorsWhatsAppPlatformRegister.Name, wire.WhatsAppPlatformRegister{
		ProjectId: request.ProjectId, Hook: request.Hook, BusinessAccount: request.BusinessAccount,
		PhoneNumber: request.PhoneNumber, WebhookSecret: appSecret, VerifyToken: verifyToken,
		AccessTokenSecret: &request.AccessTokenSecret,
	})
	if err != nil {
		return route, err
	}
	if err := json.Unmarshal(raw, &route); err != nil || route.TopicId == "" {
		return wire.PlatformWebhookRoute{}, invalid("The control plane did not return the verified WhatsApp topic.")
	}
	d.goJob("sync project WhatsApp workflows", func() { d.syncProjectWorkflowChanges(true) })
	return route, nil
}

func (d *Daemon) keepWhatsAppProjectMessage(delivery *wire.WhatsAppProjectMessage) error {
	at, err := time.Parse(time.RFC3339Nano, delivery.ReceivedAt)
	if err != nil {
		return errors.New("the WhatsApp message has no valid receipt time")
	}
	history, err := d.whatsAppProjectHistory(delivery.ProjectId, delivery.TopicId, delivery.PhoneNumber)
	if err != nil {
		return err
	}
	err = whatsappmcp.StorePlatformMessage(history, delivery.PhoneNumber, &whatsappmcp.Stored{
		ID: delivery.MessageId, Person: delivery.Person, At: at, Text: delivery.Text, ReplyTo: delivery.ReplyTo,
	})
	if err != nil {
		return errors.New("the machine could not keep the WhatsApp message in local history")
	}
	return nil
}

func (d *Daemon) whatsAppProjectHistory(project, topic, number string) (*whatsappmcp.Store, error) {
	if !wire.ValidProjectID(project) || len(d.foldersInProject(project)) == 0 {
		return nil, errors.New("this machine has no folder in the WhatsApp project")
	}
	ask := d.askControl.Load()
	if ask == nil || !d.controlHas(wire.CapConnectorsWhatsappPlatform1) {
		return nil, errors.New("the project's WhatsApp connection is unavailable")
	}
	secrets := d.secrets()
	if !whatsappmcp.ValidPlatformNumber(number) || secrets["WHATSAPP_PHONE_NUMBER_ID"] != number {
		return nil, errors.New("the WhatsApp inbox on this machine changed")
	}
	ctx, cancel := context.WithTimeout(d.ctx, 1500*time.Millisecond)
	defer cancel()
	if _, err := (*ask)(ctx, wire.CallConnectorsWhatsAppPlatformAccess.Name, wire.WhatsAppPlatformAccess{
		ProjectId: project, TopicId: topic, PhoneNumber: number,
	}); err != nil {
		return nil, errors.New("the project no longer has access to this WhatsApp inbox")
	}
	dir := whatsappmcp.DefaultStoreDir(func(name string) string { return secrets[name] })
	return &whatsappmcp.Store{Dir: dir}, nil
}

func (d *Daemon) projectWhatsAppFilter(start *wire.ProjectWorkflowStart, trigger mcpTrigger) (bool, error) {
	data := start.Event.Occurrence.Data
	var number, id, sender string
	if json.Unmarshal(data["number"], &number) != nil || json.Unmarshal(data["id"], &id) != nil ||
		json.Unmarshal(data["from"], &sender) != nil || id == "" || sender == "" {
		return false, errors.New("the WhatsApp event has no message reference")
	}
	// The text is on the project's leader only (#10630): any other machine does not filter on it.
	leaderOf := d.platformReads.leader
	if leaderOf == nil {
		leaderOf = d.projectLeader
	}
	leader, _, err := leaderOf(d.ctx, start.Scope.ProjectId)
	if err != nil {
		return false, err
	}
	me := d.platformReads.self
	if me == "" {
		me = d.ownHostID()
	}
	if me == "" || leader != me {
		return false, errors.New("this machine is not the project leader, so it keeps no WhatsApp history to filter on")
	}
	history, err := d.whatsAppProjectHistory(start.Scope.ProjectId, string(start.Event.Source.TopicId), number)
	if err != nil {
		return false, err
	}
	messages, err := history.Messages(number)
	if err != nil {
		return false, err
	}
	for i := range messages {
		message := &messages[i]
		if message.ID == id && message.Person == sender {
			return whatsappmcp.MatchStoredMessage(message, mustRaw(trigger.arguments))
		}
	}
	return false, errors.New("the WhatsApp message is unavailable in local history")
}

// platformScope is the project and connector a platform read is for. The leader puts it on the
// context of the reader it runs, which has only the operation and its arguments.
type platformScope struct{ project, connector string }

type platformScopeKey struct{}

type platformCheckKey struct{}

// withPlatformCheck puts the action the read was checked under on the reader's context, for a
// reader that must hold its arguments to that action and check its level again (#10632).
func withPlatformCheck(ctx context.Context, check *wire.ConnectorActionCheck) context.Context {
	return context.WithValue(ctx, platformCheckKey{}, check)
}

func withPlatformScope(ctx context.Context, project, connector string) context.Context {
	return context.WithValue(ctx, platformScopeKey{}, platformScope{project: project, connector: connector})
}

// platformReaderFor is the reader for a connector of a project: one registered for its name, else
// the one for its kind (every WhatsApp connector, whatever it is called, reads the leader's history).
func (d *Daemon) platformReaderFor(project, connector string) PlatformReader {
	if read := d.platformReads.reader(connector); read != nil {
		return read
	}
	entries, err := d.currentProjectMCP(project)
	if err != nil {
		return nil
	}
	for i := range entries {
		if entries[i].Name == connector {
			return d.platformReads.reader(entries[i].Definition.Kind)
		}
	}
	return nil
}

// whatsAppLeaderRead is the leader's reader for a project's WhatsApp reads (#10630): it answers
// read_messages from the history this machine keeps. A machine that does not keep it (not the
// leader, no inbox secrets, no access) says it has no credential: no other history is read.
func (d *Daemon) whatsAppLeaderRead(ctx context.Context, operation string, arguments json.RawMessage) (json.RawMessage, error) {
	if operation != whatsappmcp.ProjectReadMessages {
		return nil, errors.New("this WhatsApp read is unavailable")
	}
	scope, _ := ctx.Value(platformScopeKey{}).(platformScope)
	entries, err := d.currentProjectMCP(scope.project)
	if err != nil {
		return nil, err
	}
	index := slices.IndexFunc(entries, func(entry wire.ProjectConnector) bool {
		return entry.Name == scope.connector && entry.Definition.Kind == whatsappmcp.Provider && entry.TopicId != nil
	})
	if index < 0 {
		return nil, errors.New("the project has no such WhatsApp connector")
	}
	_, number, ok := whatsappmcp.ParseProjectEndpoint(entries[index].Definition.Endpoint)
	if !ok {
		return nil, errors.New("the project's WhatsApp inbox is unavailable")
	}
	history, err := d.whatsAppProjectHistory(scope.project, string(*entries[index].TopicId), number)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrNoPlatformCredential, err)
	}
	return whatsappmcp.ReadProjectMessages(history, number, arguments)
}

// whatsAppProjectRead answers a session's WhatsApp read_messages through the project's leader, on
// any machine of the project, without starting the local server (#10630). ok is false for any other
// call, which takes its usual path. A read that is not at the Allow level, which the relay would
// refuse, also takes it.
func (d *Daemon) whatsAppProjectRead(r *http.Request, server *hostedServer, call *message) (json.RawMessage, *Error, bool) {
	return d.platformProjectRead(r, server, call, whatsappmcp.Provider, "WhatsApp history")
}

// platformProjectRead is that read for a project connector of a kind: label names what is read.
func (d *Daemon) platformProjectRead(r *http.Request, server *hostedServer, call *message, kind, label string) (json.RawMessage, *Error, bool) {
	if server.project.kind != kind || call.Method != "tools/call" {
		return nil, nil, false
	}
	var tool projectToolCall
	if err := json.Unmarshal(call.Params, &tool); err != nil || tool.Name != "read_messages" {
		return nil, nil, false //nolint:nilerr // not a read_messages call: it takes its usual path
	}
	var check wire.ConnectorActionCheck
	level, err := d.authorizeProjectTool(r.Context(), bearer(r.Header.Get("Authorization")), server.project, call, &check)
	if err != nil {
		return nil, &Error{Code: CodeNotPermitted, Message: err.Error()}, true
	}
	if level != wire.ConnectorToolLevelAllow {
		return nil, nil, false
	}
	scope := wire.ProjectDeliveryScope{OrganisationId: server.project.topic.Organisation(), ProjectId: server.project.project}
	out, err := d.PlatformRead(r.Context(), scope, &check, tool.Arguments)
	if err != nil {
		return nil, hostedFailure("The project's " + label + " could not be read: " + err.Error()), true
	}
	if out.Status != wire.UserConnectorStatusOk {
		return nil, hostedFailure("The project's " + label + " is unavailable on its leader: " + out.Message), true
	}
	return out.Result, nil, true
}
