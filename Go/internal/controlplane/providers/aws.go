package providers

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/awsconnect"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Guided AWS EC2 connections (#9950, epic #7792, "Connect, IAM and carrier ownership",
// "Records, setup state and recovery"). The carrier, a machine of the person's, keeps the
// source (its instance profile, or an IAM user's key), takes a customer-owned role with a
// per-connection external ID, and keeps the 15-minute sessions in memory. The control plane
// keeps the attempt (no secret) and, once checked, the provider's account, role, region, tag
// selector and carrier generation (AWSConnection). It keeps no AWS secret (Principle 6).
// There is no AWS OAuth: an administrator makes the role in IAM from the instructions.

const (
	MethodProvidersAWSConnectStart  = "providers/awsConnectStart"
	MethodProvidersAWSConnectCheck  = "providers/awsConnectCheck"
	MethodProvidersAWSConnectCancel = "providers/awsConnectCancel"
)

// AWSAttemptsPrefix holds each person's guided AWS connection attempts, one record each.
// store-bounds: kind=document; count=40 a person; size=4KiB a record; age=1d; applied=on write
const AWSAttemptsPrefix = "v1/aws-attempts/"

// The bounds (#7792, "Storage and access" 6): 20 pending attempts a person, one a scope,
// each for 30 minutes; a resolved one is kept a day, at most 40 in all.
const (
	awsPendingMost  = 20
	awsAttemptsMost = 40
	awsAttemptBytes = 4 << 10
	awsResolvedAge  = 24 * time.Hour
	awsProblemMost  = 512
	awsDefaultTag   = "agents"
	awsDefaultUser  = "ec2-user"
)

// The states of an attempt (wire ProviderAWSAttempt.state).
const (
	awsAwaitingAdmin = "awaiting_admin"
	awsChecking      = "checking"
	awsValidated     = "validated"
	awsCancelled     = "cancelled"
	awsExpired       = "expired"
)

func awsPending(state string) bool { return state == awsAwaitingAdmin || state == awsChecking }

// AWSConnection is a guided AWS EC2 provider's connection (ProviderRecord.aws): never a key
// or a session. Its carrier is the record's machine.
type AWSConnection struct {
	Partition       string     `json:"partition"`
	Account         string     `json:"account"`
	RoleARN         string     `json:"roleArn"`
	SourceMode      string     `json:"sourceMode"`
	SourcePrincipal string     `json:"sourcePrincipal,omitempty"`
	Region          string     `json:"region"`
	TagKey          string     `json:"tagKey"`
	TagValue        string     `json:"tagValue,omitempty"`
	SSHUser         string     `json:"sshUser,omitempty"`
	Generation      int        `json:"generation"`
	Capabilities    []string   `json:"capabilities,omitempty"`
	CheckedAt       *wire.Date `json:"checkedAt,omitempty"`
}

func (c *AWSConnection) sameScope(partition, account, region, tagKey, tagValue string) bool {
	return c.Partition == partition && c.Account == account && c.Region == region && c.TagKey == tagKey && c.TagValue == tagValue
}

// awsAttempt is an attempt as the store keeps it: no secret, no instructions (made again
// from the scope on each read).
type awsAttempt struct {
	ID              string                   `json:"id"`
	Person          string                   `json:"person"`
	Revision        int64                    `json:"revision"`
	State           string                   `json:"state"`
	CreatedAt       time.Time                `json:"createdAt"`
	ExpiresAt       time.Time                `json:"expiresAt"`
	Machine         string                   `json:"machine"`
	Account         string                   `json:"account"`
	Region          string                   `json:"region"`
	TagKey          string                   `json:"tagKey"`
	TagValue        string                   `json:"tagValue,omitempty"`
	SSHUser         string                   `json:"sshUser,omitempty"`
	Name            string                   `json:"name,omitempty"`
	SourceMode      string                   `json:"sourceMode,omitempty"`
	SourcePrincipal string                   `json:"sourcePrincipal,omitempty"`
	KeyGiven        bool                     `json:"keyGiven,omitempty"`
	ExternalID      string                   `json:"externalId,omitempty"`
	RoleARN         string                   `json:"roleArn,omitempty"`
	Checks          []wire.ProviderAWSCheck  `json:"checks,omitempty"`
	Reason          string                   `json:"reason,omitempty"`
	Problem         string                   `json:"problem,omitempty"`
	// Target is the provider it connects again, moves or converts; Converts says it was a
	// manual one. Committed is the provider a validated attempt made or changed.
	Target    string `json:"target,omitempty"`
	Converts  bool   `json:"converts,omitempty"`
	Committed string `json:"committed,omitempty"`
	etag      string
}

