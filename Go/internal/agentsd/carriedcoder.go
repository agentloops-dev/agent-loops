package agentsd

import (
	"context"
	"log"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/coderconnect"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// connectCoder is providers/oauth for coder-api (#9829, providers.carry/8): discover reads
// the deployment's sign-in methods; stage checks a token (or the Coder CLI's session here)
// and keeps it for 10 minutes; start and finish are Coder OAuth with PKCE S256. The
// verifier, the tokens and a confidential app's secret stay here. Never logged with a value.
func (c *carriedProviders) connectCoder(request *wire.ProviderOAuthCarry) wire.ProviderCarried {
	deployment, create := deref(request.Deployment), request.Create != nil && *request.Create
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	switch request.Op {
	case "discover":
		found, err := c.coder.Discover(ctx, deployment, create)
		if err != nil {
			return carriedFailure(err)
		}
		return carriedResult(wire.ProviderOAuthCarried{Discovered: &found}, nil)
	case "stage":
		id, cred, err := c.coder.Stage(ctx, deployment, deref(request.Method), deref(request.Token), create)
		if err != nil {
			log.Printf("providers: a Coder %s for %s was not staged: %v", deref(request.Method), deployment, err)
			return carriedFailure(err)
		}
		log.Printf("providers: staged a Coder %s for %s", cred.Method, cred.Deployment)
		summary := cred.Summary(coderconnect.StateChecking)
		return carriedResult(wire.ProviderOAuthCarried{Staged: &id, Coder: &summary, Account: optionalString(cred.Username)}, nil)
	case "start":
		address, state, err := c.coder.Start(ctx, deployment, deref(request.ClientId), deref(request.ClientSecret), create,
			deref(request.Origin))
		if err != nil {
			return carriedFailure(err)
		}
		log.Printf("providers: started a Coder OAuth connection for %s", deployment)
		return carriedResult(wire.ProviderOAuthCarried{URL: &address, State: &state}, nil)
	case "finish":
		provider := ""
		if request.Provider != nil {
			provider = string(*request.Provider)
		}
		if provider == "" {
			return carriedError("The control plane named no provider to keep the connection for.")
		}
		cred, err := c.coder.Finish(ctx, provider, deref(request.State), deref(request.Code), deref(request.Error))
		if err != nil {
			log.Printf("providers: the Coder OAuth connection for %s did not finish: %v", provider, err)
			return carriedFailure(err)
		}
		c.end(provider)
		log.Printf("providers: connected %s to Coder with OAuth", provider)
		summary := cred.Summary(coderconnect.StateConnected)
		return carriedResult(wire.ProviderOAuthCarried{Account: optionalString(cred.Username), Coder: &summary,
			SecretNames: []string{coderconnect.TokenSecret, coderconnect.ConnectionSecret}}, nil)
	}
	return carriedError("No Coder connection step is called " + request.Op + ".")
}
