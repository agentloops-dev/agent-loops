package awsconnect

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/credentials/ec2rolecreds"
	"github.com/aws/aws-sdk-go-v2/feature/ec2/imds"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/sts"
	"github.com/aws/smithy-go"
)

// Store is where a carried provider's secrets are: providers.Secrets.
type Store interface {
	Values(provider string) map[string]string
	Set(provider string, secrets map[string]string) error
}

// Connection is a kept guided connection (ConnectionSecret), on this machine only: the
// source, the target role and its external ID, and for iam_user the user's key.
type Connection struct {
	Generation      int    `json:"generation"`
	Mode            string `json:"mode"`
	Scope           Scope  `json:"scope"`
	RoleARN         string `json:"roleArn,omitempty"`
	ExternalID      string `json:"externalId"`
	SourcePrincipal string `json:"sourcePrincipal,omitempty"`
	KeyID           string `json:"keyId,omitempty"`
	KeySecret       string `json:"keySecret,omitempty"`
}

// maxConnection bounds a kept connection (#7792: 8 KiB a credential entry).
const maxConnection = 8 << 10

// The lifetimes and bounds (#7792, "Credential", "Bounds").
const (
	// AttemptLife is how long an attempt's staged source waits for its check and commit.
	AttemptLife = 30 * time.Minute
	// SessionLife is a target session's asked-for length: STS's least.
	SessionLife = 15 * time.Minute
	// renewLead renews a session this long before it ends.
	renewLead = 3 * time.Minute
	// maxStaged bounds the attempts staged here at once.
	maxStaged = 20
	// maxBody caps an AWS answer before it is decoded.
	maxBody = 1 << 20
	// imdsWait bounds the instance-profile probe: off EC2 it never answers.
	imdsWait = 2 * time.Second
)

// Carrier is this machine's guided AWS connections: the staged attempts and each
// provider's session, in memory.
type Carrier struct {
	store Store
	// Endpoint, when not empty, is where STS and EC2 are asked (a test's fake); else AWS's.
	Endpoint string
	// IMDSEndpoint, when not empty, is where the instance metadata is asked (a test's
	// fake); else EC2's link-local address.
	IMDSEndpoint string
	// NoIMDS skips the instance-profile probe (a test, or a machine known to be off EC2).
	NoIMDS bool
	// HTTP is the client AWS is asked with; nil is a default with a body cap.
	HTTP *http.Client
	// ChangeWait bounds a Start's or Stop's one call (30 s when 0); Rereads and RereadEvery
	// pace the reads after one AWS did not answer (4, 5 s apart, when 0) (#9951).
	ChangeWait  time.Duration
	Rereads     int
	RereadEvery time.Duration

	mu       sync.Mutex
	staged   map[string]*staged
	sessions map[string]*session
	// renewing holds one renew at a time for each provider.
	renewing map[string]*sync.Mutex
	now      func() time.Time
}

type staged struct {
	conn    Connection
	checked bool
	until   time.Time
}

type session struct {
	generation int
	creds      aws.Credentials
}

// NewCarrier is the carrier for the secrets in store.
func NewCarrier(store Store) *Carrier {
	return &Carrier{store: store, staged: map[string]*staged{}, sessions: map[string]*session{},
		renewing: map[string]*sync.Mutex{}, now: time.Now}
}

// capped is an http.Client whose answers are cut at maxBody.
func (c *Carrier) client() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: time.Minute, Transport: cappedTransport{http.DefaultTransport}}
}

type cappedTransport struct{ next http.RoundTripper }

func (t cappedTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := t.next.RoundTrip(r)
	if err == nil {
		resp.Body = &cappedBody{ReadCloser: resp.Body, left: maxBody}
	}
	return resp, err
}

type cappedBody struct {
	io.ReadCloser
	left int64
}

func (b *cappedBody) Read(p []byte) (int, error) {
	if b.left <= 0 {
		return 0, errors.New("AWS's answer is over 1 MiB")
	}
	if int64(len(p)) > b.left {
		p = p[:b.left]
	}
	n, err := b.ReadCloser.Read(p)
	b.left -= int64(n)
	return n, err
}

func (c *Carrier) endpoint() *string {
	if c.Endpoint == "" {
		return nil
	}
	return aws.String(c.Endpoint)
}

func (c *Carrier) sts(region string, creds aws.CredentialsProvider) *sts.Client {
	return sts.New(sts.Options{Region: region, Credentials: creds, BaseEndpoint: c.endpoint(), HTTPClient: c.client()})
}

