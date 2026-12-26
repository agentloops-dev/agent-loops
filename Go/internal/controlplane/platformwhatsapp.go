package controlplane

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/go-github/v92/github"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/kms"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/whatsappmcp"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

const (
	whatsAppIngressPath      = "/v1/platform/whatsapp/"
	whatsAppWebhookMostBytes = 4 << 20
	// store-bounds: kind=document; count=128 per control plane; size=8KiB; age=until-deleted; applied=on write
	whatsAppPlatformPrefix = "v1/platform/whatsapp/"
	whatsAppPlatformMost   = 128
	whatsAppPlatformBytes  = 8 << 10
	// whatsAppReceiversMost is the most machines that may verify one inbox.
	whatsAppReceiversMost = 16
)

type whatsAppPlatformEndpoint struct {
	BusinessAccount string `json:"businessAccount"`
	PhoneNumber     string `json:"phoneNumber"`
	// Receivers are the machines that verified the inbox (#10629): each holds the same secrets.
	// Only the project's current leader among them keeps a message.
	Receivers []string `json:"receivers"`
	// Receiver is the one machine of a record from before Receivers; readWhatsAppPlatform folds it in.
	Receiver     string      `json:"receiver,omitempty"`
	Verification *kms.Sealed `json:"verification"`
	etag         string
}

func (e *whatsAppPlatformEndpoint) hasReceiver(host string) bool {
	return host != "" && slices.Contains(e.Receivers, host)
}

// whatsAppLeader is the machine that keeps the project's WhatsApp history: the project's current
// leader, when it is one of the inbox's receivers. Otherwise "" and the message is not kept.
func (s *Service) whatsAppLeader(lease *records.ProjectEventLease, endpoint *whatsAppPlatformEndpoint) string {
	if lease == nil || lease.Machine == "" || !s.now().Before(lease.ExpiresAt) || !endpoint.hasReceiver(lease.Machine) {
		return ""
	}
	return lease.Machine
}

type whatsAppVerification struct {
	AppSecret   string `json:"appSecret"`
	VerifyToken string `json:"verifyToken"`
}

func whatsAppPlatformKey(hook string) string {
	return whatsAppPlatformPrefix + strings.ToLower(hook) + ".json"
}

func (s *Service) prepareWhatsAppPlatform(host string) (wire.PlatformWebhookSetup, error) {
	admin := s.ownerOf(host)
	if s.records.Host(host) == nil || !s.isAdmin(admin) || s.suspended(admin) {
		return wire.PlatformWebhookSetup{}, fail(notPermitted, "Only an organisation admin can register a WhatsApp number.")
	}
	if !s.cfg.ProjectEvents || s.cfg.SecretKeeper == "" || !strings.HasPrefix(s.origin, "https://") {
		return wire.PlatformWebhookSetup{}, fail(storeUnavailable, "Set up the project event transport, secret keeper and HTTPS before connecting WhatsApp.")
	}
	hook := strings.ToLower(records.NewUUID())
	return wire.PlatformWebhookSetup{Hook: hook, WebhookUrl: s.origin + whatsAppIngressPath + hook}, nil
}

