package coderconnect

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Choose a machine and make one from a template (#9830, epic #7791, "Choose a machine", "One
// provider and one workspace per operation"). The calls are the data model's: one workspace
// page, one template list for the organization, authcheck for the page in batches of ten, the quota,
// one parameter read for the chosen version, at most one create for an operation, and an exact
// lookup by owner and name or by UUID. No call for each row.

// The bounds (#7791, "Storage and access"): a page is at most 50 workspaces or templates, at
// most 500 of each are read for a provider, and a summary is at most 2 KiB.
const (
	PageSize     = 50
	MostListed   = 500
	mostShort    = 128
	mostLong     = 512
	mostParams   = 100
	mostOptions  = 64
	mostAuths    = 20
	mostValue    = 4096
	adoptLeeway  = 5 * time.Minute
	NameMost     = 32
	nameSuffix   = 6
	ThrottledFor = 30 * time.Second
)

// More reasons a client can act on (#9830).
const (
	Quota     = "quota"
	Throttled = "throttled"
	// Unknown is a create whose answer was lost: looked up, never made again.
	Unknown = "unknown"
)

// The reasons create is not offered (wire CoderCreateAccess.reason).
const (
	NoPermission     = "no_permission"
	NoOrganization   = "no_organization"
	TooManyTemplates = "too_many_templates"
	// TemplatesUnread is a template list or authcheck that Coder did not answer: the
	// workspaces still show (#10556).
	TemplatesUnread = "templates_unread"
)

// cut is s in at most n bytes, on a rune boundary.
func cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	s = s[:n]
	for !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s
}

func optionalCut(s string, n int) *string {
	if s == "" {
		return nil
	}
	s = cut(s, n)
	return &s
}

// Workspace is a workspace as Coder's API gives it.
type Workspace struct {
	ID                  string    `json:"id"`
	Name                string    `json:"name"`
	OwnerID             string    `json:"owner_id"`
	OwnerName           string    `json:"owner_name"`
	OrganizationID      string    `json:"organization_id"`
	TemplateID          string    `json:"template_id"`
	TemplateName        string    `json:"template_name"`
	TemplateDisplayName string    `json:"template_display_name"`
	Outdated            bool      `json:"outdated"`
	CreatedAt           time.Time `json:"created_at"`
	UpdatedAt           time.Time `json:"updated_at"`
	LastUsedAt          time.Time `json:"last_used_at"`
	LatestBuild         struct {
		ID         string `json:"id"`
		Status     string `json:"status"`
		Transition string `json:"transition"`
	} `json:"latest_build"`
}

// Summary is the workspace as a client sees it: at most 2 KiB.
func (w *Workspace) Summary() wire.CoderWorkspace {
	out := wire.CoderWorkspace{ID: cut(w.ID, 64), Name: cut(w.Name, mostShort), OwnerId: cut(w.OwnerID, 64),
		OrganizationId: cut(w.OrganizationID, 64), OwnerName: optionalCut(w.OwnerName, mostShort),
		TemplateId: optionalCut(w.TemplateID, 64), TemplateName: optionalCut(w.TemplateName, mostShort),
		TemplateDisplayName: optionalCut(w.TemplateDisplayName, mostShort),
		Status:              optionalCut(w.LatestBuild.Status, 32), Transition: optionalCut(w.LatestBuild.Transition, 32)}
	if w.Outdated {
		out.Outdated = new(true)
	}
	if !w.LastUsedAt.IsZero() {
		out.LastUsedAt = new(wire.DateOf(w.LastUsedAt))
	}
	if !w.UpdatedAt.IsZero() {
		out.UpdatedAt = new(wire.DateOf(w.UpdatedAt))
	}
	return out
}

// Template is a template as Coder's API gives it.
type Template struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	DisplayName     string `json:"display_name"`
	OrganizationID  string `json:"organization_id"`
	OrganizationName string `json:"organization_name"`
	ActiveVersionID string `json:"active_version_id"`
	Description     string `json:"description"`
	Deprecated      bool   `json:"deprecated"`
}

