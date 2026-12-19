package agentsd

import (
	"encoding/json"
	"log"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/diskjson"
	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Which projects used each secret (#9290): Status ▸ Secrets says "Used by shop and ops". A read
// by a session whose folder is in a project adds that project to the secret's list, the first
// first, in secret-projects.json. Only project ids: never a value, a hint or a session. The list goes
// to the control plane with held (MachineSecretHeld.usedIn) and on this machine's own secrets
// (LocalSecret.usedIn). A secret this machine no longer holds goes from the file at the next
// save; one that secret-ops.json drops as one of its oldest keeps its list (#9495).

// secretProjectsMost is how many projects one secret keeps: a later one is not added.
const secretProjectsMost = 20

// secretProjectMost is the longest project id: wire.ValidProjectID's.
const secretProjectMost = 64

func (d *Daemon) secretProjectsPath() string {
	if d.Store == nil {
		return ""
	}
	return filepath.Join(d.Store.Loc.Root, "secret-projects.json")
}

// secretProjectsLocked is the record, read from disk the first time. The caller holds
// d.secretOps.mu.
func (d *Daemon) secretProjectsLocked() map[string][]string {
	b := &d.secretOps
	if !b.projectsLoaded {
		b.projectsLoaded = true
		if path := d.secretProjectsPath(); path != "" {
			if raw, err := os.ReadFile(path); err == nil && diskjson.Unmarshal(raw, &b.projects) != nil {
				log.Printf("secret-projects.json: unreadable, starting afresh")
				b.projects = nil
			}
		}
	}
	if b.projects == nil {
		b.projects = map[string][]string{}
	}
	return b.projects
}

// noteSecretProjectLocked adds project to the secret's list, and says whether the list changed.
// The caller holds d.secretOps.mu.
func (d *Daemon) noteSecretProjectLocked(name, project string) bool {
	if project == "" || len(project) > secretProjectMost {
		return false
	}
	projects := d.secretProjectsLocked()
	had := projects[name]
	if slices.Contains(had, project) || len(had) >= secretProjectsMost {
		return false
	}
	projects[name] = append(had, project)
	d.saveSecretProjectsLocked()
	return true
}

// forgetSecretProjectsLocked drops a removed secret's list.
func (d *Daemon) forgetSecretProjectsLocked(name string) {
	projects := d.secretProjectsLocked()
	if _, ok := projects[name]; ok {
		delete(projects, name)
		d.saveSecretProjectsLocked()
	}
}

// saveSecretProjectsLocked writes the record, bounded to the secrets this machine holds
// (#9495): a secret that secret-ops.json lets go of as one of its oldest keeps its list while
// it is held. More than secretOpsMost lists keep those with a last operation first.
func (d *Daemon) saveSecretProjectsLocked() {
	path := d.secretProjectsPath()
	if path == "" {
		return
	}
	projects := d.secretOps.projects
	held := d.heldSecretNames()
	maps.DeleteFunc(projects, func(n string, _ []string) bool { return !held[n] })
	if over := len(projects) - secretOpsMost; over > 0 {
		last := d.secretOpsLocked()
		for _, n := range slices.Sorted(maps.Keys(projects)) {
			if over == 0 {
				break
			}
			if _, ok := last[n]; !ok {
				delete(projects, n)
				over--
			}
		}
	}
	raw, err := json.Marshal(projects)
	if err == nil {
		// store-bounds: kind=key-value; count=500; size=4KiB a secret; age=until-deleted; applied=on write (only the secrets this machine holds, those with a last operation first, 20 projects each) (#9290, #9495)
		err = store.WriteAtomically(path, raw, 0o600)
	}
	if err != nil {
		log.Printf("secret-projects.json: could not save: %v", err)
	}
}

// secretUsedIn is the projects whose sessions read the secret here, or nil.
func (d *Daemon) secretUsedIn(name string) []string {
	d.secretOps.mu.Lock()
	defer d.secretOps.mu.Unlock()
	if used := d.secretProjectsLocked()[name]; len(used) > 0 {
		return slices.Clone(used)
	}
	return nil
}

// secretReadProject is the project of the session that read a secret, or "".
func (d *Daemon) secretReadProject(op *wire.SecretOperation) string {
	if op.What != wire.SecretOperationWhatRead || op.Agent == nil || d.Store == nil {
		return ""
	}
	return d.projectOfAgent(*op.Agent)
}
