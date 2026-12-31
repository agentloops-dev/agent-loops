package agentsd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/awsconnect"
	"github.com/agentloops-dev/agent-loops/Go/internal/coderconnect"
	"github.com/agentloops-dev/agent-loops/Go/internal/codespacessh"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/hostinstall"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/providers"
	"github.com/agentloops-dev/agent-loops/Go/internal/provideroauth"
	"github.com/agentloops-dev/agent-loops/Go/internal/workspacecommands"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// carriedProviders are the machine providers this machine carries (#3398): the control
// plane keeps each one's record, never a secret, and asks this machine on channel 0 to call
// it. Its server runs here, with the secrets kept here in
// ~/.agents-secrets/provider-secrets.json (0600).
type carriedProviders struct {
	mu    sync.Mutex
	held  map[string]*carriedConnection
	store *providers.Secrets
	// The providers here connected with OAuth (#6072): their verifiers, refreshes and revokes.
	oauth *provideroauth.Carrier
	// The guided Coder connections here (#9829): discovery, staged tokens, Coder OAuth.
	coder *coderconnect.Carrier
	// The guided AWS EC2 connections here (#9950): staged attempts and sessions in memory.
	aws *awsconnect.Carrier
	// googleMetadata is the Compute Engine metadata server's address (#9932);
	// workspacecommands.GoogleMetadata when "".
	googleMetadata string
	home           string
	dataDir        string
	// The codespaces this machine keeps awake while their machines work (#4637).
	awake awake
	// rootBoot is the lines that run the person's root.sh on a machine this one makes (#7154),
	// and what was sent; none when there is no root.sh. An error stops the make.
	rootBoot func() (string, *providers.RootBootSent, error)
}

// carriedConnection is a provider's server, as the record it was made from says.
type carriedConnection struct {
	record     []byte
	connection *providers.Connection
}

// carriedCallTimeout bounds one call: a start or stop has the contract's long timeout,
// and a little more for its server to start.
var carriedCallTimeout = providers.StandardCalls.Long + time.Minute

func (d *Daemon) carried() *carriedProviders {
	d.carriedOnce.Do(func() {
		home := d.personalHome()
		if home == "" {
			home, _ = os.UserHomeDir()
		}
		store := providers.NewSecrets(filepath.Join(home, ".agents-secrets"))
		d.carriedHeld = &carriedProviders{held: map[string]*carriedConnection{}, home: home,
			dataDir: d.machineSettingPath("providers"), store: store, oauth: provideroauth.NewCarrier(store), coder: coderconnect.NewCarrier(store),
			aws: awsconnect.NewCarrier(store), rootBoot: d.rootBootForMake}
		// A guided Coder set-up's coder ssh (#9831): the person's coder on the search path.
		d.carriedHeld.coder.CLI = func() string { return forgeCLI("coder") }
	})
	return d.carriedHeld
}

// carries says this machine carries the provider id: it has its server running here.
func (c *carriedProviders) carries(id string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.held[id] != nil
}

// carriedMethods are the asks askedProvider answers on channel 0, which no client can send:
// said in machine/hello as providers.carry/1 and, for providers/ssh keepAwake (#4637), /2,
// so the control plane asks only a host that has them; providers/oauth (#6072) is /3.
var carriedMethods = []string{wire.CallProvidersCarry.Name, wire.CallProvidersForget.Name,
	wire.CallProvidersKeepSecrets.Name, wire.CallProvidersOauth.Name, wire.CallProvidersSSH.Name, wire.CallProvidersAws.Name}

