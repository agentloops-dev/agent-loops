package awsconnect

import (
	"context"
	"errors"
	"regexp"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
)

// A guided provider's instances (#9951, epic #7792, "Choose and set up", "Setup operation",
// "Storage and access" 6 and 7): one tagged DescribeInstances page at a time, the linked
// instances read by their IDs 50 to a call, and a Start or Stop after a read of the exact
// instance and a dry run. The carrier drops each instance without the scope's tag, whatever
// AWS answered, and makes no instance and deletes none.

// The reasons a page, a read or a change can give besides the connection's (wire
// ProviderAWSInstances.reason, MachineInfo.lost).
const (
	Throttled     = "throttled"
	TagRemoved    = "tag_removed"
	Missing       = "missing"
	InstanceStore = "instance_store"
	WrongState    = "incorrect_state"
)

// The bounds (#7792, "Bounds").
const (
	// PageMost is the most instances on a page, and PageLeast the fewest AWS takes as MaxResults.
	PageMost  = 50
	PageLeast = 5
	// IDsPerRead is how many linked instances one status read asks for.
	IDsPerRead = 50
	// StatusMost bounds the linked instances one status call reads.
	StatusMost = 500
	// ThrottledFor is how long a throttled read waits before AWS is asked again.
	ThrottledFor = 30 * time.Second
	// changeWait bounds a Start's or Stop's one call: past it the outcome is not known.
	changeWait = 30 * time.Second
)

var instanceIDPattern = regexp.MustCompile(`^i-[0-9a-f]{8,17}$`)

// InstanceID says id is an EC2 instance ID.
func InstanceID(id string) bool { return instanceIDPattern.MatchString(id) }

// Instance is one instance as a client sees it: never a tag but Name and the selector's.
type Instance struct {
	ID         string `json:"id"`
	Name       string `json:"name,omitempty"`
	State      string `json:"state"`
	Type       string `json:"type,omitempty"`
	TagValue   string `json:"tagValue,omitempty"`
	PrivateIP  string `json:"privateIp,omitempty"`
	PublicIP   string `json:"publicIp,omitempty"`
	PrivateDNS string `json:"privateDns,omitempty"`
	Zone       string `json:"zone,omitempty"`
	RootDevice string `json:"rootDevice,omitempty"`
}

func instanceOf(in *ec2types.Instance, s *Scope) Instance {
	out := Instance{ID: aws.ToString(in.InstanceId), Type: string(in.InstanceType), PrivateIP: aws.ToString(in.PrivateIpAddress),
		PublicIP: aws.ToString(in.PublicIpAddress), PrivateDNS: aws.ToString(in.PrivateDnsName), RootDevice: string(in.RootDeviceType)}
	if in.State != nil {
		out.State = string(in.State.Name)
	}
	if in.Placement != nil {
		out.Zone = aws.ToString(in.Placement.AvailabilityZone)
	}
	for _, t := range in.Tags {
		switch aws.ToString(t.Key) {
		case "Name":
			out.Name = aws.ToString(t.Value)
		case s.TagKey:
			out.TagValue = aws.ToString(t.Value)
		}
	}
	return out
}

// PageAsk is one page's ask: its size, and AWS's NextToken for a page after the first.
type PageAsk struct {
	Limit int    `json:"limit,omitempty"`
	Token string `json:"token,omitempty"`
}

// Page is one page of the scope's tagged instances, with the token of the next. Code and
// Problem say why AWS gave none.
type Page struct {
	Instances  []Instance `json:"instances"`
	Next       string     `json:"next,omitempty"`
	Generation int        `json:"generation"`
	Code       string     `json:"code,omitempty"`
	Problem    string     `json:"problem,omitempty"`
}

// session is the provider's kept connection and an EC2 client with its current session.
func (c *Carrier) session(ctx context.Context, provider string) (*Connection, *ec2.Client, error) {
	conn := Kept(c.store.Values(provider))
	if conn == nil {
		return nil, nil, failure(Disconnected, "This machine keeps no AWS connection for that provider: connect it again.")
	}
	if _, _, err := c.Session(ctx, provider); err != nil {
		return nil, nil, err
	}
	c.mu.Lock()
	s := c.sessions[provider]
	c.mu.Unlock()
	if s == nil {
		return nil, nil, failure(Disconnected, "AWS gave no session for that provider.")
	}
	return conn, c.ec2(conn.Scope.Region, credentials.StaticCredentialsProvider{Value: s.creds}), nil
}

