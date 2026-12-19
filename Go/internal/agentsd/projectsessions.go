package agentsd

import (
	"context"
	"encoding/json"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// A method that names a session (spike #8953's group 3) is checked against the project the
// call is made in (#8958, epic #8952): a call that names a project reaches only the sessions
// of that project's folders, and one for another project's session is refused with
// notInProject. A call that names no project (an old client) is not checked, as before.

// sessionKind is how a method names its session, and so how its folder is found.
type sessionKind int

const (
	sessionAgentID       sessionKind = iota // agentID
	sessionAgentOrFolder                    // agentID, else folder: env/resolve
	sessionField                            // session
	sessionStarter                          // starter: the session here that started one elsewhere
	sessionCwd                              // cwd: the folder a new session starts in
	sessionPermission                       // permissionID: a session's waiting question
	sessionElicitation                      // requestID: a session's waiting form
)

// sessionMethods are the methods that name a session, and what names it. Not here:
// agents/discardDraft names a draft that has no folder yet, and artifacts/agent is the
// control plane's.
var sessionMethods = map[string]sessionKind{
	wire.CallAgentsAnswerSandbox.Name:        sessionAgentID,
	wire.CallAgentsArchive.Name:              sessionAgentID,
	wire.CallAgentsBranchFrom.Name:           sessionAgentID,
	wire.CallAgentsCancelContinue.Name:       sessionAgentID,
	wire.CallAgentsCharge.Name:               sessionAgentID,
	wire.CallAgentsContinueInFolder.Name:     sessionAgentID,
	wire.CallAgentsContinueInNew.Name:        sessionAgentID,
	wire.CallAgentsContinueInNewSession.Name: sessionAgentID,
	wire.CallAgentsContinueOnAccount.Name:    sessionAgentID,
	wire.CallAgentsContinueWhenBack.Name:     sessionAgentID,
	wire.CallAgentsDelete.Name:               sessionAgentID,
	wire.CallAgentsEditQueued.Name:           sessionAgentID,
	wire.CallAgentsEndedElsewhere.Name:       sessionStarter,
	wire.CallAgentsFind.Name:                 sessionAgentID,
	wire.CallAgentsFork.Name:                 sessionAgentID,
	wire.CallAgentsMove.Name:                 sessionAgentID,
	wire.CallAgentsMoveResolve.Name:          sessionAgentID,
	wire.CallAgentsMoveToMachine.Name:        sessionAgentID,
	wire.CallAgentsPrewarm.Name:              sessionAgentID,
	wire.CallAgentsPrompt.Name:               sessionAgentID,
	wire.CallAgentsRecreateWorktree.Name:     sessionAgentID,
	wire.CallAgentsRename.Name:               sessionAgentID,
	wire.CallAgentsSendNow.Name:              sessionAgentID,
	wire.CallAgentsSetCeiling.Name:           sessionAgentID,
	wire.CallAgentsSetClientPermission.Name:  sessionAgentID,
	wire.CallAgentsSetLabels.Name:            sessionAgentID,
	wire.CallAgentsSetLevels.Name:            sessionAgentID,
	wire.CallAgentsSetMuted.Name:             sessionAgentID,
	wire.CallAgentsSetOption.Name:            sessionAgentID,
	wire.CallAgentsSetParent.Name:            sessionAgentID,
	wire.CallAgentsSetPriority.Name:          sessionAgentID,
	wire.CallAgentsSetRefs.Name:              sessionAgentID,
	wire.CallAgentsSetSandbox.Name:           sessionAgentID,
	wire.CallAgentsSetUnread.Name:            sessionAgentID,
	wire.CallAgentsStart.Name:                sessionCwd,
	wire.CallAgentsStartNow.Name:             sessionAgentID,
	wire.CallAgentsStop.Name:                 sessionAgentID,
	wire.CallAgentsStopBackground.Name:       sessionAgentID,
	wire.CallAgentsSummarise.Name:            sessionAgentID,
	wire.CallAgentsTouchedPaths.Name:         sessionAgentID,
	wire.CallAgentsTranscript.Name:           sessionAgentID,
	wire.CallAgentsTurns.Name:                sessionAgentID,
	wire.CallAgentsUnarchive.Name:            sessionAgentID,
	wire.CallAgentsUnqueue.Name:              sessionAgentID,
	wire.CallArtifactWrite.Name:              sessionAgentID,
	wire.CallChangesFile.Name:                sessionAgentID,
	wire.CallChangesList.Name:                sessionAgentID,
	wire.CallChangesUndoTurn.Name:            sessionAgentID,
	wire.CallDesktopControlResume.Name:       sessionAgentID,
	wire.CallDesktopControlTakeOver.Name:     sessionAgentID,
	wire.CallElicitationsAnswer.Name:         sessionElicitation,
	wire.CallEnvResolve.Name:                 sessionAgentOrFolder,
	wire.CallEventsCancelWait.Name:           sessionAgentID,
	wire.CallFilesComplete.Name:              sessionAgentID,
	wire.CallFilesDiagnostics.Name:           sessionAgentID,
	wire.CallFilesList.Name:                  sessionAgentID,
	wire.CallFilesMention.Name:               sessionAgentID,
	wire.CallFilesRead.Name:                  sessionAgentID,
	wire.CallFilesUnwatch.Name:               sessionAgentID,
	wire.CallFilesWatch.Name:                 sessionAgentID,
	wire.CallFilesWrite.Name:                 sessionAgentID,
	wire.CallGitTrailers.Name:                sessionField,
	wire.CallPermissionsAnswer.Name:          sessionPermission,
	wire.CallPinsPinSession.Name:             sessionAgentID,
	wire.CallPinsUnpinSession.Name:           sessionAgentID,
	wire.CallRuntimesAssessment.Name:         sessionAgentID,
	wire.CallSecretsSessionRemove.Name:       sessionAgentID,
	wire.CallSecretsSessionSet.Name:          sessionAgentID,
	wire.CallShellAttach.Name:                sessionAgentID,
	wire.CallShellClose.Name:                 sessionAgentID,
	wire.CallShellDetach.Name:                sessionAgentID,
	wire.CallShellInput.Name:                 sessionAgentID,
	wire.CallShellList.Name:                  sessionAgentID,
	wire.CallShellOpen.Name:                  sessionAgentID,
	wire.CallShellResize.Name:                sessionAgentID,
	wire.CallShellRestart.Name:               sessionAgentID,
	wire.CallShellSignal.Name:                sessionAgentID,
	wire.CallViewsCall.Name:                  sessionAgentID,
	wire.CallViewsContext.Name:               sessionAgentID,
	wire.CallViewsLog.Name:                   sessionAgentID,
	wire.CallViewsRead.Name:                  sessionAgentID,
	wire.CallViewsShow.Name:                  sessionAgentID,
	wire.CallWorkConfirmLead.Name:            sessionField,
}

// sessionAsk is what the methods of sessionMethods say of their session.
type sessionAsk struct {
	Project      *string   `json:"project"`
	AgentID      wire.UUID `json:"agentID"`
	Session      wire.UUID `json:"session"`
	Starter      wire.UUID `json:"starter"`
	Cwd          wire.URL  `json:"cwd"`
	Folder       string    `json:"folder"`
	PermissionID wire.UUID `json:"permissionID"`
	RequestID    wire.UUID `json:"requestID"`
}

// checkSessionsInProject wraps the handler of each method of sessionMethods so that a call
// that names a project is refused notInProject for a session of another project. A call whose
// params do not read, or that names a session that is not here, is left to its handler, which
// says what is wrong.
func (d *Daemon) checkSessionsInProject() {
	for method, kind := range sessionMethods {
		h := d.handlers[method]
		if h == nil {
			continue
		}
		d.handlers[method] = func(ctx context.Context, c *Client, raw json.RawMessage) (any, error) {
			var ask sessionAsk
			if len(raw) > 0 && json.Unmarshal(raw, &ask) == nil {
				if err := d.sessionInProject(kind, &ask); err != nil {
					return nil, err
				}
			}
			return h(ctx, c, raw)
		}
	}
}

// sessionInProject checks that the session a call names is in the project it names.
func (d *Daemon) sessionInProject(kind sessionKind, ask *sessionAsk) error {
	id, err := askedProject(ask.Project)
	if err != nil || id == "" {
		return err
	}
	switch kind {
	case sessionAgentID:
		return d.agentInProject(ask.Project, ask.AgentID)
	case sessionAgentOrFolder:
		if ask.AgentID != "" {
			return d.agentInProject(ask.Project, ask.AgentID)
		}
		if ask.Folder != "" {
			return folderInProject(ask.Project, store.FolderPath(wire.URL(ask.Folder)), "That folder")
		}
	case sessionField:
		return d.agentInProject(ask.Project, ask.Session)
	case sessionStarter:
		return d.agentInProject(ask.Project, ask.Starter)
	case sessionCwd:
		if ask.Cwd != "" {
			return folderInProject(ask.Project, store.FolderPath(ask.Cwd), "That folder")
		}
	case sessionPermission:
		list := d.pendingPermissions()
		for i := range list {
			p := &list[i]
			if p.ID == ask.PermissionID {
				return d.agentInProject(ask.Project, p.AgentID)
			}
		}
	case sessionElicitation:
		for _, e := range d.pendingElicitations() {
			if e.ID == ask.RequestID {
				return d.agentInProject(ask.Project, e.AgentID)
			}
		}
		// A lost form (#4990) is answered from its request record.
		if r := d.request(ask.RequestID); r != nil {
			return folderInProject(ask.Project, store.FolderPath(wire.URL(r.Folder)), "That form")
		}
	}
	return nil
}

// agentInProject checks that the session is of a folder in the project the call names. A
// session that is not here is its handler's to say.
func (d *Daemon) agentInProject(project *string, agentID wire.UUID) error {
	if agentID == "" {
		return nil
	}
	a := d.Store.Agent(agentID)
	if a == nil {
		return nil
	}
	return folderInProject(project, folderPath(a), "That session")
}