func (t *Template) summary() wire.CoderTemplate {
	out := wire.CoderTemplate{ID: cut(t.ID, 64), Name: cut(t.Name, mostShort), OrganizationId: cut(t.OrganizationID, 64),
		ActiveVersionId: cut(t.ActiveVersionID, 64), DisplayName: optionalCut(t.DisplayName, mostShort),
		Description: optionalCut(t.Description, mostLong)}
	if t.Deprecated {
		out.Deprecated = new(true)
	}
	return out
}

// Workspaces is one page of the account's workspaces, from offset: at most 50, and none past
// 500. next is the next page's offset, or -1 on the last.
func (c *Client) Workspaces(ctx context.Context, offset int) (page []Workspace, next int, err error) {
	if offset < 0 || offset >= MostListed {
		return nil, -1, nil
	}
	limit := min(PageSize, MostListed-offset)
	var answer struct {
		Workspaces []Workspace `json:"workspaces"`
		Count      int         `json:"count"`
	}
	q := url.Values{"q": {"owner:me"}, "limit": {strconv.Itoa(limit)}, "offset": {strconv.Itoa(offset)}}
	if err := c.do(ctx, http.MethodGet, "/api/v2/workspaces?"+q.Encode(), nil, &answer); err != nil {
		return nil, -1, err
	}
	page = answer.Workspaces
	if len(page) > limit {
		page = page[:limit]
	}
	next = offset + len(page)
	if len(page) < limit || next >= answer.Count || next >= MostListed {
		next = -1
	}
	return page, next, nil
}

// Templates is the organization's templates the credential can see. Coder gives them as one
// array: more than 500 is refused, so the person narrows it or makes the workspace in Coder.
// A narrow scope sees none (#9828): an empty list never says create is not allowed.
func (c *Client) Templates(ctx context.Context, org string) ([]Template, error) {
	var all []Template
	if err := c.do(ctx, http.MethodGet, "/api/v2/organizations/"+url.PathEscape(org)+"/templates", nil, &all); err != nil {
		return nil, err
	}
	if len(all) > MostListed {
		return nil, failure(TooManyTemplates, "%s has more than %d templates: make the workspace in Coder, then choose it here.", c.Deployment, MostListed)
	}
	return all, nil
}

// MostResourceChecks is the most checks with a resource_id that Coder takes in one authcheck:
// v2.39.7 refuses more with 400 "Endpoint only supports using \"resource_id\" field 10 times"
// (#10556).
const MostResourceChecks = 10

// CreateChecks asks authcheck whether the account may make a workspace in org, and use each
// template, in batches of at most MostResourceChecks templates; the first batch also asks
// create. Template uses are keyed by the template's ID.
func (c *Client) CreateChecks(ctx context.Context, owner, org string, templates []string) (create bool, use map[string]bool, err error) {
	use = map[string]bool{}
	for start := 0; start == 0 || start < len(templates); start += MostResourceChecks {
		batch := templates[start:min(start+MostResourceChecks, len(templates))]
		checks := map[string]authCheck{}
		if start == 0 {
			checks["create"] = authCheck{authObject{ResourceType: "workspace", OwnerID: owner, OrganizationID: org}, "create"}
		}
		for i, id := range batch {
			checks["t"+strconv.Itoa(i)] = authCheck{authObject{ResourceType: "template", ResourceID: id, OrganizationID: org}, "use"}
		}
		var answer map[string]bool
		if err := c.do(ctx, http.MethodPost, "/api/v2/authcheck", map[string]any{"checks": checks}, &answer); err != nil {
			return false, nil, err
		}
		if start == 0 {
			create = answer["create"]
			if !create {
				return false, use, nil
			}
		}
		for i, id := range batch {
			use[id] = answer["t"+strconv.Itoa(i)]
		}
	}
	return create, use, nil
}

