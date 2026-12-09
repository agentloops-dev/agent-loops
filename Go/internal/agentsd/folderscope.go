package agentsd

import (
	"context"
	"encoding/json"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// A method that names a folder (spike #8953's group 2) is checked against the project the call
// is made in (#8957, epic #8952): a call that names a project reaches only a folder of that
// project, and one for another project's folder, or for a folder in no project, is refused with
// notInProject. A call that names no project (an old client) is not checked, as before.

// folderKey is how a method names its folder.
type folderKey int

const (
	folderParam       folderKey = iota // folder
	folderCwd                          // cwd: the folder a session runs in
	folderDestination                  // destination: a folder's layer, or the person's own
)

// folderMethods are the agentsd methods that name a folder, and how. Not here:
// folders/add and folders/setProject, whose project is the one the folder joins, not one it
// must be in; plugins/approve and personas/search, which name no folder of their own; and
// artifacts/document and artifacts/put, which the control plane serves.
var folderMethods = map[string]folderKey{
	wire.CallAgentConfigEditorSave.Name:            folderParam,
	wire.CallAgentsImport.Name:                     folderParam,
	wire.CallAgentsLabelVocabulary.Name:            folderParam,
	wire.CallAgentsMoveIn.Name:                     folderParam,
	wire.CallAgentsOptions.Name:                    folderCwd,
	wire.CallApprovalsAnswer.Name:                  folderParam,
	wire.CallApprovalsRead.Name:                    folderParam,
	wire.CallArtifactsOwned.Name:                   folderParam,
	wire.CallAutoPreview.Name:                      folderCwd,
	wire.CallAutopilotLog.Name:                     folderParam,
	wire.CallAutopilotResume.Name:                  folderParam,
	wire.CallAutopilotSet.Name:                     folderParam,
	wire.CallAutopilotStatus.Name:                  folderParam,
	wire.CallBackupsConfigure.Name:                 folderParam,
	wire.CallConnectorsCodespaces.Name:             folderParam,
	wire.CallConnectorsSetup.Name:                  folderParam,
	wire.CallConnectorsSetupSkip.Name:              folderParam,
	wire.CallDropboxPut.Name:                       folderParam,
	wire.CallEnvWrite.Name:                         folderParam,
	wire.CallFoldersArchive.Name:                   folderParam,
	wire.CallFoldersBringBack.Name:                 folderParam,
	wire.CallFoldersBringBackFrom.Name:             folderParam,
	wire.CallFoldersCancelProjectPendingStart.Name: folderParam,
	wire.CallFoldersConfigureProjectAdmission.Name: folderParam,
	wire.CallFoldersDelete.Name:                    folderParam,
	wire.CallFoldersKeepGuardedChange.Name:         folderParam,
	wire.CallFoldersNotCommitted.Name:              folderParam,
	wire.CallFoldersProjectAdmission.Name:          folderParam,
	wire.CallFoldersProjectPendingStarts.Name:      folderParam,
	wire.CallFoldersReadGuardedChange.Name:         folderParam,
	wire.CallFoldersReceive.Name:                   folderParam,
	wire.CallFoldersReceiveSeed.Name:               folderParam,
	wire.CallFoldersReceiveState.Name:              folderParam,
	wire.CallFoldersSendFacts.Name:                 folderParam,
	wire.CallFoldersSendPack.Name:                  folderParam,
	wire.CallFoldersSetDiskSpace.Name:              folderParam,
	wire.CallFoldersSetHelperLimits.Name:           folderParam,
	wire.CallFoldersSetPRCostComment.Name:          folderParam,
	wire.CallFoldersSetPinned.Name:                 folderParam,
	wire.CallFoldersSetWorkingHours.Name:           folderParam,
	wire.CallFoldersUnarchive.Name:                 folderParam,
	wire.CallFoldersUndoGuardedChange.Name:         folderParam,
	wire.CallForgeNext.Name:                        folderParam,
	wire.CallMCPAdd.Name:                           folderDestination,
	wire.CallMCPAddByHand.Name:                     folderDestination,
	wire.CallMCPApprove.Name:                       folderDestination,
	wire.CallMCPForgetViews.Name:                   folderDestination,
	wire.CallMCPList.Name:                          folderDestination,
	wire.CallMCPPreview.Name:                       folderDestination,
	wire.CallMCPRemove.Name:                        folderDestination,
	wire.CallMCPSetToolLevel.Name:                  folderDestination,
	wire.CallMCPTools.Name:                         folderDestination,
	wire.CallMCPVerify.Name:                        folderDestination,
	wire.CallMeetingsStart.Name:                    folderParam,
	wire.CallMessagesRead.Name:                     folderParam,
	wire.CallMessagesReply.Name:                    folderParam,
	wire.CallOptionsRemembered.Name:                folderCwd,
	wire.CallPersonasAdd.Name:                      folderDestination,
	wire.CallPersonasCheckUpdates.Name:             folderDestination,
	wire.CallPersonasList.Name:                     folderParam,
	wire.CallPersonasManaged.Name:                  folderDestination,
	wire.CallPersonasPreview.Name:                  folderDestination,
	wire.CallPersonasRemove.Name:                   folderDestination,
	wire.CallPersonasSave.Name:                     folderParam,
	wire.CallPersonasUpdatePreview.Name:            folderDestination,
	wire.CallPinsArrange.Name:                      folderParam,
	wire.CallPinsArrangeSessions.Name:              folderParam,
	wire.CallPinsArrangeWorkflows.Name:             folderParam,
	wire.CallPinsHideView.Name:                     folderParam,
	wire.CallPinsPin.Name:                          folderParam,
	wire.CallPinsPinWorkflow.Name:                  folderParam,
	wire.CallPinsRead.Name:                         folderParam,
	wire.CallPinsUnpin.Name:                        folderParam,
	wire.CallPinsUnpinWorkflow.Name:                folderParam,
	wire.CallPinsWrite.Name:                        folderParam,
	wire.CallPluginsList.Name:                      folderParam,
	wire.CallPolicyFolder.Name:                     folderParam,
	wire.CallPolicySetFolder.Name:                  folderParam,
	wire.CallReviewsDismiss.Name:                   folderParam,
	wire.CallReviewsOpen.Name:                      folderParam,
	wire.CallRuntimesAssess.Name:                   folderParam,
	wire.CallSessionsAdopt.Name:                    folderCwd,
	wire.CallSessionsDelete.Name:                   folderParam,
	wire.CallSessionsList.Name:                     folderCwd,
	wire.CallSkillsAdd.Name:                        folderDestination,
	wire.CallSkillsCheckUpdates.Name:               folderDestination,
	wire.CallSkillsList.Name:                       folderDestination,
	wire.CallSkillsRemove.Name:                     folderDestination,
	wire.CallSkillsUpdatePreview.Name:              folderDestination,
	wire.CallWorkLead.Name:                         folderParam,
	wire.CallWorkSetIssueLeadAutopilot.Name:        folderParam,
	wire.CallWorkStartLead.Name:                    folderParam,
	wire.CallWorkflowsApprove.Name:                 folderParam,
	wire.CallWorkflowsArchive.Name:                 folderParam,
	wire.CallWorkflowsDelete.Name:                  folderParam,
	wire.CallWorkflowsDeny.Name:                    folderParam,
	wire.CallWorkflowsEnable.Name:                  folderParam,
	wire.CallWorkflowsEndBroadcast.Name:            folderParam,
	wire.CallWorkflowsMcpTriggerClearMissed.Name:   folderParam,
	wire.CallWorkflowsReadyMadeKeep.Name:           folderParam,
	wire.CallWorkflowsReadyMadeTake.Name:           folderParam,
	wire.CallWorkflowsRun.Name:                     folderParam,
	wire.CallWorkflowsSetMuted.Name:                folderParam,
	wire.CallWorkflowsSettings.Name:                folderParam,
	wire.CallWorktreesCheck.Name:                   folderParam,
	wire.CallWorktreesList.Name:                    folderParam,
	wire.CallWorktreesRemove.Name:                  folderParam,
	wire.CallWorktreesRemoveBuildOutput.Name:       folderParam,
}

// folderAsk is what the methods of folderMethods say of their folder.
type folderAsk struct {
	Project     *string                `json:"project"`
	Folder      wire.URL               `json:"folder"`
	Cwd         wire.URL               `json:"cwd"`
	Destination *wire.SkillDestination `json:"destination"`
}

// checkFoldersInProject wraps the handler of each method of folderMethods so that a call that
// names a project is refused notInProject for a folder that is not in it. A call whose params
// do not read is left to its handler, which says what is wrong with them.
func (d *Daemon) checkFoldersInProject() {
	for method, key := range folderMethods {
		h := d.handlers[method]
		if h == nil {
			continue
		}
		d.handlers[method] = func(ctx context.Context, c *Client, raw json.RawMessage) (any, error) {
			var ask folderAsk
			if len(raw) > 0 && json.Unmarshal(raw, &ask) == nil {
				if err := askedFolderInProject(key, ask); err != nil {
					return nil, err
				}
			}
			return h(ctx, c, raw)
		}
	}
}

// askedFolderInProject checks that the folder a call names is in the project it names. A call
// that names no folder (the person's own layer) is in no project, so it is not refused; nor is
// one whose folder is not there, which its handler refuses or makes (folders/receive).
func askedFolderInProject(key folderKey, ask folderAsk) error {
	id, err := askedProject(ask.Project)
	if err != nil || id == "" {
		return err
	}
	folder := ""
	switch key {
	case folderParam:
		if ask.Folder != "" {
			folder = store.FolderPath(ask.Folder)
		}
	case folderCwd:
		if ask.Cwd != "" {
			folder = store.FolderPath(ask.Cwd)
		}
	case folderDestination:
		if ask.Destination != nil {
			folder = destinationFolder(*ask.Destination)
		}
	}
	if folder == "" || !isDir(folder) {
		return nil
	}
	if projectOfFolder(folder) != id {
		return notInProject("That folder")
	}
	return nil
}
