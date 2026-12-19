package providers

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/awsconnect"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// A guided AWS EC2 provider's instances (#9951, epic #7792, "Choose and set up", "Setup
// operation", "Storage and access"). providers/awsInstances reads one tagged page through
// the carrier, with a cursor bound to the person, the provider, its generation and its tag
// selector; the control plane keeps nothing of AWS's inventory. providers/refresh reads the
// linked instances by their IDs, 50 to a call. machines/link reserves the instance by its
// canonical tuple with a conditional write, so one instance is one machine.
// machines/start and machines/stop read the exact instance and dry-run the action on the
// carrier before the one change. A lost tag or a missing instance turns writes off and
// never deletes a link: only a person's unlink does.

const MethodProvidersAWSInstances = "providers/awsInstances"

// AWSLinksPrefix holds each person's guided AWS instance reservations, one record a linked
// instance, by its canonical tuple.
// store-bounds: kind=document; count=500 a person; size=1KiB a record; age=until-deleted; applied=on write
const AWSLinksPrefix = "v1/aws-links/"

// The bounds (#7792, "Bounds").
const (
	// awsScanMost is the most instances a scope's pages go to: past it a narrower tag value.
	awsScanMost  = 500
	awsCursorFor = 10 * time.Minute
	awsLinksMost = 500
	awsLinkBytes = 1 << 10
	// awsLinkInFlight is how long a reservation holds its instance before its link is kept:
	// the carrier's read and the link take this at most.
	awsLinkInFlight = 3 * time.Minute
)

// awsCursor is a page's cursor: AWS's NextToken, bound to who read it and how.
type awsCursor struct {
	Bind  string `json:"b"`
	Token string `json:"t"`
	Count int    `json:"n"`
	Until int64  `json:"u"`
}

// awsBind binds a cursor to the person, the provider, its generation and its selector.
func awsBind(person, provider string, c *AWSConnection) string {
	sum := sha256.Sum256([]byte(strings.Join([]string{person, provider, strconv.Itoa(c.Generation), c.Partition, c.Account,
		c.Region, c.TagKey, c.TagValue}, "\x00")))
	return hex.EncodeToString(sum[:16])
}

func (c *awsCursor) encode() string {
	data, _ := json.Marshal(c) //nolint:errcheck // strings and numbers always encode
	return base64.RawURLEncoding.EncodeToString(data)
}

func readAWSCursor(s string) (awsCursor, bool) {
	var c awsCursor
	if len(s) > 4096 {
		return c, false
	}
	data, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil || json.Unmarshal(data, &c) != nil || c.Token == "" {
		return c, false
	}
	return c, true
}

// guidedAWSRecord is the guided AWS provider id names.
func (p *Providers) guidedAWSRecord(id string) (ProviderRecord, error) {
	r, ok := p.record(id)
	if !ok {
		return ProviderRecord{}, invalid("There is no such provider.")
	}
	if r.AWS == nil {
		return ProviderRecord{}, invalid("%s isn’t a guided AWS EC2 provider.", r.Name)
	}
	return r, nil
}

// askAWS is one of a guided AWS provider's carry calls on its carrier.
func (p *Providers) askAWS(r *ProviderRecord, call string, options, into any) error {
	return p.askCarrier(r, wire.CapProvidersCarry12, "read AWS instances", call, options, into, 150*time.Second)
}

// awsReason is a carrier's code as providers/awsInstances' reason.
func awsReason(code string) string {
	switch code {
	case awsconnect.Throttled, awsconnect.NeedsPermission, awsconnect.Unreachable, awsconnect.Expired:
		return code
	case awsconnect.Disconnected, awsconnect.TrustDenied, awsconnect.SourceInvalid:
		return awsconnect.Disconnected
	}
	return awsconnect.Unreachable
}

