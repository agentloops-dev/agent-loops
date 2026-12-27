package agentsd

import (
	"context"
	"encoding/json"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/gitremote"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// A folder's project (#2317, specs/2317-projects): the id that .agents/folder.json names
// ("project"). This machine makes one for a folder with none, so each folder is in a
// project of its own name until the person picks another, and tells the control plane
// which folder names which (projects/joined), which adopts an id it does not know.

const folderConfig = ".agents/folder.json"

type projectBook struct {
	// joinedSending keeps one projects/joined at a time; joinedQueued says one is on its
	// way, so a burst of changes sends once.
	joinedSending sync.Mutex
	joinedQueued  atomic.Bool
}

// projectIn is the project id the file names, or why the folder is in no project.
func projectIn(m map[string]any, readErr error) (id, problem string) {
	if readErr != nil {
		return "", "The folder is in no project: " + readErr.Error()
	}
	v, ok := m["project"]
	if !ok {
		return "", ""
	}
	if s, ok := v.(string); ok && wire.ValidProjectID(s) {
		return s, ""
	}
	return "", ".agents/folder.json names a project id that is not valid. Pick a project to write a good one."
}

// projectOfFolder is the project id the folder's .agents/folder.json names now, or "" for
// a folder in no project. It reads the folder → project index (#8955), which reads the
// file again only when it changed.
func projectOfFolder(folder string) string {
	return folderProjects.of(folder)
}

// folderProjects is this process's folder → project index (#8955): the project lists
// (agents/list, client/catchUp, folders/list…) ask it for each folder on each call, so it
// keeps the id each folder.json named, with what the file looked like then. A lookup costs
// two stats, not a read and a parse. A file clock can be coarse (a few ms on Linux), so a
// second write in one tick keeps the stamp: as git's "racily clean" rule, an entry whose
// file changed less than racyFolderConfig before it was read is not trusted, and a write
// through setFolderConfig and a change the folder watch sees forget the folder.
var folderProjects = &folderProjectIndex{m: map[string]folderProjectEntry{}}

type folderProjectIndex struct {
	mu sync.Mutex
	// m has one entry per folder looked up: the folders and agent folders this host
	// knows, so it is as large as those.
	m map[string]folderProjectEntry
}

type folderProjectEntry struct {
	id    string
	stamp folderConfigStamp
	// racy says the file changed so near the read that another write may keep its stamp.
	racy bool
}

const racyFolderConfig = 2 * time.Second

// folderConfigStamp is what .agents and .agents/folder.json look like on disk: a change to
// either (a new file, a write, .agents made a link) gives another stamp.
type folderConfigStamp struct {
	agentsMode fs.FileMode
	agentsOK   bool
	fileOK     bool
	size       int64
	mod        time.Time
}

func stampFolderConfig(folder string) folderConfigStamp {
	var s folderConfigStamp
	if fi, err := os.Lstat(filepath.Join(folder, ".agents")); err == nil { //nolint:gosec // G703: a folder this host lists; only asks what .agents is
		s.agentsOK, s.agentsMode = true, fi.Mode()
	}
	if fi, err := os.Stat(folderConfigPath(folder)); err == nil {
		s.fileOK, s.size, s.mod = true, fi.Size(), fi.ModTime()
	}
	return s
}

// of is projectOfFolder through the index.
func (x *folderProjectIndex) of(folder string) string {
	stamp := stampFolderConfig(folder)
	x.mu.Lock()
	e, ok := x.m[folder]
	x.mu.Unlock()
	if ok && !e.racy && e.stamp == stamp {
		return e.id
	}
	readAt := time.Now()
	m, err := readFolderConfig(folder)
	id, _ := projectIn(m, err)
	x.mu.Lock()
	x.m[folder] = folderProjectEntry{id: id, stamp: stamp, racy: stamp.mod.After(readAt.Add(-racyFolderConfig))}
	x.mu.Unlock()
	return id
}

// forget drops the folder's entry, so the next lookup reads folder.json again.
func (x *folderProjectIndex) forget(folder string) {
	x.mu.Lock()
	delete(x.m, folder)
	x.mu.Unlock()
}

// projectAsked is the project a request names (#8955), or "" when it names none: an old
// client sends none, and gets every project's records, as before.
func projectAsked(p *string) string {
	if p == nil {
		return ""
	}
	return strings.TrimSpace(*p)
}

// projectFolders is the folders on this host whose folder.json names project: the added
// folders and those some session is in.
func (d *Daemon) projectFolders(project string) map[string]bool {
	out := map[string]bool{}
	seen := map[string]bool{}
	check := func(f string) {
		if seen[f] {
			return
		}
		seen[f] = true
		if projectOfFolder(f) == project {
			out[f] = true
		}
	}
	for _, p := range d.Store.Folders() {
		check(store.FolderPath(p.Folder))
	}
	for _, f := range d.Store.AgentFolders() {
		check(f)
	}
	return out
}

// inProject says the session's folder is in project; "" keeps every session.
func (d *Daemon) inProject(project string, agentID wire.UUID) bool {
	if project == "" {
		return true
	}
	a := d.Store.Agent(agentID)
	return a != nil && projectOfFolder(folderPath(a)) == project
}

// projectsOfFolders is projectOfFolder for many agents, each folder read once (#3276).
type projectsOfFolders map[string]string

func (p projectsOfFolders) of(a *wire.Agent) string {
	folder := folderPath(a)
	id, ok := p[folder]
	if !ok {
		id = projectOfFolder(folder)
		p[folder] = id
	}
	return id
}

// withProject is the agent with the project its folder is in now (#3276): a session
// carries its project, so a list from many machines can be grouped by it.
func withProject(a wire.Agent, id string) wire.Agent { //nolint:gocritic // hugeParam: the body changes its own copy
	a.Project = nil
	if id != "" {
		a.Project = &id
	}
	return a
}

// controlMachine is this machine's id on the control plane it joined, or "" with none.
func (d *Daemon) controlMachine() string {
	d.machineMemberMu.Lock()
	defer d.machineMemberMu.Unlock()
	if d.machineMember == nil {
		return ""
	}
	return d.machineMember.Host
}

// ensureProject writes a new project id into a folder that names none (FR-008). It leaves
// alone a folder that is not there, an .agents that is a link, a file that is not an
// object, one that names any project, and one with a change waiting for Keep or Undo.
func (d *Daemon) ensureProject(folder string) bool {
	if !isDir(folder) || !ownFolders(folder, ".agents") {
		return false
	}
	m, err := readFolderConfig(folder)
	if err != nil {
		return false
	}
	if _, named := m["project"]; named {
		return false
	}
	if !d.settled(folder, folderConfig) {
		return false
	}
	if err := setFolderConfig(folder, "project", wire.NewProjectID()); err != nil {
		log.Printf("project: %s: %v", folder, err)
		return false
	}
	d.approveWrite(folder, folderConfig)
	return true
}

// putInProject writes the project picked when the folder was added (#2671), in place of any
// it names. It leaves alone the folders ensureProject leaves alone, except one that names a
// project: the pick replaces that id.
func (d *Daemon) putInProject(folder, id string) bool {
	if !isDir(folder) || !ownFolders(folder, ".agents") {
		return false
	}
	if _, err := readFolderConfig(folder); err != nil {
		return false
	}
	if !d.settled(folder, folderConfig) {
		return false
	}
	if err := setFolderConfig(folder, "project", id); err != nil {
		log.Printf("project: %s: %v", folder, err)
		return false
	}
	d.approveWrite(folder, folderConfig)
	return true
}

// StartProjects gives each folder with none a project id, at start-up, and then says
// them to the control plane.
func (d *Daemon) StartProjects() {
	d.goJob("folder projects", func() {
		for _, p := range d.Store.Folders() {
			folder := store.FolderPath(p.Folder)
			if d.ensureProject(folder) {
				// A folder gone since Folders has nothing to say.
				_, _ = d.sendFolder(folder)
			}
		}
		d.sendJoinedSoon()
	})
}

// joined is projects/joined: every folder this machine has, archived ones too, that names
// a valid project id.
func (d *Daemon) joined() wire.ProjectsJoined {
	out := wire.ProjectsJoined{Folders: []wire.JoinedFolder{}}
	withRepository := d.controlHas(wire.CapProjectsRepository1)
	for _, p := range d.Store.Folders() {
		folder := store.FolderPath(p.Folder)
		if !isDir(folder) {
			continue
		}
		m, err := readFolderConfig(folder)
		if id, _ := projectIn(m, err); id != "" {
			joined := wire.JoinedFolder{Folder: p.Folder, Name: filepath.Base(folder), Project: id}
			if withRepository {
				joined.Origin, joined.Branch = joinedRepository(folder)
			}
			out.Folders = append(out.Folders, joined)
		}
	}
	return out
}

// joinedRepository reads only local git facts. Remove the user from SSH addresses too.
func joinedRepository(folder string) (origin, branch *string) {
	address, err := git(folder, "remote", "get-url", "origin")
	if err != nil {
		return nil, nil
	}
	address = withoutCredential(address)
	scheme, rest, isURL := strings.Cut(address, "://")
	if !isURL {
		rest = address
	}
	host, path, found := strings.Cut(rest, "/")
	if !isURL {
		host, path, found = strings.Cut(rest, ":")
	}
	if at := strings.LastIndexByte(host, '@'); at >= 0 && found {
		host = host[at+1:]
		if isURL {
			address = scheme + "://" + host + "/" + path
		} else {
			address = host + ":" + path
		}
	}
	if len(address) > 2048 || !gitremote.ValidCloneURL(address) {
		return nil, nil
	}

	ref, err := git(folder, "symbolic-ref", "-q", "refs/remotes/origin/HEAD")
	name, found := strings.CutPrefix(ref, "refs/remotes/origin/")
	if err != nil || !found || name == "" {
		name, _ = git(folder, "symbolic-ref", "-q", "--short", "HEAD")
	}
	if name != "" && len(name) <= 255 {
		branch = &name
	}
	return &address, branch
}

// sendJoinedSoon sends projects/joined once for a burst of folder changes.
func (d *Daemon) sendJoinedSoon() {
	if d.askControl.Load() == nil || d.joinedQueued.Swap(true) {
		return
	}
	d.goJob("projects/joined", d.sendJoined)
}

// sendJoined tells the control plane, if this machine has one, which folder names which
// project. A failed send is tried again when it next connects or a folder changes.
func (d *Daemon) sendJoined() {
	d.joinedSending.Lock()
	defer d.joinedSending.Unlock()
	d.joinedQueued.Store(false)
	ask := d.askControl.Load()
	if ask == nil {
		return
	}
	joined := d.joined()
	ctx, cancel := context.WithTimeout(d.ctx, reportPatience)
	defer cancel()
	answer, err := (*ask)(ctx, wire.CallProjectsJoined.Name, joined)
	if err != nil {
		log.Printf("projects/joined: not sent, tried again on the next change: %v", err)
		return
	}
	// The answer is the folders' projects' slots (#2669); a control plane from before them
	// answers {}, which says nothing.
	var projects wire.MachineProjects
	if json.Unmarshal(answer, &projects) == nil && projects.Projects != nil {
		d.heardProjects(projects)
	}
}

// setProject is folders/setProject: the folder joins the project (FR-010).
func (d *Daemon) setProject(r wire.SetFolderProjectRequest) (wire.FolderSummary, error) {
	folder := store.FolderPath(r.Folder)
	if _, ok := d.summaryFor(folder); !ok {
		return wire.FolderSummary{}, noSuchFolder(folder + " is not a folder.")
	}
	if !wire.ValidProjectID(r.Project) {
		return wire.FolderSummary{}, Invalid("%q is not a project id.", r.Project)
	}
	if !isDir(folder) {
		return wire.FolderSummary{}, noSuchFolder(folder + " is not there, so its settings cannot be written.")
	}
	if !d.settled(folder, folderConfig) {
		return wire.FolderSummary{}, guardedRefusal(folderConfig, "The project was not changed: ")
	}
	defer d.approveWrite(folder, folderConfig)
	if err := setFolderConfig(folder, "project", r.Project); err != nil {
		return wire.FolderSummary{}, configWriteError(err)
	}
	// Its sessions carry the project they are in now (#3276).
	for _, a := range d.agentsOf(folder) { //nolint:gocritic // rangeValCopy: the body passes the address of its own copy
		d.tellChanged(a, &a)
	}
	return d.sendFolder(folder)
}

// pendingPermissionsOf is pendingPermissions of project's sessions; "" is every one.
func (d *Daemon) pendingPermissionsOf(project string) []wire.PermissionRequest {
	out := []wire.PermissionRequest{}
	list := d.pendingPermissions()
	for i := range list {
		p := &list[i]
		if d.inProject(project, p.AgentID) {
			out = append(out, *p)
		}
	}
	return out
}

// pendingElicitationsOf is pendingElicitations of project's sessions; "" is every one.
func (d *Daemon) pendingElicitationsOf(project string) []wire.ElicitationRequest {
	out := []wire.ElicitationRequest{}
	for _, e := range d.pendingElicitations() {
		if d.inProject(project, e.AgentID) {
			out = append(out, e)
		}
	}
	return out
}

// attentionPendingOf is attentionPending of project's folders; "" is every one.
func (d *Daemon) attentionPendingOf(project string) wire.AttentionPending {
	all := d.attentionPending()
	if project == "" {
		return all
	}
	out := wire.AttentionPending{Needs: []wire.Need{}, Deliveries: []wire.AttentionDelivery{}}
	kept := map[wire.NeedID]bool{}
	for i := range all.Needs {
		n := &all.Needs[i]
		if projectOfFolder(store.FolderPath(n.Folder)) == project {
			out.Needs = append(out.Needs, *n)
			kept[n.ID] = true
		}
	}
	for _, dv := range all.Deliveries {
		if kept[dv.NeedID] {
			out.Deliveries = append(out.Deliveries, dv)
		}
	}
	return out
}
