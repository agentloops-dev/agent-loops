package controlplane

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strings"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/emailmcp"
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
	return projectConnectorList(project), nil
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
			if (index < 0 && definition == nil) || (index >= 0 && definition != nil && entries[index].Definition == *definition) {
				return nil, nil
			}
			next := *project
			next.Connectors = slices.Clone(entries)
			switch {
			case definition == nil:
				next.Connectors = slices.Delete(next.Connectors, index, index+1)
			case index >= 0:
				next.Connectors[index] = wire.ProjectConnector{
					Name: request.Name, Revision: int64(project.Rev) + 1, Definition: *definition,
				}
			default:
				if len(next.Connectors) >= projectConnectorsMost {
					return nil, fail(invalidParams, "This project has reached its connector limit.")
				}
				next.Connectors = append(next.Connectors, wire.ProjectConnector{
					Name: request.Name, Revision: int64(project.Rev) + 1, Definition: *definition,
				})
				slices.SortFunc(next.Connectors, func(a, b wire.ProjectConnector) int { return strings.Compare(a.Name, b.Name) })
			}
			changed = true
			return &next, nil
		})
		if err == nil && kept != nil {
			result = projectConnectorList(kept)
		}
		return err
	})
	if err == nil && changed {
		m.s.projectsChanged(request.Project, false)
	}
	return result, err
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
