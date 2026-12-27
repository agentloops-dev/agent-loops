package controlplane

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/agentloops-dev/agent-loops/Go/internal/betterstackmcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/emailmcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/gitremote"
	"github.com/agentloops-dev/agent-loops/Go/internal/googlechatmcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/projectforgeevents"
	"github.com/agentloops-dev/agent-loops/Go/internal/sentrymcp"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

const projectConnectorsMost = 16

var projectConnectorName = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)
var projectConnectorSecret = regexp.MustCompile(`^[A-Z_][A-Z0-9_]{0,63}$`)

// canEditProjectConnectors says the project is there for the person to change: the one
// person changes every project (#10657).
func (s *Service) canEditProjectConnectors(project *records.Project, user string) bool {
	return project != nil && !project.IsRemoved() && user != ""
}

func projectConnectorList(project *records.Project) wire.ProjectConnectors {
	return wire.ProjectConnectors{Connectors: append([]wire.ProjectConnector{}, project.Connectors...)}
}

// projectConnectorsAnswer is the project's connectors with its event sources and its leader (#10633).
func (m *Methods) projectConnectorsAnswer(ctx context.Context, project *records.Project) wire.ProjectConnectors {
	list := projectConnectorList(project)
	list.EventSources = m.projectConnectorEventSources(ctx, project)
	list.Leader = m.eventLeader(project)
	return list
}

// eventLeader is the machine and folder that hold the project's event lease now, or nil.
func (m *Methods) eventLeader(project *records.Project) *wire.ProjectEventLeader {
	if project.Events == nil || !m.liveLease(project.Events.Lease) {
		return nil
	}
	lease := project.Events.Lease
	leader := &wire.ProjectEventLeader{Machine: m.hostName(lease.Machine), Online: m.s.router.Reaches(lease.Machine)}
	if lease.Folder != "" {
		leader.Folder = &lease.Folder
	}
	return leader
}

func (m *Methods) liveLease(lease *records.ProjectEventLease) bool {
	return lease != nil && lease.Machine != "" && m.s.now().Before(lease.ExpiresAt)
}

// platformReadState says whether the leader answers reads of a platform connector (#10633). A
// credential on the leader is known only from its newest refusal, so no-credential is the leader's
// own word, not a check the control plane makes.
func (m *Methods) platformReadState(project *records.Project, provider string, hasHistory bool) string {
	if !m.liveLease(project.Events.Lease) {
		return "noLeader"
	}
	if !hasHistory {
		return "noHistory"
	}
	if !m.s.router.Reaches(project.Events.Lease.Machine) {
		return "leaderOffline"
	}
	for _, refusal := range project.Events.UserRefusals {
		if strings.EqualFold(refusal.Connector, provider) {
			if refusal.Reason == wire.UserConnectorRefusalReasonNoCredential {
				return "noCredential"
			}
			break
		}
	}
	return "ready"
}

func (m *Methods) projectConnectorEventSources(ctx context.Context, project *records.Project) []wire.ProjectConnectorEventSource {
	if project.Events == nil {
		return nil
	}
	state := project.Events
	sources := make([]wire.ProjectConnectorEventSource, 0, len(state.Routes))
	for _, topic := range slices.Sorted(maps.Keys(state.Routes)) {
		route := state.Routes[topic]
		provider, reference, _ := strings.Cut(route.Connection, ":")
		source := wire.ProjectConnectorEventSource{
			TopicId: topic, Provider: provider, Label: route.Label,
			Level: "platform", Owner: "Organisation", State: "unavailable",
		}
		if source.Label == "" {
			source.Label = route.Source
		}
		if len(projectPollNames(route.Connection)) != 0 {
			current := slices.ContainsFunc(project.Connectors, func(entry wire.ProjectConnector) bool {
				return entry.TopicId != nil && string(*entry.TopicId) == topic
			})
			if !current {
				continue
			}
			source.Provider, source.Level = strings.TrimPrefix(provider, "project-"), "project"
			source.Owner = m.s.personName(project.Owner)
			if source.Owner == "" {
				source.Owner = "Project owner"
			}
			m.pollingEventSourceStatus(&source, state.Lease, route.Active)
		} else if route.Active && m.s.cfg.ProjectEvents {
			m.platformEventSourceStatus(ctx, &source, route, reference, project)
		}
		sources = append(sources, source)
	}
	return sources
}

