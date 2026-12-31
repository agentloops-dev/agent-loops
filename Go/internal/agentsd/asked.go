package agentsd

import (
	"encoding/json"
	"errors"
	"path/filepath"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// workflowName is a workflow as every machine names it: by the folder's name, as
// each keeps its own copy of the folder at a path of its own.
func workflowName(folder, id string) string { return filepath.Base(folder) + "/" + id }

// Asked answers what the control plane asks on channel 0: providers/* for
// a provider carried here (#3398), machine/orgRouteCheck (#3397), runtimes/list for Auto's
// machine pick (#5375), machine/pushReady for the same pick (#10662), machine/usage for
// control/eligible (#6611), and control/receive for
// control/move (#6612). providers/* are not registered as window methods.
func (d *Daemon) Asked(method string, params json.RawMessage) (any, bool) {
	switch method {
	case wire.CallRuntimesList.Name:
		// Which runtimes are installed and signed in here: sessions/previewStart asks each
		// machine with the project (specs/5373-auto-machine). It reads, and starts nothing.
		return d.runtimeStatuses(), true
	case wire.CallMachinePushReady.Name:
		// Whether a session in a folder here can push to its forge: Auto asks before it picks
		// this machine (#10662). It reads, and reads no token.
		return d.askedPushReady(params), true
	case wire.CallMachineUsage.Name:
		// Its memory and disks: control/eligible checks them (#6611). It only reads.
		return d.machineUsageState(d.ctx), true
	case wire.CallControlReceive.Name:
		// The control plane moves here (#6612): only a machine with the control role has a
		// copy to start.
		return d.controlReceive(params), true
	case wire.CallConnectorsWhatsAppProjectMessage.Name:
		var message wire.WhatsAppProjectMessage
		if json.Unmarshal(params, &message) != nil {
			return controllink.AskFailure{Code: CodeInvalidParams, Message: "Give a verified WhatsApp message."}, true
		}
		if err := d.keepWhatsAppProjectMessage(&message); err != nil {
			return controllink.AskFailure{Code: CodeInternal, Message: err.Error()}, true
		}
		return wire.Empty{}, true
	case wire.CallForgeExecuteProject.Name:
		var call wire.ForgeProjectExecute
		if json.Unmarshal(params, &call) != nil {
			return controllink.AskFailure{Code: CodeInvalidParams, Message: "Give a project forge request."}, true
		}
		value, err := d.executeProjectForge(&call)
		if err != nil {
			var rpc *Error
			if errors.As(err, &rpc) {
				return controllink.AskFailure{Code: rpc.Code, Message: rpc.Message}, true
			}
			return controllink.AskFailure{Code: CodeInternal, Message: err.Error()}, true
		}
		return value, true
	case wire.CallWorkflowsStartProjectRun.Name:
		var start wire.ProjectWorkflowStart
		if json.Unmarshal(params, &start) != nil {
			return wire.ProjectWorkflowRunReceipt{Status: wire.ProjectWorkflowRunStatusUnknown}, true
		}
		return d.startProjectRun(&start), true
	case wire.CallWorkflowsProjectRunReceipt.Name:
		var lookup wire.ProjectWorkflowRunLookup
		if json.Unmarshal(params, &lookup) != nil {
			return wire.ProjectWorkflowRunReceipt{Status: wire.ProjectWorkflowRunStatusUnknown}, true
		}
		return d.projectRunReceipt(lookup), true
	default:
		// A machine provider this machine carries (#3398).
		return d.askedProvider(method, params)
	}
}