// withSession runs call with the provider's session, and once more with a new one when AWS
// said the session expired before its time: an expired session changed nothing in AWS.
func (c *Carrier) withSession(ctx context.Context, provider string, call func(*Connection, *ec2.Client) error) error {
	conn, client, err := c.session(ctx, provider)
	if err != nil {
		return err
	}
	err = call(conn, client)
	if code := apiCode(err); code == "ExpiredToken" || code == "RequestExpired" {
		c.Expire(provider)
		if conn, client, err = c.session(ctx, provider); err != nil {
			return err
		}
		err = call(conn, client)
	}
	return err
}

// readFailure is a read's error as a Failure: throttled has its own code.
func readFailure(err error, action string) *Failure {
	switch apiCode(err) {
	case "RequestLimitExceeded", "Throttling", "ThrottlingException":
		return failure(Throttled, "AWS throttled %s (%s): it is asked again in 30 s.", action, apiCode(err))
	}
	var f *Failure
	if errors.As(err, &f) {
		return f
	}
	return classify(err, NeedsPermission, action)
}

// Instances is one page of the scope's tagged instances: one DescribeInstances call with the
// tag filter and MaxResults, no call for each row. An instance without the tag is dropped.
func (c *Carrier) Instances(ctx context.Context, provider string, ask PageAsk) Page {
	limit := ask.Limit
	if limit <= 0 || limit > PageMost {
		limit = PageMost
	}
	limit = max(limit, PageLeast)
	var out Page
	err := c.withSession(ctx, provider, func(conn *Connection, client *ec2.Client) error {
		out.Generation = conn.Generation
		input := &ec2.DescribeInstancesInput{Filters: Filters(&conn.Scope), MaxResults: aws.Int32(int32(limit))} //nolint:gosec // G115: limit is 5 to 50
		if ask.Token != "" {
			input.NextToken = aws.String(ask.Token)
		}
		page, err := client.DescribeInstances(ctx, input)
		if err != nil {
			return err
		}
		out.Instances = out.Instances[:0]
		for r := range page.Reservations {
			for i := range page.Reservations[r].Instances {
				in := &page.Reservations[r].Instances[i]
				if Tagged(in.Tags, &conn.Scope) && len(out.Instances) < limit {
					out.Instances = append(out.Instances, instanceOf(in, &conn.Scope))
				}
			}
		}
		out.Next = aws.ToString(page.NextToken)
		return nil
	})
	if err != nil {
		f := readFailure(err, "ec2:DescribeInstances")
		return Page{Instances: []Instance{}, Generation: out.Generation, Code: f.Code, Problem: f.Words}
	}
	if out.Instances == nil {
		out.Instances = []Instance{}
	}
	return out
}

// Status is the linked instances as AWS shows them now: those with the tag, the IDs it shows
// without the tag, and those it does not show (or shows terminated). A failed read gives
// Code and Problem and says nothing of any ID: an incomplete read is no evidence of absence.
type Status struct {
	Instances  []Instance `json:"instances"`
	Untagged   []string   `json:"untagged,omitempty"`
	Missing    []string   `json:"missing,omitempty"`
	Generation int        `json:"generation"`
	Code       string     `json:"code,omitempty"`
	Problem    string     `json:"problem,omitempty"`
}

// StatusAsk is a status read's IDs.
type StatusAsk struct {
	IDs []string `json:"ids"`
}

// Status reads the linked instances by their IDs, 50 to a DescribeInstances call, with the
// IDs as an instance-id filter (no MaxResults, and an ID AWS does not know is no error).
func (c *Carrier) Status(ctx context.Context, provider string, ids []string) Status {
	var want []string
	seen := map[string]bool{}
	for _, id := range ids {
		if InstanceID(id) && !seen[id] && len(want) < StatusMost {
			seen[id] = true
			want = append(want, id)
		}
	}
	out := Status{Instances: []Instance{}}
	err := c.withSession(ctx, provider, func(conn *Connection, client *ec2.Client) error {
		out = Status{Instances: []Instance{}, Generation: conn.Generation}
		shown := map[string]bool{}
		for from := 0; from < len(want); from += IDsPerRead {
			if err := readBatch(ctx, client, &conn.Scope, want[from:min(from+IDsPerRead, len(want))], seen, shown, &out); err != nil {
				return err
			}
		}
		for _, id := range want {
			if !shown[id] {
				out.Missing = append(out.Missing, id)
			}
		}
		return nil
	})
	if err != nil {
		f := readFailure(err, "ec2:DescribeInstances")
		return Status{Instances: []Instance{}, Generation: out.Generation, Code: f.Code, Problem: f.Words}
	}
	return out
}

