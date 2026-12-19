package policylayers

import "github.com/agentloops-dev/agent-loops/Go/wire"

// WithCaps fills each rule's cap and capLine for the layer a client edits, the lowest of
// the layers eff was resolved from (data-model.md "EffectiveRule"): the tightest value of
// the layers above it, and the line that names the layer deciding it, such as "Acme: at
// most Approve for me". A client dims what is looser than the cap (FR-019); the machine
// still decides (research R12). above is the layers over the edited one, top down.
func WithCaps(eff *wire.EffectivePolicy, above []Layer) wire.EffectivePolicy {
	out := *eff
	if len(above) == 0 {
		return out
	}
	capped := Resolve(above)
	for i := range out.Rules {
		for _, c := range capped.Rules {
			if c.Rule != out.Rules[i].Rule || c.Decides == nil {
				continue
			}
			if t, ok := trailerForRule(c.Rule); ok && !trailerCapBinds(t, c.Words) {
				continue
			}
			line := CapLine(c.Rule, *c.Decides, c.Words)
			out.Rules[i].Cap = c.Value
			out.Rules[i].CapLine = &line
		}
	}
	return out
}

// CapLine is a capped row's line in the clients' words (contracts/policy-layers-api.md,
// "Client words"): the layer's name, then the value it allows.
func CapLine(rule wire.PolicyRuleName, layer wire.PolicyLayerRef, words string) string {
	if t, ok := trailerForRule(rule); ok {
		return trailerLayerName(layer) + ": " + trailerCapPhrase(t)
	}
	return LayerName(layer) + ": " + capPhrase(rule, words)
}

// LayerName is how a line names a layer: the organisation's or the folder's own name, and
// "Your policy" for the person's (#3150's words).
func LayerName(layer wire.PolicyLayerRef) string {
	if layer.Kind == "you" {
		return "Your policy"
	}
	return layer.Name
}

func capPhrase(rule wire.PolicyRuleName, words string) string {
	switch rule { //nolint:exhaustive // every other rule is a cap: "at most"
	case wire.PolicyRuleNameRuntimes, wire.PolicyRuleNameMarketplacesAllowed, wire.PolicyRuleNameEnvironment:
		return "only " + words
	case wire.PolicyRuleNameArchiveMyChats, wire.PolicyRuleNameMarketplacesCustomServers, wire.PolicyRuleNameConnectorTools:
		return words
	}
	return "at most " + words
}
