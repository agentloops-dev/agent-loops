package agentsd

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/googlechatmcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/whatsappmcp"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func TestProjectChatFilterRegistrationUsesTheVerifiedProvider(t *testing.T) {
	const topic = "urn:agentloops:topic:org:chat"
	for _, tc := range []struct {
		name, provider string
		want           []string
	}{
		{"Google Chat", googlechatmcp.ProjectProvider, []string{googlechatmcp.ProjectProvider}},
		{"WhatsApp", whatsappmcp.Provider, []string{whatsappmcp.Provider}},
		{"no provider", "", []string{whatsappmcp.Provider, googlechatmcp.ProjectProvider}},
		{"unsupported provider", "slack", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			keys := map[string]json.RawMessage{"topic": mustRaw(topic), "text": mustRaw("start *")}
			if tc.provider != "" {
				keys["provider"] = mustRaw(tc.provider)
			}
			trigger := wire.WorkflowTrigger{Unrecognised: &wire.WorkflowTriggerStoredUnrecognised{
				Name: googlechatmcp.MessageEvent, Keys: keys,
			}}
			got := verifiedProjectTriggers([]wire.WorkflowTrigger{trigger})
			providers := make([]string, 0, len(got))
			for _, registered := range got {
				if registered.TopicId != topic || registered.Name != googlechatmcp.MessageEvent || registered.Provider == nil {
					t.Fatalf("unexpected registration: %+v", registered)
				}
				providers = append(providers, *registered.Provider)
			}
			if !slices.Equal(providers, tc.want) {
				t.Fatalf("providers = %v, want %v", providers, tc.want)
			}
		})
	}
}
