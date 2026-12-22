package agentsd

import (
	"context"
	"encoding/json"
	"errors"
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

func projectWhatsAppTrigger(trigger wire.WorkflowTrigger) (mcpTrigger, bool) {
	server, ok := serverTrigger(trigger)
	return server, ok && server.event == whatsappmcp.MessageEvent && server.hears(whatsappmcp.Provider)
}

func (d *Daemon) selectProjectWhatsAppTrigger(folder string, start *wire.ProjectWorkflowStart, event *wire.Event) (*wire.WorkflowTrigger, error) {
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
		bus, _, ok := triggerBus(*trigger)
		if !ok || event.Topic == nil || !slices.Contains(bus.topics, *event.Topic) || !bus.envelopeMatches(*event) {
			continue
		}
		server, ok := projectWhatsAppTrigger(*trigger)
		if !ok || event.Name != server.event {
			continue
		}
		match, err := d.projectWhatsAppFilter(start, server)
		if err != nil {
			return nil, err
		}
		if match {
			return trigger, nil
		}
	}
	return nil, nil
}