// awsInstances is providers/awsInstances.
func (p *Providers) awsInstances(request *wire.ProviderAWSInstancesRequest, person string) (wire.ProviderAWSInstances, error) {
	r, err := p.guidedAWSRecord(string(request.ID))
	if err != nil {
		return wire.ProviderAWSInstances{}, err
	}
	c := r.AWS
	out := wire.ProviderAWSInstances{Provider: request.ID, Instances: []wire.ProviderAWSInstance{}, Generation: int64(c.Generation),
		Revision: optional(int64(r.Rev)), FetchedAt: wire.DateOf(time.Now())}
	refused := func(reason, problem string) (wire.ProviderAWSInstances, error) {
		out.Reason, out.Problem = optional(reason), optional(problem)
		if reason == awsconnect.Throttled {
			out.RetryAfterSeconds = optional(int64(awsconnect.ThrottledFor / time.Second))
		}
		return out, nil
	}
	limit := int(deref(request.Limit))
	if limit <= 0 || limit > awsconnect.PageMost {
		limit = awsconnect.PageMost
	}
	limit = max(limit, awsconnect.PageLeast)
	bind := awsBind(person, r.ID, c)
	var at awsCursor
	if cursor := deref(request.Cursor); cursor != "" {
		var ok bool
		if at, ok = readAWSCursor(cursor); !ok || at.Bind != bind {
			return wire.ProviderAWSInstances{}, invalid("That page is not one of this provider’s: read from the first page again.")
		}
		if time.Now().Unix() > at.Until {
			return refused(awsconnect.Expired, "That page was read more than 10 minutes ago: read from the first page again.")
		}
	}
	machine := deref(r.Machine)
	if !p.router.Online(machine) {
		return refused(awsconnect.StateCarrierOffline, p.hostName(machine)+", which keeps the AWS connection, is offline.")
	}
	key := strings.Join([]string{r.ID, strconv.Itoa(c.Generation), at.Token, strconv.Itoa(limit)}, "|")
	page, err := p.awsPages.read(key, false, func() (awsconnect.Page, error) {
		var page awsconnect.Page
		if err := p.askAWS(&r, "aws_instances", awsconnect.PageAsk{Limit: limit, Token: at.Token}, &page); err != nil {
			return page, err
		}
		if page.Code != "" {
			return page, coded(page.Code, page.Problem)
		}
		return page, nil
	})
	if err != nil {
		code := failureCode(err)
		if code == "" && !p.router.Online(machine) {
			code = awsconnect.StateCarrierOffline
		}
		if code == "" {
			// The carrier refused the ask itself (an older Dragon Rider): not AWS's answer.
			return wire.ProviderAWSInstances{}, err
		}
		return refused(awsReason(code), errorWords(err))
	}
	if page.Generation != c.Generation {
		return refused(awsconnect.Expired, "The AWS connection changed while it was read: read it again.")
	}
	linked := p.awsLinkedInstances(c)
	mine := p.unlinkedHostsOf(person)
	for i := range page.Instances {
		out.Instances = append(out.Instances, awsRow(&page.Instances[i], linked, mine))
	}
	if page.Next != "" {
		count := at.Count + len(page.Instances)
		if count >= awsScanMost {
			out.Limited = optional(true)
		} else {
			next := awsCursor{Bind: bind, Token: page.Next, Count: count, Until: time.Now().Add(awsCursorFor).Unix()}
			out.NextCursor = optional(next.encode())
		}
	}
	return out, nil
}

// awsRow is one instance on a page, with what Set Up can do with it.
func awsRow(in *awsconnect.Instance, linked map[string]records.MachineRecord, mine []records.MachineRecord) wire.ProviderAWSInstance {
	row := wire.ProviderAWSInstance{InstanceId: in.ID, Name: optional(in.Name), State: in.State, InstanceType: optional(in.Type),
		TagValue: optional(in.TagValue), PrivateIp: optional(in.PrivateIP), PublicIp: optional(in.PublicIP),
		PrivateDnsName: optional(in.PrivateDNS), AvailabilityZone: optional(in.Zone), RootDeviceType: optional(in.RootDevice),
		Eligibility: "eligible"}
	if h, ok := linked[in.ID]; ok {
		row.Eligibility, row.Machine, row.MachineName = "linked", optional(wire.MachineRef(h.ID)), optional(h.Name)
		return row
	}
	switch {
	case in.State == "shutting-down" || in.State == "terminated":
		row.Eligibility = "gone"
		return row
	case in.RootDevice == "instance-store":
		row.Eligibility = "instance_store"
		return row
	case in.State != "running" && in.State != "stopped":
		row.Eligibility = "transitional"
		return row
	}
	if h := enrolledAs(in, mine); h != nil {
		row.Eligibility, row.Machine, row.MachineName = "enrolled", optional(wire.MachineRef(h.ID)), optional(h.Name)
	}
	return row
}

