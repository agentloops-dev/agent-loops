package awsconnect

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeInstance is one instance the fake EC2 has.
type fakeInstance struct {
	id, state, root, name string
	tagged                bool
}

// fakeEC2 is EC2's DescribeInstances, StartInstances and StopInstances as the SDK asks them,
// with pages, the instance-id filter, dry runs and what each call was given (#9951). It
// gives one untagged instance on a tagged list, as AWS should not: the carrier drops it.
type fakeEC2 struct {
	mu        sync.Mutex
	instances []*fakeInstance
	calls     []string
	deny      map[string]bool
	throttle  bool
	// hang holds the change that long before it answers; flip makes AWS do it meanwhile.
	hang time.Duration
	flip bool
}

func newFakeEC2(n int) *fakeEC2 {
	f := &fakeEC2{deny: map[string]bool{}}
	for i := range n {
		state := "stopped"
		if i%2 == 0 {
			state = "running"
		}
		f.instances = append(f.instances, &fakeInstance{id: instanceID(i), state: state, root: "ebs", name: fmt.Sprintf("box-%d", i),
			tagged: true})
	}
	return f
}

func instanceID(i int) string { return fmt.Sprintf("i-%017x", i+1) }

func (f *fakeEC2) find(id string) *fakeInstance {
	for _, in := range f.instances {
		if in.id == id {
			return in
		}
	}
	return nil
}

// sent is the calls of an action, as "Action dry" or "Action".
func (f *fakeEC2) sent(action string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, c := range f.calls {
		if strings.HasPrefix(c, action) {
			out = append(out, c)
		}
	}
	return out
}

func (f *fakeEC2) serve(w http.ResponseWriter, r *http.Request, action, key string) {
	w.Header().Set("Content-Type", "text/xml")
	fail := func(status int, code string) {
		w.WriteHeader(status)
		fmt.Fprintf(w, `<Response><Errors><Error><Code>%s</Code><Message>no</Message></Error></Errors><RequestID>1</RequestID></Response>`, code)
	}
	if !strings.HasPrefix(key, "ASIASESSION") {
		fail(403, "UnauthorizedOperation")
		return
	}
	f.mu.Lock()
	dry := r.Form.Get("DryRun") == "true"
	var call strings.Builder
	call.WriteString(action)
	if dry {
		call.WriteString(" dry")
	}
	for k, v := range r.Form {
		if strings.HasPrefix(k, "Filter.") || k == "MaxResults" || k == "NextToken" || strings.HasPrefix(k, "InstanceId.") {
			call.WriteString(" " + k + "=" + strings.Join(v, ","))
		}
	}
	f.calls = append(f.calls, call.String())
	if f.throttle {
		f.mu.Unlock()
		fail(503, "RequestLimitExceeded")
		return
	}
	switch action {
	case "DescribeInstances":
		defer f.mu.Unlock()
		f.describe(w, r)
	case "StartInstances", "StopInstances":
		id := r.Form.Get("InstanceId.1")
		in := f.find(id)
		if in == nil {
			f.mu.Unlock()
			fail(400, "InvalidInstanceID.NotFound")
			return
		}
		if f.deny[action] || !in.tagged {
			f.mu.Unlock()
			fail(403, "UnauthorizedOperation")
			return
		}
		if dry {
			f.mu.Unlock()
			fail(412, "DryRunOperation")
			return
		}
		next, set := "pending", "instancesSet"
		if action == "StopInstances" {
			next = "stopping"
		}
		hang, flip := f.hang, f.flip
		if hang == 0 || flip {
			in.state = next
		}
		f.mu.Unlock()
		if hang > 0 {
			select {
			case <-r.Context().Done():
			case <-time.After(hang):
			}
			return
		}
		//nolint:gosec // G705: a test's fake answers its own test with XML, not a page
		fmt.Fprintf(w, `<%sResponse xmlns="http://ec2.amazonaws.com/doc/2016-11-15/"><requestId>1</requestId><%s><item><instanceId>%s</instanceId><currentState><code>0</code><name>%s</name></currentState></item></%s></%sResponse>`,
			action, set, id, next, set, action)
	default:
		f.mu.Unlock()
		fail(400, "InvalidAction")
	}
}

