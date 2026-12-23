package controlplane

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/kms"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/slackmcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/verified/connectorroute"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

const (
	slackWebhookBase      = "/v1/platform/slack/"
	slackWebhookMostBytes = 1 << 20
	// store-bounds: kind=document; count=128 per control plane; size=16KiB; age=until-deleted; applied=on write
	slackPlatformPrefix = "v1/platform/slack/"
	slackPlatformMost   = 128
	slackPlatformBytes  = 16 << 10
	slackChannelsMost   = 128
)

type slackPlatformApp struct {
	App          string      `json:"app"`
	Workspace    string      `json:"workspace"`
	Bot          string      `json:"bot"`
	Channels     []string    `json:"channels"`
	Active       bool        `json:"active"`
	Verification *kms.Sealed `json:"verification"`
}

func slackPlatformKey(hook string) string {
	return slackPlatformPrefix + strings.ToLower(hook) + ".json"
}

func (s *Service) prepareSlackPlatform(host string) (wire.PlatformWebhookSetup, error) {
	admin := s.ownerOf(host)
	if s.records.Host(host) == nil || !s.isAdmin(admin) || s.suspended(admin) {
		return wire.PlatformWebhookSetup{}, fail(notPermitted, "Only an organisation admin can register a Slack App.")
	}
	if s.cfg.ProjectEventKafka == nil || s.cfg.SecretKeeper == "" || !strings.HasPrefix(s.origin, "https://") {
		return wire.PlatformWebhookSetup{}, fail(storeUnavailable, "Set up the project event transport, secret keeper and HTTPS before connecting Slack.")
	}
	hook := strings.ToLower(records.NewUUID())
	return wire.PlatformWebhookSetup{Hook: hook, WebhookUrl: s.origin + slackWebhookBase + hook}, nil
}

func (s *Service) registerSlackPlatform(ctx context.Context, host string, request *wire.SlackPlatformRegister) (wire.PlatformWebhookRoute, error) {
	var response wire.PlatformWebhookRoute
	admin := s.ownerOf(host)
	project, err := s.readEventProject(ctx, request.ProjectId)
	if err != nil {
		return response, err
	}
	if s.records.Host(host) == nil || !s.isAdmin(admin) || !s.canEditProjectConnectors(project, admin, false) {
		return response, fail(notPermitted, "Register Slack from the project's organisation admin.")
	}
	channel := slackmcp.PlatformChannel{App: request.App, Workspace: request.Workspace, Bot: request.Bot, Channel: request.Channel}
	if !records.IsUUID(request.Hook) || !channel.Valid() || len(request.WebhookSecret) == 0 || len(request.WebhookSecret) > 1024 {
		return response, fail(invalidParams, "Give the verified Slack App, channel and inbound signing secret.")
	}
	var definition *wire.ProjectConnectorDefinition
	if request.BotTokenSecret != nil {
		if !projectConnectorSecret.MatchString(*request.BotTokenSecret) {
			return response, fail(invalidParams, "Give a valid local name for the Slack bot token secret.")
		}
		definition = &wire.ProjectConnectorDefinition{Kind: "slack", Endpoint: channel.ProjectEndpoint(), UserSecret: *request.BotTokenSecret}
	}
	key := slackPlatformKey(request.Hook)
	source := request.Workspace + "/" + request.Channel
	err = store.RetryConflicts(5, errors.New("slack app changed during registration"), func() error {
		return s.keepSlackRegistration(ctx, key, source, request)
	})
	if err != nil {
		return response, err
	}
	response.TopicId, err = s.registerProjectEventRouteWithTools(ctx, admin, request.ProjectId,
		"slack:"+strings.ToLower(request.Hook), source, request.Channel, definition)
	if err == nil {
		s.projectsChanged(request.ProjectId, false)
	}
	return response, err
}

func (s *Service) keepSlackRegistration(ctx context.Context, key, source string, request *wire.SlackPlatformRegister) error {
	app, revision, err := s.readSlackPlatformApp(ctx, request.Hook)
	if err != nil {
		return err
	}
	if app == nil {
		list, err := s.cfg.Store.List(ctx, slackPlatformPrefix)
		if err != nil {
			return err
		}
		if len(list) >= slackPlatformMost {
			return fail(invalidParams, "The control plane has too many Slack connections.")
		}
		secret, err := s.users.SealFor(ctx, []byte(request.WebhookSecret), []byte(key))
		if err != nil {
			return err
		}
		app = &slackPlatformApp{App: request.App, Workspace: request.Workspace, Bot: request.Bot, Active: true, Verification: secret}
	} else if !app.Active || app.App != request.App || app.Workspace != request.Workspace || app.Bot != request.Bot {
		return fail(notPermitted, "This address belongs to a different Slack App or was revoked.")
	}
	if revision != store.Absent {
		secret, err := s.users.OpenFor(ctx, app.Verification, []byte(key))
		if err != nil {
			return err
		}
		if subtle.ConstantTimeCompare(secret, []byte(request.WebhookSecret)) != 1 {
			return fail(invalidParams, "The signing secret changed. Prepare a new Slack webhook address.")
		}
	}
	if slices.Contains(app.Channels, source) {
		return nil
	}
	if len(app.Channels) >= slackChannelsMost {
		return fail(invalidParams, "The Slack App has too many authorised channels.")
	}
	app.Channels = append(app.Channels, source)
	slices.Sort(app.Channels)
	raw, err := json.Marshal(app)
	if err != nil {
		return err
	}
	if len(raw) > slackPlatformBytes {
		return fail(invalidParams, "The Slack registration is too large.")
	}
	_, err = s.cfg.Store.Put(ctx, key, raw, revision)
	return err
}