// enrolledAs is the person's unlinked machine that looks like the instance: its name is the
// instance's Name tag, its private DNS name, or that name's first label (EC2's default host
// name). The person confirms it with Link.
func enrolledAs(in *awsconnect.Instance, mine []records.MachineRecord) *records.MachineRecord {
	label, _, _ := strings.Cut(in.PrivateDNS, ".")
	for i := range mine {
		name := mine[i].Name
		if name == "" {
			continue
		}
		if in.Name != "" && strings.EqualFold(name, in.Name) || label != "" && strings.EqualFold(name, label) ||
			in.PrivateDNS != "" && strings.EqualFold(name, in.PrivateDNS) {
			return &mine[i]
		}
	}
	return nil
}

// unlinkedHostsOf is the person's machines that are linked to no workspace.
func (p *Providers) unlinkedHostsOf(person string) []records.MachineRecord {
	var out []records.MachineRecord
	hs := p.records.Hosts()
	for i := range hs {
		h := &hs[i]
		if LinkOf(h) == nil && (p.hooks.OwnerOf == nil || p.hooks.OwnerOf(h.ID) == person) {
			out = append(out, *h)
		}
	}
	return out
}

// awsLinkedInstances is each instance a machine links to in c's partition, account and
// region, through any provider: link identity is the instance tuple, also when two tag
// selectors overlap.
func (p *Providers) awsLinkedInstances(c *AWSConnection) map[string]records.MachineRecord {
	out := map[string]records.MachineRecord{}
	hs := p.records.Hosts()
	for i := range hs {
		h := &hs[i]
		link := LinkOf(h)
		if link == nil {
			continue
		}
		if r, ok := p.record(link.Provider); ok && r.AWS != nil && r.AWS.Partition == c.Partition && r.AWS.Account == c.Account &&
			r.AWS.Region == c.Region {
			out[link.Workspace] = *h
		}
	}
	return out
}

// awsOptions is providers/options' aws: the region catalogue, and a provider's selector and
// what its role may do.
func awsOptions(r *ProviderRecord) ProviderOptions {
	options := &wire.ProviderAWSOptions{Regions: slices.Clone(awsconnect.Regions)}
	out := ProviderOptions{Schema: rawOf(map[string]any{"type": "object", "properties": map[string]any{}}), Aws: options}
	if r != nil && r.AWS != nil {
		id := wire.ProviderID(r.ID)
		out.ID = &id
		options.Region, options.TagKey, options.TagValue = optional(r.AWS.Region), optional(r.AWS.TagKey), optional(r.AWS.TagValue)
		options.Capabilities = slices.Clone(r.AWS.Capabilities)
	}
	return out
}

