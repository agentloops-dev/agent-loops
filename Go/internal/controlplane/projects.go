package controlplane

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/gitremote"
	"github.com/agentloops-dev/agent-loops/Go/internal/safe"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Projects (#2317, specs/2317-projects): what people work on, the record that folders
// join. A machine names each folder's project id (projects/joined); the control plane
// adopts an id it does not know, with the folder's name. Any person makes a project; its
// owner or an admin renames and removes it.

// projectFoldersPrefix holds what each machine last said of its folders, one object a
// machine, written only by that machine's projects/joined.
// store-bounds: kind=document; count=1_000 folders a machine; size=512KiB a record (a machine's); age=until-deleted; applied=on write (the folders past it are cut), the hourly sweep deletes a removed machine's
const projectFoldersPrefix = "v1/projectFolders/"

const (
	mostJoinedFolders = 1000
	mostProjectName   = 80
	// mostOwnedProjects is how many project records one person may have, removed ones
	// too until the sweep deletes them (#2711).
	mostOwnedProjects = 500
)

func projectFoldersKey(host string) string { return projectFoldersPrefix + host + ".json" }

type storedProjectFolders struct {
	Folders []wire.JoinedFolder `json:"folders"`
}

// joinedFolders is every machine's folders as it last sent them, by machine. A machine
// that is no longer known is left out. A list whose entity tag has not moved since this
// copy last read it is not read again (#2735): one listing, and a read only for each
// machine whose list changed, at this copy or another.
func (s *Service) joinedFolders(ctx context.Context) (map[string][]wire.JoinedFolder, error) {
	listed, err := s.cfg.Store.List(ctx, projectFoldersPrefix)
	if err != nil {
		return nil, err
	}
	keys := make([]store.Key, 0, len(listed))
	for _, k := range listed {
		if s.records.Host(joinedHost(k.Key)) != nil {
			keys = append(keys, k)
		}
	}
	data, err := s.storeReads.read(ctx, s.cfg.Store, projectFoldersPrefix, listed, keys)
	if err != nil {
		return nil, err
	}
	out := map[string][]wire.JoinedFolder{}
	for i, k := range keys {
		var kept storedProjectFolders
		if data[i] == nil || json.Unmarshal(data[i], &kept) != nil {
			continue
		}
		out[joinedHost(k.Key)] = kept.Folders
	}
	return out, nil
}

// projectFolderPaths is the absolute paths of each machine's folders in project, by
// machine id, as the machines joined them (#3277); empty when they can't be read.
func (s *Service) projectFolderPaths(project string) map[string][]string {
	joined, err := s.joinedFolders(context.Background())
	out := map[string][]string{}
	if err != nil {
		return out
	}
	for host, folders := range joined {
		for _, f := range folders {
			if f.Project != project {
				continue
			}
			path := string(f.Folder)
			if u, err := url.Parse(path); err == nil && u.Scheme == "file" {
				path = u.Path
			}
			if len(path) > 1 {
				path = strings.TrimSuffix(path, "/")
			}
			out[host] = append(out[host], path)
		}
	}
	return out
}

func joinedHost(key string) string {
	return strings.TrimSuffix(strings.TrimPrefix(key, projectFoldersPrefix), ".json")
}

func cleanProjectName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > mostProjectName {
		return "", fail(invalidParams, "Give the project a name of 1 to %d characters.", mostProjectName)
	}
	return name, nil
}

// projectNames is each project's name in lower case, and its id: what freeProjectName
// tries names against, read once for a machine's new ids (#2735).
func (s *Service) projectNames() map[string]string {
	out := map[string]string{}
	projects := s.records.Projects()
	for i := range projects {
		p := &projects[i]
		out[strings.ToLower(p.Name)] = p.ID
	}
	return out
}