func (c *Carrier) ec2(region string, creds aws.CredentialsProvider) *ec2.Client {
	return ec2.New(ec2.Options{Region: region, Credentials: creds, BaseEndpoint: c.endpoint(), HTTPClient: c.client()})
}

// instanceProfile is the instance-role credential provider through IMDSv2.
func (c *Carrier) instanceProfile() aws.CredentialsProvider {
	options := imds.Options{Endpoint: c.IMDSEndpoint, ClientEnableState: imds.ClientEnabled,
		HTTPClient: &http.Client{Timeout: imdsWait}}
	return aws.NewCredentialsCache(ec2rolecreds.New(func(o *ec2rolecreds.Options) { o.Client = imds.New(options) }))
}

// source is the connection's source credentials: never the default chain.
func (c *Carrier) source(conn *Connection) (aws.CredentialsProvider, error) {
	switch conn.Mode {
	case SourceInstanceProfile:
		return c.instanceProfile(), nil
	case SourceIAMUser:
		if conn.KeyID == "" || conn.KeySecret == "" {
			return nil, failure(SourceInvalid, "Give the IAM user's access key first.")
		}
		return credentials.NewStaticCredentialsProvider(conn.KeyID, conn.KeySecret, ""), nil
	}
	return nil, failure(SourceInvalid, "The connection's source is not known.")
}

// Started is an attempt's source and external ID.
type Started struct {
	Mode            string
	SourcePrincipal string
	ExternalID      string
	KeyGiven        bool
}

func randomID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b) //nolint:errcheck // crypto/rand.Read never fails
	return hex.EncodeToString(b)
}

func (c *Carrier) dropExpiredLocked() {
	for id, s := range c.staged {
		if c.now().After(s.until) {
			delete(c.staged, id)
		}
	}
}