func (a *awsAttempt) scope() awsconnect.Scope {
	return awsconnect.Scope{Account: a.Account, Region: a.Region, TagKey: a.TagKey, TagValue: a.TagValue}
}

func (a *awsAttempt) say(reason, problem string) {
	if len(problem) > awsProblemMost {
		problem = strings.ToValidUTF8(problem[:awsProblemMost], "")
	}
	a.Reason, a.Problem = reason, problem
}

func awsAttemptsPrefix(person string) string {
	if person == "" {
		person = noPerson
	}
	return AWSAttemptsPrefix + url.PathEscape(person) + "/"
}

func awsAttemptKey(person, id string) string { return awsAttemptsPrefix(person) + id + ".json" }

func (p *Providers) readAWSAttempt(ctx context.Context, person, id string) (*awsAttempt, error) {
	if !operationID.MatchString(id) {
		return nil, nil
	}
	object, err := p.store.Get(ctx, awsAttemptKey(person, id))
	if err != nil || object == nil {
		return nil, err
	}
	var a awsAttempt
	if err := json.Unmarshal(object.Data, &a); err != nil {
		return nil, err
	}
	a.etag = object.ETag
	return &a, nil
}

// writeAWSAttempt writes a when the store still has what it read (absent for a new one),
// as its next revision: a conflict says another writer was first.
func (p *Providers) writeAWSAttempt(ctx context.Context, a *awsAttempt) error {
	a.Revision++
	data, err := json.Marshal(a)
	if err != nil {
		return err
	}
	if len(data) > awsAttemptBytes {
		a.Revision--
		return invalid("That AWS connection is over 4 KiB.")
	}
	when := store.Absent
	if a.etag != "" {
		when = store.Matching(a.etag)
	}
	tag, err := p.store.Put(ctx, awsAttemptKey(a.Person, a.ID), data, when)
	if err != nil {
		a.Revision--
		return err
	}
	a.etag = tag
	return nil
}

// changeAWSAttempt applies change to the attempt as the store has it, again on a conflict.
func (p *Providers) changeAWSAttempt(person, id string, change func(*awsAttempt) error) (*awsAttempt, error) {
	ctx := context.Background()
	for range 5 {
		a, err := p.readAWSAttempt(ctx, person, id)
		if err != nil {
			return nil, err
		}
		if a == nil {
			return nil, invalid("There is no such AWS connection.")
		}
		if err := change(a); err != nil {
			return a, err
		}
		if err := p.writeAWSAttempt(ctx, a); err != nil {
			if store.IsConflict(err) {
				continue
			}
			return nil, err
		}
		return a, nil
	}
	return nil, errors.New("another copy kept changing the AWS connection")
}