// nameTaken is the project, other than id, already called name in any case.
func (s *Service) nameTaken(name, id string) *records.Project {
	projects := s.records.Projects()
	for i := range projects {
		if projects[i].ID != id && strings.EqualFold(projects[i].Name, name) {
			p := projects[i]
			return &p
		}
	}
	return nil
}

// freeProjectName is name, or name with " 2", " 3", … when another project in names
// (projectNames) has it. The name it gives is added to names.
func freeProjectName(names map[string]string, name, id string) string {
	if utf8.RuneCountInString(name) > mostProjectName {
		name = string([]rune(name)[:mostProjectName])
	}
	if strings.TrimSpace(name) == "" {
		name = "Project"
	}
	taken := func(try string) bool {
		other, ok := names[strings.ToLower(try)]
		return ok && other != id
	}
	try := name
	for n := 2; taken(try); n++ {
		try = fmt.Sprintf("%s %d", name, n)
	}
	names[strings.ToLower(try)] = id
	return try
}

// keepJoined is projects/joined: the machine's list written over its last, and each id
// that no project has, or a removed one has, adopted with its folder's name (FR-007). Its
// answer is the folders' projects, which the machine then has: machine/projects tells it
// again only when they change.
func (s *Service) keepJoined(ctx context.Context, host string, joined wire.ProjectsJoined) (wire.MachineProjects, error) {
	if s.records.Host(host) == nil {
		return wire.MachineProjects{}, fail(noSuchHost, "No machine is called %s.", host)
	}
	if len(joined.Folders) > mostJoinedFolders {
		return wire.MachineProjects{}, fail(invalidParams, "Send at most %d folders.", mostJoinedFolders)
	}
	folders, err := cleanJoinedFolders(joined.Folders)
	if err != nil {
		return wire.MachineProjects{}, err
	}
	changed, err := s.putJoinedFolders(ctx, host, folders)
	if err != nil {
		return wire.MachineProjects{}, err
	}
	adopted, err := s.adoptJoinedProjects(ctx, host, folders)
	if err != nil {
		return wire.MachineProjects{}, err
	}
	changed = changed || adopted
	answer := s.machineProjects(host, folders)
	s.toldProjects.note(host, answer)
	if changed {
		s.projectsChanged("", false)
	}
	return answer, nil
}

// cleanJoinedFolders is the folders sent, each name cut to 200 characters, or why one is
// refused.
func cleanJoinedFolders(sent []wire.JoinedFolder) ([]wire.JoinedFolder, error) {
	folders := []wire.JoinedFolder{}
	for _, f := range sent {
		if !wire.ValidProjectID(f.Project) {
			return nil, fail(invalidParams, "%q is not a project id.", f.Project)
		}
		if utf8.RuneCountInString(f.Name) > 200 {
			f.Name = string([]rune(f.Name)[:200])
		}
		folders = append(folders, f)
	}
	return folders, nil
}

// putJoinedFolders writes the machine's list over its last, and says whether it changed.
// Only this machine writes its own list; the same list again changes nothing.
func (s *Service) putJoinedFolders(ctx context.Context, host string, folders []wire.JoinedFolder) (bool, error) {
	// Only the project record keeps repository metadata.
	membership := slices.Clone(folders)
	for i := range membership {
		membership[i].Origin, membership[i].Branch = nil, nil
	}
	// The folders sent first, as many as fit: the machine sends the list again (#7248).
	_, data, err := fitting(membership, projectFoldersBytes, "folders", storedProjectFolders{Folders: membership[:0]})
	if err != nil {
		return false, err
	}
	if before, err := s.cfg.Store.Get(ctx, projectFoldersKey(host)); err == nil && before != nil && bytes.Equal(before.Data, data) {
		return false, nil
	} else if _, err := s.cfg.Store.Put(ctx, projectFoldersKey(host), data, store.Always); err != nil {
		return false, err
	}
	return true, nil
}

