package mcpevents

import (
	"encoding/json"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	// ExtensionID is the Events Beta capability advertised by server/discover.
	ExtensionID            = "io.modelcontextprotocol/events"
	BetaProtocolVersion    = "2026-07-28"
	protocolVersionMeta    = "io.modelcontextprotocol/protocolVersion"
	clientCapabilitiesMeta = "io.modelcontextprotocol/clientCapabilities"
)

// BetaRequestMeta opts this request in to the Events extension.
func BetaRequestMeta() map[string]any {
	var caps mcp.ClientCapabilities
	caps.AddExtension(ExtensionID, nil)
	return map[string]any{protocolVersionMeta: BetaProtocolVersion, clientCapabilitiesMeta: caps,
		"io.modelcontextprotocol/clientInfo": mcp.Implementation{Name: "Agent Loops", Version: "1"}}
}

func betaRequested(params json.RawMessage) (explicit, accepted bool) {
	var request struct {
		Meta map[string]json.RawMessage `json:"_meta"`
	}
	if json.Unmarshal(params, &request) != nil || request.Meta == nil {
		return false, false
	}
	rawVersion, explicit := request.Meta[protocolVersionMeta]
	if !explicit {
		return false, false
	}
	var version string
	var caps mcp.ClientCapabilities
	if json.Unmarshal(rawVersion, &version) != nil || version != BetaProtocolVersion ||
		json.Unmarshal(request.Meta[clientCapabilitiesMeta], &caps) != nil {
		return true, false
	}
	settings, ok := caps.Extensions[ExtensionID].(map[string]any)
	return true, ok && settings != nil
}