// Quota is the account's quota in org: consumed and budget, ok false when the deployment
// has none (Community answers the premium route with an error).
func (c *Client) Quota(ctx context.Context, owner, org string) (consumed, budget int64, ok bool) {
	var q struct {
		Consumed int64 `json:"credits_consumed"`
		Budget   int64 `json:"budget"`
	}
	path := "/api/v2/organizations/" + url.PathEscape(org) + "/members/" + url.PathEscape(owner) + "/workspace-quota"
	if c.do(ctx, http.MethodGet, path, nil, &q) != nil {
		return 0, 0, false
	}
	return q.Consumed, q.Budget, true
}

// overQuota says a quota leaves no room for a new workspace.
func overQuota(consumed, budget int64, ok bool) bool { return ok && budget > 0 && consumed >= budget }

// Parameter is a template version's rich parameter.
type Parameter struct {
	Name         string `json:"name"`
	DisplayName  string `json:"display_name"`
	Description  string `json:"description"`
	Type         string `json:"type"`
	FormType     string `json:"form_type"`
	Mutable      bool   `json:"mutable"`
	DefaultValue string `json:"default_value"`
	Required     bool   `json:"required"`
	Ephemeral    bool   `json:"ephemeral"`
	Options      []struct {
		Name  string `json:"name"`
		Value string `json:"value"`
	} `json:"options"`
}

// supportedForms are the form types New Machine asks for: a field, a box, a choice.
var supportedForms = map[string]bool{"": true, "input": true, "textarea": true, "radio": true, "dropdown": true,
	"checkbox": true, "switch": true, "slider": true}

var supportedTypes = map[string]bool{"string": true, "number": true, "bool": true}

func (p *Parameter) summary() wire.CoderParameter {
	out := wire.CoderParameter{Name: cut(p.Name, mostShort), Type: cut(p.Type, 32), Required: p.Required,
		Supported: supportedTypes[p.Type] && supportedForms[p.FormType] && len(p.Options) <= mostOptions,
		DisplayName: optionalCut(p.DisplayName, mostShort), Description: optionalCut(p.Description, mostLong),
		FormType: optionalCut(p.FormType, 32), DefaultValue: optionalCut(p.DefaultValue, mostValue)}
	if p.Mutable {
		out.Mutable = new(true)
	}
	if p.Ephemeral {
		out.Ephemeral = new(true)
	}
	for i := range p.Options {
		if i == mostOptions {
			break
		}
		out.Options = append(out.Options, wire.CoderParameterOption{Name: cut(p.Options[i].Name, mostShort),
			Value: cut(p.Options[i].Value, mostValue)})
	}
	return out
}

// Inputs is what a template version asks for: its parameters and external sign-ins.
func (c *Client) Inputs(ctx context.Context, version string) ([]Parameter, []wire.CoderExternalAuth, error) {
	var params []Parameter
	base := "/api/v2/templateversions/" + url.PathEscape(version)
	if err := c.do(ctx, http.MethodGet, base+"/rich-parameters", nil, &params); err != nil {
		return nil, nil, err
	}
	var auths []struct {
		ID            string `json:"id"`
		DisplayName   string `json:"display_name"`
		Authenticated bool   `json:"authenticated"`
		Optional      bool   `json:"optional"`
	}
	if err := c.do(ctx, http.MethodGet, base+"/external-auth", nil, &auths); err != nil && status(err) != http.StatusNotFound {
		return nil, nil, err
	}
	var out []wire.CoderExternalAuth
	for i := range auths {
		if auths[i].Optional && !auths[i].Authenticated {
			continue
		}
		if len(out) == mostAuths {
			break
		}
		out = append(out, wire.CoderExternalAuth{ID: cut(auths[i].ID, mostShort), Authenticated: auths[i].Authenticated,
			DisplayName: optionalCut(auths[i].DisplayName, mostShort)})
	}
	if len(params) > mostParams {
		params = params[:mostParams]
	}
	return params, out, nil
}

// WorkspaceByName is the owner's workspace called name: the exact lookup, no list.
func (c *Client) WorkspaceByName(ctx context.Context, owner, name string) (Workspace, error) {
	var w Workspace
	err := c.do(ctx, http.MethodGet, "/api/v2/users/"+url.PathEscape(owner)+"/workspace/"+url.PathEscape(name), nil, &w)
	return w, err
}