// awsLinked is providers/refresh's list of a guided AWS provider: its linked instances read
// by their IDs, 50 to a call, and none when it links none. One AWS does not show with the tag
// is kept, lost: a read is never evidence to delete a link. A carrier from before
// providers.carry/12 lists with the preset, as before.
func (p *Providers) awsLinked(r *ProviderRecord, list func() ([]MachineInfo, error)) ([]MachineInfo, error) {
	machine := deref(r.Machine)
	if p.router.Online(machine) && !p.router.HostCan(machine, wire.CapProvidersCarry12) {
		return list()
	}
	var ids []string
	hs := p.records.Hosts()
	for i := range hs {
		if link := LinkOf(&hs[i]); link != nil && link.Provider == r.ID && awsconnect.InstanceID(link.Workspace) &&
			!slices.Contains(ids, link.Workspace) && len(ids) < awsconnect.StatusMost {
			ids = append(ids, link.Workspace)
		}
	}
	if len(ids) == 0 {
		return []MachineInfo{}, nil
	}
	slices.Sort(ids)
	var status awsconnect.Status
	if err := p.askAWS(r, "aws_status", awsconnect.StatusAsk{IDs: ids}, &status); err != nil {
		return nil, err
	}
	if status.Code != "" {
		return nil, coded(status.Code, status.Problem)
	}
	if status.Generation != r.AWS.Generation {
		return nil, coded(awsconnect.Expired, "The AWS connection changed while it was read: read it again.")
	}
	before := map[string]string{}
	p.mu.Lock()
	if l := p.listed[r.ID]; l != nil {
		for i := range l.workspaces {
			before[l.workspaces[i].ID] = l.workspaces[i].Name
		}
	}
	p.mu.Unlock()
	user := r.AWS.SSHUser
	if user == "" {
		user = strOr(get(r.Commands, "user"))
	}
	if user == "" {
		user = awsDefaultUser
	}
	tunnel, _ := get(r.Commands, "tunnel").(bool) //nolint:errcheck // not a bool is no tunnel
	out := make([]MachineInfo, 0, len(ids))
	for i := range status.Instances {
		out = append(out, awsMachine(&status.Instances[i], user, tunnel))
	}
	lost := func(id, why string) {
		name := before[id]
		if name == "" {
			name = id
		}
		out = append(out, MachineInfo{ID: id, Name: name, State: "unknown", Lost: optional(why)})
	}
	for _, id := range status.Untagged {
		lost(id, awsconnect.TagRemoved)
	}
	for _, id := range status.Missing {
		lost(id, awsconnect.Missing)
	}
	return out, nil
}

// awsMachine is a linked instance as a provider's list says it: as the aws-ec2-api preset
// does, reached by ssh at its public address, else its private one.
func awsMachine(in *awsconnect.Instance, user string, tunnel bool) MachineInfo {
	state := map[string]string{"pending": "starting", "running": "running", "stopping": "stopping", "stopped": "stopped",
		"shutting-down": "stopping"}[in.State]
	if state == "" {
		state = "unknown"
	}
	name := in.Name
	if name == "" {
		name = in.ID
	}
	w := MachineInfo{ID: in.ID, Name: name, State: state}
	address := in.PublicIP
	if address != "" {
		w.Addresses = []string{address}
	} else {
		address = in.PrivateIP
	}
	if address != "" {
		w.SSH = optional(user + "@" + address)
	}
	if tunnel {
		w.Tunnel = optional(true)
	}
	return w
}

// awsPower is a start or stop of a guided AWS provider's instance, on its carrier: a read of
// the exact instance and a dry run, then the one change. An outcome AWS did not say is an
// error, and the next start or stop reads the instance before it sends anything.
func (p *Providers) awsPower(r *ProviderRecord, instance string, kind activityKind) error {
	action := awsconnect.ActionStop
	if kind == starting {
		action = awsconnect.ActionStart
	}
	var out awsconnect.PowerResult
	if err := p.askAWS(r, "aws_power", awsconnect.PowerAsk{Instance: instance, Action: action, Generation: r.AWS.Generation}, &out); err != nil {
		return err
	}
	switch out.Outcome {
	case awsconnect.OutcomeDone, awsconnect.OutcomeAlready:
		return nil
	case awsconnect.OutcomeUnknown:
		return coded("outcome_unknown", out.Reason)
	}
	if out.Code == awsconnect.TagRemoved || out.Code == awsconnect.Missing {
		// Its row says it is lost, and Start and Stop are off, until a read shows it again.
		go p.Refresh(r.ID)
	}
	return coded(out.Code, out.Reason)
}

// MARK: One instance, one machine

// awsLink is one reserved instance: its canonical tuple and the machine that links it.
type awsLink struct {
	Person     string    `json:"person"`
	Host       string    `json:"host"`
	Provider   string    `json:"provider"`
	Partition  string    `json:"partition"`
	Account    string    `json:"account"`
	Region     string    `json:"region"`
	Instance   string    `json:"instance"`
	At         time.Time `json:"at"`
	Generation int       `json:"generation,omitempty"`
	Running    bool      `json:"running,omitempty"`
	Cancelled  bool      `json:"cancelled,omitempty"`
	LinkOnly   bool      `json:"linkOnly,omitempty"`
}

func awsTuple(c *AWSConnection, instance string) string {
	return c.Partition + "/" + c.Account + "/" + c.Region + "/" + instance
}