// adoptJoinedProjects adopts each id of folders that no project has, or a removed one has,
// with its folder's name. It also fills repository metadata while the project is empty.
func (s *Service) adoptJoinedProjects(ctx context.Context, host string, folders []wire.JoinedFolder) (bool, error) {
	var ids []string
	names := map[string]string{}
	repositories := map[string]*wire.ProjectRepository{}
	for _, f := range folders {
		p := s.records.Project(f.Project)
		if p != nil && p.Repository != nil {
			continue
		}
		if repositories[f.Project] == nil {
			repositories[f.Project] = joinedProjectRepository(f)
		}
		if _, seen := names[f.Project]; !seen && (p == nil || repositories[f.Project] != nil) {
			ids = append(ids, f.Project)
			names[f.Project] = f.Name
		}
	}
	if len(ids) == 0 {
		return false, nil
	}
	owner := s.ownerOf(host)
	if owner == "" {
		owner = s.localOwner()
	}
	changed := false
	var taken map[string]string
	refused := 0
	err := s.records.ChangeProjects(ctx, ids, func(id string, p *records.Project) (*records.Project, error) {
		repository := repositories[id]
		if p != nil && !p.IsRemoved() {
			if p.Repository != nil || repository == nil {
				return nil, nil
			}
			next := *p
			next.Repository = repository
			changed = true
			return &next, nil
		}
		if taken == nil {
			// Read under the lock, after projects were read again.
			taken = s.projectNames()
		}
		changed = true
		if p != nil {
			// A removed id that a folder names again comes back, with its old name.
			next := *p
			next.Removed, next.RemovedAt = nil, nil
			next.Name = freeProjectName(taken, p.Name, p.ID)
			if next.Repository == nil {
				next.Repository = repository
			}
			return &next, nil
		}
		if s.records.ProjectsOwnedBy(owner) >= mostOwnedProjects {
			// Not adopted: the folder has no project until its owner has fewer.
			refused++
			return nil, nil
		}
		return &records.Project{ID: id, Name: freeProjectName(taken, names[id], id), Owner: owner, MadeAt: records.Now(), Repository: repository}, nil
	})
	if refused > 0 {
		s.log(fmt.Sprintf("projects/joined from %s: %d project ids not adopted, as %s has %d projects already", host, refused, owner, mostOwnedProjects))
	}
	return changed, err
}

// projectsMethod answers projects/list, projects/set, projects/setSlot, projects/setBoards and
// projects/remove.
func (m *Methods) projectsMethod(ctx context.Context, method string, params json.RawMessage, from Caller) (any, error) {
	user := m.callerPerson(from)
	admin := m.s.isAdmin(user)
	switch method {
	case "projects/connectors":
		request, err := require[wire.ProjectScope](params, "ProjectScope")
		if err != nil {
			return nil, err
		}
		project, err := m.s.readEventProject(ctx, deref(request.Project))
		if err != nil {
			return nil, err
		}
		if !m.s.canEditProjectConnectors(project, user, admin) {
			return nil, fail(notInProject, "The project's connectors are unavailable to this caller.")
		}
		list := projectConnectorList(project)
		list.EventSources = m.projectConnectorEventSources(ctx, project)
		return list, nil
	case "projects/setConnector":
		request, err := require[wire.ProjectConnectorSet](params, "ProjectConnectorSet")
		if err != nil {
			return nil, err
		}
		return m.setProjectConnector(ctx, request, user, admin)
	case "projects/list":
		joined, err := m.s.joinedFolders(ctx)
		if err != nil {
			return nil, err
		}
		return m.s.projectList(user, admin, joined), nil
	case "projects/set":
		request, err := require[wire.ProjectSet](params, "ProjectSet")
		if err != nil {
			return nil, err
		}
		return m.setProject(ctx, request, user, admin)
	case "projects/setRepository":
		request, err := require[wire.ProjectRepositorySet](params, "ProjectRepositorySet")
		if err != nil {
			return nil, err
		}
		return m.setProjectRepository(ctx, request, user, admin)
	case "projects/setSlot":
		request, err := require[wire.ProjectSlotSet](params, "ProjectSlotSet")
		if err != nil {
			return nil, err
		}
		return m.setProjectSlot(ctx, request, user, admin)
	case "projects/setBoards":
		request, err := require[wire.ProjectBoardsSet](params, "ProjectBoardsSet")
		if err != nil {
			return nil, err
		}
		return m.setProjectBoards(ctx, request, user, admin)
	case "projects/remove":
		request, err := require[wire.ProjectRequest](params, "ProjectRequest")
		if err != nil {
			return nil, err
		}
		return wire.Empty{}, m.removeProject(ctx, request.ID, user, admin)
	case "projects/sessions":
		request, err := require[wire.ProjectSessionsRequest](params, "ProjectSessionsRequest")
		if err != nil {
			return nil, err
		}
		return m.projectSessions(ctx, request, user, from)
	}
	return nil, notFound(method)
}