// awsAttempts is the person's attempts, the oldest first. A pending one past its expiry is
// read as expired.
func (p *Providers) awsAttempts(ctx context.Context, person string) ([]*awsAttempt, error) {
	keys, err := p.store.List(ctx, awsAttemptsPrefix(person))
	if err != nil {
		return nil, err
	}
	out := make([]*awsAttempt, 0, len(keys))
	for _, k := range keys {
		id := strings.TrimSuffix(strings.TrimPrefix(k.Key, awsAttemptsPrefix(person)), ".json")
		a, err := p.readAWSAttempt(ctx, person, id)
		if err != nil || a == nil {
			continue
		}
		out = append(out, a)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return out, nil
}

// expireAWS fences an attempt past its 30 minutes: expired, and its carrier drops what it
// staged. It says whether it did.
func (p *Providers) expireAWS(a *awsAttempt) bool {
	if !awsPending(a.State) || time.Now().Before(a.ExpiresAt) {
		return false
	}
	if changed, err := p.changeAWSAttempt(a.Person, a.ID, func(b *awsAttempt) error {
		if !awsPending(b.State) {
			return errNoChange
		}
		b.State = awsExpired
		b.say(awsconnect.Expired, "That AWS connection waited more than 30 minutes: start again.")
		return nil
	}); err == nil {
		*a = *changed
	}
	p.dropAWSStaged(a)
	return true
}

var errNoChange = errors.New("no change")

// dropAWSStaged has the attempt's carrier drop its staged source and key, when it is online.
func (p *Providers) dropAWSStaged(a *awsAttempt) {
	if a.Machine == "" || !p.router.Online(a.Machine) {
		return
	}
	go func() {
		if _, err := Ask(p.router, a.Machine, p.hostName(a.Machine), wire.CallProvidersAws.Name,
			wire.ProviderAWSCarry{Op: "cancel", Attempt: a.ID}, 30*time.Second); err != nil {
			p.log("provider: the AWS connection " + a.ID + " stays staged on " + p.hostName(a.Machine) + ": " + errorWords(err))
		}
	}()
}

// roomForAWSAttempt expires the person's old attempts and makes room for one more: a
// resolved one past a day goes, then the oldest resolved ones past 40. More than 20
// pending is refused.
func (p *Providers) roomForAWSAttempt(ctx context.Context, person string) ([]*awsAttempt, error) {
	all, err := p.awsAttempts(ctx, person)
	if err != nil {
		return nil, err
	}
	pending, kept := 0, len(all)
	for _, a := range all {
		p.expireAWS(a)
		if awsPending(a.State) {
			pending++
		}
	}
	if pending >= awsPendingMost {
		return nil, invalid("You have %d AWS connections that are not finished: finish or cancel one first.", pending)
	}
	live := all[:0]
	for _, a := range all {
		if !awsPending(a.State) && (time.Since(a.ExpiresAt) > awsResolvedAge || kept >= awsAttemptsMost) {
			if p.store.Delete(ctx, awsAttemptKey(person, a.ID)) == nil {
				kept--
				continue
			}
		}
		live = append(live, a)
	}
	return live, nil
}

func newAttemptID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b) //nolint:errcheck // crypto/rand.Read never fails
	return "aws-" + hex.EncodeToString(b)
}

// awsConnectStart is providers/awsConnectStart: no AWS call. The reservation is kept before
// the carrier makes the external ID, and the instructions are shown after.
func (p *Providers) awsConnectStart(request wire.ProviderAWSConnectStart, caller Caller) (wire.ProviderAWSAttempt, error) { //nolint:gocritic // as the other answers
	ctx := context.Background()
	scope, err := awsScopeOf(&request)
	if err != nil {
		return wire.ProviderAWSAttempt{}, err
	}
	if a, err := p.resumedAWS(ctx, caller.Person, deref(request.Attempt), &scope); a != nil || err != nil {
		return p.awsView(a), err
	}
	target, converts, err := p.awsTarget(string(deref(request.ID)), &scope)
	if err != nil {
		return wire.ProviderAWSAttempt{}, err
	}
	var before *ProviderRecord
	if target != "" {
		r, _ := p.record(target)
		before = &r
	} else if err := p.room(); err != nil {
		return wire.ProviderAWSAttempt{}, err
	}
	host, err := p.carrier(&ProviderAdd{Machine: request.Machine}, before, caller)
	if err != nil {
		return wire.ProviderAWSAttempt{}, err
	}
	if !p.router.HostCan(host, wire.CapProvidersCarry11) {
		return wire.ProviderAWSAttempt{}, invalid("%s can’t connect AWS: update Dragon Rider on it first.", p.hostName(host))
	}
	if a, err := p.pendingAWS(ctx, caller.Person, &scope, host, target); a != nil || err != nil {
		return p.awsView(a), err
	}
	sshUser := strings.TrimSpace(deref(request.SshUser))
	if sshUser == "" && before != nil && before.AWS != nil {
		sshUser = before.AWS.SSHUser
	}
	if sshUser == "" {
		sshUser = awsDefaultUser
	}
	now := time.Now()
	a := &awsAttempt{ID: newAttemptID(), Person: caller.Person, State: awsAwaitingAdmin, CreatedAt: now,
		ExpiresAt: now.Add(awsconnect.AttemptLife), Machine: host, Account: scope.Account, Region: scope.Region,
		TagKey: scope.TagKey, TagValue: scope.TagValue, SSHUser: sshUser, Name: strings.TrimSpace(deref(request.Name)),
		Target: target, Converts: converts}
	if err := p.writeAWSAttempt(ctx, a); err != nil {
		return wire.ProviderAWSAttempt{}, err
	}
	raw, err := Ask(p.router, host, p.hostName(host), wire.CallProvidersAws.Name, wire.ProviderAWSCarry{Op: "start", Attempt: a.ID,
		Account: &scope.Account, Region: &scope.Region, TagKey: &scope.TagKey, TagValue: optional(scope.TagValue)}, time.Minute)
	var started wire.ProviderAWSCarried
	if err == nil && (json.Unmarshal(raw, &started) != nil || deref(started.ExternalId) == "" || started.SourceMode == nil) {
		err = providerFailure("%s answered with something this control plane can’t read.", p.hostName(host))
	}
	if err != nil {
		_ = p.store.Delete(ctx, awsAttemptKey(a.Person, a.ID)) //nolint:errcheck // it expires all the same
		return wire.ProviderAWSAttempt{}, err
	}
	a, err = p.changeAWSAttempt(a.Person, a.ID, func(b *awsAttempt) error {
		b.SourceMode, b.SourcePrincipal, b.ExternalID = string(*started.SourceMode), deref(started.SourcePrincipal), *started.ExternalId
		return nil
	})
	if err != nil {
		return wire.ProviderAWSAttempt{}, err
	}
	p.log(fmt.Sprintf("provider: AWS connection %s started on %s for %s in %s (%s)", a.ID, p.hostName(host), a.Account,
		a.Region, a.SourceMode))
	return p.awsView(a), nil
}