func awsLinksPrefix(person string) string {
	if person == "" {
		person = noPerson
	}
	return AWSLinksPrefix + url.PathEscape(person) + "/"
}

func awsLinkKey(person, tuple string) string {
	sum := sha256.Sum256([]byte(tuple))
	return awsLinksPrefix(person) + hex.EncodeToString(sum[:16]) + ".json"
}

// awsLinkLive says the machine a reservation names still links its instance, or is linking it
// now.
func (p *Providers) awsLinkLive(l *awsLink) bool {
	if l.LinkOnly {
		return false
	}
	if time.Since(l.At) < awsLinkInFlight || l.Generation != 0 && time.Since(l.At) < awsSetupRetention && p.hooks.Setup(l.Host) != nil {
		return true
	}
	h := p.records.Host(l.Host)
	if h == nil {
		return false
	}
	link := LinkOf(h)
	if link == nil || link.Workspace != l.Instance {
		return false
	}
	r, ok := p.record(link.Provider)
	return ok && r.AWS != nil && r.AWS.Partition == l.Partition && r.AWS.Account == l.Account && r.AWS.Region == l.Region
}

// reserveAWSLink reserves the instance for host with a conditional write: written only when
// the store has no reservation, or one whose machine links it no more. The same machine's
// second submit finds its own. made says this call wrote it.
func (p *Providers) reserveAWSLink(person string, r *ProviderRecord, host *records.MachineRecord, instance string) (made bool, err error) {
	ctx := context.Background()
	c := r.AWS
	key := awsLinkKey(person, awsTuple(c, instance))
	for range 3 {
		object, err := p.store.Get(ctx, key)
		if err != nil {
			return false, err
		}
		when := store.Absent
		if object != nil {
			var had awsLink
			if json.Unmarshal(object.Data, &had) == nil {
				if had.Host == host.ID {
					return false, nil
				}
				if p.awsLinkLive(&had) {
					return false, invalid("%s is linked to %s already: unlink it there first.", instance, p.hostName(had.Host))
				}
			}
			when = store.Matching(object.ETag)
		} else if err := p.roomForAWSLink(ctx, person); err != nil {
			return false, err
		}
		data, err := json.Marshal(awsLink{Person: person, Host: host.ID, Provider: r.ID, Partition: c.Partition, Account: c.Account,
			Region: c.Region, Instance: instance, At: time.Now()})
		if err != nil {
			return false, err
		}
		if len(data) > awsLinkBytes {
			return false, invalid("That link is over 1 KiB.")
		}
		if _, err := p.store.Put(ctx, key, data, when); err != nil {
			if store.IsConflict(err) {
				continue
			}
			return false, err
		}
		return true, nil
	}
	return false, invalid("Another submit is linking %s now: wait for it.", instance)
}

// roomForAWSLink makes room for one more of the person's reservations: those whose machine
// links them no more go first. More than 500 live is refused.
func (p *Providers) roomForAWSLink(ctx context.Context, person string) error {
	keys, err := p.store.List(ctx, awsLinksPrefix(person))
	if err != nil || len(keys) < awsLinksMost {
		return err
	}
	live := len(keys)
	for _, k := range keys {
		object, err := p.store.Get(ctx, k.Key)
		if err != nil || object == nil {
			continue
		}
		var l awsLink
		if json.Unmarshal(object.Data, &l) != nil || !p.awsLinkLive(&l) {
			if p.store.Delete(ctx, k.Key) == nil {
				live--
			}
		}
	}
	if live >= awsLinksMost {
		return invalid("You have %d AWS instances linked: unlink one first.", live)
	}
	return nil
}

// releaseAWSLink drops host's reservation of the instance, when it is host's.
func (p *Providers) releaseAWSLink(person string, c *AWSConnection, instance, host string) {
	ctx := context.Background()
	key := awsLinkKey(person, awsTuple(c, instance))
	object, err := p.store.Get(ctx, key)
	if err != nil || object == nil {
		return
	}
	var l awsLink
	if json.Unmarshal(object.Data, &l) == nil && l.Host != host {
		return
	}
	if err := p.store.Delete(ctx, key); err != nil {
		p.log("workspace: the AWS link of " + instance + " stays reserved: " + errorWords(err))
	}
}