func (s *Service) registerWhatsAppPlatform(ctx context.Context, host string, request *wire.WhatsAppPlatformRegister) (wire.PlatformWebhookRoute, error) {
	var route wire.PlatformWebhookRoute
	admin := s.ownerOf(host)
	project, err := s.readEventProject(ctx, request.ProjectId)
	if err != nil {
		return route, err
	}
	if !s.isAdmin(admin) || !s.canEditProjectConnectors(project, admin, false) {
		return route, fail(notPermitted, "Register WhatsApp from the project's organisation admin.")
	}
	joined, err := s.eventFoldersOnHost(ctx, host)
	if err != nil {
		return route, err
	}
	if !joined[project.ID] {
		return route, fail(notPermitted, "This machine has no registered folder in the project.")
	}
	if !records.IsUUID(request.Hook) || !whatsappmcp.ValidPlatformNumber(request.BusinessAccount) ||
		!whatsappmcp.ValidPlatformNumber(request.PhoneNumber) || request.WebhookSecret == "" ||
		len(request.WebhookSecret) > 1024 || request.VerifyToken == "" || len(request.VerifyToken) > 1024 {
		return route, fail(invalidParams, "Give the verified business account, receiving number and webhook verification settings.")
	}
	var definition *wire.ProjectConnectorDefinition
	if request.AccessTokenSecret != nil {
		if !projectConnectorSecret.MatchString(*request.AccessTokenSecret) {
			return route, fail(invalidParams, "Give a valid local name for the WhatsApp access token secret.")
		}
		definition = &wire.ProjectConnectorDefinition{Kind: "whatsapp", Endpoint: request.BusinessAccount + "/" + request.PhoneNumber, UserSecret: *request.AccessTokenSecret}
	}
	key := whatsAppPlatformKey(request.Hook)
	err = store.RetryConflicts(5, errors.New("WhatsApp endpoint changed during registration"), func() error {
		return s.keepWhatsAppRegistration(ctx, key, host, request)
	})
	if err != nil {
		return route, err
	}
	route.TopicId, err = s.registerProjectEventRouteWithTools(ctx, admin, request.ProjectId,
		"whatsapp:"+strings.ToLower(request.Hook), request.PhoneNumber, request.PhoneNumber, definition)
	if err == nil {
		s.projectsChanged(request.ProjectId, false)
	}
	return route, err
}

func (s *Service) keepWhatsAppRegistration(ctx context.Context, key, host string, request *wire.WhatsAppPlatformRegister) error {
	endpoint, err := s.readWhatsAppPlatform(ctx, request.Hook)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(whatsAppVerification{AppSecret: request.WebhookSecret, VerifyToken: request.VerifyToken})
	if err != nil {
		return err
	}
	if endpoint != nil {
		if endpoint.BusinessAccount != request.BusinessAccount || endpoint.PhoneNumber != request.PhoneNumber {
			return fail(notPermitted, "This address belongs to another WhatsApp account or number.")
		}
		kept, err := s.users.OpenFor(ctx, endpoint.Verification, []byte(key))
		if err != nil {
			return err
		}
		if subtle.ConstantTimeCompare(kept, raw) != 1 {
			return fail(invalidParams, "The verification settings changed. Prepare a new WhatsApp webhook address.")
		}
		if endpoint.hasReceiver(host) {
			return nil
		}
		// Another machine that holds the same secrets joins the receivers; the leader among them keeps the history.
		if len(endpoint.Receivers) >= whatsAppReceiversMost {
			return fail(invalidParams, "This WhatsApp inbox has too many verified machines.")
		}
		endpoint.Receivers = append(slices.Clone(endpoint.Receivers), host)
		return s.putWhatsAppPlatform(ctx, key, endpoint, store.Matching(endpoint.etag))
	}
	list, err := s.cfg.Store.List(ctx, whatsAppPlatformPrefix)
	if err != nil {
		return err
	}
	if len(list) >= whatsAppPlatformMost {
		return fail(invalidParams, "The control plane has too many WhatsApp connections.")
	}
	verification, err := s.users.SealFor(ctx, raw, []byte(key))
	if err != nil {
		return err
	}
	return s.putWhatsAppPlatform(ctx, key, &whatsAppPlatformEndpoint{BusinessAccount: request.BusinessAccount,
		PhoneNumber: request.PhoneNumber, Receivers: []string{host}, Verification: verification}, store.Absent)
}

func (s *Service) putWhatsAppPlatform(ctx context.Context, key string, endpoint *whatsAppPlatformEndpoint, when store.Condition) error {
	endpoint.Receiver = ""
	record, err := json.Marshal(endpoint)
	if err != nil {
		return err
	}
	if len(record) > whatsAppPlatformBytes {
		return fail(invalidParams, "The WhatsApp connection record is too large.")
	}
	_, err = s.cfg.Store.Put(ctx, key, record, when)
	return err
}