func (m *Methods) pollingEventSourceStatus(source *wire.ProjectConnectorEventSource, lease *records.ProjectEventLease, active bool) {
	if !active || !m.s.cfg.ProjectEvents {
		return
	}
	source.State = "waitingForLeader"
	if lease == nil || lease.Machine == "" || !m.s.now().Before(lease.ExpiresAt) {
		return
	}
	source.Machine = new(m.hostName(lease.Machine))
	if m.s.router.Reaches(lease.Machine) {
		source.State = "available"
	}
}

func (m *Methods) platformEventSourceStatus(ctx context.Context, source *wire.ProjectConnectorEventSource, route records.ProjectEventRoute, reference string, project *records.Project) {
	lease := project.Events.Lease
	if source.Provider != "whatsapp" {
		source.Read = new(m.platformReadState(project, source.Provider, true))
		if active, err := m.s.platformEventSourceActive(ctx, route); err == nil && active {
			source.State = "available"
		}
		return
	}
	endpoint, err := m.s.readWhatsAppPlatform(ctx, reference)
	if err != nil || endpoint == nil || endpoint.PhoneNumber != route.Source {
		return
	}
	// The leader keeps the history (#10629); with no leader among the receivers, nothing is kept.
	leader := m.s.whatsAppLeader(lease, endpoint)
	source.Read = new(m.platformReadState(project, source.Provider, leader != "" || !m.liveLease(lease)))
	if leader == "" {
		source.State = "waitingForLeader"
		return
	}
	source.Machine = new(m.hostName(leader))
	if m.s.router.Reaches(leader) {
		source.State = "available"
	}
}

func (s *Service) machineProjectConnectors(ctx context.Context, host, projectID string) (wire.ProjectConnectors, error) {
	project, err := s.readEventProject(ctx, projectID)
	if err != nil {
		return wire.ProjectConnectors{}, err
	}
	owner := s.ownerOf(host)
	if !s.canEditProjectConnectors(project, owner) {
		return wire.ProjectConnectors{}, fail(notInProject, "The machine cannot read this project's connectors.")
	}
	folders, err := s.eventFoldersOnHost(ctx, host)
	if err != nil {
		return wire.ProjectConnectors{}, err
	}
	if !folders[projectID] {
		return wire.ProjectConnectors{}, fail(notInProject, "The machine has no registered folder in the project.")
	}
	return wire.ProjectConnectors{Connectors: machineConnectors(project)}, nil
}

// machineConnectors supplies a project tool declaration separately from
// webhook authority. Each machine still has to approve the tool declaration.
func machineConnectors(project *records.Project) []wire.ProjectConnector {
	entries := projectConnectorList(project).Connectors
	if project.Events == nil {
		return entries
	}
	for _, entry := range entries {
		if entry.Name == "github" {
			return entries
		}
	}
	var repo string
	if project.Repository != nil {
		if remote, ok := gitremote.ParseAddress(project.Repository.URL); ok && remote.Host == "github.com" {
			repo = remote.Path
		}
	}
	var selected *wire.ProjectConnector
	for topic, route := range project.Events.Routes {
		if !route.Active || route.Label == "" || !strings.HasPrefix(route.Connection, "github:") || (repo != "" && repo != route.Label) {
			continue
		}
		if selected != nil {
			return entries
		}
		selected = &wire.ProjectConnector{Name: "github", Revision: max(1, route.Revision),
			TopicId:    new(wire.VerifiedEventTopicId(topic)),
			Definition: wire.ProjectConnectorDefinition{Kind: "github", Endpoint: route.Label}}
	}
	if selected != nil {
		entries = append(entries, *selected)
	}
	return entries
}