// Start stages an attempt: a new external ID, and the source this machine has: its EC2
// instance profile when IMDSv2 gives one, else an IAM user key to be given. A started
// attempt is given back as it is.
func (c *Carrier) Start(ctx context.Context, attempt string, scope Scope) (Started, error) {
	if err := scope.Check(); err != nil {
		return Started{}, failure("", "%s", capital(err.Error()))
	}
	c.mu.Lock()
	c.dropExpiredLocked()
	if s := c.staged[attempt]; s != nil {
		started := startedOf(&s.conn)
		c.mu.Unlock()
		return started, nil
	}
	if len(c.staged) >= maxStaged {
		c.mu.Unlock()
		return Started{}, failure("", "Too many AWS connections are unfinished on this machine: wait 30 minutes.")
	}
	c.mu.Unlock()
	conn := Connection{Mode: SourceIAMUser, Scope: scope, ExternalID: randomID()}
	if principal, ok := c.probeInstanceProfile(ctx, scope.Region); ok {
		conn.Mode, conn.SourcePrincipal = SourceInstanceProfile, principal
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if s := c.staged[attempt]; s != nil {
		return startedOf(&s.conn), nil
	}
	c.staged[attempt] = &staged{conn: conn, until: c.now().Add(AttemptLife)}
	return startedOf(&conn), nil
}

func startedOf(conn *Connection) Started {
	return Started{Mode: conn.Mode, SourcePrincipal: conn.SourcePrincipal, ExternalID: conn.ExternalID,
		KeyGiven: conn.KeyID != ""}
}

// probeInstanceProfile is this machine's instance-profile role ARN, when it is on EC2 and has
// one.
func (c *Carrier) probeInstanceProfile(ctx context.Context, region string) (string, bool) {
	if c.NoIMDS {
		return "", false
	}
	ctx, cancel := context.WithTimeout(ctx, 2*imdsWait)
	defer cancel()
	out, err := c.sts(region, c.instanceProfile()).GetCallerIdentity(ctx, &sts.GetCallerIdentityInput{})
	if err != nil || out.Arn == nil {
		return "", false
	}
	return SourceRoleARN(*out.Arn)
}

// Step is one step of a check.
type Step struct {
	Name, State, Action, Detail string
}

// Checked is a check's outcome. Passed is the source, the role, the session's account and
// the list all good; the dry runs set Capabilities only.
type Checked struct {
	Mode            string
	SourcePrincipal string
	Account         string
	RoleARN         string
	Capabilities    []string
	Steps           []Step
	Passed          bool
	Reason          string
	Problem         string
}

// GiveKey keeps an IAM user's access key for the attempt, after STS says whose it is.
func (c *Carrier) GiveKey(ctx context.Context, attempt, keyID, secret string) (Checked, error) {
	conn, err := c.stagedConn(attempt)
	if err != nil {
		return Checked{}, err
	}
	if conn.Mode != SourceIAMUser {
		return Checked{}, failure(SourceInvalid, "This machine takes the role with its instance profile: it needs no key.")
	}
	keyID, secret = strings.TrimSpace(keyID), strings.TrimSpace(secret)
	if !keyIDPattern.MatchString(keyID) || len(secret) < 16 || len(secret) > 128 {
		return Checked{}, failure(SourceInvalid, "That is not an AWS access key: its ID starts with AKIA.")
	}
	if strings.HasPrefix(keyID, "ASIA") {
		return Checked{}, failure(SourceInvalid, "That is a temporary key: give the IAM user's long-term access key.")
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	out, err := c.sts(conn.Scope.Region, credentials.NewStaticCredentialsProvider(keyID, secret, "")).
		GetCallerIdentity(ctx, &sts.GetCallerIdentityInput{})
	step := Step{Name: StepSourceIdentity, State: Passed}
	if err != nil {
		f := classify(err, SourceInvalid, "sts:GetCallerIdentity")
		return Checked{Mode: conn.Mode, Steps: []Step{failedStep(StepSourceIdentity, f)}, Reason: f.Code, Problem: f.Words}, nil
	}
	arn := aws.ToString(out.Arn)
	if !IAMUserARN(arn) {
		f := failure(SourceInvalid, "That key is not an IAM user's (%s): make a dedicated IAM user.", arn)
		return Checked{Mode: conn.Mode, Steps: []Step{failedStep(StepSourceIdentity, f)}, Reason: f.Code, Problem: f.Words}, nil
	}
	c.mu.Lock()
	if s := c.staged[attempt]; s != nil {
		s.conn.KeyID, s.conn.KeySecret, s.conn.SourcePrincipal, s.checked = keyID, secret, arn, false
	}
	c.mu.Unlock()
	return Checked{Mode: conn.Mode, SourcePrincipal: arn, Steps: []Step{step}}, nil
}

func (c *Carrier) stagedConn(attempt string) (Connection, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.dropExpiredLocked()
	s := c.staged[attempt]
	if s == nil {
		return Connection{}, failure(Expired, "That AWS connection was started too long ago, or on another machine: start again.")
	}
	return s.conn, nil
}

// Check checks the attempt with the role ARN: the source's identity, AssumeRole with the
// external ID and the session policy, the session's identity, one tagged DescribeInstances
// page, and a dry-run Start and Stop on a tagged instance when there is one.
func (c *Carrier) Check(ctx context.Context, attempt, roleARN string) (Checked, error) {
	conn, err := c.stagedConn(attempt)
	if err != nil {
		return Checked{}, err
	}
	account, _, err := RoleARN(roleARN)
	if err != nil {
		return Checked{}, failure(TrustDenied, "%s", capital(err.Error()))
	}
	if account != conn.Scope.Account {
		return Checked{}, failure(AccountMismatch, "That role is in account %s, not %s.", account, conn.Scope.Account)
	}
	conn.RoleARN = strings.TrimSpace(roleARN)
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	out := c.check(ctx, &conn, "check-"+attempt)
	c.mu.Lock()
	if s := c.staged[attempt]; s != nil {
		s.conn.RoleARN, s.checked = conn.RoleARN, out.Passed
		if s.conn.SourcePrincipal == "" {
			s.conn.SourcePrincipal = out.SourcePrincipal
		}
	}
	c.mu.Unlock()
	return out, nil
}

func (c *Carrier) check(ctx context.Context, conn *Connection, sessionName string) Checked {
	out := Checked{Mode: conn.Mode, SourcePrincipal: conn.SourcePrincipal, RoleARN: conn.RoleARN}
	fail := func(step string, f *Failure) Checked {
		out.Steps = append(out.Steps, failedStep(step, f))
		out.Reason, out.Problem = f.Code, f.Words
		return out
	}
	source, err := c.source(conn)
	if err != nil {
		return fail(StepSourceIdentity, asFailure(err, SourceInvalid))
	}
	region := conn.Scope.Region
	who, err := c.sts(region, source).GetCallerIdentity(ctx, &sts.GetCallerIdentityInput{})
	if err != nil {
		return fail(StepSourceIdentity, classify(err, SourceInvalid, "sts:GetCallerIdentity"))
	}
	if conn.Mode == SourceInstanceProfile {
		if role, ok := SourceRoleARN(aws.ToString(who.Arn)); ok {
			out.SourcePrincipal = role
		}
	} else {
		out.SourcePrincipal = aws.ToString(who.Arn)
	}
	out.Steps = append(out.Steps, Step{Name: StepSourceIdentity, State: Passed})
	creds, err := c.assume(ctx, conn, source, sessionName)
	if err != nil {
		return fail(StepAssumeRole, asFailure(err, TrustDenied))
	}
	out.Steps = append(out.Steps, Step{Name: StepAssumeRole, State: Passed})
	sessionCreds := credentials.StaticCredentialsProvider{Value: creds}
	me, err := c.sts(region, sessionCreds).GetCallerIdentity(ctx, &sts.GetCallerIdentityInput{})
	if err != nil {
		return fail(StepSessionIdentity, classify(err, TrustDenied, "sts:GetCallerIdentity"))
	}
	out.Account = aws.ToString(me.Account)
	if out.Account != conn.Scope.Account {
		return fail(StepSessionIdentity, failure(AccountMismatch, "The session is in account %s, not %s.", out.Account, conn.Scope.Account))
	}
	out.Steps = append(out.Steps, Step{Name: StepSessionIdentity, State: Passed})
	client := c.ec2(region, sessionCreds)
	page, err := client.DescribeInstances(ctx, &ec2.DescribeInstancesInput{Filters: Filters(&conn.Scope), MaxResults: aws.Int32(5)})
	if err != nil {
		return fail(StepDescribe, classify(err, NeedsPermission, "ec2:DescribeInstances"))
	}
	out.Steps = append(out.Steps, Step{Name: StepDescribe, State: Passed})
	out.Capabilities = []string{CanList}
	out.Passed = true
	instance := ""
	for r := range page.Reservations {
		for i := range page.Reservations[r].Instances {
			in := &page.Reservations[r].Instances[i]
			if instance == "" && Tagged(in.Tags, &conn.Scope) {
				instance = aws.ToString(in.InstanceId)
			}
		}
	}
	for _, dry := range []struct{ step, action, capability string }{
		{StepStartDryRun, "ec2:StartInstances", CanStart}, {StepStopDryRun, "ec2:StopInstances", CanStop},
	} {
		if instance == "" {
			out.Steps = append(out.Steps, Step{Name: dry.step, State: Skipped, Action: dry.action,
				Detail: "No tagged instance to try it on."})
			continue
		}
		var err error
		if dry.capability == CanStart {
			_, err = client.StartInstances(ctx, &ec2.StartInstancesInput{InstanceIds: []string{instance}, DryRun: aws.Bool(true)})
		} else {
			_, err = client.StopInstances(ctx, &ec2.StopInstancesInput{InstanceIds: []string{instance}, DryRun: aws.Bool(true)})
		}
		switch apiCode(err) {
		case "DryRunOperation":
			out.Steps = append(out.Steps, Step{Name: dry.step, State: Passed, Action: dry.action})
			out.Capabilities = append(out.Capabilities, dry.capability)
		case "UnauthorizedOperation", "AccessDenied", "AccessDeniedException":
			out.Steps = append(out.Steps, Step{Name: dry.step, State: Failed, Action: dry.action,
				Detail: "The role may not " + dry.action + " on " + instance + "."})
		default:
			// A state that the action does not fit says nothing about the permission.
			out.Steps = append(out.Steps, Step{Name: dry.step, State: Skipped, Action: dry.action,
				Detail: "AWS did not say: " + errorCode(err)})
		}
	}
	return out
}

// sessionName is a valid RoleSessionName: at most 64 of [\w+=,.@-].
var sessionNameBad = regexp.MustCompile(`[^\w+=,.@-]`)

func sessionNameOf(name string) string {
	name = sessionNameBad.ReplaceAllString("agent-loops-"+name, "-")
	if len(name) > 64 {
		name = name[:64]
	}
	return name
}

// assume takes the target role for 15 minutes, limited by the session policy.
func (c *Carrier) assume(ctx context.Context, conn *Connection, source aws.CredentialsProvider, name string) (aws.Credentials, error) {
	out, err := c.sts(conn.Scope.Region, source).AssumeRole(ctx, &sts.AssumeRoleInput{
		RoleArn: aws.String(conn.RoleARN), RoleSessionName: aws.String(sessionNameOf(name)),
		ExternalId: aws.String(conn.ExternalID), DurationSeconds: aws.Int32(int32(SessionLife / time.Second)),
		Policy: aws.String(PermissionsPolicy(&conn.Scope)),
	})
	if err != nil {
		f := classify(err, TrustDenied, "sts:AssumeRole")
		if f.Code == TrustDenied {
			f.Words = fmt.Sprintf("AWS refused to give %s a session of %s: the role's trust must name %s with the external ID, and the source may call sts:AssumeRole on it.",
				orWords(conn.SourcePrincipal, "the source"), conn.RoleARN, orWords(conn.SourcePrincipal, "the source"))
		}
		return aws.Credentials{}, f
	}
	if out.Credentials == nil {
		return aws.Credentials{}, failure(Unreachable, "AWS gave no session.")
	}
	return aws.Credentials{AccessKeyID: aws.ToString(out.Credentials.AccessKeyId),
		SecretAccessKey: aws.ToString(out.Credentials.SecretAccessKey), SessionToken: aws.ToString(out.Credentials.SessionToken),
		CanExpire: true, Expires: aws.ToTime(out.Credentials.Expiration), Source: "agent-loops"}, nil
}

// Keep makes a checked attempt the provider's connection, as generation: the keys a manual
// provider had go (the sessions replace them), and the session cache of the provider is
// emptied. The attempt is spent.
func (c *Carrier) Keep(provider, attempt string, generation int) ([]string, error) {
	c.mu.Lock()
	s := c.staged[attempt]
	if s == nil || c.now().After(s.until) {
		c.mu.Unlock()
		return nil, failure(Expired, "That AWS connection was started too long ago, or on another machine: start again.")
	}
	if !s.checked {
		c.mu.Unlock()
		return nil, failure(TrustDenied, "That AWS connection has not passed its check.")
	}
	conn := s.conn
	c.mu.Unlock()
	conn.Generation = generation
	data, err := json.Marshal(conn) //nolint:gosec // G117: written only to this machine's provider secrets (0600)
	if err != nil {
		return nil, err
	}
	if len(data) > maxConnection {
		return nil, errors.New("the AWS connection is over 8 KiB")
	}
	if err := c.store.Set(provider, map[string]string{ConnectionSecret: string(data), KeySecret: "", SecretSecret: "",
		SessionSecret: ""}); err != nil {
		return nil, err
	}
	c.mu.Lock()
	delete(c.staged, attempt)
	delete(c.sessions, provider)
	c.mu.Unlock()
	return []string{ConnectionSecret}, nil
}

// Cancel drops what the attempt staged here: its source key goes with it.
func (c *Carrier) Cancel(attempt string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.staged, attempt)
}

// Kept is the provider's kept connection, or nil.
func Kept(values map[string]string) *Connection {
	raw := values[ConnectionSecret]
	if raw == "" {
		return nil
	}
	var conn Connection
	if json.Unmarshal([]byte(raw), &conn) != nil || conn.RoleARN == "" {
		return nil
	}
	return &conn
}

// Session is the provider's session keys, laid over its values for one call: renewed here
// when it ends within 3 minutes, one renew at a time for each provider; renewed says a new
// session was made, so a provider server made with the old one is made again. Nil when the
// provider is not a guided AWS one.
func (c *Carrier) Session(ctx context.Context, provider string) (values map[string]string, renewed bool, err error) {
	conn := Kept(c.store.Values(provider))
	if conn == nil {
		return nil, false, nil
	}
	c.mu.Lock()
	turn := c.renewing[provider]
	if turn == nil {
		turn = &sync.Mutex{}
		c.renewing[provider] = turn
	}
	c.mu.Unlock()
	turn.Lock()
	defer turn.Unlock()
	c.mu.Lock()
	s := c.sessions[provider]
	c.mu.Unlock()
	if s == nil || s.generation != conn.Generation || c.now().Add(renewLead).After(s.creds.Expires) {
		source, err := c.source(conn)
		if err != nil {
			return nil, false, err
		}
		creds, err := c.assume(ctx, conn, source, provider)
		if err != nil {
			var f *Failure
			if errors.As(err, &f) && f.Code == TrustDenied {
				f.Code = Disconnected
			}
			if s != nil && s.generation == conn.Generation && c.now().Before(s.creds.Expires) && isTransport(err) {
				// A transport error keeps the last session while it lasts.
				return sessionValues(&s.creds), false, nil
			}
			return nil, false, err
		}
		s = &session{generation: conn.Generation, creds: creds}
		c.mu.Lock()
		c.sessions[provider] = s
		c.mu.Unlock()
		renewed = true
	}
	return sessionValues(&s.creds), renewed, nil
}

// Current is the provider's session keys as they are now, with no renew: what a provider
// server is made with. Nil when it has none.
func (c *Carrier) Current(provider string) map[string]string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if s := c.sessions[provider]; s != nil {
		return sessionValues(&s.creds)
	}
	return nil
}