// projectList is every project, with its folders: an admin's on every machine, a
// person's on their own machines only, as another person's machines are not theirs to see
// (#1117).
func (s *Service) projectList(user string, admin bool, joined map[string][]wire.JoinedFolder) wire.ProjectList {
	byProject := map[string][]wire.ProjectFolder{}
	for host, folders := range joined {
		if !admin && s.ownerOf(host) != user {
			continue
		}
		for _, f := range folders {
			byProject[f.Project] = append(byProject[f.Project], wire.ProjectFolder{Machine: wire.MachineRef(host), Folder: f.Folder, Name: f.Name})
		}
	}
	out := wire.ProjectList{Projects: []wire.Project{}}
	projects := s.records.Projects()
	for i := range projects {
		p := &projects[i]
		out.Projects = append(out.Projects, projectOnWire(p, byProject[p.ID], admin || p.Owner == user))
	}
	return out
}

func projectOnWire(p *records.Project, folders []wire.ProjectFolder, mayChange bool) wire.Project {
	if folders == nil {
		folders = []wire.ProjectFolder{}
	}
	out := wire.Project{ID: p.ID, Name: p.Name, Owner: p.Owner, Folders: folders, MayChange: mayChange, Repository: p.Repository}
	if len(p.Slots) > 0 {
		out.Slots = p.Slots
	}
	if len(p.Boards) > 0 {
		out.Boards = p.Boards
	}
	return out
}

func (m *Methods) setProject(ctx context.Context, request wire.ProjectSet, user string, admin bool) (wire.Project, error) {
	name, err := cleanProjectName(request.Name)
	if err != nil {
		return wire.Project{}, err
	}
	id := deref(request.ID)
	if other := m.s.nameTaken(name, id); other != nil {
		return wire.Project{}, fail(invalidParams, "There is already a project called %s.", other.Name)
	}
	making := id == ""
	if making {
		id = wire.NewProjectID()
	}
	kept, err := m.records.ChangeProject(ctx, id, func(p *records.Project) (*records.Project, error) {
		if making {
			if m.records.ProjectsOwnedBy(user) >= mostOwnedProjects {
				return nil, fail(notPermitted, "You have %d projects, counting those removed in the last week. Remove one first.", mostOwnedProjects)
			}
			return &records.Project{ID: id, Name: name, Owner: user, MadeAt: records.Now()}, nil
		}
		if p == nil || p.IsRemoved() {
			return nil, fail(invalidParams, "There is no such project.")
		}
		if !admin && p.Owner != user {
			return nil, fail(notPermitted, "Only the project's owner or an admin can change it.")
		}
		next := *p
		next.Name = name
		return &next, nil
	})
	if err != nil {
		return wire.Project{}, err
	}
	m.s.projectsChanged(id, false)
	return projectOnWire(kept, nil, admin || kept.Owner == user), nil
}