// readBatch reads up to 50 of the IDs, as an instance-id filter, into out: each it shows once,
// tagged or not, and marks it shown. A terminated one is not shown.
func readBatch(ctx context.Context, client *ec2.Client, s *Scope, batch []string, asked, shown map[string]bool, out *Status) error {
	input := &ec2.DescribeInstancesInput{Filters: []ec2types.Filter{{Name: aws.String("instance-id"), Values: batch}}}
	for range IDsPerRead {
		page, err := client.DescribeInstances(ctx, input)
		if err != nil {
			return err
		}
		for r := range page.Reservations {
			for i := range page.Reservations[r].Instances {
				in := &page.Reservations[r].Instances[i]
				id := aws.ToString(in.InstanceId)
				if !asked[id] || shown[id] || in.State != nil && in.State.Name == ec2types.InstanceStateNameTerminated {
					continue
				}
				shown[id] = true
				if Tagged(in.Tags, s) {
					out.Instances = append(out.Instances, instanceOf(in, s))
				} else {
					out.Untagged = append(out.Untagged, id)
				}
			}
		}
		if aws.ToString(page.NextToken) == "" {
			return nil
		}
		input.NextToken = page.NextToken
	}
	return nil
}

// The actions and outcomes of a change (PowerAsk, PowerResult).
const (
	ActionStart = "start"
	ActionStop  = "stop"

	// Done: AWS took the one change. Already: the instance was in, or on its way to, the
	// state asked for, and nothing was sent. Refused: nothing was changed, for Code.
	// Unknown: the change was sent and AWS did not answer, and the reads after did not
	// show it: nothing more is sent until the instance is read again.
	OutcomeDone    = "done"
	OutcomeAlready = "already"
	OutcomeRefused = "refused"
	OutcomeUnknown = "unknown"
)

// PowerAsk is a Start or Stop of one instance.
type PowerAsk struct {
	Instance   string `json:"instance"`
	Action     string `json:"action"`
	Generation int    `json:"generation,omitempty"`
}

// PowerResult is how a Start or Stop went. Sent says the change itself was sent to AWS.
type PowerResult struct {
	Outcome  string    `json:"outcome"`
	State    string    `json:"state,omitempty"`
	Code     string    `json:"code,omitempty"`
	Reason   string    `json:"reason,omitempty"`
	Sent     bool      `json:"sent,omitempty"`
	Instance *Instance `json:"instance,omitempty"`
}

func refused(code, format string, args ...any) PowerResult {
	f := failure(code, format, args...)
	return PowerResult{Outcome: OutcomeRefused, Code: f.Code, Reason: f.Words}
}

// arrived says state is the action's end or on its way there.
func arrived(action, state string) bool {
	if action == ActionStart {
		return state == "running" || state == "pending"
	}
	return state == "stopped" || state == "stopping"
}

// Power starts or stops one instance (#7792, "Setup operation", "Calls by screen"): it reads
// the exact instance first (its tag, its root device and its state), dry-runs the action as
// the permission signal, then sends the one change. When AWS does not answer the change, it
// reads the instance again, paced, and never sends a second change.
func (c *Carrier) Power(ctx context.Context, provider string, ask PowerAsk) PowerResult {
	if !InstanceID(ask.Instance) {
		return refused(Missing, "%q is not an EC2 instance ID.", ask.Instance)
	}
	if ask.Action != ActionStart && ask.Action != ActionStop {
		return refused("", "There is no instance action called %s.", ask.Action)
	}
	var out PowerResult
	err := c.withSession(ctx, provider, func(conn *Connection, client *ec2.Client) error {
		var err error
		if ask.Generation != 0 && ask.Generation != conn.Generation {
			out = refused(Expired, "The AWS connection changed. Refresh the provider.")
			return nil
		}
		out, err = c.power(ctx, conn, client, ask)
		return err
	})
	if err != nil {
		f := readFailure(err, "ec2:DescribeInstances")
		return PowerResult{Outcome: OutcomeRefused, Code: f.Code, Reason: f.Words}
	}
	return out
}