// askedProvider answers a providers/* ask; false for any other method.
func (d *Daemon) askedProvider(method string, params json.RawMessage) (any, bool) {
	c := d.carried()
	switch method {
	case wire.CallProvidersCarry.Name:
		var request wire.ProviderCarry
		if err := json.Unmarshal(params, &request); err != nil {
			return carriedError("The control plane's request was not understood."), true
		}
		return c.carry(request), true
	case wire.CallProvidersKeepSecrets.Name:
		var request wire.ProviderSecretsKeep
		if err := json.Unmarshal(params, &request); err != nil {
			return carriedError("The control plane's request was not understood."), true
		}
		return c.keep(request), true
	case wire.CallProvidersForget.Name:
		var request wire.ProviderForget
		if err := json.Unmarshal(params, &request); err != nil {
			return carriedError("The control plane's request was not understood."), true
		}
		return c.forget(string(request.Provider)), true
	case wire.CallProvidersOauth.Name:
		var request wire.ProviderOAuthCarry
		if err := json.Unmarshal(params, &request); err != nil {
			return carriedError("The control plane's request was not understood."), true
		}
		return c.connectOAuth(request), true
	case wire.CallProvidersAws.Name:
		var request wire.ProviderAWSCarry
		if err := json.Unmarshal(params, &request); err != nil {
			return carriedError("The control plane's request was not understood."), true
		}
		return c.connectAWS(&request), true
	case wire.CallProvidersSSH.Name:
		var request wire.ProviderSSH
		if err := json.Unmarshal(params, &request); err != nil {
			return carriedError("The control plane's request was not understood."), true
		}
		return c.ssh(&request, d.installProgress), true
	}
	return nil, false
}

func carriedError(words string) wire.ProviderCarried { return wire.ProviderCarried{Error: &words} }

// rootBootRefused is a make that root.sh stopped, with its code when root.sh is not the text a
// client approved.
func rootBootRefused(err error) wire.ProviderCarried {
	words := err.Error()
	var e *Error
	if errors.As(err, &e) {
		// The person's words, not the code before them.
		words = e.Message
	}
	out := carriedError(words)
	if failureCode(err) == wire.FailureSetupScriptChanged {
		code := providers.SetupScriptChanged
		out.Code = &code
	}
	return out
}

// carriedFailure is err as ProviderCarried says it, with its code when a client can act on it.
func carriedFailure(err error) wire.ProviderCarried {
	out := carriedError(err.Error())
	var f *provideroauth.Failure
	var cf *coderconnect.Failure
	var af *awsconnect.Failure
	switch {
	case errors.As(err, &af):
		if af.Code != "" {
			code := af.Code
			out.Code = &code
		}
	case errors.As(err, &f):
		code := f.Code
		out.Code = &code
	case errors.As(err, &cf):
		code := cf.Code
		out.Code = &code
	}
	return out
}

func carriedResult(v any, err error) wire.ProviderCarried {
	if err != nil {
		out := carriedError(err.Error())
		var failure *providers.ProviderFailure
		if errors.As(err, &failure) && failure.Code == providers.RetryCreate {
			out.Code = &failure.Code
		}
		return out
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return carriedError("Its answer could not be written.")
	}
	return wire.ProviderCarried{Result: raw}
}

// carry is providers/carry: the call, on the provider's server here. What it answers goes
// back with every secret's value taken out, so none reaches the
// control plane from here.
func (c *carriedProviders) carry(request wire.ProviderCarry) wire.ProviderCarried { //nolint:gocritic // hugeParam: the body takes the address of its own copy
	provider := string(request.Provider)
	if len(request.Secrets) == 0 {
		// An OAuth connection's token is refreshed first, when it is near its end (#6072):
		// the server is made again with the new one.
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		refreshed, err := c.oauth.Fresh(ctx, provider)
		if err == nil {
			var again bool
			again, err = c.coder.Fresh(ctx, provider)
			refreshed = refreshed || again
		}
		if err == nil {
			// A guided AWS provider's 15-minute session (#9950), renewed here, kept in memory.
			var again bool
			_, again, err = c.aws.Session(ctx, provider)
			refreshed = refreshed || again
		}
		cancel()
		if err != nil {
			out := redacted(providers.NewRedaction(c.store.Values(provider)), carriedFailure(err))
			logCarried(&request, out)
			return out
		}
		if refreshed {
			c.end(provider)
		}
	}
	if staged := deref(request.Staged); staged != "" {
		// A Coder credential providers/stage checked (#9829): this check uses it, and keeps it not.
		given, ok := c.coder.StagedValues(staged)
		if !ok {
			out := carriedFailure(&coderconnect.Failure{Code: coderconnect.Expired,
				Words: "That Coder credential was given too long ago, or to another machine: give it again."})
			logCarried(&request, out)
			return out
		}
		secrets := map[string]string{}
		for k, v := range request.Secrets {
			secrets[k] = v
		}
		for k, v := range given {
			secrets[k] = v
		}
		request.Secrets = secrets
	}
	values := c.values(provider)
	for k, v := range request.Secrets {
		if v != "" {
			values[k] = v
		}
	}
	out := c.call(&request)
	if again, ok := c.awsAgain(&request, out); ok {
		values, out = c.values(provider), again
	}
	if out.Error != nil && strings.Contains(*out.Error, " answered 401") {
		switch {
		case c.oauth.Connected(values):
			// The token was refused although it is fresh: the person removed Dragon Rider there.
			code := provideroauth.Disconnected
			out.Code = &code
		case deref(request.Staged) == "" && c.coder.Refused(provider) != "":
			// A Coder credential refused (#9829): expired past its known end, else disconnected.
			code := c.coder.Refused(provider)
			out.Code = &code
		}
	}
	awsCoded(&out, c.aws.Current(provider) != nil)
	googleCoded(&out, request.Record)
	out = redacted(providers.NewRedaction(values), out)
	logCarried(&request, out)
	return out
}