func (s *Service) readWhatsAppPlatform(ctx context.Context, hook string) (*whatsAppPlatformEndpoint, error) {
	if !records.IsUUID(hook) {
		return nil, nil
	}
	object, err := s.cfg.Store.Get(ctx, whatsAppPlatformKey(hook))
	if err != nil || object == nil {
		return nil, err
	}
	var endpoint whatsAppPlatformEndpoint
	if len(object.Data) > whatsAppPlatformBytes || json.Unmarshal(object.Data, &endpoint) != nil || endpoint.Verification == nil {
		return nil, errors.New("invalid WhatsApp platform endpoint")
	}
	if len(endpoint.Receivers) == 0 && endpoint.Receiver != "" {
		endpoint.Receivers = []string{endpoint.Receiver}
	}
	endpoint.etag = object.ETag
	return &endpoint, nil
}

func (s *Service) serveWhatsAppWebhook(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		w.Header().Set("Allow", "GET, POST")
		plain(w, http.StatusMethodNotAllowed, "Use GET to verify the URL or POST to deliver WhatsApp events.\n")
		return
	}
	if !s.cfg.ProjectEvents {
		plain(w, http.StatusServiceUnavailable, "Project event transport is unavailable.\n")
		return
	}
	ctx := r.Context()
	hook := strings.TrimPrefix(r.URL.Path, whatsAppIngressPath)
	endpoint, err := s.readWhatsAppPlatform(ctx, hook)
	if err != nil {
		plain(w, http.StatusServiceUnavailable, "WhatsApp connections are unavailable.\n")
		return
	}
	if endpoint == nil {
		plain(w, http.StatusForbidden, "The WhatsApp webhook could not be verified.\n")
		return
	}
	sealed, err := s.users.OpenFor(ctx, endpoint.Verification, []byte(whatsAppPlatformKey(hook)))
	var verify whatsAppVerification
	if err != nil || json.Unmarshal(sealed, &verify) != nil || verify.VerifyToken == "" || verify.AppSecret == "" {
		plain(w, http.StatusServiceUnavailable, "The WhatsApp verification settings are unavailable.\n")
		return
	}
	if r.Method == http.MethodGet {
		serveWhatsAppChallenge(w, r, verify.VerifyToken)
		return
	}
	signature := r.Header.Get(github.SHA256SignatureHeader)
	if !strings.HasPrefix(signature, "sha256=") || len(signature) != len("sha256=")+64 {
		plain(w, http.StatusForbidden, "A WhatsApp signature is required.\n")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, whatsAppWebhookMostBytes))
	if err != nil {
		plain(w, http.StatusBadRequest, "The WhatsApp delivery could not be read.\n")
		return
	}
	if github.ValidateSignature(signature, body, []byte(verify.AppSecret)) != nil {
		plain(w, http.StatusForbidden, "The WhatsApp delivery could not be verified.\n")
		return
	}
	messages, err := whatsappmcp.DecodePlatformMessages(body, endpoint.BusinessAccount, endpoint.PhoneNumber)
	if err != nil {
		plain(w, http.StatusBadRequest, "The WhatsApp delivery could not be read.\n")
		return
	}
	for i := range messages {
		message := &messages[i]
		var receive func(*records.Project, wire.VerifiedEventTopicId) error
		if message.Occurrence.Name == whatsappmcp.MessageEvent {
			receive = func(project *records.Project, topic wire.VerifiedEventTopicId) error {
				return s.keepWhatsAppProjectHistory(ctx, endpoint, project, topic, &message.History)
			}
		}
		err := s.routePlatformOccurrence(ctx, "whatsapp:"+strings.ToLower(hook), endpoint.PhoneNumber, message.Occurrence, receive)
		if err != nil {
			plain(w, http.StatusServiceUnavailable, "The WhatsApp delivery could not be committed.\n")
			return
		}
	}
	w.WriteHeader(http.StatusOK)
}

func serveWhatsAppChallenge(w http.ResponseWriter, r *http.Request, token string) {
	query := r.URL.Query()
	if query.Get("hub.mode") != "subscribe" || subtle.ConstantTimeCompare([]byte(query.Get("hub.verify_token")), []byte(token)) != 1 {
		plain(w, http.StatusForbidden, "The WhatsApp webhook could not be verified.\n")
		return
	}
	challenge, err := strconv.ParseUint(query.Get("hub.challenge"), 10, 64)
	if err != nil {
		plain(w, http.StatusBadRequest, "The WhatsApp verification challenge must be a number.\n")
		return
	}
	plain(w, http.StatusOK, strconv.FormatUint(challenge, 10))
}