// awsScopeOf is a start's scope, with the default tag, or why it is not one.
func awsScopeOf(request *wire.ProviderAWSConnectStart) (awsconnect.Scope, error) {
	scope := awsconnect.Scope{Account: strings.TrimSpace(request.Account), Region: strings.TrimSpace(request.Region),
		TagKey: strings.TrimSpace(deref(request.TagKey)), TagValue: strings.TrimSpace(deref(request.TagValue))}
	if scope.TagKey == "" {
		scope.TagKey = awsDefaultTag
	}
	if err := scope.Check(); err != nil {
		return scope, invalid("%s", capitalWords(err.Error()))
	}
	return scope, nil
}

// resumedAWS is the attempt a start names, when it is still pending for the same scope.
func (p *Providers) resumedAWS(ctx context.Context, person, id string, scope *awsconnect.Scope) (*awsAttempt, error) {
	if id == "" {
		return nil, nil
	}
	a, err := p.readAWSAttempt(ctx, person, id)
	if err != nil || a == nil {
		return nil, err
	}
	if !p.expireAWS(a) && awsPending(a.State) && a.scope() == *scope {
		return a, nil
	}
	return nil, nil
}

// pendingAWS makes room for a new attempt, and is the pending one for the same scope,
// carrier and provider when there is one: one pending attempt for each person and scope. A
// pending one for another carrier or provider is fenced first.
func (p *Providers) pendingAWS(ctx context.Context, person string, scope *awsconnect.Scope, host, target string) (*awsAttempt, error) {
	all, err := p.roomForAWSAttempt(ctx, person)
	if err != nil {
		return nil, err
	}
	for _, a := range all {
		if !awsPending(a.State) || a.scope() != *scope {
			continue
		}
		if a.Machine == host && a.Target == target {
			return a, nil
		}
		if _, err := p.awsCancel(person, a.ID, a.Revision); err != nil {
			return nil, err
		}
	}
	return nil, nil
}

// awsTarget is the provider an attempt connects again, moves or converts: the one named, or
// the guided one that has the scope. A manual aws-ec2-api provider is converted only when
// its region and tag match; a guided one of another scope is refused: that is a separate
// connection.
func (p *Providers) awsTarget(id string, scope *awsconnect.Scope) (target string, converts bool, err error) {
	if id != "" {
		r, ok := p.record(id)
		if !ok {
			return "", false, invalid("There is no such provider.")
		}
		if r.preset() != awsconnect.Preset {
			return "", false, invalid("%s isn't an AWS EC2 provider.", r.Name)
		}
		if r.AWS != nil {
			if !r.AWS.sameScope(awsconnect.Partition, scope.Account, scope.Region, scope.TagKey, scope.TagValue) {
				return "", false, invalid("%s is account %s, %s, tag %s: connect another scope as another provider.", r.Name,
					r.AWS.Account, r.AWS.Region, tagWords(r.AWS.TagKey, r.AWS.TagValue))
			}
			return r.ID, false, nil
		}
		region, tag, value := strOr(get(r.Commands, "region")), strOr(get(r.Commands, "tag")), strOr(get(r.Commands, "tagValue"))
		if tag == "" {
			tag = awsDefaultTag
		}
		if region != scope.Region || tag != scope.TagKey || value != scope.TagValue {
			return "", false, invalid("%s lists %s with tag %s: convert it with the same region and tag.", r.Name, region,
				tagWords(tag, value))
		}
		return r.ID, true, nil
	}
	if other := p.guidedAWS(awsconnect.Partition, scope, ""); other != nil {
		return other.ID, false, nil
	}
	return "", false, nil
}

