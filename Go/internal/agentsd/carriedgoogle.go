package agentsd

import (
	"encoding/json"
	"log"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/providers"
	"github.com/agentloops-dev/agent-loops/Go/internal/workspacecommands"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// googleMetadataWait bounds the ask of the metadata server: on a machine that is not a
// Compute Engine VM, its name does not resolve, or nothing answers.
const googleMetadataWait = 3 * time.Second

// connectGoogle is providers/oauth for gcp-compute-api (#9932, providers.carry/12):
// discover says whether this machine is a Compute Engine VM with an attached service
// account, then the key. Nothing is kept.
func (c *carriedProviders) connectGoogle(request *wire.ProviderOAuthCarry) wire.ProviderCarried {
	if request.Op != "discover" {
		return carriedError("Google Compute Engine connects with a service account key or this machine’s identity here.")
	}
	methods := []wire.ProviderConnectMethod{}
	if identity, ok := workspacecommands.AttachedGoogle(c.googleMetadata, nil, googleMetadataWait); ok {
		attached := wire.ProviderConnectMethod{Method: providers.CredentialAttached, Available: true,
			Account: &identity.Account, Project: optionalString(identity.Project)}
		if !workspacecommands.GoogleScopesAllowCompute(identity.Scopes) {
			attached.Available = false
			attached.Reason = optionalString("This VM’s access scopes leave out Compute Engine. An admin stops the VM, sets its access scopes to allow Compute Engine (or full access to all Cloud APIs), and starts it again.")
		}
		methods = append(methods, attached)
		log.Printf("providers: this machine has an attached Google identity (compute allowed %v)", attached.Available)
	}
	methods = append(methods, wire.ProviderConnectMethod{Method: providers.CredentialServiceAccountKey, Available: true,
		Page: optionalString("https://console.cloud.google.com/iam-admin/serviceaccounts")})
	return carriedResult(wire.ProviderOAuthCarried{Discovered: &wire.ProviderDiscovered{
		Deployment: "https://compute.googleapis.com", Methods: methods}}, nil)
}

// googleCoded gives a gcp-compute-api provider's refusal its credential state (#9932,
// specs/7796-gce-guided-setup §3.4): disconnected, scope_missing, api_disabled,
// permission_denied or billing_disabled.
func googleCoded(out *wire.ProviderCarried, record json.RawMessage) {
	if out.Error == nil || out.Code != nil || !strings.Contains(string(record), providers.GooglePreset) {
		return
	}
	var r providers.ProviderRecord
	if json.Unmarshal(record, &r) != nil {
		return
	}
	if preset, _ := r.Commands.(map[string]any)["preset"].(string); preset != providers.GooglePreset {
		return
	}
	if code := workspacecommands.GoogleRefusalCode(*out.Error); code != "" {
		out.Code = &code
	}
}