func joinedProjectRepository(folder wire.JoinedFolder) *wire.ProjectRepository {
	if folder.Origin == nil {
		return nil
	}
	repository := &wire.ProjectRepository{URL: *folder.Origin, Branch: deref(folder.Branch)}
	if validateProjectRepository(repository) != nil {
		return nil
	}
	return repository
}

func validateProjectRepository(repository *wire.ProjectRepository) error {
	if repository == nil {
		return nil
	}
	if len(repository.URL) > 2048 || !gitremote.ValidCloneURL(repository.URL) {
		return fail(invalidParams, "Give an HTTPS, SSH or SCP Git address of at most 2048 bytes, without a user or password.")
	}
	if len(repository.Branch) > 255 || strings.HasPrefix(repository.Branch, "-") ||
		strings.ContainsAny(repository.Branch, "\x00\r\n") {
		return fail(invalidParams, "Give a branch name of at most 255 bytes.")
	}
	return nil
}

func (m *Methods) setProjectRepository(ctx context.Context, request wire.ProjectRepositorySet, user string, admin bool) (wire.Project, error) {
	if err := validateProjectRepository(request.Repository); err != nil {
		return wire.Project{}, err
	}
	return m.updateProject(ctx, request.ID, user, admin, func(next *records.Project) {
		next.Repository = request.Repository
	})
}

func (m *Methods) updateProject(ctx context.Context, id, user string, admin bool, update func(*records.Project)) (wire.Project, error) {
	kept, err := m.records.ChangeProject(ctx, id, func(p *records.Project) (*records.Project, error) {
		if p == nil || p.IsRemoved() {
			return nil, fail(invalidParams, "There is no such project.")
		}
		if !admin && p.Owner != user {
			return nil, fail(notPermitted, "Only the project's owner or an admin can change it.")
		}
		next := *p
		update(&next)
		return &next, nil
	})
	if err != nil {
		return wire.Project{}, err
	}
	m.s.projectsChanged(id, false)
	return projectOnWire(kept, nil, true), nil
}

func (m *Methods) removeProject(ctx context.Context, id, user string, admin bool) error {
	p := m.records.Project(id)
	if p == nil {
		return fail(invalidParams, "There is no such project.")
	}
	if !admin && p.Owner != user {
		return fail(notPermitted, "Only the project's owner or an admin can change it.")
	}
	joined, err := m.s.joinedFolders(ctx)
	if err != nil {
		return err
	}
	for _, folders := range joined {
		for _, f := range folders {
			if f.Project == id {
				return fail(notPermitted, "A folder is still in %s. Move its folders to another project first.", p.Name)
			}
		}
	}
	_, err = m.records.ChangeProject(ctx, id, func(p *records.Project) (*records.Project, error) {
		if p == nil || p.IsRemoved() {
			return nil, nil
		}
		yes, now := true, records.Now()
		next := *p
		next.Removed, next.RemovedAt = &yes, &now
		return &next, nil
	})
	if err != nil {
		return err
	}
	m.s.projectsChanged(id, true)
	return nil
}

// A project's sessions on every machine (#3276, specs/3273-project-unit slice 3): a
// session carries the project its folder is in, and the control plane asks each machine
// that has a folder of the project for its sessions in it, now.

const (
	// mostProjectMachines bounds the machines one projects/sessions asks at once, each
	// for at most projectSessionsPatience; the rest are said as not reached.
	mostProjectMachines     = 50
	projectSessionsPatience = 5 * time.Second
	// mostProjectSessions bounds the sessions one machine's answer adds.
	mostProjectSessions = 500
)