func (f *fakeEC2) describe(w http.ResponseWriter, r *http.Request) {
	filters := map[string][]string{}
	for n := 1; n < 10; n++ {
		name := r.Form.Get("Filter." + strconv.Itoa(n) + ".Name")
		if name == "" {
			break
		}
		for m := 1; ; m++ {
			v := r.Form.Get("Filter." + strconv.Itoa(n) + ".Value." + strconv.Itoa(m))
			if v == "" {
				break
			}
			filters[name] = append(filters[name], v)
		}
	}
	var shown []*fakeInstance
	for _, in := range f.instances {
		if ids := filters["instance-id"]; ids != nil && !slices.Contains(ids, in.id) {
			continue
		}
		if states := filters["instance-state-name"]; states != nil && !slices.Contains(states, in.state) {
			continue
		}
		shown = append(shown, in)
	}
	from, _ := strconv.Atoi(r.Form.Get("NextToken"))
	shown = shown[min(from, len(shown)):]
	next := ""
	if most, _ := strconv.Atoi(r.Form.Get("MaxResults")); most > 0 && len(shown) > most {
		shown, next = shown[:most], strconv.Itoa(from+most)
	}
	var b strings.Builder
	b.WriteString(`<DescribeInstancesResponse xmlns="http://ec2.amazonaws.com/doc/2016-11-15/"><requestId>1</requestId><reservationSet><item><reservationId>r-1</reservationId><instancesSet>`)
	for _, in := range shown {
		tags := `<tagSet><item><key>Name</key><value>` + in.name + `</value></item><item><key>owner</key><value>secret-team</value></item>`
		if in.tagged {
			tags += `<item><key>agents</key><value>team-a</value></item>`
		}
		tags += `</tagSet>`
		fmt.Fprintf(&b, `<item><instanceId>%s</instanceId><instanceState><code>16</code><name>%s</name></instanceState><instanceType>t3.large</instanceType><privateIpAddress>10.0.1.84</privateIpAddress><privateDnsName>ip-10-0-1-84.us-east-1.compute.internal</privateDnsName><ipAddress>203.0.113.9</ipAddress><placement><availabilityZone>us-east-1a</availabilityZone></placement><rootDeviceType>%s</rootDeviceType>%s</item>`,
			in.id, in.state, in.root, tags)
	}
	b.WriteString(`</instancesSet></item></reservationSet>`)
	if next != "" {
		b.WriteString(`<nextToken>` + next + `</nextToken>`)
	}
	b.WriteString(`</DescribeInstancesResponse>`)
	fmt.Fprint(w, b.String())
}

func withEC2(t *testing.T, n int) (*Carrier, *fakeEC2) {
	t.Helper()
	c, f, _ := connected(t)
	e := newFakeEC2(n)
	f.mu.Lock()
	f.ec2 = e
	f.mu.Unlock()
	return c, e
}

// Pages: one tagged DescribeInstances call each, with MaxResults and AWS's NextToken, no call
// for each row; an untagged instance AWS gave is dropped, and only Name and the selector's
// tag come back (#9951).
func TestInstancePages(t *testing.T) {
	ctx := context.Background()
	c, e := withEC2(t, 12)
	e.instances[7].tagged = false
	page := c.Instances(ctx, "p1", PageAsk{Limit: 5})
	if page.Code != "" || page.Generation != 1 || len(page.Instances) != 5 || page.Next != "5" {
		t.Fatalf("%+v", page)
	}
	first := page.Instances[0]
	if first.ID != instanceID(0) || first.Name != "box-0" || first.TagValue != "team-a" || first.RootDevice != "ebs" ||
		first.PrivateDNS == "" || first.Zone != "us-east-1a" || first.Type != "t3.large" {
		t.Fatalf("%+v", first)
	}
	page = c.Instances(ctx, "p1", PageAsk{Limit: 5, Token: page.Next})
	if len(page.Instances) != 4 || slices.ContainsFunc(page.Instances, func(in Instance) bool { return in.ID == instanceID(7) }) {
		t.Fatalf("the untagged instance came back: %+v", page.Instances)
	}
	page = c.Instances(ctx, "p1", PageAsk{Limit: 5, Token: page.Next})
	if len(page.Instances) != 2 || page.Next != "" {
		t.Fatalf("%+v", page)
	}
	describes := e.sent("DescribeInstances")
	if len(describes) != 3 || len(e.sent("Start"))+len(e.sent("Stop")) != 0 {
		t.Fatalf("%v", e.calls)
	}
	if !strings.Contains(describes[0], "MaxResults=5") || !strings.Contains(describes[0], "tag-key") ||
		!strings.Contains(describes[1], "NextToken=5") {
		t.Fatalf("%v", describes)
	}
	// A page asks for at least 5 and at most 50.
	_ = c.Instances(ctx, "p1", PageAsk{Limit: 500})
	if last := e.sent("DescribeInstances")[3]; !strings.Contains(last, "MaxResults=50") {
		t.Fatal(last)
	}
	// Throttled: the code says so, with no rows.
	e.mu.Lock()
	e.throttle = true
	e.mu.Unlock()
	if page := c.Instances(ctx, "p1", PageAsk{}); page.Code != Throttled || len(page.Instances) != 0 {
		t.Fatalf("%+v", page)
	}
}