func sessionValues(creds *aws.Credentials) map[string]string {
	return map[string]string{KeySecret: creds.AccessKeyID, SecretSecret: creds.SecretAccessKey, SessionSecret: creds.SessionToken}
}

// Expire drops the provider's session, after AWS said it expired: the next call renews it.
func (c *Carrier) Expire(provider string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.sessions, provider)
}

// Forget drops the provider's session; its secrets go with the store's. A session AWS gave
// already lasts until it ends: RevokeSessionsURL says how to cut it off.
func (c *Carrier) Forget(provider string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.sessions, provider)
	delete(c.renewing, provider)
}

// Filters is DescribeInstances' filter for the scope's tag, and the states a guided provider
// lists (not terminated).
func Filters(s *Scope) []ec2types.Filter {
	tag := ec2types.Filter{Name: aws.String("tag-key"), Values: []string{s.TagKey}}
	if s.TagValue != "" {
		tag = ec2types.Filter{Name: aws.String("tag:" + s.TagKey), Values: []string{s.TagValue}}
	}
	return []ec2types.Filter{tag, {Name: aws.String("instance-state-name"),
		Values: []string{"pending", "running", "stopping", "stopped", "shutting-down"}}}
}

// Tagged says an instance has the scope's tag: the carrier drops any that has not, whatever
// AWS answered.
func Tagged(tags []ec2types.Tag, s *Scope) bool {
	for _, t := range tags {
		if aws.ToString(t.Key) == s.TagKey && (s.TagValue == "" || aws.ToString(t.Value) == s.TagValue) {
			return true
		}
	}
	return false
}

