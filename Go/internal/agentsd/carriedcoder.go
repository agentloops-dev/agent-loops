package agentsd

import (
	"context"
	"encoding/json"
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

// carryCoder is providers/carry's coder_options, coder_create and coder_lookup (#9830,
// providers.carry/9), and coder_ready and coder_install (#9831, providers.carry/10) and
// coder_install_watch (#9892; an older carrier refuses it, and the join wait goes on), their
// arguments in options. A create's or a lookup's result is always
// a CreateResult, also when it failed: its sent says whether Coder may have made a workspace.
func (c *carriedProviders) carryCoder(provider string, request *wire.ProviderCarry) wire.ProviderCarried {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	switch request.Call {
	case "coder_options":
		var ask coderconnect.OptionsAsk
		if len(request.Options) > 0 && json.Unmarshal(request.Options, &ask) != nil {
			return carriedError("The Coder options asked for are not valid.")
		}
		options, err := c.coder.Options(ctx, provider, ask)
		if err != nil {
			return carriedFailure(err)
		}
		return carriedResult(options, nil)
	case "coder_create", "coder_lookup":
		var ask coderconnect.CreateAsk
		if json.Unmarshal(request.Options, &ask) != nil || ask.Operation == "" {
			return carriedError("The Coder operation sent is not valid.")
		}
		var out coderconnect.CreateResult
		if request.Call == "coder_create" {
			out = c.coder.Create(ctx, provider, &ask)
		} else {
			out = c.coder.Lookup(ctx, provider, &ask)
		}
		// The operation's ID and outcome only: never a parameter's value.
		log.Printf("providers: %s %s for %s: %s", request.Call, ask.Operation, provider, out.Outcome)
		return carriedResult(out, nil)
	case "coder_ready", "coder_install", "coder_install_watch":
		// A set-up (#9831, providers.carry/10): its own deadlines, not the call's 2 minutes.
		var ask coderconnect.SetupAsk
		if json.Unmarshal(request.Options, &ask) != nil || ask.Operation == "" || ask.Workspace == "" {
			return carriedError("The Coder set-up sent is not valid.")
		}
		var out coderconnect.SetupResult
		switch request.Call {
		case "coder_ready":
			out = c.coder.Ready(context.Background(), provider, &ask)
		case "coder_install":
			out = c.coder.Install(context.Background(), provider, &ask)
		default:
			out = c.coder.Watch(context.Background(), provider, &ask)
		}
		// The operation, the target and what happened: never the install line or a token.
		log.Printf("providers: %s %s for %s at %s: checked=%t installing=%t ended=%t exit=%d %s", request.Call, ask.Operation,
			provider, out.Target, out.Checked, out.Installing, out.Ended, out.Exit, out.Code)
		return carriedResult(out, nil)
	}
	return carriedError("No Coder call is called " + request.Call + ".")
}