func (s *Service) whatsAppPlatformAccess(ctx context.Context, host string, request wire.WhatsAppPlatformAccess) error {
	project, err := s.readEventProject(ctx, request.ProjectId)
	if err != nil {
		return err
	}
	if !s.canHearProjectEvents(host, project, wire.VerifiedEventTopicId(request.TopicId).Organisation()) {
		return fail(notPermitted, "This machine cannot use the project's WhatsApp connection.")
	}
	route := project.Events.Routes[request.TopicId]
	hook, ok := strings.CutPrefix(route.Connection, "whatsapp:")
	if !ok || !route.Active || route.Source != request.PhoneNumber {
		return fail(notPermitted, "The project's WhatsApp inbox is unavailable.")
	}
	endpoint, err := s.readWhatsAppPlatform(ctx, hook)
	if err != nil {
		return err
	}
	if endpoint == nil || !endpoint.hasReceiver(host) || endpoint.PhoneNumber != request.PhoneNumber {
		return fail(notPermitted, "This machine does not carry the project's WhatsApp inbox.")
	}
	if s.whatsAppLeader(project.Events.Lease, endpoint) != host {
		return fail(notPermitted, "This machine is not the project's leader, so it keeps no WhatsApp history.")
	}
	return nil
}

func (s *Service) keepWhatsAppProjectHistory(ctx context.Context, endpoint *whatsAppPlatformEndpoint,
	project *records.Project, topic wire.VerifiedEventTopicId, message *whatsappmcp.Stored) error {
	// The project's current leader keeps the history. With no leader, or a leader that did not verify the
	// inbox, nothing is kept and the webhook is not acknowledged, so WhatsApp sends the message again.
	leader := s.whatsAppLeader(project.Events.Lease, endpoint)
	if leader == "" {
		return fail(storeUnavailable, "The project has no leader that verified the WhatsApp inbox, so the message is not kept yet.")
	}
	if !s.canHearProjectEvents(leader, project, topic.Organisation()) {
		return fail(notPermitted, "No authorised receiver can keep the project's WhatsApp message.")
	}
	joined, err := s.eventFoldersOnHost(ctx, leader)
	if err != nil {
		return err
	}
	if !joined[project.ID] {
		return fail(notPermitted, "The project leader has no registered folder in the project.")
	}
	delivery := wire.WhatsAppProjectMessage{
		ProjectId: project.ID, TopicId: string(topic), PhoneNumber: endpoint.PhoneNumber,
		MessageId: message.ID, Person: message.Person, Text: message.Text,
		ReceivedAt: message.At.UTC().Format(time.RFC3339Nano), ReplyTo: message.ReplyTo,
	}
	if s.router.Holds(leader) {
		if s.askWhatsAppHistory(leader, &delivery) {
			return nil
		}
	} else if s.mesh != nil {
		work, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		if _, ok := s.mesh.askHolder(work, leader, wire.CallConnectorsWhatsAppProjectMessage.Name, delivery); ok {
			return nil
		}
	}
	return fail(storeUnavailable, "The project leader did not confirm the message in local history.")
}

func (s *Service) askWhatsAppHistory(host string, delivery *wire.WhatsAppProjectMessage) bool {
	answer := s.router.Ask(host, wire.CallConnectorsWhatsAppProjectMessage.Name, delivery, 2*time.Second)
	return answer != nil && len(answer.Error) == 0 && len(answer.Result) != 0
}

func keepWhatsAppHistoryForPeer(ctx context.Context, s *Service, host string, raw json.RawMessage) (any, bool) {
	var delivery wire.WhatsAppProjectMessage
	if json.Unmarshal(raw, &delivery) != nil {
		return nil, false
	}
	access := wire.WhatsAppPlatformAccess{
		ProjectId: delivery.ProjectId, TopicId: delivery.TopicId, PhoneNumber: delivery.PhoneNumber,
	}
	if s.whatsAppPlatformAccess(ctx, host, access) != nil {
		return nil, false
	}
	joined, err := s.eventFoldersOnHost(ctx, host)
	if err != nil || !joined[delivery.ProjectId] {
		return nil, false
	}
	return wire.Empty{}, s.askWhatsAppHistory(host, &delivery)
}