// guidedAWS is the guided provider other than except that has the scope, or nil.
func (p *Providers) guidedAWS(partition string, scope *awsconnect.Scope, except string) *ProviderRecord {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, h := range p.providers { //nolint:gocritic // a map's values cannot be addressed
		c := h.record.AWS
		if h.record.ID != except && c != nil && c.sameScope(partition, scope.Account, scope.Region, scope.TagKey, scope.TagValue) {
			r := h.record
			return &r
		}
	}
	return nil
}

func tagWords(key, value string) string {
	if value == "" {
		return key
	}
	return key + "=" + value
}

// awsAttemptFor reads the caller's attempt for a check or a cancel: a missing one, another
// person's, or a stale revision is refused.
func (p *Providers) awsAttemptFor(person, id string, revision int64) (*awsAttempt, error) {
	a, err := p.readAWSAttempt(context.Background(), person, id)
	if err != nil {
		return nil, err
	}
	if a == nil {
		return nil, invalid("There is no such AWS connection.")
	}
	if a.Revision != revision {
		return nil, invalid("That AWS connection changed since it was shown: reload it.")
	}
	return a, nil
}

// awsConnectCheck is providers/awsConnectCheck.
func (p *Providers) awsConnectCheck(request wire.ProviderAWSConnectCheck, caller Caller) (wire.ProviderAWSAttempt, error) { //nolint:gocritic // as the other answers
	a, err := p.awsAttemptFor(caller.Person, request.Attempt, request.ExpectedRevision)
	if err != nil {
		return wire.ProviderAWSAttempt{}, err
	}
	if p.expireAWS(a) || a.State == awsExpired {
		return wire.ProviderAWSAttempt{}, coded(awsconnect.Expired, "That AWS connection waited more than 30 minutes: start again.")
	}
	switch a.State {
	case awsCancelled:
		return wire.ProviderAWSAttempt{}, coded(awsCancelled, "That AWS connection was cancelled: start again.")
	case awsValidated:
		return p.awsView(a), nil
	case awsChecking:
		return wire.ProviderAWSAttempt{}, invalid("That AWS connection is being checked: wait for it.")
	}
	roleARN := strings.TrimSpace(deref(request.RoleArn))
	if roleARN == "" {
		roleARN = a.RoleARN
	}
	if request.SourceKey == nil && roleARN == "" {
		return wire.ProviderAWSAttempt{}, invalid("Give the role ARN the administrator made.")
	}
	if !p.router.Online(a.Machine) {
		return wire.ProviderAWSAttempt{}, coded(awsconnect.StateCarrierOffline, p.hostName(a.Machine)+", which keeps the connection, is offline.")
	}
	checking, err := p.changeAWSAttempt(a.Person, a.ID, func(b *awsAttempt) error {
		if b.Revision != a.Revision || !awsPending(b.State) {
			return invalid("That AWS connection changed since it was shown: reload it.")
		}
		b.State = awsChecking
		return nil
	})
	if err != nil {
		return wire.ProviderAWSAttempt{}, err
	}
	ask := wire.ProviderAWSCarry{Op: "check", Attempt: a.ID, RoleArn: optional(roleARN), SourceKey: request.SourceKey}
	raw, askErr := Ask(p.router, a.Machine, p.hostName(a.Machine), wire.CallProvidersAws.Name, ask, 3*time.Minute)
	var checked wire.ProviderAWSCarried
	if askErr == nil && json.Unmarshal(raw, &checked) != nil {
		askErr = providerFailure("%s answered with something this control plane can’t read.", p.hostName(a.Machine))
	}
	// Fenced: a cancel or an expiry while the carrier checked drops this result.
	after, err := p.changeAWSAttempt(a.Person, a.ID, func(b *awsAttempt) error {
		if b.State != awsChecking || b.Revision != checking.Revision {
			return errNoChange
		}
		b.State = awsAwaitingAdmin
		recordAWSCheck(b, askErr, &checked, request.SourceKey != nil, deref(request.RoleArn) != "", roleARN)
		return nil
	})
	if errors.Is(err, errNoChange) {
		p.dropAWSStaged(after)
		return wire.ProviderAWSAttempt{}, coded(awsCancelled, "That AWS connection was cancelled while it was checked.")
	}
	if err != nil {
		return wire.ProviderAWSAttempt{}, err
	}
	if passed := askErr == nil && deref(checked.Passed); !passed {
		return p.awsView(after), nil
	}
	return p.awsCommit(after, &checked, caller)
}

