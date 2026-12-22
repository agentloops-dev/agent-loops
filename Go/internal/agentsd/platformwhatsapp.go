package agentsd

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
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
		return d.verifyWhatsAppPlatform(ctx, request)
	})
}

func (d *Daemon) verifyWhatsAppPlatform(ctx context.Context, request wire.WhatsAppPlatformVerify) (wire.PlatformWebhookRoute, error) {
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

func (d *Daemon) keepWhatsAppProjectMessage(delivery wire.WhatsAppProjectMessage) error {
	if !wire.ValidProjectID(delivery.ProjectId) || len(d.foldersInProject(delivery.ProjectId)) == 0 {
		return errors.New("this machine has no folder in the WhatsApp project")
	}
	ask := d.askControl.Load()
	if ask == nil || !d.controlHas(wire.CapConnectorsWhatsappPlatform1) {
		return errors.New("the project's WhatsApp connection is unavailable")
	}
	secrets := d.secrets()
	if secrets["WHATSAPP_PHONE_NUMBER_ID"] != delivery.PhoneNumber {
		return errors.New("the WhatsApp inbox on this machine changed")
	}
	at, err := time.Parse(time.RFC3339Nano, delivery.ReceivedAt)
	if err != nil {
		return errors.New("the WhatsApp message has no valid receipt time")
	}
	ctx, cancel := context.WithTimeout(d.ctx, 1500*time.Millisecond)
	defer cancel()
	if _, err := (*ask)(ctx, wire.CallConnectorsWhatsAppPlatformAccess.Name, wire.WhatsAppPlatformAccess{
		ProjectId: delivery.ProjectId, TopicId: delivery.TopicId, PhoneNumber: delivery.PhoneNumber,
	}); err != nil {
		return errors.New("the project no longer has access to this WhatsApp inbox")
	}
	dir := whatsappmcp.DefaultStoreDir(func(name string) string { return secrets[name] })
	history := &whatsappmcp.Store{Dir: dir}
	err = whatsappmcp.StorePlatformMessage(history, delivery.PhoneNumber, whatsappmcp.Stored{
		ID: delivery.MessageId, Person: delivery.Person, At: at, Text: delivery.Text, ReplyTo: delivery.ReplyTo,
	})
	if err != nil {
		return errors.New("the machine could not keep the WhatsApp message in local history")
	}
	return nil
}
