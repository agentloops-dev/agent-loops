package agentsd

import (
	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// The project of a project-scoped notification (#8956): BroadcastIn sends it only to the
// connections that watch that project. When the project is not known ("": the record is
// gone, the folder is in no project), it goes to every connection, as a notification that
// reaches one connection too many costs a frame, and one that reaches one too few leaves a
// window wrong.

// projectOfAgent is the project of the folder the agent works in, or "".
func (d *Daemon) projectOfAgent(id wire.UUID) string {
	a := d.Store.Agent(id)
	if a == nil {
		return ""
	}
	return projectOfFolder(folderPath(a))
}

// projectOfFolderURL is projectOfFolder for a folder named by its URL.
func projectOfFolderURL(u wire.URL) string {
	if u == "" {
		return ""
	}
	return projectOfFolder(store.FolderPath(u))
}

// tellRequestChanged is requests/changed for the project of the request's folder; a
// request with no folder (a secret's, a terminal's) goes to every connection.
func tellRequestChanged(d *Daemon, r *wire.Request) {
	BroadcastIn(d, projectOfFolderURL(wire.URL(r.Folder)), wire.NotifyRequestsChanged, wire.RequestUpdate{Request: *r})
}

// tellFolderChanged is folder/changed for the folder's project. A folder in no project,
// one with a problem, and one whose project is not the one this host last told go to
// every connection: the windows of the project it left must hear that it left.
func tellFolderChanged(d *Daemon, s *wire.FolderSummary) {
	project := ""
	if s.Project != nil && s.ProjectProblem == nil {
		project = *s.Project
	}
	if was, ok := d.folderToldProject.Swap(s.Folder.Folder, project); ok && was.(string) != project {
		project = ""
	}
	BroadcastIn(d, project, wire.NotifyFolderChanged, *s)
}
