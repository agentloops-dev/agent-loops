package controlplane

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/emailmcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/gitremote"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

const projectConnectorsMost = 16

var projectConnectorName = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)
var projectConnectorSecret = regexp.MustCompile(`^[A-Z_][A-Z0-9_]{0,63}$`)

func (s *Service) canEditProjectConnectors(project *records.Project, user string, admin bool) bool {
	return project != nil && !project.IsRemoved() && user != "" && !s.suspended(user) && (admin || project.Owner == user)
}

func projectConnectorList(project *records.Project) wire.ProjectConnectors {
	return wire.ProjectConnectors{Connectors: append([]wire.ProjectConnector{}, project.Connectors...)}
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
		if provider == "project-email" {
			// Replaced email revisions have distinct topics. Show the current one.
			current := slices.ContainsFunc(project.Connectors, func(entry wire.ProjectConnector) bool {
				return entry.TopicId != nil && string(*entry.TopicId) == topic
			})
			if !current {
				continue
			}
			source.Provider, source.Level = "email", "project"
			source.Owner = m.s.personName(project.Owner)
			if source.Owner == "" {
				source.Owner = "Project owner"
			}
			if route.Active && m.s.cfg.ProjectEventKafka != nil {
				source.State = "waitingForLeader"
				if lease := state.Lease; lease != nil && lease.Machine != "" && m.s.now().Before(lease.ExpiresAt) {
					name := m.hostName(lease.Machine)
					source.Machine = &name
					if m.s.router.Reaches(lease.Machine) {
						source.State = "available"
					}
				}
			}
		} else if route.Active && m.s.cfg.ProjectEventKafka != nil {
			switch provider {
			case "whatsapp":
				endpoint, err := m.s.readWhatsAppPlatform(ctx, reference)
				if err == nil && endpoint != nil && endpoint.PhoneNumber == route.Source {
					name := m.hostName(endpoint.Receiver)
					source.Machine = &name
					if m.s.router.Reaches(endpoint.Receiver) {
						source.State = "available"
					}
				}
			default:
				if active, err := m.s.platformEventSourceActive(ctx, route); err == nil && active {
					source.State = "available"
				}
			}
		}
		sources = append(sources, source)
	}
	return sources
}

func (s *Service) machineProjectConnectors(ctx context.Context, host, projectID string) (wire.ProjectConnectors, error) {
	project, err := s.readEventProject(ctx, projectID)
	if err != nil {
		return wire.ProjectConnectors{}, err
	}
	owner := s.ownerOf(host)
	if !s.canEditProjectConnectors(project, owner, false) {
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

func (m *Methods) setProjectConnector(ctx context.Context, request wire.ProjectConnectorSet, user string, admin bool) (wire.ProjectConnectors, error) {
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
	if !m.s.canEditProjectConnectors(current, user, admin) {
		return result, fail(notInProject, "The project's connectors are unavailable to this caller.")
	}
	var organisation, topic string
	if definition != nil {
		if request.Revision == 0 && len(current.Connectors) >= projectConnectorsMost {
			return result, fail(invalidParams, "This project has reached its connector limit.")
		}
		organisation, topic, err = m.s.registerProjectEventTopic(ctx, "project-email:"+request.Project, request.Name)
		if err != nil {
			return result, err
		}
	}
	var changed bool
	err = store.RetryConflicts(5, errors.New("project changed during connector setup"), func() error {
		changed = false
		kept, err := m.records.ChangeProject(ctx, request.Project, func(project *records.Project) (*records.Project, error) {
			if !m.s.canEditProjectConnectors(project, user, admin) {
				return nil, fail(notInProject, "The project's connectors are unavailable to this caller.")
			}
			entries := project.Connectors
			index := slices.IndexFunc(entries, func(c wire.ProjectConnector) bool { return c.Name == request.Name })
			var revision int64
			if index >= 0 {
				revision = entries[index].Revision
			}
			if revision != request.Revision {
				return nil, fail(changedElsewhere, "The connector changed. Read the current revision before saving.")
			}
			result = projectConnectorList(project)
			if (index < 0 && definition == nil) || (index >= 0 && definition != nil &&
				entries[index].Definition == *definition && entries[index].TopicId != nil) {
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
			if err := setProjectConnectorRoute(&next, request.Name, organisation, topic, prior); err != nil {
				return nil, err
			}
			changed = true
			return &next, nil
		})
		if err == nil && kept != nil {
			result = projectConnectorList(kept)
			result.EventSources = m.projectConnectorEventSources(ctx, kept)
		}
		return err
	})
	if err == nil && changed {
		m.s.projectsChanged(request.Project, false)
	}
	return result, err
}

func setProjectConnectorRoute(project *records.Project, name, organisation, topic, prior string) error {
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
	if topic == "" {
		route := state.Routes[prior]
		route.Active = false
		state.Routes[prior] = route
	} else {
		if _, exists := state.Routes[topic]; !exists && len(state.Routes) >= projectEventMostRoutes {
			return fail(invalidParams, "The project has too many event routes.")
		}
		state.Routes[topic] = records.ProjectEventRoute{Active: true, Source: name,
			Connection: fmt.Sprintf("project-email:%s:%d", project.ID, project.Rev+1)}
	}
	// A changed mailbox must start with a new cursor. A staged segment from the
	// old connection can finish publishing but cannot start a new project run.
	state.Subscriptions = maps.Clone(state.Subscriptions)
	subscription := projectEmailSubscription(name)
	if checkpoint, exists := state.Subscriptions[subscription]; exists {
		checkpoint.Cursor, checkpoint.TruncatedAt = nil, nil
		state.Subscriptions[subscription] = checkpoint
	}
	if state.Lease != nil {
		state.Lease = &records.ProjectEventLease{Generation: state.Lease.Generation}
	}
	project.Events = &state
	return nil
}

func projectEmailSubscription(name string) string { return "email:" + name }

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
		if entry.TopicId == nil || !s.projectPollHasListener(project, *entry.TopicId) {
			continue
		}
		route := project.Events.Routes[string(*entry.TopicId)]
		if !route.Active || route.Source != entry.Name {
			continue
		}
		subscription := projectEmailSubscription(entry.Name)
		var cursor *string
		if hasGrant {
			cursor = project.Events.Subscriptions[subscription].Cursor
		}
		result.Polls = append(result.Polls, wire.ProjectEventPoll{Connector: entry.Name, Revision: entry.Revision,
			SubscriptionId: subscription, Cursor: cursor,
			Source: wire.ProjectEventSource{ConnectionId: route.Connection, TopicId: *entry.TopicId}})
	}
	return result, nil
}

func (s *Service) projectPollHasListener(project *records.Project, topic wire.VerifiedEventTopicId) bool {
	for _, workflow := range project.Events.Workflows {
		if slices.Contains(workflow.Triggers[string(topic)], emailmcp.EventName) {
			return true
		}
	}
	scope := wire.ProjectDeliveryScope{OrganisationId: project.Events.Organisation, ProjectId: project.ID}
	s.bus.mu.Lock()
	defer s.bus.mu.Unlock()
	for _, waits := range s.bus.projectWaits {
		if slices.ContainsFunc(waits, func(wait wire.ProjectEventWait) bool { return wait.Matches(scope, topic, emailmcp.EventName) }) {
			return true
		}
	}
	return false
}

func cleanProjectConnector(definition *wire.ProjectConnectorDefinition) (*wire.ProjectConnectorDefinition, error) {
	if definition == nil {
		return nil, nil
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
	return &clean, nil
}