// WorkspaceByID is the workspace with that UUID.
func (c *Client) WorkspaceByID(ctx context.Context, id string) (Workspace, error) {
	var w Workspace
	err := c.do(ctx, http.MethodGet, "/api/v2/workspaces/"+url.PathEscape(id), nil, &w)
	return w, err
}

// CreateWorkspace is the one create: from version when given, else the template's active one.
func (c *Client) CreateWorkspace(ctx context.Context, org, owner, name, template, version string, params []wire.CoderParameterValue) (Workspace, error) {
	body := map[string]any{"name": name}
	if version != "" {
		body["template_version_id"] = version
	} else {
		body["template_id"] = template
	}
	if len(params) > 0 {
		values := make([]map[string]string, 0, len(params))
		for _, p := range params {
			values = append(values, map[string]string{"name": p.Name, "value": p.Value})
		}
		body["rich_parameter_values"] = values
	}
	var w Workspace
	path := "/api/v2/organizations/" + url.PathEscape(org) + "/members/" + url.PathEscape(owner) + "/workspaces"
	err := c.do(ctx, http.MethodPost, path, body, &w)
	return w, err
}

var notName = regexp.MustCompile(`[^a-z0-9]+`)

// ReservedName is the Coder workspace name an operation reserves: the name asked for, in
// Coder's form, and a suffix from the operation's ID, so the same operation always reserves
// the same name and another one never does. At most 32 characters.
func ReservedName(asked, operation string) string {
	base := strings.Trim(notName.ReplaceAllString(strings.ToLower(asked), "-"), "-")
	if base == "" || base[0] < 'a' || base[0] > 'z' {
		base = "agents-" + base
		base = strings.TrimSuffix(base, "-")
	}
	base = strings.TrimRight(cut(base, NameMost-nameSuffix-1), "-")
	return base + "-" + suffix(operation)
}

// suffix is six hex digits of an FNV-1a hash of the operation's ID: opaque, stable.
func suffix(operation string) string {
	h := uint32(2166136261)
	for i := 0; i < len(operation); i++ {
		h ^= uint32(operation[i])
		h *= 16777619
	}
	return fmt.Sprintf("%06x", h&0xffffff)
}

// OptionsAsk is coder_options's arguments (ProviderCarry.options).
type OptionsAsk struct {
	Cursor         string `json:"cursor,omitempty"`
	TemplateCursor string `json:"templateCursor,omitempty"`
	Organization   string `json:"organization,omitempty"`
	Template       string `json:"template,omitempty"`
}

func offsetOf(cursor string) (int, error) {
	if cursor == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(cursor)
	if err != nil || n < 0 || n >= MostListed {
		return 0, errors.New("that page is not one this provider gave")
	}
	return n, nil
}

func cursorOf(next int) *string {
	if next < 0 {
		return nil
	}
	return new(strconv.Itoa(next))
}

// client is provider's API client with its kept credential, refreshed first when it ends soon.
func (c *Carrier) client(ctx context.Context, provider string) (*Client, *Credential, error) {
	if _, err := c.Fresh(ctx, provider); err != nil {
		return nil, nil, err
	}
	cred, token := Kept(c.Store.Values(provider))
	if cred == nil || token == "" {
		return nil, nil, failure(Disconnected, "This machine has no Coder credential for that provider: connect it again.")
	}
	return &Client{Deployment: cred.Deployment, Token: token, HTTP: c.HTTP}, cred, nil
}

// orgs is the account's organizations: kept with the credential since #9830, else read once.
func (c *Carrier) orgs(ctx context.Context, client *Client, cred *Credential) ([]string, error) {
	if len(cred.OrgIDs) > 0 {
		return cred.OrgIDs, nil
	}
	me, err := client.Me(ctx)
	if err != nil {
		return nil, err
	}
	return me.OrgIDs, nil
}

