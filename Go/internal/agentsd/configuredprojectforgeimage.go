package agentsd

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"

	"github.com/agentloops-dev/agent-loops/Go/internal/forgejomcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/gitlabmcp"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// configuredProjectForgeImage reads an image of a forge page (#10319) with the project connector's
// own root and token, after the read_image grant check. The machine's own GitLab, Forgejo or
// Bitbucket sign-in is not used, and its kept images are apart from the machine's. The redirect
// and token rules are those of forge/image: the token goes only to the connector's own image
// paths, and to none after a hop to another host.
func (d *Daemon) configuredProjectForgeImage(ctx context.Context, definition *wire.ProjectConnectorDefinition,
	call *wire.ForgeProjectExecute) (wire.ForgeImage, error) {
	var request wire.ForgeImageRequest
	if json.Unmarshal(call.Request, &request) != nil || !wire.ConfiguredProjectImageForge(definition.Kind) {
		return wire.ForgeImage{}, Invalid("Give a project forge image request.")
	}
	if len(request.Show) > 0 && deref(call.Person) == "" {
		return wire.ForgeImage{}, &Error{Code: CodeNotPermitted, Message: "Only your own clients can show a blocked image."}
	}
	host, err := d.projectImageHost(definition)
	if err != nil {
		return wire.ForgeImage{}, err
	}
	scope := "project " + call.Project + " " + call.Target.Account + " " + call.Repository
	return d.forgeImageFrom(ctx, request.URL, request.Show, scope, []forgeImageHost{publicAvatars{}, host})
}

// projectImageHost is the image host of a project's GitLab, Forgejo or Bitbucket connector, with
// the connector's root and its credential from this machine's secrets.
func (d *Daemon) projectImageHost(definition *wire.ProjectConnectorDefinition) (forgeImageHost, error) {
	secrets := d.secrets()
	missing := errors.New("this machine does not have the registered forge credential")
	value := strings.TrimSpace(secrets[definition.UserSecret])
	if value == "" || d.secretIsSealed("", definition.UserSecret) {
		return nil, missing
	}
	switch definition.Kind {
	case "gitlab":
		return gitlabImages{project: &projectImageAccess{root: gitlabmcp.BaseURL(deref(definition.Server)), authorization: "Bearer " + value}}, nil
	case "forgejo":
		return forgejoImages{project: &projectImageAccess{root: forgejomcp.BaseURL(deref(definition.Server)), authorization: "token " + value}}, nil
	case "bitbucket":
		emailName := deref(definition.IdentitySecret)
		email := strings.TrimSpace(secrets[emailName])
		if emailName != "" && (email == "" || d.secretIsSealed("", emailName)) {
			return nil, missing
		}
		// As the connector's API takes it: with the e-mail, an API token; without, an OAuth token.
		authorization := "Bearer " + value
		if email != "" {
			authorization = "Basic " + base64.StdEncoding.EncodeToString([]byte(email+":"+value))
		}
		return bitbucketImages{project: &projectImageAccess{authorization: authorization}}, nil
	}
	return nil, Invalid("Give a project forge image request.")
}