// Status reads the linked instances by their IDs, 50 to a call, as an instance-id filter with
// no MaxResults; one without the tag, or not there, is said, never dropped (#9951).
func TestStatusByIDs(t *testing.T) {
	ctx := context.Background()
	c, e := withEC2(t, 118)
	e.instances[7].tagged = false
	ids := make([]string, 0, 120)
	ids = append(ids, "i-0000000000000ffff", "not-an-id")
	for i := range 118 {
		ids = append(ids, instanceID(i))
	}
	status := c.Status(ctx, "p1", ids)
	if status.Code != "" || len(status.Instances) != 117 || !slices.Equal(status.Untagged, []string{instanceID(7)}) ||
		!slices.Equal(status.Missing, []string{"i-0000000000000ffff"}) {
		t.Fatalf("%d %v %v %s", len(status.Instances), status.Untagged, status.Missing, status.Code)
	}
	describes := e.sent("DescribeInstances")
	if len(describes) != 3 {
		t.Fatalf("%d reads: %v", len(describes), describes)
	}
	for _, d := range describes {
		if strings.Contains(d, "MaxResults") || !strings.Contains(d, "instance-id") {
			t.Fatal(d)
		}
	}
}

// A Start or Stop reads the exact instance, dry-runs the action, then sends the one change.
// One already there sends nothing; a denied dry run, a lost tag or an instance-store root
// changes nothing (#9951).
func TestPowerReadsAndDryRunsBeforeTheOneChange(t *testing.T) {
	ctx := context.Background()
	c, e := withEC2(t, 4)
	running, stopped := instanceID(0), instanceID(1)
	out := c.Power(ctx, "p1", PowerAsk{Instance: running, Action: ActionStop})
	if out.Outcome != OutcomeDone || !out.Sent || out.State != "stopping" {
		t.Fatalf("%+v", out)
	}
	if got := e.sent("StopInstances"); len(got) != 2 || !strings.HasPrefix(got[0], "StopInstances dry") ||
		strings.HasPrefix(got[1], "StopInstances dry") {
		t.Fatalf("%v", got)
	}
	if e.calls[0] == "" || !strings.HasPrefix(e.calls[0], "DescribeInstances") {
		t.Fatalf("not read first: %v", e.calls)
	}
	// Already stopping: nothing is sent.
	if out := c.Power(ctx, "p1", PowerAsk{Instance: running, Action: ActionStop}); out.Outcome != OutcomeAlready || out.Sent {
		t.Fatalf("%+v", out)
	}
	if len(e.sent("StopInstances")) != 2 {
		t.Fatal("a second Stop was sent")
	}
	// The dry run denied: the role needs it; no change.
	e.mu.Lock()
	e.deny["StartInstances"] = true
	e.mu.Unlock()
	if out := c.Power(ctx, "p1", PowerAsk{Instance: stopped, Action: ActionStart}); out.Outcome != OutcomeRefused ||
		out.Code != NeedsPermission || !strings.Contains(out.Reason, "ec2:StartInstances") {
		t.Fatalf("%+v", out)
	}
	if got := e.sent("StartInstances"); len(got) != 1 || !strings.Contains(got[0], "dry") {
		t.Fatalf("%v", got)
	}
	// Its tag removed, it is gone, or its root is instance-store: refused after the read.
	e.mu.Lock()
	e.instances[2].tagged = false
	e.instances[3].root = "instance-store"
	e.mu.Unlock()
	for id, code := range map[string]string{instanceID(2): TagRemoved, "i-0000000000000ffff": Missing, instanceID(3): InstanceStore} {
		if out := c.Power(ctx, "p1", PowerAsk{Instance: id, Action: ActionStop}); out.Outcome != OutcomeRefused || out.Code != code {
			t.Fatalf("%s: %+v", id, out)
		}
	}
	if len(e.sent("StopInstances")) != 2 {
		t.Fatalf("a refused Stop was sent: %v", e.sent("StopInstances"))
	}
}

// A change AWS does not answer is read again, paced, and never sent twice: AWS did it, so it
// is done; or the reads do not show it, so the outcome is unknown (#9951).
func TestPowerWithNoAnswerIsReadAgain(t *testing.T) {
	ctx := context.Background()
	c, e := withEC2(t, 2)
	c.ChangeWait, c.Rereads, c.RereadEvery = 100*time.Millisecond, 3, 10*time.Millisecond
	stopped := instanceID(1)
	e.mu.Lock()
	e.hang, e.flip = time.Second, true
	e.mu.Unlock()
	out := c.Power(ctx, "p1", PowerAsk{Instance: stopped, Action: ActionStart})
	if out.Outcome != OutcomeDone || !out.Sent || out.State != "pending" {
		t.Fatalf("%+v", out)
	}
	if got := e.sent("StartInstances"); len(got) != 2 {
		t.Fatalf("%v", got)
	}
	// AWS did nothing and said nothing: unknown, with one change sent.
	e.mu.Lock()
	e.flip = false
	e.calls = nil
	e.mu.Unlock()
	out = c.Power(ctx, "p1", PowerAsk{Instance: instanceID(0), Action: ActionStop})
	if out.Outcome != OutcomeUnknown || !out.Sent || out.Code != Unreachable || out.State != "running" {
		t.Fatalf("%+v", out)
	}
	if got := e.sent("StopInstances"); len(got) != 2 {
		t.Fatalf("%v", got)
	}
	if reads := e.sent("DescribeInstances"); len(reads) != 1+3 {
		t.Fatalf("%d reads: %v", len(reads), reads)
	}
}