// Options is New Machine's choices on a guided Coder provider: one page of the account's
// workspaces first; then, when Coder's authcheck says it may make one in the organization
// and its quota has room, one page of the templates it may use; and the inputs of the chosen
// template's active version.
func (c *Carrier) Options(ctx context.Context, provider string, ask OptionsAsk) (wire.CoderOptions, error) {
	client, cred, err := c.client(ctx, provider)
	if err != nil {
		return wire.CoderOptions{}, err
	}
	offset, err := offsetOf(ask.Cursor)
	if err != nil {
		return wire.CoderOptions{}, err
	}
	page, next, err := client.Workspaces(ctx, offset)
	if err != nil {
		return wire.CoderOptions{}, coderFailure(client, err, "list workspaces")
	}
	out := wire.CoderOptions{Workspaces: make([]wire.CoderWorkspace, 0, len(page)), NextCursor: cursorOf(next),
		FetchedAt: wire.DateOf(c.now())}
	for i := range page {
		out.Workspaces = append(out.Workspaces, page[i].Summary())
	}
	orgs, err := c.orgs(ctx, client, cred)
	if err != nil {
		return wire.CoderOptions{}, coderFailure(client, err, "read the account")
	}
	if len(orgs) > 50 {
		orgs = orgs[:50]
	}
	out.Organizations = orgs
	org := ask.Organization
	switch {
	case len(orgs) == 0:
		out.Create = wire.CoderCreateAccess{Reason: new(NoOrganization)}
		return out, nil
	case org == "":
		org = orgs[0]
	case !contains(orgs, org):
		return wire.CoderOptions{}, errors.New("the account is not in that organization")
	}
	out.Organization = &org
	access, templates, inputs, err := c.templates(ctx, client, cred.UserID, org, ask)
	if err != nil {
		return wire.CoderOptions{}, err
	}
	out.Create, out.Templates, out.Template = access, templates.page, inputs
	out.NextTemplateCursor = cursorOf(templates.next)
	return out, nil
}

type templatePage struct {
	page []wire.CoderTemplate
	next int
}

// templates is the create part of Options: one template list, authcheck for the page in
// batches of ten, the quota, and the chosen template's inputs.
func (c *Carrier) templates(ctx context.Context, client *Client, owner, org string, ask OptionsAsk) (wire.CoderCreateAccess, templatePage, *wire.CoderTemplateInputs, error) {
	none := templatePage{next: -1}
	all, err := client.Templates(ctx, org)
	var f *Failure
	if errors.As(err, &f) && f.Code == TooManyTemplates {
		return wire.CoderCreateAccess{Reason: new(TooManyTemplates)}, none, nil, nil
	}
	if s := status(err); s == http.StatusForbidden || s == http.StatusNotFound {
		// The scope hides the organization's templates: authcheck still says create.
		all, err = nil, nil
	}
	if err != nil {
		return unread(client, err, "list templates")
	}
	offset, err := offsetOf(ask.TemplateCursor)
	if err != nil {
		return wire.CoderCreateAccess{}, none, nil, err
	}
	live, shown, end, chosen, ids := window(all, offset, ask.Template)
	create, use, err := client.CreateChecks(ctx, owner, org, ids)
	if err != nil {
		return unread(client, err, "check what the account may do")
	}
	access := wire.CoderCreateAccess{Allowed: create}
	if !create {
		access.Reason = new(NoPermission)
		return access, none, nil, nil
	}
	consumed, budget, ok := client.Quota(ctx, owner, org)
	if ok && budget > 0 {
		access.QuotaConsumed, access.QuotaBudget = new(consumed), new(budget)
	}
	if overQuota(consumed, budget, ok) {
		access.Allowed, access.Reason = false, new(Quota)
		return access, none, nil, nil
	}
	page := templatePage{page: []wire.CoderTemplate{}, next: -1}
	for i := range shown {
		if use[shown[i].ID] {
			page.page = append(page.page, shown[i].summary())
		}
	}
	if end < len(live) && end < MostListed {
		page.next = end
	}
	if chosen == nil || !use[chosen.ID] {
		if ask.Template != "" {
			return access, page, nil, failure(NeedsPermission, "That template is not one this account may use.")
		}
		return access, page, nil, nil
	}
	inputs, err := inputsOf(ctx, client, chosen)
	return access, page, inputs, err
}

