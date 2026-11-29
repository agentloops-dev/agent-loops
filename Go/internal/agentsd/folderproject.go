package agentsd

import (
	"context"
	"encoding/json"
	"log"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"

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
// a folder in no project.
func projectOfFolder(folder string) string {
	m, err := readFolderConfig(folder)
	id, _ := projectIn(m, err)
	return id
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
func withProject(a wire.Agent, id string) wire.Agent {
	a.Project = nil
	if id != "" {
		a.Project = &id
	}
	return a
}

// controlMachine is this machine's id on the control plane it joined, or "" with none.
func (d *Daemon) controlMachine() string {
	d.machinePinMu.Lock()
	defer d.machinePinMu.Unlock()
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
	for _, a := range d.agentsOf(folder) {
		d.tellChanged(a, &a)
	}
	return d.sendFolder(folder)
}