func (m *Methods) setProjectConnector(ctx context.Context, request wire.ProjectConnectorSet, user string) (wire.ProjectConnectors, error) {
	var result wire.ProjectConnectors
	if !wire.ValidProjectID(request.Project) || !projectConnectorName.MatchString(request.Name) || request.Revision < 0 {
		return result, fail(invalidParams, "Give a project, connector name and current revision.")
	}
	definition, err := cleanProjectConnector(request.Definition)
	if err != nil {
		return result, err
	}
	current, err := m.s.readEventProject(ctx, request.Project)
	if err != nil {
		return result, err
	}
	if !m.s.canEditProjectConnectors(current, user) {
		return result, fail(notInProject, "The project's connectors are unavailable to this caller.")
	}
	var organisation, topic string
	if definition != nil {
		if request.Revision == 0 && len(current.Connectors) >= projectConnectorsMost {
			return result, fail(invalidParams, "This project has reached its connector limit.")
		}
		if definition.Kind == "googlechat" {
			if err := m.s.reserveProjectChatSubscription(ctx, request.Project, request.Name, deref(definition.Subscription)); err != nil {
				return result, err
			}
		}
		organisation, topic, err = m.s.registerProjectEventTopic(ctx, "project-"+string(definition.Kind)+":"+request.Project, request.Name)
		if err != nil {
			return result, err
		}
	}
	var changed bool
	err = store.RetryConflicts(5, errors.New("project changed during connector setup"), func() error {
		changed = false
		kept, err := m.records.ChangeProject(ctx, request.Project, func(project *records.Project) (*records.Project, error) {
			if !m.s.canEditProjectConnectors(project, user) {
				return nil, fail(notInProject, "The project's connectors are unavailable to this caller.")
			}
			next, err := replaceProjectConnector(project, &request, definition, organisation, topic)
			changed = next != nil
			return next, err
		})
		if err == nil && kept != nil {
			result = m.projectConnectorsAnswer(ctx, kept)
		}
		return err
	})
	if err == nil && changed {
		m.s.projectsChanged(request.Project, false)
	}
	return result, err
}

func replaceProjectConnector(project *records.Project, request *wire.ProjectConnectorSet, definition *wire.ProjectConnectorDefinition,
	organisation, topic string) (*records.Project, error) {
	entries := project.Connectors
	index := slices.IndexFunc(entries, func(c wire.ProjectConnector) bool { return c.Name == request.Name })
	var revision int64
	if index >= 0 {
		if entries[index].Definition.Kind == "slack" || entries[index].Definition.Kind == "whatsapp" {
			return nil, fail(invalidParams, "Change the verified connector through platform setup.")
		}
		revision = entries[index].Revision
	}
	if revision != request.Revision {
		return nil, fail(changedElsewhere, "The connector changed. Read the current revision before saving.")
	}
	if (index < 0 && definition == nil) || (index >= 0 && definition != nil &&
		sameProjectConnectorDefinition(&entries[index].Definition, definition) && entries[index].TopicId != nil) {
		return nil, nil
	}
	next := *project
	next.Connectors = slices.Clone(entries)
	var prior string
	if index >= 0 && entries[index].TopicId != nil {
		prior = string(*entries[index].TopicId)
	}
	switch {
	case definition == nil:
		next.Connectors = slices.Delete(next.Connectors, index, index+1)
	case index >= 0:
		next.Connectors[index] = wire.ProjectConnector{
			Name: request.Name, Revision: int64(project.Rev) + 1, Definition: *definition,
			TopicId: new(wire.VerifiedEventTopicId(topic)),
		}
	default:
		if len(next.Connectors) >= projectConnectorsMost {
			return nil, fail(invalidParams, "This project has reached its connector limit.")
		}
		next.Connectors = append(next.Connectors, wire.ProjectConnector{
			Name: request.Name, Revision: int64(project.Rev) + 1, Definition: *definition,
			TopicId: new(wire.VerifiedEventTopicId(topic)),
		})
		slices.SortFunc(next.Connectors, func(a, b wire.ProjectConnector) int { return strings.Compare(a.Name, b.Name) })
	}
	if err := setProjectConnectorRoute(&next, request.Name, organisation, topic, prior, definition); err != nil {
		return nil, err
	}
	return &next, nil
}

