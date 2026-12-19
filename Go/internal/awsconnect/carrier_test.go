package awsconnect

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

// memStore is providers.Secrets in memory.
type memStore struct {
	mu  sync.Mutex
	all map[string]map[string]string
}

func (s *memStore) Values(provider string) map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]string{}
	for k, v := range s.all[provider] {
		out[k] = v
	}
	return out
}

func (s *memStore) Set(provider string, secrets map[string]string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.all == nil {
		s.all = map[string]map[string]string{}
	}
	mine := s.all[provider]
	if mine == nil {
		mine = map[string]string{}
	}
	for k, v := range secrets {
		if v == "" {
			delete(mine, k)
		} else {
			mine[k] = v
		}
	}
	s.all[provider] = mine
	return nil
}

//nolint:gosec // G101: a fake's keys
const (
	account    = "123456789012"
	userKey    = "AKIAUSERKEY000000001"
	userSecret = "user-secret-access-key-0001"
	userARN    = "arn:aws:iam::123456789012:user/agent-loops"
	profileKey = "ASIAPROFILE000000001"
	targetRole = "arn:aws:iam::123456789012:role/AgentLoopsEC2-us-east-1"
)

// fakeAWS is STS and EC2's Query APIs as the SDK asks them, with what each call was given.
type fakeAWS struct {
	mu         sync.Mutex
	externalID string
	trustDeny  bool
	assumes    int
	calls      []string
	policies   []string
	durations  []string
	filters    []string
	expiry     time.Duration
	// ec2, when set, answers DescribeInstances, StartInstances and StopInstances (#9951).
	ec2 *fakeEC2
}

func keyOf(r *http.Request) string {
	auth := r.Header.Get("Authorization")
	_, rest, _ := strings.Cut(auth, "Credential=")
	key, _, _ := strings.Cut(rest, "/")
	return key
}

func (f *fakeAWS) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", 400)
		return
	}
	action, key := r.Form.Get("Action"), keyOf(r)
	if f.ec2 != nil && strings.HasSuffix(action, "Instances") {
		f.ec2.serve(w, r, action, key)
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, action+" "+key)
	stsError := func(status int, code string) {
		w.WriteHeader(status)
		fmt.Fprintf(w, `<ErrorResponse><Error><Type>Sender</Type><Code>%s</Code><Message>no</Message></Error><RequestId>1</RequestId></ErrorResponse>`, code)
	}
	ec2Error := func(status int, code string) {
		w.WriteHeader(status)
		fmt.Fprintf(w, `<Response><Errors><Error><Code>%s</Code><Message>no</Message></Error></Errors><RequestID>1</RequestID></Response>`, code)
	}
	w.Header().Set("Content-Type", "text/xml")
	switch action {
	case "GetCallerIdentity":
		arn := ""
		switch {
		case key == userKey:
			arn = userARN
		case key == profileKey:
			arn = "arn:aws:sts::123456789012:assumed-role/CarrierProfile/i-0carrier"
		case strings.HasPrefix(key, "ASIASESSION"):
			arn = "arn:aws:sts::123456789012:assumed-role/AgentLoopsEC2-us-east-1/agent-loops"
		default:
			stsError(403, "InvalidClientTokenId")
			return
		}
		fmt.Fprintf(w, `<GetCallerIdentityResponse xmlns="https://sts.amazonaws.com/doc/2011-06-15/"><GetCallerIdentityResult><Arn>%s</Arn><UserId>U</UserId><Account>%s</Account></GetCallerIdentityResult><ResponseMetadata><RequestId>1</RequestId></ResponseMetadata></GetCallerIdentityResponse>`, arn, account)
	case "AssumeRole":
		f.policies = append(f.policies, r.Form.Get("Policy"))
		f.durations = append(f.durations, r.Form.Get("DurationSeconds"))
		if f.trustDeny || r.Form.Get("ExternalId") != f.externalID || r.Form.Get("RoleArn") != targetRole ||
			(key != userKey && key != profileKey) {
			stsError(403, "AccessDenied")
			return
		}
		f.assumes++
		expiry := f.expiry
		if expiry == 0 {
			expiry = 15 * time.Minute
		}
		fmt.Fprintf(w, `<AssumeRoleResponse xmlns="https://sts.amazonaws.com/doc/2011-06-15/"><AssumeRoleResult><Credentials><AccessKeyId>ASIASESSION%08d</AccessKeyId><SecretAccessKey>session-secret</SecretAccessKey><SessionToken>session-token-%d</SessionToken><Expiration>%s</Expiration></Credentials><AssumedRoleUser><Arn>a</Arn><AssumedRoleId>b</AssumedRoleId></AssumedRoleUser></AssumeRoleResult><ResponseMetadata><RequestId>1</RequestId></ResponseMetadata></AssumeRoleResponse>`,
			f.assumes, f.assumes, time.Now().Add(expiry).UTC().Format(time.RFC3339))
	case "DescribeInstances":
		if !strings.HasPrefix(key, "ASIASESSION") {
			ec2Error(403, "UnauthorizedOperation")
			return
		}
		var filters []string
		for k, v := range r.Form {
			if strings.HasPrefix(k, "Filter.") {
				filters = append(filters, k+"="+strings.Join(v, ","))
			}
		}
		f.filters = append(f.filters, strings.Join(filters, "&"))
		// One untagged instance AWS should not have given, then a tagged one.
		fmt.Fprint(w, `<DescribeInstancesResponse xmlns="http://ec2.amazonaws.com/doc/2016-11-15/"><requestId>1</requestId><reservationSet><item><reservationId>r-1</reservationId><instancesSet><item><instanceId>i-untagged</instanceId><instanceState><code>80</code><name>stopped</name></instanceState></item><item><instanceId>i-0tagged</instanceId><instanceState><code>80</code><name>stopped</name></instanceState><tagSet><item><key>agents</key><value>yes</value></item></tagSet></item></instancesSet></item></reservationSet></DescribeInstancesResponse>`)
	case "StartInstances":
		if r.Form.Get("DryRun") != "true" || r.Form.Get("InstanceId.1") != "i-0tagged" {
			ec2Error(400, "InvalidParameter")
			return
		}
		ec2Error(412, "DryRunOperation")
	case "StopInstances":
		ec2Error(403, "UnauthorizedOperation")
	default:
		ec2Error(400, "InvalidAction")
	}
}