// read is the exact instance as AWS shows it now, or why not: missing, or without the tag.
func (c *Carrier) read(ctx context.Context, conn *Connection, client *ec2.Client, id string) (*Instance, PowerResult, error) {
	page, err := client.DescribeInstances(ctx, &ec2.DescribeInstancesInput{
		Filters: []ec2types.Filter{{Name: aws.String("instance-id"), Values: []string{id}}}})
	if err != nil {
		return nil, PowerResult{}, err
	}
	for r := range page.Reservations {
		for i := range page.Reservations[r].Instances {
			in := &page.Reservations[r].Instances[i]
			if aws.ToString(in.InstanceId) != id || in.State != nil && in.State.Name == ec2types.InstanceStateNameTerminated {
				continue
			}
			if !Tagged(in.Tags, &conn.Scope) {
				return nil, refused(TagRemoved, "AWS does not show %s with the tag %s now: Start and Stop are off.", id,
					scopeTag(&conn.Scope)), nil
			}
			shown := instanceOf(in, &conn.Scope)
			return &shown, PowerResult{}, nil
		}
	}
	return nil, refused(Missing, "AWS does not show %s in %s now: Start and Stop are off.", id, conn.Scope.Region), nil
}

func scopeTag(s *Scope) string {
	if s.TagValue == "" {
		return s.TagKey
	}
	return s.TagKey + "=" + s.TagValue
}

// power is Power with the session; its error is the first read's, which changed nothing, so
// an expired session's is tried again with a new one.
func (c *Carrier) power(ctx context.Context, conn *Connection, client *ec2.Client, ask PowerAsk) (PowerResult, error) {
	id, action := ask.Instance, "ec2:StartInstances"
	if ask.Action == ActionStop {
		action = "ec2:StopInstances"
	}
	shown, why, err := c.read(ctx, conn, client, id)
	if err != nil {
		return PowerResult{}, err
	}
	if shown == nil {
		return why, nil
	}
	return c.change(ctx, conn, client, ask, action, shown), nil
}

// change is a read instance's dry run and its one change.
func (c *Carrier) change(ctx context.Context, conn *Connection, client *ec2.Client, ask PowerAsk, action string, shown *Instance) PowerResult {
	id := ask.Instance
	if shown.RootDevice == string(ec2types.DeviceTypeInstanceStore) {
		r := refused(InstanceStore, "%s has an instance-store root: Agent Loops cannot start or stop it.", id)
		r.Instance = shown
		return r
	}
	if arrived(ask.Action, shown.State) {
		return PowerResult{Outcome: OutcomeAlready, State: shown.State, Instance: shown}
	}
	if shown.State != "running" && shown.State != "stopped" {
		r := refused(WrongState, "%s is %s: wait until it is running or stopped, then try again.", id, shown.State)
		r.State, r.Instance = shown.State, shown
		return r
	}
	ids := []string{id}
	change := func(ctx context.Context, dry bool) (string, error) {
		// Sent once: the SDK's retries are off, so a change AWS may have made is read, never
		// sent again.
		once := func(o *ec2.Options) { o.RetryMaxAttempts = 1 }
		if ask.Action == ActionStart {
			out, err := client.StartInstances(ctx, &ec2.StartInstancesInput{InstanceIds: ids, DryRun: aws.Bool(dry)}, once)
			if err == nil && len(out.StartingInstances) > 0 && out.StartingInstances[0].CurrentState != nil {
				return string(out.StartingInstances[0].CurrentState.Name), nil
			}
			return "", err
		}
		out, err := client.StopInstances(ctx, &ec2.StopInstancesInput{InstanceIds: ids, DryRun: aws.Bool(dry)}, once)
		if err == nil && len(out.StoppingInstances) > 0 && out.StoppingInstances[0].CurrentState != nil {
			return string(out.StoppingInstances[0].CurrentState.Name), nil
		}
		return "", err
	}
	// The dry run is the permission signal for this action on this instance: it changes
	// nothing, and says nothing of whether the change or SSH will work.
	_, err := change(ctx, true)
	switch code := apiCode(err); code {
	case "DryRunOperation":
	case "UnauthorizedOperation", "AccessDenied", "AccessDeniedException":
		r := refused(NeedsPermission, "AWS refused %s on %s (%s): the role needs it for instances with the tag %s.", action, id, code,
			scopeTag(&conn.Scope))
		r.State, r.Instance = shown.State, shown
		return r
	case "IncorrectInstanceState":
		r := refused(WrongState, "AWS: IncorrectInstanceState. %s is not in a state to %s: refresh, then try again.", id, ask.Action)
		r.State, r.Instance = shown.State, shown
		return r
	default:
		f := readFailure(err, action)
		return PowerResult{Outcome: OutcomeRefused, Code: f.Code, Reason: f.Words, State: shown.State, Instance: shown}
	}
	// The one change.
	changeCtx, cancel := context.WithTimeout(ctx, c.changeWait())
	state, err := change(changeCtx, false)
	cancel()
	if err == nil {
		shown.State = orWords(state, shown.State)
		return PowerResult{Outcome: OutcomeDone, State: shown.State, Sent: true, Instance: shown}
	}
	if code := apiCode(err); code != "" && !errors.Is(changeCtx.Err(), context.DeadlineExceeded) && !serverError(code) {
		// AWS answered with a refusal: nothing changed.
		f := readFailure(err, action)
		if code == "IncorrectInstanceState" {
			f = failure(WrongState, "AWS: IncorrectInstanceState. %s is not in a state to %s: refresh, then try again.", id, ask.Action)
		}
		if code == "UnauthorizedOperation" {
			f.Code = NeedsPermission
		}
		return PowerResult{Outcome: OutcomeRefused, Code: f.Code, Reason: f.Words, State: shown.State, Instance: shown}
	}
	return c.reconcile(ctx, conn, client, ask, shown)
}