// unread is the create part when Coder did not answer it: no templates, and the reason, so
// the workspaces still show (#10556). A credential Coder refuses, or a cancel, still fails.
func unread(client *Client, err error, doing string) (wire.CoderCreateAccess, templatePage, *wire.CoderTemplateInputs, error) {
	none := templatePage{next: -1}
	if status(err) == http.StatusUnauthorized || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return wire.CoderCreateAccess{}, none, nil, coderFailure(client, err, doing)
	}
	log.Printf("coder: templates not shown: %s could not %s: %v", client.Deployment, doing, err)
	return wire.CoderCreateAccess{Reason: new(TemplatesUnread)}, none, nil, nil
}

// window is the page of the organization's live templates from offset (a deprecated one
// only when it is the chosen one), the chosen template, and the IDs to check: the page's,
// and the chosen one's.
func window(all []Template, offset int, template string) (live, shown []Template, end int, chosen *Template, ids []string) {
	for i := range all {
		if !all[i].Deprecated || all[i].ID == template {
			live = append(live, all[i])
		}
	}
	end = min(offset+PageSize, len(live))
	shown = []Template{}
	if offset < end {
		shown = live[offset:end]
	}
	ids = make([]string, 0, len(shown)+1)
	for i := range shown {
		ids = append(ids, shown[i].ID)
	}
	for i := range live {
		if live[i].ID == template {
			chosen = &live[i]
		}
	}
	if chosen != nil && !contains(ids, chosen.ID) {
		ids = append(ids, chosen.ID)
	}
	return live, shown, end, chosen, ids
}

// inputsOf is what the chosen template's active version asks for, and where to make the
// workspace in Coder instead when New Machine can't ask for all of it.
func inputsOf(ctx context.Context, client *Client, chosen *Template) (*wire.CoderTemplateInputs, error) {
	params, auths, err := client.Inputs(ctx, chosen.ActiveVersionID)
	if err != nil {
		return nil, coderFailure(client, err, "read the template's parameters")
	}
	inputs := &wire.CoderTemplateInputs{TemplateId: chosen.ID, VersionId: chosen.ActiveVersionID,
		Parameters: make([]wire.CoderParameter, 0, len(params)), ExternalAuth: auths}
	inCoder := false
	for i := range params {
		s := params[i].summary()
		inCoder = inCoder || s.Required && !s.Supported
		inputs.Parameters = append(inputs.Parameters, s)
	}
	for _, a := range auths {
		inCoder = inCoder || !a.Authenticated
	}
	if inCoder {
		address := client.Deployment + "/templates/" + url.PathEscape(templateOrg(chosen)) + "/" + url.PathEscape(chosen.Name) + "/workspace"
		inputs.OpenInCoder = &address
	}
	return inputs, nil
}

func templateOrg(t *Template) string {
	if t.OrganizationName != "" {
		return t.OrganizationName
	}
	return "default"
}

// coderFailure is a refused call as a reason a client can act on.
func coderFailure(client *Client, err error, doing string) error {
	switch status(err) {
	case 0:
		return err
	case http.StatusUnauthorized:
		return failure(Disconnected, "%s refused Dragon Rider's credential: connect it again.", client.Deployment)
	case http.StatusForbidden, http.StatusNotFound:
		return failure(NeedsPermission, "%s did not let this account %s (%d).", client.Deployment, doing, status(err))
	case http.StatusTooManyRequests:
		return failure(Throttled, "%s asked Dragon Rider to slow down: try again in a minute.", client.Deployment)
	}
	return fmt.Errorf("%s could not %s (%d)", client.Deployment, doing, status(err))
}

