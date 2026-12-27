package controlplane

import (
	"context"
	"net/http"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/scim"
)

// SCIM groups (#1002) went with groups (#10655): the provider is told this control plane keeps
// none, and reading them finds none. SCIM's users are as before.

// errNoGroups is the answer to a group change.
var errNoGroups = &scim.Error{Status: http.StatusNotImplemented, Detail: "This control plane keeps no groups."}

func (d scimDirectory) Groups(context.Context, string, func(scim.Group) bool) ([]scim.Group, error) {
	return []scim.Group{}, nil
}

func (d scimDirectory) Group(context.Context, string, string) (*scim.Group, error) { return nil, nil }

func (d scimDirectory) CreateGroup(context.Context, scim.Caller, scim.Group) (*scim.Group, error) { //nolint:gocritic // hugeParam: the interface it fills fixes its signature
	return nil, errNoGroups
}

func (d scimDirectory) ReplaceGroup(context.Context, scim.Caller, scim.Group) (*scim.Group, error) { //nolint:gocritic // hugeParam: the interface it fills fixes its signature
	return nil, errNoGroups
}

func (d scimDirectory) DeleteGroup(context.Context, scim.Caller, string) error { return errNoGroups }