// ExpiredSession says an error is AWS refusing an expired session.
func ExpiredSession(words string) bool {
	return strings.Contains(words, "ExpiredToken") || strings.Contains(words, "RequestExpired") ||
		strings.Contains(words, "security token included in the request is expired") || strings.Contains(words, "token has expired")
}

func apiCode(err error) string {
	var api smithy.APIError
	if errors.As(err, &api) {
		return api.ErrorCode()
	}
	return ""
}

func errorCode(err error) string {
	if code := apiCode(err); code != "" {
		return code
	}
	return "no answer"
}

func isTransport(err error) bool {
	var netErr net.Error
	var f *Failure
	return errors.As(err, &netErr) || (errors.As(err, &f) && f.Code == Unreachable)
}

// classify is an AWS error as a Failure: a denial is denied's code with the action; a
// network error is unreachable. Never the answer's body.
func classify(err error, denied, action string) *Failure {
	code := apiCode(err)
	switch code {
	case "":
		if errors.Is(err, context.DeadlineExceeded) || isTransport(err) {
			return failure(Unreachable, "AWS did not answer %s.", action)
		}
		var f *Failure
		if errors.As(err, &f) {
			return f
		}
		return failure(Unreachable, "AWS did not answer %s.", action)
	case "AccessDenied", "AccessDeniedException", "UnauthorizedOperation", "UnauthorizedAccess":
		return &Failure{Code: denied, Words: "AWS refused " + action + " (" + code + ")."}
	case "InvalidClientTokenId", "SignatureDoesNotMatch", "AuthFailure", "InvalidAccessKeyId":
		return failure(SourceInvalid, "AWS does not know that key (%s): give the IAM user's key again.", code)
	case "ExpiredToken", "RequestExpired":
		return failure(Expired, "AWS said the session expired (%s).", code)
	case "RegionDisabledException", "OptInRequired":
		return failure(NeedsPermission, "The region is not on for this account (%s).", code)
	}
	return failure(denied, "AWS refused %s (%s).", action, code)
}

func asFailure(err error, code string) *Failure {
	var f *Failure
	if errors.As(err, &f) {
		return f
	}
	return failure(code, "%s", err.Error())
}

func failedStep(name string, f *Failure) Step {
	step := Step{Name: name, State: Failed, Detail: f.Words}
	switch name {
	case StepAssumeRole:
		step.Action = "sts:AssumeRole"
	case StepDescribe:
		step.Action = "ec2:DescribeInstances"
	}
	return step
}

func orWords(s, otherwise string) string {
	if s == "" {
		return otherwise
	}
	return s
}

func capital(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:] + "."
}