// fakeIMDS is IMDSv2 with an instance profile, CarrierProfile.
func fakeIMDS() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPut && r.URL.Path == "/latest/api/token":
			w.Header().Set("X-Aws-Ec2-Metadata-Token-Ttl-Seconds", "21600")
			fmt.Fprint(w, "imds-token")
		case r.Header.Get("X-Aws-Ec2-Metadata-Token") != "imds-token":
			w.WriteHeader(401)
		case r.URL.Path == "/latest/meta-data/iam/security-credentials/":
			fmt.Fprint(w, "CarrierProfile")
		case r.URL.Path == "/latest/meta-data/iam/security-credentials/CarrierProfile":
			_ = json.NewEncoder(w).Encode(map[string]string{"Code": "Success", "Type": "AWS-HMAC", "AccessKeyId": profileKey,
				"SecretAccessKey": "profile-secret", "Token": "profile-token",
				"Expiration": time.Now().Add(time.Hour).UTC().Format(time.RFC3339), "LastUpdated": time.Now().UTC().Format(time.RFC3339)})
		default:
			w.WriteHeader(404)
		}
	})
}

func newTestCarrier(t *testing.T, imds bool) (*Carrier, *fakeAWS, *memStore) {
	t.Helper()
	f := &fakeAWS{}
	server := httptest.NewServer(f)
	t.Cleanup(server.Close)
	store := &memStore{}
	c := NewCarrier(store)
	c.Endpoint, c.NoIMDS = server.URL, !imds
	if imds {
		m := httptest.NewServer(fakeIMDS())
		t.Cleanup(m.Close)
		c.IMDSEndpoint = m.URL
	}
	return c, f, store
}

var scope = Scope{Account: account, Region: "us-east-1", TagKey: "agents"}