// connectOAuth is providers/oauth (#6072): start keeps a verifier here and gives the
// address to open; finish spends the code and keeps the tokens here. Neither is logged
// with a value.
func (c *carriedProviders) connectOAuth(request wire.ProviderOAuthCarry) wire.ProviderCarried { //nolint:gocritic // hugeParam: as the other asks
	if request.Preset == coderconnect.Preset {
		return c.connectCoder(&request)
	}
	if request.Preset == providers.GooglePreset && request.Op == "discover" {
		return c.connectGoogle()
	}
	if request.Preset == provideroauth.CodespacesPreset {
		return c.connectGitHub(&request)
	}
	switch request.Op {
	case "start":
		address, state, err := c.oauth.Start(request.Preset, deref(request.Origin))
		if err != nil {
			return carriedFailure(err)
		}
		log.Printf("providers: started an OAuth connection for %s", request.Preset)
		return carriedResult(wire.ProviderOAuthCarried{URL: &address, State: &state}, nil)
	case "finish":
		provider := ""
		if request.Provider != nil {
			provider = string(*request.Provider)
		}
		if provider == "" {
			return carriedError("The control plane named no provider to keep the connection for.")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		connected, err := c.oauth.Finish(ctx, provider, deref(request.State), deref(request.Code), deref(request.Error))
		if err != nil {
			log.Printf("providers: the OAuth connection for %s did not finish: %v", provider, err)
			return carriedFailure(err)
		}
		c.end(provider)
		log.Printf("providers: connected %s with OAuth", provider)
		names := connected.SecretNames
		return carriedResult(wire.ProviderOAuthCarried{Account: optionalString(connected.Account),
			Team: optionalString(connected.Team), Scope: optionalString(connected.Scope), SecretNames: names}, nil)
	}
	return carriedError("No OAuth step is called " + string(request.Op) + ".")
}

// githubWaitMost is the longest a device flow's finish waits for the person here: under
// the control plane's own wait for the answer.
const githubWaitMost = 2 * time.Minute

// connectGitHub is providers/oauth for codespaces-api (#9739): the GitHub App's device flow.
// start asks GitHub for a code and keeps the device code here; finish waits for the person
// and keeps the token pair; check reads whether the App is installed for them.
func (c *carriedProviders) connectGitHub(request *wire.ProviderOAuthCarry) wire.ProviderCarried {
	provider := ""
	if request.Provider != nil {
		provider = string(*request.Provider)
	}
	switch request.Op {
	case "start":
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		started, err := c.oauth.StartDevice(ctx, request.Preset)
		if err != nil {
			return carriedFailure(err)
		}
		log.Printf("providers: started a GitHub device flow for %s", request.Preset)
		expires := wire.DateOf(started.ExpiresAt)
		interval := int64(started.Interval / time.Second)
		return carriedResult(wire.ProviderOAuthCarried{URL: &started.URL, State: &started.State,
			UserCode: &started.UserCode, ExpiresAt: &expires, Interval: &interval}, nil)
	case "finish":
		if provider == "" {
			return carriedError("The control plane named no provider to keep the connection for.")
		}
		wait := githubWaitMost
		if request.Wait != nil && *request.Wait > 0 && time.Duration(*request.Wait)*time.Second < wait {
			wait = time.Duration(*request.Wait) * time.Second
		}
		ctx, cancel := context.WithTimeout(context.Background(), wait+time.Minute)
		defer cancel()
		connected, err := c.oauth.FinishDevice(ctx, provider, deref(request.State), wait)
		if err != nil {
			if failureCodeOf(err) != provideroauth.Pending {
				log.Printf("providers: the GitHub connection for %s did not finish: %v", provider, err)
			}
			return carriedFailure(err)
		}
		c.end(provider)
		log.Printf("providers: connected %s with GitHub (installed %t)", provider, connected.Installed)
		return carriedResult(wire.ProviderOAuthCarried{Account: optionalString(connected.Account),
			SecretNames: connected.SecretNames, Installed: &connected.Installed}, nil)
	case "check":
		if provider == "" {
			return carriedError("The control plane named no provider to check.")
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		installed, err := c.oauth.Installed(ctx, provider)
		if err != nil {
			return carriedFailure(err)
		}
		return carriedResult(wire.ProviderOAuthCarried{Installed: &installed}, nil)
	}
	return carriedError("No GitHub step is called " + request.Op + ".")
}

// failureCodeOf is err's provideroauth code, or "".
func failureCodeOf(err error) string {
	var f *provideroauth.Failure
	if errors.As(err, &f) {
		return f.Code
	}
	return ""
}

// logCarried logs a call that failed, with its reason, and a create's outcome, here on the
// machine that carries the provider (#4706): the control plane's copy of a failed make's
// reason went with a redeploy, and this log had only "providers: create <id>". The reason
// is the redacted one, as the control plane gets it.
func logCarried(request *wire.ProviderCarry, out wire.ProviderCarried) {
	name := ""
	if request.Name != nil && *request.Name != "" {
		name = " " + *request.Name
	}
	switch {
	case out.Error != nil:
		log.Printf("providers: %s%s at %s failed: %s", request.Call, name, request.Provider, *out.Error)
	case request.Call == "create":
		log.Printf("providers: create%s at %s: ok", name, request.Provider)
	}
}

// redacted is out with each secret's value said as ${NAME}.
func redacted(r providers.Redaction, out wire.ProviderCarried) wire.ProviderCarried {
	if out.Error != nil {
		words := r.Text(*out.Error)
		out.Error = &words
	}
	if len(out.Result) > 0 {
		text := r.Text(string(out.Result))
		if !json.Valid([]byte(text)) {
			return carriedError("Its answer held a secret, so it was not sent.")
		}
		out.Result = json.RawMessage(text)
	}
	return out
}

func (c *carriedProviders) call(request *wire.ProviderCarry) wire.ProviderCarried {
	var record providers.ProviderRecord
	if err := json.Unmarshal(request.Record, &record); err != nil || record.ID != string(request.Provider) {
		return carriedError("The control plane sent no provider record this machine can read.")
	}
	if strings.HasPrefix(request.Call, "coder_") {
		// A guided Coder provider's choices, create and lookup (#9830): Coder's API with the
		// credential kept here, no provider server.
		return c.carryCoder(record.ID, request)
	}
	if request.Call == "aws_ssh" || request.Call == "aws_install" {
		return c.setupAWS(&record, request)
	}
	if strings.HasPrefix(request.Call, "aws_") {
		// A guided AWS EC2 provider's instance pages, linked status and Start or Stop
		// (#9951): EC2 with the session made here, no provider server.
		return c.carryAWS(record.ID, request)
	}
	connection, checking, err := c.connection(record, request.Record, request.Secrets)
	if err != nil {
		return carriedError(err.Error())
	}
	if checking {
		// An add's or an update's secrets are not kept, and nor is its server.
		defer connection.End()
	}
	workspace := ""
	if request.Workspace != nil {
		workspace = *request.Workspace
	}
	log.Printf("providers: %s %s", request.Call, record.ID)
	switch request.Call {
	case "check":
		return carriedResult(connection.Check())
	case "list":
		return carriedResult(connection.List())
	case "groups_list", "group_members", "group_history":
		var options wire.ProviderGroupPageOptions
		if len(request.Options) > 0 && json.Unmarshal(request.Options, &options) != nil {
			return carriedError("The group page options are not valid.")
		}
		return carriedResult(connection.GroupPage(request.Call, workspace, deref(options.Cursor)))
	case "image":
		return carriedImage(connection, request.Options)
	case "start":
		return carriedResult(connection.Start(workspace))
	case "stop":
		return carriedResult(connection.Stop(workspace))
	case "options":
		return carriedResult(connection.Options())
	case "joinMarker":
		remove := request.RemoveMarker != nil && *request.RemoveMarker
		return carriedResult(nil, connection.JoinMarker(workspace, deref(request.Marker), remove))
	case "gcp_setup":
		// A Compute Engine VM's set-up and its port 22 check from here (#9934).
		var args struct{ Name, Zone string }
		if len(request.Options) == 0 || json.Unmarshal(request.Options, &args) != nil {
			return carriedError("The set-up read's arguments are not valid.")
		}
		return carriedResult(connection.GCPSetup(args.Name, args.Zone))
	case "gcp_projects":
		// A page of the Google Cloud projects the connection can see (#10602).
		var args struct{ Cursor string }
		if len(request.Options) > 0 && json.Unmarshal(request.Options, &args) != nil {
			return carriedError("The project page's arguments are not valid.")
		}
		return carriedResult(connection.GCPProjects(args.Cursor))
	case "gcp_check":
		// Whether the provider's project can be used (#10602).
		return carriedResult(connection.GCPCheck())
	case "create":
		return c.carriedCreate(connection, request)
	case "delete":
		err := connection.Delete(workspace)
		if err == nil {
			forgetCodespaceSSH(workspace)
		}
		return carriedResult(nil, err)
	}
	return carriedError("No provider call is called " + request.Call + ".")
}

// carriedImage is one step of a tested machine image (#9619), its arguments in options.
func carriedImage(connection *providers.Connection, options json.RawMessage) wire.ProviderCarried {
	var args providers.ImageArgs
	if len(options) == 0 || json.Unmarshal(options, &args) != nil {
		return carriedError("The image step's arguments are not valid.")
	}
	return carriedResult(connection.Image(&args))
}

// connection is the provider's server as record says, made again when the record
// changed. With the secrets an add or an update checks with, a new one that is not kept: true.
func (c *carriedProviders) connection(record providers.ProviderRecord, raw []byte, checking map[string]string) (*providers.Connection, bool, error) { //nolint:gocritic // hugeParam: the body takes the address of its own copy
	folder := filepath.Join(c.home, ".agents", "providers")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return nil, false, err
	}
	logf := func(s string) { log.Print(s) }
	if len(checking) > 0 {
		values := c.values(record.ID)
		for k, v := range checking {
			if v != "" {
				values[k] = v
			}
		}
		made, err := providers.NewConnection(&record, values, folder, c.dataDir, providers.StandardCalls, providers.CommandProvider(), logf)
		return made, true, err
	}
	c.mu.Lock()
	held := c.held[record.ID]
	if held != nil && bytes.Equal(held.record, raw) {
		c.mu.Unlock()
		return held.connection, false, nil
	}
	delete(c.held, record.ID)
	c.mu.Unlock()
	if held != nil {
		held.connection.End()
	}
	made, err := providers.NewConnection(&record, c.values(record.ID), folder, c.dataDir, providers.StandardCalls,
		providers.CommandProvider(), logf)
	if err != nil {
		return nil, false, err
	}
	c.mu.Lock()
	if other := c.held[record.ID]; other != nil {
		// Another call made one first: that one is used.
		c.mu.Unlock()
		made.End()
		return other.connection, false, nil
	}
	c.held[record.ID] = &carriedConnection{record: append([]byte(nil), raw...), connection: made}
	c.mu.Unlock()
	return made, false, nil
}

// end ends a provider's server here, so the next call starts it with what is kept now.
func (c *carriedProviders) end(provider string) {
	c.mu.Lock()
	held := c.held[provider]
	delete(c.held, provider)
	c.mu.Unlock()
	if held != nil {
		held.connection.End()
	}
}

// keep is providers/keepSecrets. Never logged.
func (c *carriedProviders) keep(request wire.ProviderSecretsKeep) wire.ProviderCarried {
	// The old Coder key a new one replaces, when Coder did not revoke it (#10586).
	notRevoked := ""
	if staged := deref(request.Staged); staged != "" {
		// A Coder credential providers/stage checked (#9829), kept before the secrets given.
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		_, words, err := c.coder.Keep(ctx, string(request.Provider), staged)
		cancel()
		if err != nil {
			return carriedFailure(err)
		}
		notRevoked = words
		log.Printf("providers: kept a Coder credential for %s", request.Provider)
	}
	if err := c.store.Set(string(request.Provider), c.oauth.Pasted(request.Secrets)); err != nil {
		if limit := (store.LimitError{}); errors.As(err, &limit) {
			return carriedError("This machine could not keep the provider's secrets: " + limit.Words + ".")
		}
		return carriedError("This machine could not keep the provider's secrets.")
	}
	c.end(string(request.Provider))
	log.Printf("providers: kept secrets for %s", request.Provider)
	return carriedResult(wire.ProviderRemoved{NotRevoked: optionalString(notRevoked)}, nil)
}

// forget is providers/forget.
func (c *carriedProviders) forget(provider string) wire.ProviderCarried {
	c.end(provider)
	c.awake.forget(provider)
	// An OAuth connection is revoked at the provider first (#6072): both tokens stop and
	// the grant goes from the account's list. The secrets go all the same.
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	if err := c.oauth.Revoke(ctx, provider); err != nil {
		log.Printf("providers: %s's connection was not revoked: %v", provider, err)
	}
	notRevoked := ""
	if err := c.coder.Revoke(ctx, provider); err != nil {
		// #9829, #10586: said to the person, who revokes it in Coder; the secrets here go all the same.
		log.Printf("providers: %s's Coder credential was not revoked in Coder: %v", provider, err)
		notRevoked = err.Error()
	}
	cancel()
	// A guided AWS session (#9950) goes from memory; one AWS gave lasts until it ends.
	c.aws.Forget(provider)
	if err := c.store.Remove(provider); err != nil {
		return carriedError("This machine could not delete the provider's secrets.")
	}
	log.Printf("providers: forgot %s", provider)
	return carriedResult(wire.ProviderRemoved{NotRevoked: optionalString(notRevoked)}, nil)
}

// installProgress says a step of an install this machine runs to the control plane
// (machine/installProgress, #3497), which says it to the person's clients.
func (d *Daemon) installProgress(name, step string) {
	if tell := d.tellControl.Load(); tell != nil {
		(*tell)(wire.NotifyMachineInstallProgress.Name, wire.ControlInstallProgress{Name: name, Step: step})
	}
}

// ssh is providers/ssh: a codespace reached through gh with the provider's token, which
// stays here (#3347), or a machine group's member over this machine's own ssh (#7971).
// progress says an install's steps.
func (c *carriedProviders) ssh(request *wire.ProviderSSH, progress func(name, step string)) wire.ProviderCarried {
	if request.Op == "installMember" {
		return c.installMember(request, progress)
	}
	codespace := deref(request.Codespace)
	if request.Op != "letSleep" {
		// A GitHub App user token lasts 8 hours (#9739): refreshed first, so gh gets a fresh one.
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		refreshed, err := c.oauth.Fresh(ctx, string(request.Provider))
		cancel()
		if err != nil {
			return redacted(providers.NewRedaction(c.store.Values(string(request.Provider))), carriedFailure(err))
		}
		if refreshed {
			c.end(string(request.Provider))
		}
	}
	token := c.store.Values(string(request.Provider))[workspacecommands.GitHubSecret]
	if request.Op == "letSleep" && codespace != "" {
		// Its token can have gone, with the provider: the session ends all the same.
		c.awake.letSleep(codespace)
		return wire.ProviderCarried{}
	}
	if token == "" || codespace == "" {
		return carriedError("This machine has no GitHub token for that codespace.")
	}
	if request.Op == "keepAwake" {
		// Held here, after this answer, until a letSleep or its lease ends (#4637).
		c.awake.keepAwake(string(request.Provider), codespace, token)
		return wire.ProviderCarried{}
	}
	installer := &hostinstall.Installer{
		Log:      func(format string, args ...any) { log.Printf(format, args...) },
		Progress: progress,
		Prepare: func(ctx context.Context, destination string) ([]string, error) {
			if err := codespacessh.Prepare(ctx, sshConfigPath(), codespace, destination, token, os.Environ()); err != nil {
				return nil, err
			}
			return []string{codespacessh.Token(token)}, nil
		}}
	ctx, cancel := context.WithTimeout(context.Background(), carriedCallTimeout)
	defer cancel()
	switch request.Op {
	case "start":
		taken, err := installer.StartDaemon(ctx, providers.SSHDestination(request.Destination), deref(request.KnownHosts),
			deref(request.Name), request.Renew != nil && *request.Renew)
		return carriedResult(wire.ProviderSSHResult{KnownHosts: optionalString(taken)}, err)
	case "hostKey":
		known, trust, err := installer.HostKey(ctx, request.Destination, deref(request.Trust))
		return carriedResult(wire.ProviderSSHResult{KnownHosts: optionalString(known), NeedsTrust: optionalString(trust)}, err)
	case "install":
		// Add as Machine… (#3497): the key the person's known_hosts trusts, or the one they
		// were shown and trust, and then the control plane's install.sh with its host code.
		name := deref(request.Name)
		progress(name, "connect")
		known, trust, err := installer.HostKey(ctx, request.Destination, deref(request.Trust))
		if err != nil || trust != "" {
			return carriedResult(wire.ProviderSSHResult{NeedsTrust: optionalString(trust)}, err)
		}
		progress(name, "checkSystem")
		err = installer.InstallWithCode(ctx, providers.SSHDestination(request.Destination), known, deref(request.HostCode), name)
		// What the install said goes back with the token's value taken out.
		return redacted(providers.NewRedaction(map[string]string{workspacecommands.GitHubSecret: token}),
			carriedResult(wire.ProviderSSHResult{KnownHosts: optionalString(known)}, err))
	}
	return carriedError("No ssh call is called " + request.Op + ".")
}

// forgetCodespaceSSH takes a deleted workspace's block out of the ssh config here, the one
// providers/ssh put there for a codespace (#3746). Another workspace has none.
func forgetCodespaceSSH(workspace string) {
	if workspace == "" {
		return
	}
	removed, err := codespacessh.Remove(sshConfigPath(), workspace)
	switch {
	case err != nil:
		log.Printf("providers: %s's ssh block: %v", workspace, err)
	case removed:
		log.Printf("providers: removed %s's ssh block", workspace)
	}
}

// sshConfigPath is the ssh config ssh reads here: AGENTS_SSH_CONFIG, else ~/.ssh/config.
func sshConfigPath() string {
	if file := os.Getenv("AGENTS_SSH_CONFIG"); file != "" {
		return file
	}
	home, err := os.UserHomeDir()
	if err != nil {
		home = "/"
	}
	return filepath.Join(home, ".ssh", "config")
}

// carriedCreate is providers/carry's create: the make, with the lines that run root.sh.
func (c *carriedProviders) carriedCreate(connection *providers.Connection, request *wire.ProviderCarry) wire.ProviderCarried {
	name := ""
	if request.Name != nil {
		name = *request.Name
	}
	var options any
	if len(request.Options) > 0 {
		if err := json.Unmarshal(request.Options, &options); err != nil {
			return carriedError("The options are not JSON: " + err.Error())
		}
	}
	// The lines that run root.sh are this machine's to fill in (#7154): nothing in the
	// control plane's request sets them.
	rootBoot, sent := "", (*providers.RootBootSent)(nil)
	if c.rootBoot != nil {
		var err error
		if rootBoot, sent, err = c.rootBoot(); err != nil {
			return rootBootRefused(err)
		}
	}
	made, err := connection.CreateRooted(name, options, request.FirstBoot, rootBoot)
	made.Root = sent
	out := carriedResult(made, nil)
	if err != nil {
		out.Error = new(err.Error())
		var failure *providers.ProviderFailure
		if errors.As(err, &failure) && failure.Code != "" {
			out.Code = &failure.Code
		}
	}
	return out
}