// projectSessions is projects/sessions: the project's sessions on each of the caller's
// machines that has a folder of it, newest activity first, each with its machine. Only the
// caller's own machines, for an admin too: a session on another person's machine is theirs
// (FR-038). A machine that is offline, too old to say a session's project, or slower than
// projectSessionsPatience is in unreached.
func (m *Methods) projectSessions(ctx context.Context, request wire.ProjectSessionsRequest, user string, from Caller) (wire.ProjectSessions, error) {
	if !wire.ValidProjectID(request.Project) {
		return wire.ProjectSessions{}, fail(invalidParams, "%q is not a project id.", request.Project)
	}
	joined, err := m.s.joinedFolders(ctx)
	if err != nil {
		return wire.ProjectSessions{}, err
	}
	var hosts []string
	for host, folders := range joined {
		if m.s.ownerOf(host) != user {
			continue
		}
		if slices.ContainsFunc(folders, func(f wire.JoinedFolder) bool { return f.Project == request.Project }) {
			hosts = append(hosts, host)
		}
	}
	slices.Sort(hosts)
	asked := hosts[:min(len(hosts), mostProjectMachines)]
	answers := make([][]wire.Agent, len(asked))
	var wg sync.WaitGroup
	for i, host := range asked {
		wg.Go(func() { answers[i] = m.askProjectSessions(host, request, from) })
	}
	wg.Wait()
	out := wire.ProjectSessions{Sessions: []wire.ProjectSession{}, Unreached: []wire.ProjectMachine{}}
	for i, host := range hosts {
		machine, name := wire.MachineRef(host), host
		if h := m.records.Host(host); h != nil {
			name = h.Name
		}
		if i >= len(answers) || answers[i] == nil {
			out.Unreached = append(out.Unreached, wire.ProjectMachine{Machine: machine, MachineName: name})
			continue
		}
		for j := range answers[i] {
			a := &answers[i][j]
			// A machine from before #3276 does not narrow its list: only what says the project.
			if a.Project != nil && *a.Project == request.Project {
				out.Sessions = append(out.Sessions, wire.ProjectSession{Machine: machine, MachineName: name, Session: *a})
			}
		}
	}
	slices.SortStableFunc(out.Sessions, func(a, b wire.ProjectSession) int {
		if a.Session.LastActivityAt != b.Session.LastActivityAt {
			if a.Session.LastActivityAt > b.Session.LastActivityAt {
				return -1
			}
			return 1
		}
		return strings.Compare(string(a.Session.ID), string(b.Session.ID))
	})
	return out, nil
}

// askProjectSessions is one machine's agents/list of the project's sessions, lean; nil
// when it does not answer, or not with a list.
func (m *Methods) askProjectSessions(host string, request wire.ProjectSessionsRequest, from Caller) []wire.Agent {
	list := wire.ListRequest{Lean: true, IncludeArchived: deref(request.IncludeArchived), Project: &request.Project,
		Limit: new(int64(mostProjectSessions))}
	answer := m.router.DeliverKept(wire.CallAgentsList.Name, list, from.Client, from.Kind, host, projectSessionsPatience)
	if answer == nil || len(answer.Error) > 0 {
		return nil
	}
	agents := []wire.Agent{}
	if json.Unmarshal(answer.Result, &agents) != nil {
		return nil
	}
	return agents
}

// projectsChanged tells this copy's clients and machines, and every other copy, that
// projects changed.
func (s *Service) projectsChanged(id string, removed bool) {
	s.tellProjectsChanged(id, removed)
	s.announce("projectsChanged", id, "")
}

func (s *Service) tellProjectsChanged(id string, removed bool) {
	change := wire.ProjectsChanged{}
	if id != "" {
		change.ID = &id
	}
	if removed {
		change.Removed = &removed
	}
	s.router.BroadcastControl(wire.NotifyControlProjectsChanged.Name, change)
	s.toldProjects.soon(s.tellMachinesProjects)
}

// The project's slots (#2669, specs/2317-projects User Story 4): Tasks, Code review and
// CI, one per slot, set by the project's owner or an admin, for every folder in the
// project. A machine gets them in projects/joined's answer, and again (machine/projects) when
// a project changes; a slot the project does not set is each folder's own.