// An IAM-user carrier: the key is checked with STS and kept for the attempt; the check takes
// the role with the external ID, a 15-minute session and the session policy, reads the
// session's account, lists with the tag filter and dry-runs Start and Stop on the tagged
// instance; keep makes it the provider's connection; the session goes to the preset in
// memory and is renewed before its end (#9950).
func TestAnIAMUserConnection(t *testing.T) {
	ctx := context.Background()
	c, f, store := newTestCarrier(t, false)
	started, err := c.Start(ctx, "a1", scope)
	if err != nil || started.Mode != SourceIAMUser || len(started.ExternalID) != 32 || started.SourcePrincipal != "" {
		t.Fatalf("%v %+v", err, started)
	}
	f.externalID = started.ExternalID
	if again, _ := c.Start(ctx, "a1", scope); again.ExternalID != started.ExternalID {
		t.Fatal("a started attempt got a new external ID")
	}
	if _, err := c.Keep("p1", "a1", 1); err == nil {
		t.Fatal("an unchecked attempt was kept")
	}
	if _, err := c.Check(ctx, "a1", targetRole); err != nil {
		t.Fatal(err)
	}
	// No key yet: the source step fails.
	given, err := c.GiveKey(ctx, "a1", "AKIAWRONG0000000001", "wrong-secret-access-key")
	if err != nil || given.Reason != SourceInvalid {
		t.Fatalf("%v %+v", err, given)
	}
	given, err = c.GiveKey(ctx, "a1", userKey, userSecret)
	if err != nil || given.SourcePrincipal != userARN || given.Reason != "" {
		t.Fatalf("%v %+v", err, given)
	}
	checked, err := c.Check(ctx, "a1", targetRole)
	if err != nil || !checked.Passed || checked.Account != account || checked.SourcePrincipal != userARN {
		t.Fatalf("%v %+v", err, checked)
	}
	if got := strings.Join(checked.Capabilities, ","); got != "list,start" {
		t.Fatalf("capabilities %s, %+v", got, checked.Steps)
	}
	steps := map[string]Step{}
	for _, s := range checked.Steps {
		steps[s.Name] = s
	}
	if steps[StepStopDryRun].State != Failed || steps[StepStopDryRun].Action != "ec2:StopInstances" || len(steps) != 6 {
		t.Fatalf("%+v", checked.Steps)
	}
	if f.durations[len(f.durations)-1] != "900" || !strings.Contains(f.policies[len(f.policies)-1], `"aws:ResourceTag/agents": "false"`) {
		t.Fatalf("%v %s", f.durations, f.policies[len(f.policies)-1])
	}
	if !strings.Contains(f.filters[0], "tag-key") || !strings.Contains(f.filters[0], "instance-state-name") {
		t.Fatalf("%s", f.filters[0])
	}
	names, err := c.Keep("p1", "a1", 3)
	if err != nil || len(names) != 1 || names[0] != ConnectionSecret {
		t.Fatalf("%v %v", err, names)
	}
	kept := Kept(store.Values("p1"))
	if kept == nil || kept.Generation != 3 || kept.KeyID != userKey || kept.RoleARN != targetRole {
		t.Fatalf("%+v", kept)
	}
	if _, err := c.Keep("p1", "a1", 4); err == nil {
		t.Fatal("an attempt was spent twice")
	}
}

// The kept connection's session: made once and laid over the values, renewed near its end,
// and disconnected when the role's trust is removed (#9950).
func TestASessionIsRenewedOnTheCarrier(t *testing.T) {
	ctx := context.Background()
	c, f, store := connected(t)
	values, renewed, err := c.Session(ctx, "p1")
	if err != nil || !renewed || values[KeySecret] == "" || values[SessionSecret] == "" || store.Values("p1")[KeySecret] != "" {
		t.Fatalf("%v %v %v", err, renewed, values)
	}
	if _, renewed, _ := c.Session(ctx, "p1"); renewed {
		t.Fatal("a fresh session was made again")
	}
	f.mu.Lock()
	f.expiry = time.Minute
	f.mu.Unlock()
	c.Expire("p1")
	_, _, _ = c.Session(ctx, "p1")
	if _, renewed, _ := c.Session(ctx, "p1"); !renewed {
		t.Fatal("a session ending within 3 minutes was not renewed")
	}
	// The role's trust removed: disconnected.
	f.mu.Lock()
	f.trustDeny = true
	f.mu.Unlock()
	c.Expire("p1")
	if _, _, err := c.Session(ctx, "p1"); err == nil || codeOf(err) != Disconnected {
		t.Fatalf("%v", err)
	}
	if c.Current("p2") != nil {
		t.Fatal("a provider with no connection has a session")
	}
}

// An EC2 carrier takes the role with its instance profile through IMDSv2: the source is
// the profile's role, and no key is asked for (#9950).
func TestAnInstanceProfileConnection(t *testing.T) {
	ctx := context.Background()
	c, f, _ := newTestCarrier(t, true)
	started, err := c.Start(ctx, "a1", scope)
	if err != nil || started.Mode != SourceInstanceProfile || started.SourcePrincipal != "arn:aws:iam::123456789012:role/CarrierProfile" {
		t.Fatalf("%v %+v", err, started)
	}
	if _, err := c.GiveKey(ctx, "a1", userKey, userSecret); err == nil {
		t.Fatal("a key was taken for an instance profile")
	}
	f.externalID = "not-this-one"
	checked, err := c.Check(ctx, "a1", targetRole)
	if err != nil || checked.Passed || checked.Reason != TrustDenied || !strings.Contains(checked.Problem, "external ID") {
		t.Fatalf("%v %+v", err, checked)
	}
	f.externalID = started.ExternalID
	checked, err = c.Check(ctx, "a1", targetRole)
	if err != nil || !checked.Passed {
		t.Fatalf("%v %+v", err, checked)
	}
}