func setProjectConnectorRoute(project *records.Project, name, organisation, topic, prior string, definition *wire.ProjectConnectorDefinition) error {
	if topic == "" && prior == "" {
		return nil
	}
	state := records.ProjectEventState{Organisation: organisation}
	if project.Events != nil {
		state = *project.Events
	}
	if topic != "" && state.Organisation != organisation {
		return fail(notPermitted, "The connector is outside the project's organisation.")
	}
	state.Routes = maps.Clone(state.Routes)
	if state.Routes == nil {
		state.Routes = map[string]records.ProjectEventRoute{}
	}
	if prior != "" && prior != topic {
		route := state.Routes[prior]
		route.Active = false
		state.Routes[prior] = route
	}
	if topic != "" {
		if _, exists := state.Routes[topic]; !exists && len(state.Routes) >= projectEventMostRoutes {
			return fail(invalidParams, "The project has too many event routes.")
		}
		state.Routes[topic] = records.ProjectEventRoute{Active: true, Source: name,
			Connection: fmt.Sprintf("project-%s:%s:%d", definition.Kind, project.ID, project.Rev+1)}
		if definition.Kind != "email" {
			route := state.Routes[topic]
			route.Label = definition.Endpoint
			state.Routes[topic] = route
		}
	}
	// A changed mailbox must start with a new cursor. A staged segment from the
	// old connection can finish publishing but cannot start a new project run.
	state.Subscriptions = maps.Clone(state.Subscriptions)
	for _, candidate := range []string{topic, prior} {
		connection := state.Routes[candidate].Connection
		for _, event := range projectPollNames(connection) {
			subscription := projectPollSubscription(connection, name, event)
			if checkpoint, exists := state.Subscriptions[subscription]; exists {
				checkpoint.Cursor, checkpoint.TruncatedAt = nil, nil
				state.Subscriptions[subscription] = checkpoint
			}
		}
	}
	if state.Lease != nil {
		state.Lease = &records.ProjectEventLease{Generation: state.Lease.Generation}
	}
	project.Events = &state
	return nil
}

func projectPollSubscription(connection, name, event string) string {
	kind, _, _ := strings.Cut(strings.TrimPrefix(connection, "project-"), ":")
	if len(projectPollNames(connection)) > 1 {
		return kind + ":" + name + ":" + event
	}
	return kind + ":" + name
}

func projectPollNames(connection string) []string {
	if provider, ok := projectforgeevents.ForConnection(connection); ok {
		return provider.EventNames()
	}
	switch {
	case strings.HasPrefix(connection, "project-email:"):
		return []string{emailmcp.EventName}
	case strings.HasPrefix(connection, "project-googlechat:"):
		return []string{googlechatmcp.MessageEvent}
	case strings.HasPrefix(connection, "project-sentry:"):
		return sentrymcp.EventNames()
	case strings.HasPrefix(connection, "project-betterstack:"):
		return betterstackmcp.EventNames()
	default:
		return nil
	}
}