// recordAWSCheck keeps what a carrier's check said in the attempt: the source, the key given,
// the role ARN, the steps and why it failed. Never a key.
func recordAWSCheck(b *awsAttempt, askErr error, checked *wire.ProviderAWSCarried, keyGiven, roleGiven bool, roleARN string) {
	if askErr != nil {
		b.say(failureCode(askErr), errorWords(askErr))
		return
	}
	if checked.SourcePrincipal != nil {
		b.SourcePrincipal = *checked.SourcePrincipal
	}
	if keyGiven && deref(checked.Reason) == "" {
		b.KeyGiven = true
	}
	if checked.RoleArn != nil {
		b.RoleARN = *checked.RoleArn
	} else if roleGiven {
		b.RoleARN = roleARN
	}
	b.Checks = checked.Checks
	b.say(deref(checked.Reason), deref(checked.Problem))
}

// awsCommit keeps a checked attempt's provider: the carrier promotes the attempt to the
// provider's connection as its next generation, then the provider is saved (checked and
// listed) with it. A provider that moves carrier is forgotten on the old one after.
func (p *Providers) awsCommit(a *awsAttempt, checked *wire.ProviderAWSCarried, caller Caller) (wire.ProviderAWSAttempt, error) {
	scope := a.scope()
	fail := func(reason, words string) (wire.ProviderAWSAttempt, error) {
		after, err := p.changeAWSAttempt(a.Person, a.ID, func(b *awsAttempt) error {
			if !awsPending(b.State) {
				return errNoChange
			}
			b.say(reason, words)
			return nil
		})
		if err != nil {
			return p.awsView(a), nil //nolint:nilerr // the attempt is shown as it was
		}
		return p.awsView(after), nil
	}
	if account := deref(checked.Account); account != a.Account {
		return fail(awsconnect.AccountMismatch, fmt.Sprintf("The session is in account %s, not %s.", account, a.Account))
	}
	if other := p.guidedAWS(awsconnect.Partition, &scope, a.Target); other != nil {
		return fail("duplicate", fmt.Sprintf("%s already connects account %s, %s, tag %s.", other.Name, a.Account, a.Region,
			tagWords(a.TagKey, a.TagValue)))
	}
	commands := map[string]any{"preset": awsconnect.Preset, "region": a.Region, "tag": a.TagKey, "user": a.SSHUser}
	if a.TagValue != "" {
		commands["tagValue"] = a.TagValue
	}
	request := ProviderAdd{Kind: KindCommands, Commands: jsonValue(commands)}
	updating := a.Target != ""
	generation := 1
	if updating {
		r, ok := p.record(a.Target)
		if !ok {
			return fail("", "The provider it connects again was removed: start again.")
		}
		id := wire.ProviderID(r.ID)
		request.ID, request.Name = &id, r.Name
		if r.AWS != nil {
			generation = r.AWS.Generation + 1
			commands = mergedCommands(r.Commands, commands)
			request.Commands = jsonValue(commands)
		}
	} else {
		if err := p.room(); err != nil {
			return wire.ProviderAWSAttempt{}, err
		}
		request.Name = a.Name
		if request.Name == "" {
			request.Name = "AWS " + a.Account + " " + a.Region
		}
	}
	id, _, _, err := p.saving(&request, updating)
	if err != nil {
		return fail("", errorWords(err))
	}
	pid := wire.ProviderID(id)
	gen := int64(generation)
	raw, err := Ask(p.router, a.Machine, p.hostName(a.Machine), wire.CallProvidersAws.Name,
		wire.ProviderAWSCarry{Op: "keep", Attempt: a.ID, Provider: &pid, Generation: &gen}, time.Minute)
	var kept wire.ProviderAWSCarried
	if err == nil && json.Unmarshal(raw, &kept) != nil {
		err = providerFailure("%s answered with something this control plane can’t read.", p.hostName(a.Machine))
	}
	if err != nil {
		return fail(failureCode(err), errorWords(err))
	}
	now := wire.DateOf(time.Now())
	connection := &AWSConnection{Partition: awsconnect.Partition, Account: a.Account, RoleARN: deref(checked.RoleArn),
		SourceMode: a.SourceMode, SourcePrincipal: a.SourcePrincipal, Region: a.Region, TagKey: a.TagKey, TagValue: a.TagValue,
		SSHUser: a.SSHUser, Generation: generation, Capabilities: checked.Capabilities, CheckedAt: &now}
	if connection.RoleARN == "" {
		connection.RoleARN = a.RoleARN
	}
	m := wire.MachineRef(a.Machine)
	request.Machine = &m
	_, err = p.saveConnected(request, updating, caller, &connectedSave{id: id, machine: a.Machine, names: kept.SecretNames,
		aws: connection})
	if err != nil {
		if !updating {
			p.forget(&ProviderRecord{ID: id, Machine: &a.Machine})
		}
		return fail(failureCode(err), errorWords(err))
	}
	after, err := p.changeAWSAttempt(a.Person, a.ID, func(b *awsAttempt) error {
		b.State, b.Committed = awsValidated, id
		b.say("", "")
		return nil
	})
	if err != nil {
		return wire.ProviderAWSAttempt{}, err
	}
	verb := "connected"
	switch {
	case a.Converts:
		verb = "converted"
	case updating:
		verb = "connected again"
	}
	p.log(fmt.Sprintf("provider: %s %s to AWS %s %s, generation %d on %s", verb, id, a.Account, a.Region, generation,
		p.hostName(a.Machine)))
	return p.awsView(after), nil
}