// A role in another account, a cancelled attempt, an expired one and a bad scope are
// refused before AWS is asked (#9950).
func TestRefusedBeforeAWS(t *testing.T) {
	ctx := context.Background()
	c, f, _ := newTestCarrier(t, false)
	if _, err := c.Start(ctx, "a0", Scope{Account: "1234", Region: "us-east-1", TagKey: "agents"}); err == nil {
		t.Fatal("a short account was taken")
	}
	if _, err := c.Start(ctx, "a0", Scope{Account: account, Region: "us-east-1", TagKey: "aws:name"}); err == nil {
		t.Fatal("an aws: tag was taken")
	}
	if _, err := c.Start(ctx, "a1", scope); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Check(ctx, "a1", "arn:aws:iam::999999999999:role/x"); err == nil || codeOf(err) != AccountMismatch {
		t.Fatalf("%v", err)
	}
	c.Cancel("a1")
	if _, err := c.Check(ctx, "a1", targetRole); err == nil || codeOf(err) != Expired {
		t.Fatalf("%v", err)
	}
	if _, err := c.Start(ctx, "a2", scope); err != nil {
		t.Fatal(err)
	}
	c.now = func() time.Time { return time.Now().Add(AttemptLife + time.Minute) }
	if _, err := c.Check(ctx, "a2", targetRole); err == nil {
		t.Fatal("an expired attempt was checked")
	}
	if len(f.calls) != 0 {
		t.Fatalf("AWS was asked: %v", f.calls)
	}
}

// The policies name exactly the scope: Describe in the region, Start and Stop on tagged
// instances of the account, the trust's principal and external ID.
func TestPolicies(t *testing.T) {
	s := Scope{Account: account, Region: "eu-west-1", TagKey: "team", TagValue: "ops"}
	var p policy
	if err := json.Unmarshal([]byte(PermissionsPolicy(&s)), &p); err != nil || len(p.Statement) != 2 {
		t.Fatalf("%v %+v", err, p)
	}
	text := PermissionsPolicy(&s)
	for _, want := range []string{`"arn:aws:ec2:eu-west-1:123456789012:instance/*"`, `"aws:ResourceTag/team": "ops"`,
		`"aws:RequestedRegion": "eu-west-1"`} {
		if !strings.Contains(text, want) {
			t.Fatalf("%s lacks %s", text, want)
		}
	}
	trust := TrustPolicy(userARN, "ext")
	if !strings.Contains(trust, `"sts:ExternalId": "ext"`) || !strings.Contains(trust, userARN) {
		t.Fatal(trust)
	}
	if u, err := url.Parse(ConsoleURL); err != nil || u.RawQuery != "" || u.Host != "console.aws.amazon.com" {
		t.Fatal(ConsoleURL)
	}
	if role, ok := SourceRoleARN("arn:aws:sts::123456789012:assumed-role/R/i-1"); !ok || role != "arn:aws:iam::123456789012:role/R" {
		t.Fatal(role)
	}
	if _, name, err := RoleARN(" arn:aws:iam::123456789012:role/path/Name "); err != nil || name != "Name" {
		t.Fatal(name, err)
	}
	if ExpiredSession("answered 400: The security token included in the request is expired") != true {
		t.Fatal("expired not read")
	}
}

// connected is a carrier with p1 kept: an IAM user's checked connection.
func connected(t *testing.T) (*Carrier, *fakeAWS, *memStore) {
	t.Helper()
	ctx := context.Background()
	c, f, store := newTestCarrier(t, false)
	started, err := c.Start(ctx, "a1", scope)
	if err != nil {
		t.Fatal(err)
	}
	f.externalID = started.ExternalID
	if _, err := c.GiveKey(ctx, "a1", userKey, userSecret); err != nil {
		t.Fatal(err)
	}
	if checked, err := c.Check(ctx, "a1", targetRole); err != nil || !checked.Passed {
		t.Fatalf("%v %+v", err, checked)
	}
	if _, err := c.Keep("p1", "a1", 1); err != nil {
		t.Fatal(err)
	}
	return c, f, store
}

func codeOf(err error) string {
	var f *Failure
	if errors.As(err, &f) {
		return f.Code
	}
	return ""
}