// reconcile reads an instance whose change got no answer, paced, until it shows the change
// or the reads run out. It never sends the change again.
func (c *Carrier) reconcile(ctx context.Context, conn *Connection, client *ec2.Client, ask PowerAsk, before *Instance) PowerResult {
	unknown := PowerResult{Outcome: OutcomeUnknown, Code: Unreachable, Sent: true, State: before.State, Instance: before,
		Reason: "AWS did not answer the " + ask.Action + " of " + ask.Instance + ", and reading it again did not show it: read it before you try again."}
	reads, every := c.rereads()
	for n := range reads {
		if n > 0 && !sleepCtx(ctx, every) {
			return unknown
		}
		shown, why, err := c.read(ctx, conn, client, ask.Instance)
		if err != nil {
			continue
		}
		if shown == nil {
			why.Sent = true
			return why
		}
		unknown.State, unknown.Instance = shown.State, shown
		if arrived(ask.Action, shown.State) {
			return PowerResult{Outcome: OutcomeDone, State: shown.State, Sent: true, Instance: shown}
		}
	}
	return unknown
}

// serverError says AWS failed in itself: a change it failed on may have been made.
func serverError(code string) bool {
	return code == "InternalError" || code == "InternalFailure" || code == "ServiceUnavailable" || code == "Unavailable"
}

func (c *Carrier) changeWait() time.Duration {
	if c.ChangeWait > 0 {
		return c.ChangeWait
	}
	return changeWait
}

func (c *Carrier) rereads() (int, time.Duration) {
	reads, every := c.Rereads, c.RereadEvery
	if reads <= 0 {
		reads = 4
	}
	if every <= 0 {
		every = 5 * time.Second
	}
	return reads, every
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// Regions is the commercial AWS regions a guided provider can choose (#7792: "an SDK-backed
// region picker", capped at 100). The AWS SDK for Go v2 keeps its endpoint tables internal,
// so the catalogue is here; DescribeRegions is never called for it.
var Regions = []string{
	"af-south-1", "ap-east-1", "ap-east-2", "ap-northeast-1", "ap-northeast-2", "ap-northeast-3", "ap-south-1",
	"ap-south-2", "ap-southeast-1", "ap-southeast-2", "ap-southeast-3", "ap-southeast-4", "ap-southeast-5",
	"ap-southeast-6", "ap-southeast-7", "ca-central-1", "ca-west-1", "eu-central-1", "eu-central-2", "eu-north-1",
	"eu-south-1", "eu-south-2", "eu-west-1", "eu-west-2", "eu-west-3", "il-central-1", "me-central-1", "me-south-1",
	"mx-central-1", "sa-east-1", "us-east-1", "us-east-2", "us-west-1", "us-west-2",
}