func (s *Service) readSlackPlatformApp(ctx context.Context, hook string) (*slackPlatformApp, store.Condition, error) {
	if !records.IsUUID(hook) {
		return nil, store.Absent, nil
	}
	object, err := s.cfg.Store.Get(ctx, slackPlatformKey(hook))
	if err != nil || object == nil {
		return nil, store.Absent, err
	}
	var app slackPlatformApp
	if len(object.Data) > slackPlatformBytes || json.Unmarshal(object.Data, &app) != nil || app.Verification == nil {
		return nil, store.Absent, errors.New("invalid Slack platform connection record")
	}
	return &app, store.Matching(object.ETag), nil
}

func (s *Service) serveSlackWebhook(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		plain(w, http.StatusMethodNotAllowed, "Use POST for Slack webhook deliveries.\n")
		return
	}
	if s.cfg.ProjectEventKafka == nil {
		plain(w, http.StatusServiceUnavailable, "Project event transport is unavailable.\n")
		return
	}
	if r.Header.Get("X-Slack-Signature") == "" {
		plain(w, http.StatusForbidden, "A Slack signature is required.\n")
		return
	}
	ctx, cancel, interactive := slackWebhookContext(r)
	defer cancel()
	hook := strings.TrimPrefix(r.URL.Path, slackWebhookBase)
	app, revision, err := s.readSlackPlatformApp(ctx, hook)
	if err != nil {
		plain(w, http.StatusServiceUnavailable, "Slack connections are unavailable.\n")
		return
	}
	if app == nil || !app.Active {
		plain(w, http.StatusForbidden, "The Slack delivery could not be verified.\n")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, slackWebhookMostBytes))
	if err != nil {
		plain(w, http.StatusBadRequest, "The Slack delivery could not be read.\n")
		return
	}
	secret, err := s.users.OpenFor(ctx, app.Verification, []byte(slackPlatformKey(hook)))
	if err != nil {
		plain(w, http.StatusServiceUnavailable, "The Slack verification secret is unavailable.\n")
		return
	}
	if slackmcp.VerifyPlatformSignature(r.Header, body, secret) != nil {
		plain(w, http.StatusForbidden, "The Slack delivery could not be verified.\n")
		return
	}
	delivery, err := decodeSlackDelivery(body, interactive)
	if err != nil {
		plain(w, http.StatusBadRequest, "The Slack delivery could not be read.\n")
		return
	}
	if delivery.Challenge != "" {
		plain(w, http.StatusOK, delivery.Challenge)
		return
	}
	if delivery.Occurrence == nil && !delivery.Uninstalled {
		w.WriteHeader(http.StatusOK)
		return
	}
	if delivery.App != app.App || delivery.Workspace != app.Workspace {
		plain(w, http.StatusForbidden, "The delivery is outside this Slack App or workspace.\n")
		return
	}
	if delivery.Uninstalled {
		app.Active = false
		raw, _ := json.Marshal(app)
		if _, err := s.cfg.Store.Put(ctx, slackPlatformKey(hook), raw, revision); err != nil {
			plain(w, http.StatusServiceUnavailable, "The Slack App removal could not be committed.\n")
			return
		}
	}
	if delivery.Occurrence != nil {
		if err := s.routeSlackDelivery(ctx, hook, app.Channels, &delivery); err != nil {
			plain(w, http.StatusServiceUnavailable, "The Slack delivery could not be committed.\n")
			return
		}
	}
	w.WriteHeader(http.StatusOK)
}

func slackWebhookContext(r *http.Request) (context.Context, context.CancelFunc, bool) {
	contentType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if contentType == "application/x-www-form-urlencoded" {
		ctx, cancel := context.WithTimeout(r.Context(), 2500*time.Millisecond)
		return ctx, cancel, true
	}
	return r.Context(), func() {}, false
}

func decodeSlackDelivery(body []byte, interactive bool) (slackmcp.PlatformDelivery, error) {
	if interactive {
		return slackmcp.DecodePlatformInteraction(body)
	}
	return slackmcp.DecodePlatformDelivery(body)
}

func (s *Service) routeSlackDelivery(ctx context.Context, hook string, channels []string, delivery *slackmcp.PlatformDelivery) error {
	source := delivery.Workspace + "/" + delivery.Channel
	if !slices.Contains(channels, source) {
		return nil
	}
	connection := "slack:" + strings.ToLower(hook)
	if delivery.Project != "" {
		return s.routeSlackProjectAnswer(ctx, connection, source, delivery)
	}
	return s.routePlatformOccurrence(ctx, connection, source, *delivery.Occurrence, nil)
}

func (s *Service) routeSlackProjectAnswer(ctx context.Context, connection, source string, delivery *slackmcp.PlatformDelivery) error {
	project, err := s.readEventProject(ctx, delivery.Project)
	if err != nil || project == nil || project.Events == nil {
		return err
	}
	answer, ok := slackmcp.ProjectAnswer(delivery.Occurrence)
	if !ok {
		return nil
	}
	scope := wire.ProjectDeliveryScope{OrganisationId: project.Events.Organisation, ProjectId: project.ID}
	question, bound := liveProjectChatQuestion(project, scope, answer.Question, s.now())
	if !bound || question.Post.Provider != slackmcp.Provider || !matchesProjectChatAnswer(&question.Post, &answer) {
		return nil
	}
	topic := string(question.Post.TopicId)
	verified := connectorroute.Source{Organisation: scope.OrganisationId, Connection: connection, ID: source, Active: true}
	if !allowsPlatformEvent(project, verified, topic) {
		return nil
	}
	allowed, err := s.platformActorAllowed(ctx, project, connection, delivery.Occurrence)
	if err != nil || !allowed {
		return err
	}
	return s.commitPlatformEvent(ctx, project.ID, verified, topic, *delivery.Occurrence, nil)
}