// projectSlots is the slots a project may set, in the page's order.
var projectSlots = []wire.ConnectorSlotKind{wire.ConnectorSlotKindTasks, wire.ConnectorSlotKindCodeReview, wire.ConnectorSlotKindCi}

const mostSlotText = 200

// machineProjects is the projects that folders name, with their slots.
func (s *Service) machineProjects(host string, folders []wire.JoinedFolder) wire.MachineProjects {
	out := wire.MachineProjects{Projects: []wire.ProjectTools{}}
	seen := map[string]bool{}
	for _, f := range folders {
		if seen[f.Project] {
			continue
		}
		seen[f.Project] = true
		if p := s.records.Project(f.Project); p != nil {
			slots := p.Slots
			if slots == nil {
				slots = []wire.ProjectSlot{}
			}
			tools := wire.ProjectTools{ID: p.ID, Name: p.Name, Slots: slots}
			if owner := s.ownerOf(host); owner != "" && !s.suspended(owner) && p.Owner == owner {
				tools.Connectors = machineConnectors(p)
			}
			if len(p.Boards) > 0 {
				tools.Boards = p.Boards
			}
			out.Projects = append(out.Projects, tools)
		}
	}
	return out
}

// toldProjects is what each machine here was last sent of its folders' projects, by a
// hash (#2735), so a change tells only the machines whose projects it changed. One send to
// the machines runs at a time; a change while it runs makes one more.
type toldProjects struct {
	mu      sync.Mutex
	last    map[string][sha256.Size]byte
	running bool
	again   bool
}

func projectsSum(m wire.MachineProjects) [sha256.Size]byte {
	b, _ := json.Marshal(m)
	return sha256.Sum256(b)
}

// note is what a machine has now: projects/joined's answer, or a send it took.
func (t *toldProjects) note(host string, m wire.MachineProjects) {
	sum := projectsSum(m)
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.last == nil {
		t.last = map[string][sha256.Size]byte{}
	}
	t.last[host] = sum
}

// same says the machine has m already.
func (t *toldProjects) same(host string, m wire.MachineProjects) bool {
	sum := projectsSum(m)
	t.mu.Lock()
	defer t.mu.Unlock()
	last, ok := t.last[host]
	return ok && last == sum
}

// keepOnly forgets each machine not in hosts: one whose uplink went is told again.
func (t *toldProjects) keepOnly(hosts []string) {
	here := make(map[string]bool, len(hosts))
	for _, host := range hosts {
		here[host] = true
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	for host := range t.last {
		if !here[host] {
			delete(t.last, host)
		}
	}
}

func (t *toldProjects) forget(host string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.last, host)
}

// soon runs send, now if none is running, else once more when it ends.
func (t *toldProjects) soon(send func()) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.running {
		t.again = true
		return
	}
	t.running = true
	safe.Go("machine/projects", func() {
		defer func() {
			t.mu.Lock()
			t.running = false
			t.mu.Unlock()
		}()
		for {
			send()
			t.mu.Lock()
			again := t.again
			t.again = false
			t.mu.Unlock()
			if !again {
				return
			}
		}
	})
}

// tellMachinesProjects sends each machine on this copy its folders' projects, when they
// are not what it was last sent. No lock is held while it sends.
func (s *Service) tellMachinesProjects() {
	held := s.router.HostsHeldHere()
	s.toldProjects.keepOnly(held)
	if len(held) == 0 {
		return
	}
	joined, err := s.joinedFolders(context.Background())
	if err != nil {
		s.log("projects could not be sent to the machines: " + err.Error())
		return
	}
	for _, host := range held {
		folders, ok := joined[host]
		if !ok {
			continue
		}
		projects := s.machineProjects(host, folders)
		if s.toldProjects.same(host, projects) {
			continue
		}
		if s.router.Tell(host, wire.NotifyMachineProjects.Name, projects) {
			s.toldProjects.note(host, projects)
		} else {
			s.toldProjects.forget(host)
		}
	}
}