func (s *Service) projectConnectorPolls(ctx context.Context, machine string, request wire.ProjectEventLeaseRequest) (wire.ProjectEventPolls, error) {
	result := wire.ProjectEventPolls{Polls: []wire.ProjectEventPoll{}}
	project, err := s.readEventProject(ctx, request.Scope.ProjectId)
	if err != nil {
		return result, err
	}
	if !s.canHearProjectEvents(machine, project, request.Scope.OrganisationId) {
		return result, fail(notPermitted, "This machine cannot read the project's polling state.")
	}
	lease := project.Events.Lease
	hasGrant := request.Generation != nil
	if hasGrant && (lease == nil || lease.Machine != machine || lease.Folder != request.FolderId ||
		lease.Generation != int64(*request.Generation) || !s.now().Before(lease.ExpiresAt)) {
		return result, fail(notPermitted, "This folder does not hold the current project event lease.")
	}
	joined, err := s.eventFolderIsOnHost(ctx, machine, project.ID, request.FolderId)
	if err != nil {
		return result, err
	}
	if !joined {
		return result, fail(notPermitted, "This folder is not registered in the project.")
	}
	for i := range project.Connectors {
		entry := &project.Connectors[i]
		if entry.TopicId == nil {
			continue
		}
		route := project.Events.Routes[string(*entry.TopicId)]
		if !route.Active || route.Source != entry.Name {
			continue
		}
		result.Polls = append(result.Polls, s.projectConnectorReadyPolls(ctx, project, entry, &route, hasGrant)...)
	}
	return result, nil
}

func (s *Service) projectConnectorReadyPolls(ctx context.Context, project *records.Project, entry *wire.ProjectConnector,
	route *records.ProjectEventRoute, hasGrant bool) []wire.ProjectEventPoll {
	var polls []wire.ProjectEventPoll
	names := projectPollNames(route.Connection)
	for _, event := range names {
		if !s.openProjectChatQuestions(project, entry) && !s.projectPollHasListener(ctx, project, *entry.TopicId, event) {
			continue
		}
		subscription := projectPollSubscription(route.Connection, entry.Name, event)
		poll := wire.ProjectEventPoll{Connector: entry.Name, Revision: entry.Revision, SubscriptionId: subscription,
			Source: wire.ProjectEventSource{ConnectionId: route.Connection, TopicId: *entry.TopicId}}
		if hasGrant {
			poll.Cursor = project.Events.Subscriptions[subscription].Cursor
		}
		if len(names) > 1 {
			poll.Event = new(event)
		}
		polls = append(polls, poll)
	}
	return polls
}

func (s *Service) openProjectChatQuestions(project *records.Project, entry *wire.ProjectConnector) bool {
	if entry.Definition.Kind != googlechatmcp.Provider {
		return false
	}
	now := s.now()
	for _, q := range project.Events.ChatQuestions { //nolint:gocritic // rangeValCopy: each bounded map entry is read once.
		if q.Post.TopicId == *entry.TopicId && q.Post.Revision == entry.Revision && q.Answer == nil && now.Before(q.ExpiresAt) {
			return true
		}
	}
	return false
}

func (s *Service) projectPollHasListener(ctx context.Context, project *records.Project, topic wire.VerifiedEventTopicId, name string) bool {
	for _, workflow := range project.Events.Workflows {
		if slices.Contains(workflow.Triggers[string(topic)], name) {
			return true
		}
	}
	wait := wire.ProjectEventWait{
		Scope:   wire.ProjectDeliveryScope{OrganisationId: project.Events.Organisation, ProjectId: project.ID},
		TopicId: topic, Name: name,
	}
	return s.hasLocalProjectWait(&wait) || s.mesh != nil && s.mesh.hasPeerProjectWait(ctx, &wait)
}

func (s *Service) hasLocalProjectWait(wanted *wire.ProjectEventWait) bool {
	s.polls.mu.Lock()
	defer s.polls.mu.Unlock()
	for host, waits := range s.polls.projectWaits {
		if s.router.Holds(host) && slices.ContainsFunc(waits, func(wait wire.ProjectEventWait) bool {
			return wait.Matches(wanted.Scope, wanted.TopicId, wanted.Name)
		}) {
			return true
		}
	}
	return false
}