// mergedCommands is a guided provider's commands with the scope's laid over: a field a
// person set by hand (a tunnel) stays.
func mergedCommands(before any, scope map[string]any) map[string]any {
	out := map[string]any{}
	if m, ok := before.(map[string]any); ok {
		for k, v := range m {
			out[k] = v
		}
	}
	delete(out, "tagValue")
	for k, v := range scope {
		out[k] = v
	}
	return out
}

// awsConnectCancel is providers/awsConnectCancel.
func (p *Providers) awsConnectCancel(request wire.ProviderAWSConnectCancel, caller Caller) (wire.ProviderAWSAttempt, error) { //nolint:gocritic // as the other answers
	a, err := p.awsCancel(caller.Person, request.Attempt, request.ExpectedRevision)
	if err != nil {
		return wire.ProviderAWSAttempt{}, err
	}
	return p.awsView(a), nil
}

// awsCancel fences a pending attempt: cancelled, and its carrier drops what it staged. A
// validated one keeps its provider and is said as it is.
func (p *Providers) awsCancel(person, id string, revision int64) (*awsAttempt, error) {
	a, err := p.awsAttemptFor(person, id, revision)
	if err != nil {
		return nil, err
	}
	if !awsPending(a.State) {
		return a, nil
	}
	after, err := p.changeAWSAttempt(person, id, func(b *awsAttempt) error {
		if !awsPending(b.State) {
			return errNoChange
		}
		b.State = awsCancelled
		b.say("", "")
		return nil
	})
	if errors.Is(err, errNoChange) {
		return after, nil
	}
	if err != nil {
		return nil, err
	}
	p.dropAWSStaged(after)
	p.log("provider: AWS connection " + id + " cancelled")
	return after, nil
}