// cleanProjectSlot is value as the project keeps it, or why it is not taken.
func cleanProjectSlot(slot wire.ConnectorSlotKind, value *wire.ProjectSlot) (*wire.ProjectSlot, error) {
	if !slices.Contains(projectSlots, slot) {
		return nil, fail(invalidParams, "A project sets only Tasks, Code review and CI.")
	}
	if value == nil {
		return nil, nil
	}
	if value.Slot != "" && value.Slot != slot {
		return nil, fail(invalidParams, "The value is for another slot.")
	}
	if value.Skipped != nil && *value.Skipped {
		yes := true
		return &wire.ProjectSlot{Slot: slot, Skipped: &yes}, nil
	}
	forge := wire.ConnectionProviderGithub
	if value.Forge != nil {
		forge = *value.Forge
	}
	if forge != wire.ConnectionProviderGithub && forge != wire.ConnectionProviderGitlab && forge != wire.ConnectionProviderForgejo &&
		forge != wire.ConnectionProviderBitbucket {
		return nil, fail(invalidParams, "A project's slot is on GitHub, GitLab, Forgejo or Bitbucket.")
	}
	repo := strings.Trim(strings.TrimSpace(deref(value.Repository)), "/")
	site := strings.ToLower(strings.TrimSpace(deref(value.Site)))
	if site == "" {
		site = map[wire.ConnectionProvider]string{wire.ConnectionProviderGithub: "github.com", wire.ConnectionProviderGitlab: "gitlab.com",
			wire.ConnectionProviderForgejo: "codeberg.org"}[forge]
	}
	if forge == wire.ConnectionProviderGithub {
		site = "github.com"
	}
	if forge == wire.ConnectionProviderBitbucket {
		// Bitbucket Cloud only (#3785).
		site = "bitbucket.org"
	}
	parts := strings.Split(repo, "/")
	if len(parts) < 2 || (forge != wire.ConnectionProviderGitlab && len(parts) != 2) || slices.Contains(parts, "") ||
		utf8.RuneCountInString(repo) > mostSlotText || strings.ContainsAny(repo, " \t\n?#") {
		return nil, fail(invalidParams, "Give the repository as owner/name, or a GitLab group/project.")
	}
	if utf8.RuneCountInString(site) > mostSlotText || strings.ContainsAny(site, "/ \t\n?#@") {
		return nil, fail(invalidParams, "Give the site as a host name, such as gitlab.com.")
	}
	return &wire.ProjectSlot{Slot: slot, Forge: &forge, Repository: &repo, Site: &site}, nil
}

// setProjectSlot is projects/setSlot: only the owner or an admin.
func (m *Methods) setProjectSlot(ctx context.Context, request wire.ProjectSlotSet, user string, admin bool) (wire.Project, error) {
	value, err := cleanProjectSlot(request.Slot, request.Value)
	if err != nil {
		return wire.Project{}, err
	}
	kept, err := m.records.ChangeProject(ctx, request.ID, func(p *records.Project) (*records.Project, error) {
		if p == nil || p.IsRemoved() {
			return nil, fail(invalidParams, "There is no such project.")
		}
		if !admin && p.Owner != user {
			return nil, fail(notPermitted, "Only the project's owner or an admin can change it.")
		}
		next := *p
		next.Slots = nil
		for _, slot := range projectSlots {
			if slot == request.Slot {
				if value != nil {
					next.Slots = append(next.Slots, *value)
				}
				continue
			}
			for _, had := range p.Slots {
				if had.Slot == slot {
					next.Slots = append(next.Slots, had)
				}
			}
		}
		return &next, nil
	})
	if err != nil {
		return wire.Project{}, err
	}
	m.s.projectsChanged(request.ID, false)
	return projectOnWire(kept, nil, true), nil
}