// CreateAsk is coder_create's and coder_lookup's arguments: an operation as the control
// plane keeps it. The parameter values come with a create only, and are never kept.
type CreateAsk struct {
	Operation    string                     `json:"operation"`
	Choice       string                     `json:"choice"`
	Name         string                     `json:"name"`
	Organization string                     `json:"organization,omitempty"`
	Owner        string                     `json:"owner,omitempty"`
	Template     string                     `json:"template,omitempty"`
	Version      string                     `json:"version,omitempty"`
	Workspace    string                     `json:"workspace,omitempty"`
	IntentAt     time.Time                  `json:"intentAt"`
	Parameters   []wire.CoderParameterValue `json:"parameters,omitempty"`
}

// The outcomes of coder_create and coder_lookup.
const (
	Created  = "created"  // Coder made it with this create
	Adopted  = "adopted"  // a lookup found the workspace this operation made
	Selected = "selected" // an existing workspace, checked
	Missing  = "missing"  // the lookup found none: still unknown after a send
	Mismatch = "mismatch" // a workspace with the name is not this operation's
	Refused  = "refused"  // refused before anything was sent
	Lost     = "lost"     // sent, and the answer was lost
)

// CreateResult is what coder_create and coder_lookup found. Sent says a create left this
// machine: when it did and the outcome is lost, the control plane never sends another.
type CreateResult struct {
	Sent         bool                 `json:"sent"`
	Outcome      string               `json:"outcome"`
	Workspace    *wire.CoderWorkspace `json:"workspace,omitempty"`
	BuildID      string               `json:"buildId,omitempty"`
	Organization string               `json:"organization,omitempty"`
	Owner        string               `json:"owner,omitempty"`
	Code         string               `json:"code,omitempty"`
	Reason       string               `json:"reason,omitempty"`
}

func refused(err error) CreateResult {
	out := CreateResult{Outcome: Refused, Reason: err.Error()}
	var f *Failure
	if errors.As(err, &f) {
		out.Code = f.Code
	}
	return out
}

// Create is an operation's one create: it checks again that the account may make a
// workspace in the organization from the template, and that its quota has room, then asks
// Coder once. 409 (the name is taken) is looked up by owner and name; a lost answer is said
// lost, and only looked up after.
func (c *Carrier) Create(ctx context.Context, provider string, ask *CreateAsk) CreateResult {
	if ask.Choice == "existing" {
		return c.Lookup(ctx, provider, ask)
	}
	if err := checkParameters(ask.Parameters); err != nil {
		return refused(err)
	}
	client, cred, err := c.client(ctx, provider)
	if err != nil {
		return refused(err)
	}
	owner, org := cred.UserID, ask.Organization
	if ask.Owner != "" && ask.Owner != owner {
		return refused(errors.New("that operation is for another Coder account: start again"))
	}
	if org == "" {
		orgs, err := c.orgs(ctx, client, cred)
		if err != nil {
			return refused(coderFailure(client, err, "read the account"))
		}
		if len(orgs) == 0 {
			return refused(failure(NeedsPermission, "This Coder account is in no organization."))
		}
		org = orgs[0]
	}
	create, use, err := client.CreateChecks(ctx, owner, org, []string{ask.Template})
	switch {
	case err != nil:
		return refused(coderFailure(client, err, "check what the account may do"))
	case !create:
		return refused(failure(NeedsPermission, "%s does not let this account make workspaces in that organization.", client.Deployment))
	case !use[ask.Template]:
		return refused(failure(NeedsPermission, "%s does not let this account use that template.", client.Deployment))
	}
	if overQuota(client.Quota(ctx, owner, org)) {
		return refused(failure(Quota, "This account's Coder quota is spent: stop or delete a workspace in Coder first."))
	}
	made, err := client.CreateWorkspace(ctx, org, owner, ask.Name, ask.Template, ask.Version, ask.Parameters)
	switch s := status(err); {
	case err == nil:
		return c.known(&made, Created, org, owner)
	case s == http.StatusConflict:
		// The name is taken: this operation's own create, sent before, or another's.
		found := c.Lookup(ctx, provider, &CreateAsk{Operation: ask.Operation, Choice: ask.Choice, Name: ask.Name,
			Organization: org, Owner: owner, Template: ask.Template, IntentAt: ask.IntentAt})
		found.Sent = true
		if found.Outcome == Missing {
			found.Outcome = Lost
		}
		return found
	case s >= 400 && s < 500 && s != http.StatusRequestTimeout && s != http.StatusTooManyRequests:
		// Coder refused it: nothing was made.
		out := refused(coderFailure(client, err, "make the workspace"))
		out.Organization, out.Owner = org, owner
		return out
	}
	// No answer, a 5xx or a timeout: Coder may have made it. It is looked up, never sent again.
	return CreateResult{Sent: true, Outcome: Lost, Organization: org, Owner: owner, Code: Unknown,
		Reason: "Coder's answer to the create was lost: Dragon Rider looks for the workspace by its name."}
}