// awsView is the attempt as a client sees it, with its instructions made from its scope.
func (p *Providers) awsView(a *awsAttempt) wire.ProviderAWSAttempt {
	if a == nil {
		return wire.ProviderAWSAttempt{}
	}
	scope := a.scope()
	instructions := wire.ProviderAWSInstructions{RoleName: awsconnect.RoleName(&scope),
		PermissionsPolicy: awsconnect.PermissionsPolicy(&scope), SourcePolicy: awsconnect.SourcePolicy(&scope),
		ConsoleUrl: awsconnect.ConsoleURL, RevokeSessionsUrl: optional(awsconnect.RevokeSessionsURL)}
	if a.SourcePrincipal != "" && a.ExternalID != "" {
		instructions.TrustPolicy = optional(awsconnect.TrustPolicy(a.SourcePrincipal, a.ExternalID))
	}
	mode := wire.ProviderAWSSourceMode(a.SourceMode)
	if mode == "" {
		mode = awsconnect.SourceIAMUser
	}
	out := wire.ProviderAWSAttempt{Attempt: a.ID, Revision: a.Revision, State: a.State, ExpiresAt: wire.DateOf(a.ExpiresAt),
		Machine: wire.MachineRef(a.Machine), MachineName: optional(p.hostName(a.Machine)), Partition: awsconnect.Partition,
		Account: a.Account, Region: a.Region, TagKey: a.TagKey, TagValue: optional(a.TagValue), SshUser: optional(a.SSHUser),
		SourceMode: mode, SourcePrincipal: optional(a.SourcePrincipal), SourceKeyGiven: optional(a.KeyGiven),
		ExternalId: a.ExternalID, RoleArn: optional(a.RoleARN), Instructions: instructions, Checks: a.Checks,
		Reason: optional(a.Reason), Problem: optional(a.Problem)}
	if a.Converts {
		out.Converts = optional(wire.ProviderID(a.Target))
	}
	if a.State == awsValidated && a.Committed != "" {
		if s, err := p.savedSummary(a.Committed); err == nil {
			out.Provider = &s
		}
	}
	return out
}

// summaryAWS is a summary's aws: its state from its carrier and its last list.
func (p *Providers) summaryAWS(r *ProviderRecord, l *listed) *wire.ProviderAWS {
	c := r.AWS
	if c == nil {
		return nil
	}
	state, credential := awsconnect.StateConnected, "valid"
	switch {
	case deref(r.Machine) != "" && !p.router.Online(deref(r.Machine)):
		state, credential = awsconnect.StateCarrierOffline, ""
	case l.code == awsconnect.Disconnected, l.code == awsconnect.TrustDenied, l.code == awsconnect.SourceInvalid:
		state, credential = awsconnect.StateDisconnected, "revoked"
	case l.code == awsconnect.Expired:
		state, credential = awsconnect.StateConnected, "expired"
	case l.code == awsconnect.NeedsPermission:
		state = awsconnect.StateNeedsPermission
	case l.code == awsconnect.Unreachable:
		state, credential = awsconnect.StateUnreachable, ""
	case !l.current && l.listedAt != nil:
		credential = ""
	}
	out := &wire.ProviderAWS{Partition: c.Partition, Account: c.Account, RoleArn: c.RoleARN,
		SourceMode: wire.ProviderAWSSourceMode(c.SourceMode), SourcePrincipal: optional(c.SourcePrincipal), Region: c.Region,
		TagKey: c.TagKey, TagValue: optional(c.TagValue), SshUser: optional(c.SSHUser), Generation: int64(c.Generation),
		Revision: optional(int64(r.Rev)), State: state, Credential: optional(credential), Capabilities: c.Capabilities,
		CheckedAt: c.CheckedAt}
	return out
}

func capitalWords(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:] + "."
}

// answerAWS is providers/awsConnectStart, awsConnectCheck and awsConnectCancel.
func (p *Providers) answerAWS(method string, params json.RawMessage, caller Caller) (any, error) {
	switch method {
	case MethodProvidersAWSConnectStart:
		var request wire.ProviderAWSConnectStart
		if err := requireParams(params, &request, "ProviderAWSConnectStart", "account", "region"); err != nil {
			return nil, err
		}
		return p.awsConnectStart(request, caller)
	case MethodProvidersAWSConnectCheck:
		var request wire.ProviderAWSConnectCheck
		if err := requireParams(params, &request, "ProviderAWSConnectCheck", "attempt", "expectedRevision"); err != nil {
			return nil, err
		}
		return p.awsConnectCheck(request, caller)
	}
	var request wire.ProviderAWSConnectCancel
	if err := requireParams(params, &request, "ProviderAWSConnectCancel", "attempt", "expectedRevision"); err != nil {
		return nil, err
	}
	return p.awsConnectCancel(request, caller)
}
