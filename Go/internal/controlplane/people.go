package controlplane

import (
	"context"
	"encoding/json"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// One person per control plane (#10657): the local owner, or the hosted account's person,
// owns every client and every machine. People, roles and invites are removed; see #10657's
// write-up to bring them back.

// codeOwnerKey carries, through a context, the person a code is made for.
type codeOwnerKey struct{}

// withCodeOwner says whose a client or machine that uses the code made under ctx is.
func withCodeOwner(ctx context.Context, person string) context.Context {
	if person == "" {
		return ctx
	}
	return context.WithValue(ctx, codeOwnerKey{}, person)
}

func codeOwnerOf(ctx context.Context) *string {
	if person, ok := ctx.Value(codeOwnerKey{}).(string); ok && person != "" {
		return &person
	}
	return nil
}

// codeWorkspaceKey carries, through a context, the workspace a host code is made for.
type codeWorkspaceKey struct{}

// withInstallWorkspace says which workspace a host code made under ctx is for: the one
// machines/install names (Add as Machine…, #3871), if any.
func withInstallWorkspace(ctx context.Context, request wire.MachineInstall) context.Context { //nolint:gocritic // hugeParam: its callers pass a call's result; a pointer would need a variable at each
	if request.Provider == nil || request.Workspace == nil || *request.Provider == "" || *request.Workspace == "" {
		return ctx
	}
	return context.WithValue(ctx, codeWorkspaceKey{}, codeWorkspace{Provider: string(*request.Provider),
		Workspace: *request.Workspace, Trust: deref(request.Trust)})
}

func codeWorkspaceOf(ctx context.Context) *codeWorkspace {
	if w, ok := ctx.Value(codeWorkspaceKey{}).(codeWorkspace); ok {
		return &w
	}
	return nil
}

// localOwner is the first person: control.json's owner, or "local" before it has one.
func (s *Service) localOwner() string {
	if settings := s.records.Settings(); settings != nil && settings.Owner != nil && *settings.Owner != "" {
		return *settings.Owner
	}
	return "local"
}

// anotherPerson says a client or machine belongs to a person other than the one person: a
// member or an invited person from an older store (#10657). It is not let in, so it gets
// neither the one person's reach nor a role of its own.
func (s *Service) anotherPerson(person string) bool { return person != s.localOwner() }

// PersonOf is the person a client belongs to: its owner, else the local owner.
func (s *Service) PersonOf(client string) string {
	if c := s.records.Client(client); c != nil && c.Owner != nil && *c.Owner != "" {
		return *c.Owner
	}
	return s.localOwner()
}

// OwnerOf is the user a machine belongs to: its owner, else the local owner.
func (s *Service) OwnerOf(host string) string { return s.ownerOf(host) }

// NoAgentsRefusal is why a client's request does not reach a machine that runs the control
// plane and no agents (#7314), or "" for one that runs agents.
func (s *Service) NoAgentsRefusal(host string) string {
	h := s.records.Host(host)
	if h == nil || !h.ControlOnly() {
		return ""
	}
	return h.Name + " runs the control plane and no agents: it takes no sessions, folders or other agent work."
}

func (s *Service) ownerOf(host string) string {
	if h := s.records.Host(host); h != nil && h.Owner != nil && *h.Owner != "" {
		return *h.Owner
	}
	return s.localOwner()
}

// personName is what a person is called, for the screen.
func (s *Service) personName(user string) string {
	if p := s.records.Person(user); p != nil && p.Name != "" {
		return p.Name
	}
	return ""
}

// callerPerson is the caller's person: as the router knew it, or from the records.
func (m *Methods) callerPerson(from Caller) string {
	if from.Person != "" {
		return from.Person
	}
	return m.s.PersonOf(from.Client)
}

// me is control/status's person: who the caller belongs to.
func (m *Methods) me(from Caller) *wire.ControlPerson {
	user := m.callerPerson(from)
	me := &wire.ControlPerson{ID: user, Name: m.s.personName(user)}
	if user == m.s.localOwner() {
		yes := true
		me.LocalOwner = &yes
		if me.Name == "" || (m.records.Settings() != nil && me.Name == m.records.Settings().Name) {
			me.Name = localOwnerName
		}
	}
	if p := m.records.Person(user); p != nil {
		me.SignIns = signInsOnWire(p.SignIns)
	}
	return me
}

// signInsOnWire is a person's sign-ins as control/status lists them.
func signInsOnWire(signIns []records.SignIn) []wire.SignIn {
	out := make([]wire.SignIn, 0, len(signIns))
	for _, sign := range signIns {
		in := wire.SignIn{Provider: sign.Provider, Email: optional(sign.Email), Login: optional(sign.Login)}
		if sign.Added != nil {
			in.Added = new(dateOf(sign.Added.Time))
		}
		// An outside account, so its person can take it off (#995); never a code's, which
		// is part of the code's secret.
		if outsideProvider(sign.Provider) {
			in.Account = optional(sign.Account)
		}
		out = append(out, in)
	}
	return out
}

// localOwnerName is the local owner as the screen says them, until they give a name.
const localOwnerName = "Local owner"

// peopleMethod answers people/forViews and people/setForgeLogins: the one person's forge
// logins (#2951). People, roles and invites are removed (#10657).
func (m *Methods) peopleMethod(ctx context.Context, method string, params json.RawMessage, from Caller) (any, error) {
	user := m.callerPerson(from)
	switch method {
	case "people/forViews":
		return m.peopleForViews(user), nil
	case "people/setForgeLogins":
		return m.saveForgeLogins(ctx, params, user)
	}
	return nil, notFound(method)
}

// saveForgeLogins is people/setForgeLogins: the caller's own logins on the forges.
func (m *Methods) saveForgeLogins(ctx context.Context, params json.RawMessage, user string) (any, error) {
	request, err := require[wire.ForgeLogins](params, "ForgeLogins")
	if err != nil {
		return nil, err
	}
	err = m.records.ChangePeople(ctx, func(all map[string]records.Person) ([]records.Person, error) {
		p, ok := all[user]
		if !ok || p.IsRemoved() {
			// The local owner's own record may not exist yet (#994's migration).
			p = records.Person{ID: user, Kind: records.KindPerson}
		}
		applyForgeLogins(&p, request)
		return []records.Person{p}, nil
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{}, nil
}

// applyForgeLogins sets each forge login the request says on the person, and keeps the
// others.
func applyForgeLogins(p *records.Person, request wire.ForgeLogins) {
	if request.Github != nil {
		p.GitHubLogin = *request.Github
	}
	if request.Gitlab != nil {
		p.GitLabLogin = *request.Gitlab
	}
	if request.Linear != nil {
		p.LinearLogin = *request.Linear
	}
	if request.Jira != nil {
		p.JiraLogin = *request.Jira
	}
	if request.Forgejo != nil {
		p.ForgejoLogin = *request.Forgejo
	}
	if request.Bitbucket != nil {
		p.BitbucketLogin = *request.Bitbucket
	}
	if request.AzureDevOps != nil {
		p.AzureDevOpsLogin = *request.AzureDevOps
	}
}

// peopleForViews is people/forViews (#2951): every person and bot on this control plane,
// open to a member as much as an admin, for the github, gitlab, linear and jira servers' Team
// section and "An agent is on it". Narrower than peopleList: no role, clients or machines.
func (m *Methods) peopleForViews(user string) wire.PeopleForViews {
	people := m.records.People()
	if len(people) == 0 {
		people = []records.Person{{ID: m.s.localOwner(), Kind: records.KindPerson}}
	}
	out := wire.PeopleForViews{People: []wire.TeamPerson{}}
	for i := range people {
		p := &people[i]
		row := wire.TeamPerson{ID: p.ID, Name: p.Name, Kind: kindOf(p),
			GithubLogin: optional(p.GitHubLogin), GitlabLogin: optional(p.GitLabLogin), LinearLogin: optional(p.LinearLogin),
			JiraLogin: optional(p.JiraLogin), ForgejoLogin: optional(p.ForgejoLogin),
			BitbucketLogin: optional(p.BitbucketLogin), AzureDevOpsLogin: optional(p.AzureDevOpsLogin)}
		if p.ID == m.s.localOwner() && (row.Name == "" || (m.records.Settings() != nil && row.Name == m.records.Settings().Name)) {
			row.Name = localOwnerName
		}
		if p.ID == user {
			yes := true
			row.You = &yes
		}
		out.People = append(out.People, row)
	}
	return out
}

func kindOf(p *records.Person) string {
	if p.Kind == "" {
		return records.KindPerson
	}
	return p.Kind
}

// previewPatience is how long a delete's preview waits for a started machine to say what
// work on it is not pushed.
var previewPatience = 10 * time.Second

// unpushedOn asks a started machine for its worktrees, on a channel bound to the client
// that asked, and keeps those with work that is not pushed.
func (m *Methods) unpushedOn(h *records.MachineRecord, from Caller) wire.StartedMachinePreview {
	state, _ := m.router.Described(h.ID)["state"].(string)
	preview := wire.StartedMachinePreview{Host: wire.MachineRef(h.ID), Name: h.Name, State: state, Unpushed: []wire.UnpushedWork{}}
	if s, ok := m.router.State(h.ID); !ok || !s.online() {
		preview.Unknown = optional(h.Name + " is not online, so it could not be asked.")
		return preview
	}
	answer := m.router.DeliverKept(wire.CallWorktreesAll.Name, wire.ProjectScope{}, from.Client, from.Kind, h.ID, previewPatience)
	var folders []wire.FolderWorktrees
	if answer == nil || len(answer.Error) > 0 || json.Unmarshal(answer.Result, &folders) != nil {
		preview.Unknown = optional(h.Name + " did not say what work on it is not pushed.")
		return preview
	}
	for _, p := range folders {
		for _, w := range p.Worktrees {
			if w.Status == nil || !unpushed(*w.Status) {
				continue
			}
			work := wire.UnpushedWork{Folder: p.Folder, Worktree: w.Root, Branch: w.Branch, Ahead: w.Status.Ahead,
				Unmerged: w.Status.Unmerged}
			if w.Status.Uncommitted > 0 {
				work.Uncommitted = new(w.Status.Uncommitted)
			}
			preview.Unpushed = append(preview.Unpushed, work)
		}
	}
	return preview
}

// unpushed says a worktree has work that would be lost: changes not committed, commits
// ahead of its upstream, or, with no upstream, commits not on the base.
func unpushed(s wire.WorktreeStatus) bool {
	if s.Uncommitted > 0 || (s.Ahead != nil && *s.Ahead > 0) {
		return true
	}
	return s.Ahead == nil && s.Unmerged != nil && *s.Unmerged > 0
}

// madeMachineKey carries, through a context, that a host code is for a machine the control
// plane makes (#5359), and the host id it joins as (#5765): chosen when the code is made, so
// the machine's set-up is kept from step 1, before the machine has joined.
type madeMachineKey struct{}

func withMadeMachine(ctx context.Context, host string) context.Context {
	return context.WithValue(ctx, madeMachineKey{}, host)
}

// madeMachine is the host id a code for a made machine joins as, or "".
func madeMachine(ctx context.Context) string {
	host, _ := ctx.Value(madeMachineKey{}).(string)
	return host
}

// isBot says the user's record is a bot's (#1761): bots are gone (#10655), and a bot
// record left in an older store signs in, links and acts as nobody.
func (s *Service) isBot(user string) bool {
	p := s.records.Person(user)
	return p != nil && !p.IsRemoved() && p.IsBot()
}