func (c *Carrier) known(w *Workspace, outcome, org, owner string) CreateResult {
	s := w.Summary()
	return CreateResult{Sent: outcome == Created, Outcome: outcome, Workspace: &s, BuildID: w.LatestBuild.ID,
		Organization: org, Owner: owner}
}

// Lookup is the exact lookup of an operation's workspace: by its UUID when it has one,
// else by owner and the reserved name. A workspace found by name is adopted only when its
// owner, name, organization and template are the operation's, and it was made after the
// operation began. An existing choice is checked to be the account's own.
func (c *Carrier) Lookup(ctx context.Context, provider string, ask *CreateAsk) CreateResult {
	client, cred, err := c.client(ctx, provider)
	if err != nil {
		return refused(err)
	}
	owner := cred.UserID
	if ask.Owner != "" && ask.Owner != owner {
		return refused(errors.New("that operation is for another Coder account"))
	}
	var w Workspace
	if ask.Workspace != "" {
		w, err = client.WorkspaceByID(ctx, ask.Workspace)
	} else {
		w, err = client.WorkspaceByName(ctx, owner, ask.Name)
	}
	if s := status(err); s == http.StatusNotFound || s == http.StatusForbidden {
		// Missing, or hidden by policy: not the same as deleted.
		return CreateResult{Outcome: Missing, Owner: owner, Organization: ask.Organization, Code: Unknown,
			Reason: "Coder shows no workspace " + ask.Name + " for this account."}
	}
	if err != nil {
		out := refused(coderFailure(client, err, "look up the workspace"))
		out.Outcome = Missing
		return out
	}
	if ask.Choice == "existing" {
		if w.OwnerID != owner {
			return refused(failure(NeedsPermission, "That workspace is not this Coder account's own."))
		}
		return c.known(&w, Selected, w.OrganizationID, owner)
	}
	if ask.Workspace != "" && w.ID == ask.Workspace {
		return c.known(&w, Adopted, w.OrganizationID, owner)
	}
	if w.OwnerID != owner || w.Name != ask.Name || ask.Organization != "" && w.OrganizationID != ask.Organization ||
		ask.Template != "" && w.TemplateID != ask.Template ||
		!ask.IntentAt.IsZero() && !w.CreatedAt.IsZero() && w.CreatedAt.Before(ask.IntentAt.Add(-adoptLeeway)) {
		s := w.Summary()
		return CreateResult{Outcome: Mismatch, Workspace: &s, Owner: owner, Organization: w.OrganizationID,
			Reason: "Coder has a workspace called " + w.Name + " that this set-up did not make: rename or delete it in Coder, or cancel."}
	}
	return c.known(&w, Adopted, w.OrganizationID, owner)
}

func checkParameters(params []wire.CoderParameterValue) error {
	if len(params) > mostParams {
		return fmt.Errorf("at most %d parameters", mostParams)
	}
	for _, p := range params {
		if p.Name == "" || len(p.Name) > mostShort || len(p.Value) > mostValue {
			return errors.New("a parameter has no name, or is too long")
		}
	}
	return nil
}