func cleanProjectConnector(definition *wire.ProjectConnectorDefinition) (*wire.ProjectConnectorDefinition, error) {
	if definition == nil {
		return nil, nil
	}
	if provider, ok := projectforgeevents.For(string(definition.Kind)); ok {
		identity := deref(definition.IdentitySecret)
		if !provider.ValidScope(definition.Endpoint) || !provider.ValidSite(deref(definition.Server)) ||
			!projectConnectorSecret.MatchString(definition.UserSecret) || definition.PasswordSecret != "" || definition.Subscription != nil ||
			identity != "" && (provider.IdentityEnv == "" || !projectConnectorSecret.MatchString(identity)) {
			return nil, fail(invalidParams, "Give a repository, an allowed HTTPS server and local forge secret names.")
		}
		clean := *definition
		return &clean, nil
	}
	if definition.Server != nil || definition.IdentitySecret != nil {
		return nil, fail(invalidParams, "This connector does not take forge server settings.")
	}
	if definition.Kind == "sentry" {
		if _, _, ok := sentrymcp.ParseProjectEndpoint(definition.Endpoint); !ok || !projectConnectorSecret.MatchString(definition.UserSecret) ||
			definition.PasswordSecret != "" || definition.Subscription != nil {
			return nil, fail(invalidParams, "Give the Sentry organisation, project and local event token secret name.")
		}
		clean := *definition
		return &clean, nil
	}
	if definition.Kind == "betterstack" {
		if _, _, ok := betterstackmcp.ParseProjectEndpoint(definition.Endpoint); !ok || !projectConnectorSecret.MatchString(definition.UserSecret) ||
			definition.PasswordSecret != "" || definition.Subscription != nil {
			return nil, fail(invalidParams, "Give the Better Stack team, monitor ID and local Uptime token secret name.")
		}
		clean := *definition
		return &clean, nil
	}
	if definition.Kind == "googlechat" {
		if !googlechatmcp.ValidProjectScope(definition.Endpoint, deref(definition.Subscription)) ||
			!projectConnectorSecret.MatchString(definition.UserSecret) || definition.PasswordSecret != "" {
			return nil, fail(invalidParams, "Give the Google Chat space, dedicated Pub/Sub subscription and credentials secret name.")
		}
		clean := *definition
		return &clean, nil
	}
	if string(definition.Kind) != "email" || len(definition.Endpoint) > 512 ||
		!projectConnectorSecret.MatchString(definition.UserSecret) || !projectConnectorSecret.MatchString(definition.PasswordSecret) ||
		definition.UserSecret == definition.PasswordSecret {
		return nil, fail(invalidParams, "Give an Email server and separate secret names for its user and password.")
	}
	address, security, err := emailmcp.ParseServer(definition.Endpoint)
	if err != nil || security == emailmcp.Insecure {
		return nil, fail(invalidParams, "Give an IMAP server that uses TLS or STARTTLS.")
	}
	clean := *definition
	clean.Endpoint = emailmcp.ServerURL(address, security)
	clean.Subscription = nil
	return &clean, nil
}

func sameProjectConnectorDefinition(a, b *wire.ProjectConnectorDefinition) bool {
	return a.Kind == b.Kind && a.Endpoint == b.Endpoint && a.UserSecret == b.UserSecret &&
		a.PasswordSecret == b.PasswordSecret && deref(a.Subscription) == deref(b.Subscription) &&
		deref(a.Server) == deref(b.Server) && deref(a.IdentitySecret) == deref(b.IdentitySecret)
}

// store-bounds: kind=key-value; size=256 bytes; age=until-deleted; applied=on write
const projectChatSubscriptionPrefix = "v1/project-events/chat-subscriptions/"

func (s *Service) reserveProjectChatSubscription(ctx context.Context, project, connector, subscription string) error {
	key := fmt.Sprintf("%s%x.json", projectChatSubscriptionPrefix, sha256.Sum256([]byte(subscription)))
	reservation := []byte(project + "/" + connector)
	if _, err := s.cfg.Store.Put(ctx, key, reservation, store.Absent); err != nil {
		held, readErr := s.cfg.Store.Get(ctx, key)
		if readErr == nil && held != nil {
			if bytes.Equal(held.Data, reservation) {
				return nil
			}
			return fail(notPermitted, "That Pub/Sub subscription is reserved for another project connector.")
		}
		return err
	}
	return nil
}