// awsLinkMachine is machines/link for a guided AWS provider: the instance is reserved for
// the machine, then read again on the carrier (its ID, its tag, its state and its root
// device) before the link is kept. The machine is enrolled already: it keeps its trust, with
// no install and no digits.
func (p *Providers) awsLinkMachine(request MachineLink, r *ProviderRecord, caller Caller) (any, error) { //nolint:gocritic // hugeParam: as link
	instance := request.Workspace
	if !awsconnect.InstanceID(instance) {
		return nil, invalid("%q is not an EC2 instance ID.", instance)
	}
	host := p.records.Host(string(request.Host))
	if host == nil {
		return nil, fail(CodeNoSuchHost, "No machine is called %s.", request.Host)
	}
	if other, ok := p.awsLinkedInstances(r.AWS)[instance]; ok && other.ID != host.ID {
		if p.hooks.OwnerOf != nil && p.hooks.OwnerOf(other.ID) != caller.Person && !p.isAdmin(caller.Person) {
			return nil, invalid("There is no such workspace.")
		}
		return nil, invalid("%s is linked to %s already: unlink it there first.", instance, other.Name)
	}
	if had := LinkOf(host); had != nil && had.Provider == r.ID && had.Workspace == instance {
		// A second submit: the same link.
		return p.methods.HostRow(*host), nil
	}
	made, err := p.reserveAWSLink(caller.Person, r, host, instance)
	if err != nil {
		return nil, err
	}
	release := func() {
		if made {
			p.releaseAWSLink(caller.Person, r.AWS, instance, host.ID)
		}
	}
	if err := p.awsLinkable(r, instance); err != nil {
		release()
		return nil, err
	}
	row, err := p.link(request)
	if err != nil {
		release()
		return nil, err
	}
	p.log(fmt.Sprintf("workspace: linked %s to AWS %s in %s at %s", host.Name, instance, r.AWS.Region, r.Name))
	return row, nil
}

// awsLinkable reads the exact instance on the carrier: it has the tag, it runs or is
// stopped, and its root is EBS.
func (p *Providers) awsLinkable(r *ProviderRecord, instance string) error {
	var status awsconnect.Status
	if err := p.askAWS(r, "aws_status", awsconnect.StatusAsk{IDs: []string{instance}}, &status); err != nil {
		return err
	}
	switch {
	case status.Code != "":
		return coded(status.Code, status.Problem)
	case slices.Contains(status.Untagged, instance):
		return coded(awsconnect.TagRemoved, fmt.Sprintf("AWS does not show %s with the tag %s now.", instance,
			tagWords(r.AWS.TagKey, r.AWS.TagValue)))
	case len(status.Instances) != 1 || status.Instances[0].ID != instance:
		return coded(awsconnect.Missing, fmt.Sprintf("AWS does not show %s in %s now.", instance, r.AWS.Region))
	}
	in := status.Instances[0]
	if in.RootDevice == "instance-store" {
		return coded(awsconnect.InstanceStore, instance+" has an instance-store root: Agent Loops cannot start or stop it.")
	}
	if in.State != "running" && in.State != "stopped" {
		return coded(awsconnect.WrongState, fmt.Sprintf("%s is %s: wait until it is running or stopped, then refresh.", instance, in.State))
	}
	return nil
}

// answerAWSInstances is providers/awsInstances' params, read.
func (p *Providers) answerAWSInstances(params json.RawMessage, caller Caller) (any, error) {
	var request wire.ProviderAWSInstancesRequest
	if err := requireParams(params, &request, "ProviderAWSInstancesRequest", "id"); err != nil {
		return nil, err
	}
	return p.awsInstances(&request, caller.Person)
}

// releaseAWSLinkOf drops the reservation of the instance host links, before an unlink.
func (p *Providers) releaseAWSLinkOf(host, person string) {
	h := p.records.Host(host)
	if h == nil {
		return
	}
	link := LinkOf(h)
	if link == nil {
		return
	}
	if r, ok := p.record(link.Provider); ok && r.AWS != nil {
		p.releaseAWSLink(person, r.AWS, link.Workspace, host)
	}
}
