package controlplane

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/artifacts"
	"github.com/agentloops-dev/agent-loops/Go/internal/blobstore"
	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/apns"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/maturity"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/providers"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/web"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/webpush"
	"github.com/agentloops-dev/agent-loops/Go/internal/lineage"
	"github.com/agentloops-dev/agent-loops/Go/internal/sessionadmission"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Methods is ControlMethods: the methods the control plane answers itself (058,
// contracts/control-api.md), and what it does with a host's channel 0.
type Methods struct {
	s        *Service
	records  *records.Records
	maturity *maturity.Records
	router   *Router
	// The artifacts' records and versions (#5953), in the organisation's store.
	artifacts *artifacts.Store

	mu sync.Mutex
	// The web remote's listener as it stands (071 R3), set as it binds.
	web *web.Status
	// Frozen for a handover (R16): records are not to change until it is done.
	frozen bool
}

func newMethods(s *Service) *Methods {
	// The audit (#996) is told each call the router passes on or answers here.
	s.startAudit()
	// Each service uses the store for its organisation. A caller cannot select a store.
	maturityRecords, _ := maturity.New(s.cfg.Store, maturity.RegisteredFeatureIDs())
	return &Methods{s: s, records: s.records, maturity: maturityRecords, router: s.router,
		artifacts: artifactStore(s.cfg.Store).WithControlKey(func() ([]byte, []byte) {
			keys := s.currentKeys()
			return keys.private, keys.public
		})}
}

// artifactStore preserves each tenant prefix while finding its bucket backend.
func artifactStore(records store.Store) *artifacts.Store {
	prefix := artifacts.Prefix
	for backend := records; ; {
		switch current := backend.(type) {
		case *store.Prefixed:
			prefix = current.Prefix() + prefix
			backend = current.Inner
		case interface{ Unwrap() store.Store }:
			backend = current.Unwrap()
		case interface {
			ArtifactBucket(string) *blobstore.Bucket
		}:
			return artifacts.New(current.ArtifactBucket(prefix), records, artifacts.Prefix)
		default:
			return artifacts.New(blobstore.NewKeyed(records, artifacts.Prefix), records, artifacts.Prefix)
		}
	}
}

// own is ControlMethods.own: the methods with no host named that are the control
// plane's. Workspace methods join them once providers are ported. One a line, sorted, so
// two features that each add one touch different lines (#2020).
var own = methodSet(
	"artifacts/get",
	"artifacts/getPolicy",
	"artifacts/list",
	"artifacts/put",
	"artifacts/restore",
	"artifacts/search",
	"artifacts/setPolicy",
	"artifacts/verify",
	"artifacts/versions",
	"audit/export",
	"audit/list",
	"audit/setSinks",
	"audit/sinks",
	"bots/make",
	"bots/setCaps",
	"bots/stopRun",
	"bus/log",
	"events/log",
	"clients/connections",
	"clients/forget",
	"clients/forgetSelf",
	"clients/list",
	"clients/setActivityToken",
	"clients/setGrant",
	"clients/setPushToken",
	"clients/setWebPush",
	"clients/startPairing",
	"clients/stopPairing",
	"clients/webPushKey",
	"control/connectAnother",
	"control/connectReport",
	"control/eligible",
	"control/move",
	"control/moves/list",
	"control/planeMove",
	"control/planeMoveReport",
	"control/restart",
	"control/retryWeb",
	"control/rotate",
	"control/setAuditDays",
	"control/setWeb",
	"control/status",
	"daemon/ping",
	"devices/forget",
	"devices/list",
	"devices/startPairing",
	"devices/stopPairing",
	"connections/listAll",
	"docs/listAll",
	"events/listAll",
	"forge/boardsAll",
	"forge/listAll",
	"forge/projectChecks",
	"forge/projectComment",
	"forge/projectIssue",
	"forge/projectIssues",
	"forge/projectList",
	"forge/projectPull",
	"forge/projectPulls",
	"governance/approvals",
	"governance/decide",
	"governance/request",
	"governance/requests",
	"governance/revoke",
	"governance/usage",
	"groups/list",
	"groups/remove",
	"groups/set",
	"groups/setRole",
	"machineGroups/approveInstall",
	"machineGroups/discover",
	"machineGroups/get",
	"machineGroups/history",
	"machineGroups/installAgain",
	"machineGroups/linkMember",
	"machineGroups/list",
	"machineGroups/refresh",
	"machineGroups/register",
	"machineGroups/remove",
	"machineGroups/set",
	"machineGroups/stopInstall",
	"machines/approveJoin",
	"machines/cancelSetup",
	"machines/checkAgain",
	"machines/deletePreview",
	"machines/denyJoin",
	"machines/detect",
	"machines/install",
	"machines/joinRequests",
	"machines/lastHeard",
	"machines/lastHeardAll",
	"machines/list",
	"messages/conversationsAll",
	"lineage/forecastAll",
	"reports/featuresAll",
	"machines/remove",
	"machines/sshHosts",
	"machines/startEnroll",
	"machines/update",
	"maturity/complete",
	"lineage/sessionsOn",
	"lineage/walkAll",
	"builds/historyAll",
	"builds/runAll",
	"deploys/deliveryAll",
	"links/approve",
	"links/deny",
	"links/list",
	"links/remove",
	"links/requests",
	"lock/add",
	"lock/get",
	"lock/join",
	"lock/joinAnswer",
	"lock/joinDeny",
	"lock/joinRequests",
	"lock/joinReveal",
	"lock/reset",
	"orgRoutes/check",
	"orgRoutes/list",
	"orgRoutes/mine",
	"orgRoutes/recipients",
	"orgRoutes/remove",
	"orgRoutes/replaceKey",
	"orgRoutes/sealed",
	"orgRoutes/set",
	"people/forViews",
	"people/invite",
	"people/list",
	"people/remove",
	"people/removePreview",
	"people/removeRequests",
	"people/setForgeLogins",
	"people/setRole",
	"policy/askForMore",
	"policy/get",
	"policy/mine",
	"policy/raise",
	"policy/refuseMore",
	"policy/requests",
	"policy/set",
	"policy/stopAll",
	"pool/claim",
	"pool/delete",
	"pool/list",
	"pool/set",
	"projects/actionGrants",
	"projects/connectors",
	"projects/decideUserCall",
	"projects/list",
	"projects/remove",
	"projects/sessions",
	"projects/set",
	"projects/setBoards",
	"projects/setActionGrant",
	"projects/setConnector",
	"projects/setRepository",
	"projects/setSlot",
	"projects/setUserGrant",
	"projects/userGrants",
	"providers/setGroup",
	"readApi/list",
	"readApi/make",
	"readApi/revoke",
	"reports/changes",
	"reports/export",
	"reports/nodes",
	"reports/output",
	"reports/sendStoreSizes",
	"reports/statement",
	"reports/storeSizes",
	"reports/usage",
	"reports/value",
	"scim/set",
	"scim/tokens/list",
	"scim/tokens/make",
	"scim/tokens/revoke",
	"sealing/add",
	"sealing/work",
	"sessions/previewStart",
	"signIn/addToMe",
	"signIn/approve",
	"signIn/configure",
	"signIn/deny",
	"signIn/discover",
	"signIn/domains/check",
	"signIn/domains/claim",
	"signIn/domains/list",
	"signIn/domains/preview",
	"signIn/domains/remove",
	"signIn/domains/set",
	"signIn/orgProviders/check",
	"signIn/orgProviders/list",
	"signIn/orgProviders/remove",
	"signIn/orgProviders/set",
	"signIn/orgStart",
	"signIn/pair",
	"signIn/providers",
	"signIn/removeFromMe",
	"signIn/requests",
	"signIn/ticket",
	"user/dropSecretOffer",
	"user/removeSecret",
	"user/sealedSecret",
	"user/secretNames",
	"user/secretOffers",
	"user/secretRecipients",
	"user/setAgentConfigFile",
	"user/setSecret",
	"user/setSettings",
	"user/settings",
)

// Handles says whether a bare method is the control plane's. A bare daemon/ping from
// today's Remote is the home host's to answer: that is how the Remote knows its Mac is
// there.
func (m *Methods) Handles(method string) bool {
	return method != "daemon/ping" && (own[method] || workspaceMethods[method] || consoleMethods[method] || scopeMethods[method])
}

// methodSet is a list of methods as a set: a list, not a map literal, so that gofmt does
// not align it (#2020).
func methodSet(methods ...string) map[string]bool {
	out := make(map[string]bool, len(methods))
	for _, method := range methods {
		out[method] = true
	}
	return out
}

func (m *Methods) setFrozen(frozen bool) {
	m.mu.Lock()
	m.frozen = frozen
	m.mu.Unlock()
}

// writes is ControlMethods.writes: what changes records, refused while frozen. One a
// line, sorted (#2020).
var writes = methodSet(
	"artifacts/put",
	"artifacts/restore",
	"artifacts/setPolicy",
	"audit/setSinks",
	"bots/make",
	"bots/setCaps",
	"clients/forget",
	"clients/setActivityToken",
	"clients/setPushToken",
	"clients/setWebPush",
	"clients/startPairing",
	"control/rotate",
	"control/setAuditDays",
	"devices/forget",
	"devices/startPairing",
	"governance/decide",
	"governance/request",
	"governance/revoke",
	"groups/remove",
	"groups/set",
	"groups/setRole",
	"machineGroups/approveInstall",
	"machineGroups/installAgain",
	"machineGroups/linkMember",
	"machineGroups/refresh",
	"machineGroups/register",
	"machineGroups/remove",
	"machineGroups/set",
	"machineGroups/stopInstall",
	"machines/approveJoin",
	"machines/cancelSetup",
	"machines/denyJoin",
	"machines/detect",
	"machines/install",
	"machines/remove",
	"machines/retrySetup",
	"machines/setLabels",
	"machines/startEnroll",
	"machines/update",
	"maturity/complete",
	"links/approve",
	"links/deny",
	"links/remove",
	"lock/add",
	"lock/join",
	"lock/joinAnswer",
	"lock/joinDeny",
	"lock/joinReveal",
	"lock/reset",
	"orgRoutes/remove",
	"orgRoutes/replaceKey",
	"orgRoutes/set",
	"people/invite",
	"people/remove",
	"people/setForgeLogins",
	"people/setRole",
	"policy/askForMore",
	"policy/raise",
	"policy/refuseMore",
	"policy/set",
	"policy/stopAll",
	"pool/claim",
	"pool/delete",
	"pool/set",
	"projects/remove",
	"projects/set",
	"projects/setBoards",
	"projects/setRepository",
	"projects/setSlot",
	"providers/setGroup",
	"readApi/make",
	"readApi/revoke",
	"reports/setCostCentres",
	"reports/setPolicy",
	"scim/set",
	"scim/tokens/make",
	"scim/tokens/revoke",
	"sealing/add",
	"signIn/addToMe",
	"signIn/approve",
	"signIn/configure",
	"signIn/deny",
	"signIn/domains/check",
	"signIn/domains/claim",
	"signIn/domains/remove",
	"signIn/domains/set",
	"signIn/orgProviders/remove",
	"signIn/orgProviders/set",
	"signIn/orgStart",
	"signIn/removeFromMe",
	"signIn/ticket",
	"user/dropSecretOffer",
	"user/removeSecret",
	"user/setAgentConfigFile",
	"user/setSecret",
	"user/setSettings",
)

// installCarried is machines/install from the machine that carries a codespace's provider,
// with a host code that makes the codespace the caller's; false for any other install.
func (m *Methods) installCarried(params json.RawMessage, from Caller) (any, bool, error) {
	var request wire.MachineInstall
	if parsed := json.Unmarshal(params, &request) == nil; !parsed {
		// Let the regular install path report parameter errors.
		return nil, false, nil
	}
	person := m.callerPerson(from)
	if request.Aws != nil {
		answer, err := m.s.providers.InstallAWS(&request, person)
		return answer, true, err
	}
	return m.s.providers.InstallCarried(&request, person, func() (string, error) {
		ctx := withInstallWorkspace(withCodeOwner(context.Background(), person), request)
		text, _, err := m.s.codes.HostCode(ctx, "")
		return text, err
	})
}

func (m *Methods) Handle(method string, params json.RawMessage, from Caller) (any, error) {
	ctx := context.Background()
	if answer, done, err := m.beforeDispatch(method, params, from); done {
		return answer, err
	}
	// What a code makes is the caller's person's (FR-017).
	ctx = withCodeOwner(ctx, m.callerPerson(from))
	if consoleMethods[method] {
		return m.consoleMethod(ctx, method, params, from)
	}
	if scopeMethods[method] {
		return m.reportMethod(ctx, method, params, from)
	}
	switch method {
	case "daemon/ping":
		return map[string]any{}, nil
	case "control/status":
		return m.status(from), nil
	case "maturity/complete":
		return m.completeMaturity(ctx, params, from)
	case "machineGroups/approveInstall", "machineGroups/discover", "machineGroups/get", "machineGroups/history",
		"machineGroups/installAgain", "machineGroups/linkMember", "machineGroups/list", "machineGroups/refresh",
		"machineGroups/register", "machineGroups/remove", "machineGroups/set", "machineGroups/stopInstall":
		return m.machineGroupMethod(ctx, method, params, from)
	case "machines/list":
		return m.hostList(ctx, from, params)
	case "artifacts/get", "artifacts/getPolicy", "artifacts/list", "artifacts/put", "artifacts/restore", "artifacts/search", "artifacts/setPolicy", "artifacts/verify", "artifacts/versions":
		return m.artifactsMethod(ctx, method, params, from)
	case "clients/list", "devices/list":
		return m.ownClients(from), nil
	case "people/list", "people/invite", "people/setRole", "people/remove", "people/removePreview", "people/removeRequests",
		"people/forViews", "people/setForgeLogins":
		return m.peopleMethod(ctx, method, params, from)
	case "groups/list", "groups/set", "groups/remove", "groups/setRole", "providers/setGroup":
		return m.groupsMethod(ctx, method, params, from)
	case "forge/projectList":
		request, err := require[wire.ForgeListAllRequest](params, "ForgeListAllRequest")
		if err != nil {
			return nil, err
		}
		return m.listProjectForgeAll(ctx, &request, from)
	case "forge/projectAddChild", "forge/projectBlockedBy", "forge/projectApprove", "forge/projectAssign", "forge/projectCancelAutoMerge", "forge/projectChecks", "forge/projectClose", "forge/projectComment", "forge/projectDiff",
		"forge/projectHold", "forge/projectImage", "forge/projectIssue", "forge/projectIssues", "forge/projectLabel", "forge/projectLabels", "forge/projectLog", "forge/projectMerge",
		"forge/projectPlan", "forge/projectPriority", "forge/projectPull", "forge/projectPulls", "forge/projectReady", "forge/projectRelease", "forge/projectReleases", "forge/projectRequestChanges", "forge/projectRerun":
		return m.projectForgeMethod(ctx, method, params, from)
	case wire.CallProjectsActionGrants.Name, wire.CallProjectsSetActionGrant.Name:
		return m.connectorGrantMethod(ctx, method, params, from)
	case wire.CallProjectsUserGrants.Name, wire.CallProjectsSetUserGrant.Name, wire.CallProjectsDecideUserCall.Name:
		return m.userConnectorGrantMethod(ctx, method, params, from)
	case "projects/connectors", "projects/setConnector", "projects/list", "projects/set", "projects/remove", "projects/setSlot", "projects/setBoards", "projects/setRepository", "projects/sessions":
		return m.projectsMethod(ctx, method, params, from)
	case wire.CallSessionsPreviewStart.Name:
		request, err := require[wire.AutoMachineRequest](params, "AutoMachineRequest")
		if err != nil {
			return nil, err
		}
		return m.previewStart(ctx, request, from)
	case "scim/set", "scim/tokens/list", "scim/tokens/make", "scim/tokens/revoke":
		return m.scimMethod(ctx, method, params, from)
	case "bots/make", "bots/setCaps", "bots/stopRun":
		return m.botsMethod(ctx, method, params, from)
	case "policy/get", "policy/mine", "policy/set", "policy/stopAll", "policy/raise":
		return m.policyMethod(ctx, method, params, from)
	case "pool/list", "pool/set", "pool/delete", "pool/claim":
		return m.poolMethod(ctx, method, params, from)
	case wire.CallMachineImagesList.Name, wire.CallMachineImagesRefresh.Name, wire.CallMachineImagesRetire.Name:
		return m.imagesMethod(ctx, method, params, from)
	case "policy/askForMore", "policy/requests", "policy/refuseMore":
		return m.policyAskMethod(ctx, method, params, from)
	case "orgRoutes/mine", "orgRoutes/list", "orgRoutes/set", "orgRoutes/replaceKey", "orgRoutes/check", "orgRoutes/remove",
		"orgRoutes/recipients", "orgRoutes/sealed":
		return m.orgRoutesMethod(ctx, method, params, from)
	case "sealing/work", "sealing/add":
		return m.sealingMethod(ctx, method, params, from)
	case wire.CallEventsLog.Name:
		return m.eventLogMethod(ctx, params, from)
	case wire.CallBusLog.Name:
		return m.busLogMethod(ctx, params, from)
	case wire.CallDocsListAll.Name, wire.CallMessagesConversationsAll.Name:
		return m.fanMethod(ctx, method, params, from)
	case wire.CallForgeListAll.Name, wire.CallForgeBoardsAll.Name, wire.CallLineageForecastAll.Name, wire.CallReportsFeaturesAll.Name,
		wire.CallEventsListAll.Name, wire.CallConnectionsListAll.Name:
		return m.fanAllMethod(ctx, method, params, from)
	case "lineage/walkAll", "lineage/sessionsOn":
		return m.lineageReadMethod(ctx, method, params, from)
	case wire.CallBuildsHistoryAll.Name, wire.CallBuildsRunAll.Name:
		return m.buildsReadMethod(ctx, method, params, from)
	case wire.CallDeploysDeliveryAll.Name:
		return m.deploysReadMethod(ctx, params, from)
	case "links/list", "links/requests", "links/approve", "links/deny", "links/remove":
		return m.linksMethod(ctx, method, params, from)
	case "lock/get", "lock/add", "lock/reset":
		return m.lockMethod(ctx, method, params, from)
	case "lock/join", "lock/joinRequests", "lock/joinAnswer", "lock/joinReveal", "lock/joinDeny":
		return m.lockJoinMethod(ctx, method, params, from)
	case "signIn/providers", "signIn/pair", "signIn/addToMe", "signIn/removeFromMe", "signIn/configure",
		"signIn/requests", "signIn/approve", "signIn/deny", "signIn/discover", "signIn/orgStart", "signIn/ticket",
		"signIn/orgProviders/check", "signIn/orgProviders/list", "signIn/orgProviders/remove", "signIn/orgProviders/set",
		"signIn/domains/check", "signIn/domains/claim", "signIn/domains/list", "signIn/domains/preview",
		"signIn/domains/remove", "signIn/domains/set":
		return m.signInMethod(ctx, method, params, from)
	case "reports/usage", "reports/export", "reports/value", "reports/nodes", "reports/changes", wire.CallReportsOutput.Name, "reports/statement", wire.CallReportsStoreSizes.Name,
		wire.CallReportsSendStoreSizes.Name:
		return m.reportMethod(ctx, method, params, from)
	case "user/settings", "user/setAgentConfigFile", "user/setSettings", "user/setSecret", "user/removeSecret", "user/secretNames",
		"user/secretRecipients", "user/sealedSecret", "user/secretOffers", "user/dropSecretOffer":
		return m.userMethod(ctx, method, params, from)
	case "machines/joinRequests":
		return m.s.joins.list(ctx, m.callerPerson(from))
	case "machines/approveJoin", "machines/denyJoin":
		return m.decideJoin(ctx, method, params, from)
	case "clients/connections":
		return m.ownConnections(from), nil
	case "clients/startPairing":
		// A grant an older window still sends is let go: every client may do everything
		// (#111).
		var p wire.ClientPairingRequest
		// The params are optional: none, or ones that do not read, are the defaults.
		_ = json.Unmarshal(params, &p)
		return m.s.codes.Issue(ctx, false, deref(p.Kind) == records.KindBrowser, controllink.CodeLifetime)
	case "devices/startPairing":
		return m.s.codes.Issue(ctx, false, false, controllink.CodeLifetime)
	case "clients/stopPairing", "devices/stopPairing":
		return map[string]any{}, nil
	case "clients/setGrant":
		// An older window's grant picker, refused in words: there is nothing left to set.
		return nil, fail(notSupported, "Every paired client may do everything now, so there is no grant to change. Update this window to lose the choice.")
	case "clients/forget", "devices/forget":
		return m.forgetClient(ctx, params, from)
	case "clients/forgetSelf":
		// Only itself. The reply goes before the sockets close, so the caller hears it.
		if err := m.forget(ctx, from.Client, 200*time.Millisecond); err != nil {
			return nil, err
		}
		m.s.announce("clientForgotten", from.Client, from.Client)
		return map[string]any{}, nil
	case "clients/setPushToken":
		return m.savePushToken(ctx, params, from)
	case "clients/setWebPush":
		return m.saveWebPush(ctx, params, from)
	case "clients/webPushKey":
		return m.webPushKey(), nil
	case "clients/setActivityToken":
		return m.saveActivityToken(ctx, params, from)
	case "machines/startEnroll":
		return m.startEnroll(ctx, params, from)
	case "machines/install":
		var request wire.MachineInstall
		// The params are optional: none, or ones that do not read, are the defaults.
		_ = json.Unmarshal(params, &request)
		return m.s.installer.Install(withInstallWorkspace(ctx, request), params)
	case "machines/detect":
		return m.s.installer.Detect(ctx)
	case "machines/sshHosts":
		var p wire.SSHHostsRequest
		// The params are optional: none, or ones that do not read, are the defaults.
		_ = json.Unmarshal(params, &p)
		return m.s.installer.SSHHosts(ctx, strings.TrimSpace(deref(p.Destination)))
	case "machines/update":
		return m.updateMachine(ctx, params)
	case "machines/setLabels":
		return m.setMachineLabels(ctx, params, from)
	case "machines/checkAgain":
		request, err := require[wire.MachineRequest](params, "MachineRequest")
		if err != nil {
			return nil, err
		}
		return map[string]any{}, m.s.installer.CheckAgain(ctx, string(request.Host))
	case "audit/list", "audit/export", "control/setAuditDays":
		return m.auditMethod(ctx, method, params, from)
	case "audit/sinks", "audit/setSinks":
		return m.auditSinksMethod(ctx, method, params, from)
	case "governance/usage", "governance/request", "governance/requests", "governance/decide", "governance/approvals", "governance/revoke":
		return m.governanceMethod(ctx, method, params, from)
	case "readApi/list", "readApi/make", "readApi/revoke":
		return m.readAPIMethod(ctx, method, params, from)
	case "control/connectAnother", "control/connectReport":
		return m.connectAnotherMethod(method, params, from)
	case "control/planeMove", "control/planeMoveReport":
		return m.planeMoveMethod(method, params, from)
	case "control/eligible":
		return m.controlEligible(ctx, params, from)
	case "control/move", "control/moves/list":
		return m.controlMoveMethod(ctx, method, params, from)
	case "control/rotate":
		return wire.Empty{}, m.s.rotate(ctx, from)
	case "control/restart", "control/retryWeb", "control/setWeb":
		return m.localMethod(ctx, method, params, from)
	case "machines/remove":
		return m.removeMachine(ctx, params, from)
	case "machines/cancelSetup":
		request, err := require[wire.MachineCancelSetup](params, "MachineCancelSetup")
		if err != nil {
			return nil, err
		}
		if m.s.providers == nil {
			return nil, m.s.providersOff()
		}
		return m.s.providers.CancelAWSSetup(&request, m.callerPerson(from))
	case "machines/retrySetup":
		return m.retryMachineSetup(ctx, params, from)
	case "machines/deletePreview":
		return m.deletePreview(ctx, params, from)
	case "machines/lastHeard":
		return m.machineLastHeard(params)
	case "machines/lastHeardAll":
		return m.machinesLastHeardAll(ctx, from)
	case "machines/versions":
		return m.ownMachineVersions(ctx, params, from)
	case "machines/agents":
		return m.ownMachineAgents(ctx, params, from)
	case "machines/agentsChanges":
		return m.agentsChangesBetween(ctx, params)
	}
	return m.workspaceAnswer(method, params, from)
}

// beforeDispatch runs Handle's checks before it picks the method: a control plane that is
// moving, a codespace install that another machine carries, ssh on a hosted control plane,
// another user's machine, and the owner's ssh. done says Handle returns its answer at once.
func (m *Methods) beforeDispatch(method string, params json.RawMessage, from Caller) (answer any, done bool, err error) {
	m.mu.Lock()
	frozen := m.frozen
	m.mu.Unlock()
	readsOnly := method == "providers/list" || method == "providers/refresh" || method == "machines/listKept"
	if frozen && (writes[method] || workspaceMethods[method] && !readsOnly) {
		return nil, true, fail(storeUnavailable, "The control plane is moving to another machine. Nothing was changed; try again in a minute.")
	}
	// Add as Machine… on a codespace whose provider a machine carries (#3497): that
	// machine's ssh installs it, not this one's, so neither a hosted copy's refusal nor the
	// owner's ssh applies.
	if method == "machines/install" && m.s.providers != nil {
		if answer, done, err := m.installFirst(params, from); done {
			return answer, true, err
		}
	}
	if m.s.cfg.Hosted && overSSH[method] {
		return nil, true, noSSHHere
	}
	// Another user's machine is not there (#994, FR-018); bots/stopRun names a bot's, an
	// admin's to stop (#1761), and console/stopAgent anyone's, an admin's to stop (#2019, M9).
	if method != "bots/stopRun" && method != "console/stopAgent" {
		if err := m.refuseOthersHosts(params, from); err != nil {
			return nil, true, err
		}
	}
	if ownersSSH[method] && m.callerPerson(from) != m.s.localOwner() {
		return nil, true, notOwnersSSH
	}
	return nil, false, nil
}

// installFirst is what machines/install does with a machine provider before Handle picks the
// method: a carried install answers at once, and a stopped machine is started to join.
func (m *Methods) installFirst(params json.RawMessage, from Caller) (answer any, done bool, err error) {
	if answer, carried, err := m.installCarried(params, from); carried {
		return answer, true, err
	}
	// A click on a machine that never joined (#4978): its provider starts a stopped one first.
	var request wire.MachineInstall
	if json.Unmarshal(params, &request) == nil {
		if err := m.s.providers.StartToJoin(&request, m.callerPerson(from)); err != nil {
			return nil, true, err
		}
	}
	return nil, false, nil
}

// workspaceAnswer is a machine provider's method, or notFound for a method nothing answers.
func (m *Methods) workspaceAnswer(method string, params json.RawMessage, from Caller) (any, error) {
	if workspaceMethods[method] {
		if m.s.providers == nil {
			return nil, m.s.providersOff()
		}
		return m.s.providers.Answer(method, params, providersCaller(from))
	}
	return nil, notFound(method)
}

// ownClients is clients/list: the caller's person's own clients (#994).
func (m *Methods) ownClients(from Caller) []wire.ClientRecord {
	out := []wire.ClientRecord{}
	clients := m.records.Clients()
	for i := range clients {
		c := &clients[i]
		if m.s.PersonOf(c.ID) == m.callerPerson(from) {
			out = append(out, clientOnWire(c))
		}
	}
	return out
}

// decideJoin is machines/approveJoin and machines/denyJoin: the caller's answer to a
// machine that asked to join.
func (m *Methods) decideJoin(ctx context.Context, method string, params json.RawMessage, from Caller) (any, error) {
	request, err := require[wire.JoinRequestDecide](params, "JoinRequestDecide")
	if err != nil {
		return nil, err
	}
	approved, err := m.s.joins.decide(ctx, request.Request, m.callerPerson(from), method == "machines/approveJoin")
	if err != nil || approved == nil {
		return map[string]any{}, err
	}
	return approved, nil
}

// ownConnections is clients/connections: the caller's person's clients that are connected
// now, sorted by id.
func (m *Methods) ownConnections(from Caller) []wire.ClientConnection {
	out := []wire.ClientConnection{}
	for _, client := range m.router.Connections() {
		if m.s.PersonOf(client) != m.callerPerson(from) {
			continue
		}
		out = append(out, wire.ClientConnection{Client: wire.UUID(client)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Client < out[j].Client })
	return out
}

// forgetClient is clients/forget and devices/forget: it removes one of the caller's
// person's own clients.
func (m *Methods) forgetClient(ctx context.Context, params json.RawMessage, from Caller) (any, error) {
	// clients/forget says the client; devices/forget, from an older Remote, its id.
	var client wire.ClientRequest
	var device wire.DeviceForget
	// The params are one of the two: the other does not read, and is empty.
	_ = json.Unmarshal(params, &client)
	_ = json.Unmarshal(params, &device)
	id := string(client.Client)
	if !controllink.IsUUID(id) {
		id = string(device.ID)
	}
	if !controllink.IsUUID(id) {
		return nil, fail(invalidParams, "Which client?")
	}
	// Only the person's own; an admin removes another's with the person (#994).
	if m.records.Client(id) != nil && m.s.PersonOf(id) != m.callerPerson(from) {
		return nil, fail(invalidParams, "There is no such client.")
	}
	if err := m.forget(ctx, strings.ToUpper(id), 0); err != nil {
		return nil, err
	}
	m.s.announce("clientForgotten", strings.ToUpper(id), from.Client)
	return map[string]any{}, nil
}

// savePushToken is clients/setPushToken: the calling client's push token.
func (m *Methods) savePushToken(ctx context.Context, params json.RawMessage, from Caller) (any, error) {
	request, err := require[wire.PushToken](params, "PushToken")
	if err != nil {
		return nil, err
	}
	if err := m.setPushToken(ctx, from.Client, request); err != nil {
		return nil, err
	}
	return map[string]any{}, nil
}

// saveWebPush is clients/setWebPush: the calling client's web push subscription.
func (m *Methods) saveWebPush(ctx context.Context, params json.RawMessage, from Caller) (any, error) {
	request, err := require[wire.WebPushSubscription](params, "WebPushSubscription")
	if err != nil {
		return nil, err
	}
	if err := m.setWebPush(ctx, from.Client, request); err != nil {
		return nil, err
	}
	return map[string]any{}, nil
}

// webPushKey is clients/webPushKey: the public key for web push, when web push is on.
func (m *Methods) webPushKey() wire.WebPushKey {
	key := wire.WebPushKey{}
	if m.s.webPush != nil {
		public := m.s.webPush.sender.PublicKey()
		key.PublicKey = &public
	}
	return key
}

// saveActivityToken is clients/setActivityToken: the calling client's Live Activity token.
func (m *Methods) saveActivityToken(ctx context.Context, params json.RawMessage, from Caller) (any, error) {
	request, err := require[wire.ActivityToken](params, "ActivityToken")
	if err != nil {
		return nil, err
	}
	if err := m.setActivityToken(ctx, from.Client, request); err != nil {
		return nil, err
	}
	return map[string]any{}, nil
}

// startEnroll is machines/startEnroll: a code to enrol a machine. With as, a machine for a
// bot, which an admin enrols (#1761, FR-030).
func (m *Methods) startEnroll(ctx context.Context, params json.RawMessage, from Caller) (any, error) {
	var enroll wire.MachineEnroll
	// The params are optional: none, or ones that do not read, are the defaults.
	_ = json.Unmarshal(params, &enroll)
	if deref(enroll.PendingSetup) {
		if deref(enroll.As) != "" {
			return nil, fail(invalidParams, "A pending setup is for your own machine.")
		}
		shown, setup, err := m.s.beginPendingJoin(ctx, m.callerPerson(from), true, false, controllink.CodeLifetime)
		if err == nil {
			shown.SetupId = &setup
		}
		return shown, err
	}
	if bot := deref(enroll.As); bot != "" {
		if !m.s.isAdmin(m.callerPerson(from)) {
			return nil, fail(notPermitted, "Only an admin can add a machine for a bot.")
		}
		if !m.s.isBot(bot) {
			return nil, fail(invalidParams, "There is no such bot.")
		}
		ctx = withCodeOwner(ctx, bot)
	}
	return m.s.codes.Issue(ctx, true, false, controllink.CodeLifetime)
}

// updateMachine is machines/update: the installer updates a known machine.
func (m *Methods) updateMachine(ctx context.Context, params json.RawMessage) (any, error) {
	request, err := require[wire.MachineUpdate](params, "MachineUpdate")
	if err != nil {
		return nil, err
	}
	h := m.s.records.Host(string(request.Host))
	if h == nil {
		return nil, &RPCError{Code: wire.FailureNoSuchHost, Message: "There is no such host."}
	}
	// It updates the host on the machine, and a control-only machine has none (#7310).
	if err := m.refuseControlOnly(h.ID); err != nil {
		return nil, err
	}
	return m.s.installer.Update(ctx, request, h.Name)
}

// setMachineLabels is machines/setLabels: it sets the labels, and announces each machine
// again when any label changed.
func (m *Methods) setMachineLabels(ctx context.Context, params json.RawMessage, from Caller) (any, error) {
	request, err := require[wire.MachineLabelsRequest](params, "MachineLabelsRequest")
	if err != nil {
		return nil, err
	}
	answer, err := m.setLabels(ctx, &request, from)
	if answer.Changed > 0 {
		for _, id := range request.Machines {
			m.s.announce("hostEnrolled", string(id), from.Client)
		}
	}
	return answer, err
}

// removeMachine is machines/remove: it takes one of the caller's machines off the control
// plane.
func (m *Methods) removeMachine(ctx context.Context, params json.RawMessage, from Caller) (any, error) {
	request, err := require[wire.MachineRequest](params, "MachineRequest")
	if err != nil {
		return nil, err
	}
	host, err := m.ownHostNamed(from, string(request.Host))
	if err != nil {
		return nil, err
	}
	gone, err := m.removeHost(ctx, host, from)
	if err != nil {
		return nil, err
	}
	if !gone {
		return nil, fail(noSuchHost, "No machine is called %s.", host)
	}
	return map[string]any{}, nil
}

// ownMachine is the machine a MachineRequest names, when it is one of the caller's own;
// else noSuchHost.
func (m *Methods) ownMachine(params json.RawMessage, from Caller) (string, error) {
	request, err := require[wire.MachineRequest](params, "MachineRequest")
	if err != nil {
		return "", err
	}
	host, err := m.ownHostNamed(from, string(request.Host))
	if err != nil {
		return "", err
	}
	if m.records.Host(host) == nil || !m.owns(from, host) {
		return "", fail(noSuchHost, "No machine is called %s.", host)
	}
	if err := m.refuseControlOnly(host); err != nil {
		return "", err
	}
	return host, nil
}

// refuseControlOnly refuses a machine that only runs the control plane (#6609): it is not
// changed or given a provider's action. Its removal is refuseControlCopy's (#7346).
func (m *Methods) refuseControlOnly(host string) error {
	if h := m.records.Host(host); h != nil && h.ControlOnly() {
		return fail(invalidParams, "%s", h.ControlOnlyRefusal())
	}
	return nil
}

// refuseControlCopy refuses to remove a machine that only runs the control plane while a
// copy of it runs there (#7346): moving that is a control move (#6612). A control-only
// machine that runs no copy, such as one that joined by mistake, is removed as any other.
func (m *Methods) refuseControlCopy(ctx context.Context, host string) error {
	h := m.records.Host(host)
	if h == nil || !h.ControlOnly() {
		return nil
	}
	runs, err := m.s.runsCopy(ctx, host)
	if err != nil {
		return err
	}
	if runs {
		return fail(invalidParams, "%s", h.ControlOnlyRefusal())
	}
	return nil
}

// retryMachineSetup is machines/retrySetup: Try Again on a machine's set-up (#5355).
func (m *Methods) retryMachineSetup(ctx context.Context, params json.RawMessage, from Caller) (any, error) {
	request, err := require[wire.MachineSetupRetryRequest](params, "MachineSetupRetryRequest")
	if err != nil {
		return nil, err
	}
	if request.Aws != nil && m.s.providers != nil {
		return m.s.providers.RetryAWSSetup(&request, m.callerPerson(from))
	}
	if setup := deref(request.SetupId); setup != "" {
		if request.Host != nil || deref(request.Step) != wire.MachineSetupStepIDJoin {
			return nil, fail(invalidParams, "Name the pending setup ID and its join step.")
		}
		return m.s.retryPendingJoin(ctx, setup, m.callerPerson(from))
	}
	host, err := m.ownMachine(params, from)
	if err != nil {
		return nil, err
	}
	if request.Step != nil {
		return wire.MachineSetupRetryResult{}, m.s.retrySetup(ctx, host, *request.Step)
	}
	return wire.MachineSetupRetryResult{}, m.s.retrySetup(ctx, host)
}

// deletePreview is machines/deletePreview, Delete's question (#3979): the worktrees on the
// machine with work not pushed.
func (m *Methods) deletePreview(ctx context.Context, params json.RawMessage, from Caller) (any, error) {
	request, err := require[wire.MachineRequest](params, "MachineRequest")
	if err != nil {
		return nil, err
	}
	host, err := m.ownHostNamed(from, string(request.Host))
	if err != nil {
		return nil, err
	}
	h := m.records.Host(host)
	if h == nil {
		return nil, fail(noSuchHost, "No machine is called %s.", host)
	}
	if err := m.refuseControlCopy(ctx, host); err != nil {
		return nil, err
	}
	return m.unpushedOn(h, from), nil
}

// machineLastHeard is machines/lastHeard: when the control plane last heard from a machine.
func (m *Methods) machineLastHeard(params json.RawMessage) (any, error) {
	request, err := require[wire.MachineRequest](params, "MachineRequest")
	if err != nil {
		return nil, err
	}
	host := string(request.Host)
	if m.records.Host(host) == nil {
		return nil, fail(noSuchHost, "No machine is called %s.", host)
	}
	return m.s.copies.lastHeard(host), nil
}

// lastHeardAllBytes is the most machines/lastHeardAll sends (#7368). One refresh is one
// call, at 1 machine and at 1,000. A machine that does not fit is counted in notAsked.
// Its copy stays on machines/lastHeard.
const lastHeardAllBytes = 8 << 20

// machinesLastHeardAll is machines/lastHeardAll: every offline machine of the caller's,
// by name, in one answer.
func (m *Methods) machinesLastHeardAll(ctx context.Context, from Caller) (any, error) {
	rows := m.offlineOwned(from)
	return packLastHeard(len(rows), func(i int) map[string]any {
		return m.s.copies.lastHeardUncached(ctx, rows[i].ID)
	}), nil
}

// offlineOwned is the caller's machines that do not answer, by name, then id. The same
// machines machines/list shows, and the ones a client used to ask machines/lastHeard for.
func (m *Methods) offlineOwned(from Caller) []records.MachineRecord {
	admin := m.s.isAdmin(m.callerPerson(from))
	var rows []records.MachineRecord
	machines := m.records.Machines()
	for k := range machines {
		h := &machines[k]
		if !((h.ControlOnly() && admin) || (!h.ControlOnly() && m.owns(from, h.ID))) {
			continue
		}
		if m.hostAnswers(h.ID) {
			continue
		}
		rows = append(rows, *h)
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Name != rows[j].Name {
			return rows[i].Name < rows[j].Name
		}
		return rows[i].ID < rows[j].ID
	})
	return rows
}

// hostAnswers is whether a client reads the machine live: online, or needs an update.
func (m *Methods) hostAnswers(id string) bool {
	state, _ := m.router.Described(id)["state"].(string)
	return state == "online" || state == "needsUpdate"
}

type lastHeardBatch struct {
	Heard    []json.RawMessage `json:"heard"`
	NotAsked int               `json:"notAsked,omitempty"`
}

// packLastHeard reads only the prefix that fits and the first copy that overflows.
// Reserve room for the result object, array and maximum omitted count before reading.
func packLastHeard(count int, read func(int) map[string]any) lastHeardBatch {
	answer := lastHeardBatch{Heard: []json.RawMessage{}}
	size := len(`{"heard":[],"notAsked":}`) + len(strconv.Itoa(count))
	for i := range count {
		raw, err := json.Marshal(read(i))
		next := size + len(raw)
		if i > 0 {
			next++ // comma between copies
		}
		if err != nil || next > lastHeardAllBytes {
			answer.NotAsked = count - i
			break
		}
		answer.Heard = append(answer.Heard, raw)
		size = next
	}
	return answer
}

// ownMachineVersions is machines/versions: the Agents versions one of the caller's
// machines ran (#5272), for its page (#5273).
func (m *Methods) ownMachineVersions(ctx context.Context, params json.RawMessage, from Caller) (any, error) {
	host, err := m.ownMachine(params, from)
	if err != nil {
		return nil, err
	}
	return m.s.machineVersions(ctx, host)
}

// ownMachineAgents is machines/agents: a machine page's Agents section (#5273).
func (m *Methods) ownMachineAgents(ctx context.Context, params json.RawMessage, from Caller) (any, error) {
	host, err := m.ownMachine(params, from)
	if err != nil {
		return nil, err
	}
	return m.machineAgents(ctx, host, from)
}

// agentsChangesBetween is machines/agentsChanges: the changes between two Agents versions
// (#5273), public, from GitHub.
func (m *Methods) agentsChangesBetween(ctx context.Context, params json.RawMessage) (any, error) {
	request, err := require[wire.AgentsChangesRequest](params, "AgentsChangesRequest")
	if err != nil {
		return nil, err
	}
	limit := 0
	if request.Limit != nil {
		limit = max(int(*request.Limit), 0)
	}
	return m.s.agentsChanges(ctx, request.Base, request.Head, limit)
}

// workspaceMethods is DaemonAPI.Method.workspaceMethods: machine providers (#691).
var workspaceMethods = providers.WorkspaceMethods

func (m *Methods) status(from Caller) wire.ControlStatus {
	settings := m.records.Settings()
	if settings == nil {
		settings = &records.Settings{Name: m.s.cfg.Name, MachineID: m.s.cfg.MachineID}
	}
	status := wire.ControlStatus{Name: settings.Name, Version: m.s.cfg.Version, HomeHost: (*wire.MachineRef)(settings.HomeHost),
		MachineID: settings.MachineID, StartedAt: new(dateOf(m.s.started)), Port: new(int64(m.s.cfg.Port)),
		You: optional(wire.UUID(from.Client)), Person: m.me(from)}
	m.mu.Lock()
	status.Web = m.web
	m.mu.Unlock()
	if m.s.cfg.Restart != nil {
		status.Restartable = new(true)
	}
	if m.s.page != nil {
		status.PublicWeb = new(m.s.page.Address())
		if views := m.s.page.ViewsOrigin(); views != "" {
			status.PublicViews = new(views)
		}
	}
	status.ThisMacHost = m.s.thisMacHost()
	if m.s.tunnels != nil {
		status.UnjoinedTunnels = m.s.tunnels.Unjoined()
		if len(status.UnjoinedTunnels) == 0 {
			status.UnjoinedTunnels = nil
		}
	}
	needed := requiredNow(m.router.Team())
	status.Capabilities, status.Required = capabilities(), &needed
	status.Maturity = wire.MaturityOf(status.Capabilities)
	return status
}

// SetWeb says how the web remote's listener stands, for control/status.
func (m *Methods) SetWeb(status *web.Status) {
	m.mu.Lock()
	m.web = status
	m.mu.Unlock()
}

// hostList is the caller's own machines (#994): another's are in People, by name and
// state only. With no query it is every one, up to the cap, as an array; with one (#5283) it
// is a page, filtered and sorted, with the counts for each filter's values. With a project
// (#9461), only the machines that joined a folder of it.
func (m *Methods) hostList(ctx context.Context, from Caller, params json.RawMessage) (any, error) {
	var query wire.MachineListQuery
	if len(bytes.TrimSpace(params)) > 0 && string(bytes.TrimSpace(params)) != "null" {
		if err := json.Unmarshal(params, &query); err != nil {
			return nil, fail(invalidParams, "machines/list: %v", err)
		}
	}
	rows, err := m.visibleMachineFacts(ctx, from, query.Project)
	if err != nil {
		return nil, err
	}
	return m.listMachines(rows, &query)
}

func (m *Methods) visibleMachineFacts(ctx context.Context, from Caller, project *string) ([]machineFacts, error) {
	var rows []machineFacts
	groupNames := map[string]string{}
	person := m.callerPerson(from)
	admin := m.s.isAdmin(person)
	var held poolInventory
	if m.s.pools != nil {
		var err error
		held, err = m.s.pools.inventory(ctx, person)
		if err != nil {
			return nil, fail(storeUnavailable, "The warm pools could not be read: %v", err)
		}
	}
	// A project's window lists only the machines with a folder in it (#9461).
	var inProject map[string][]string
	if project != nil {
		inProject = m.s.projectFolderPaths(*project)
	}
	machines := m.records.Machines()
	for i := range machines {
		h := &machines[i]
		// A machine with only the control role is shown to admins only (#6609).
		if (h.ControlOnly() && admin) || (!h.ControlOnly() && m.owns(from, h.ID)) {
			if held.contains(h) {
				continue
			}
			if _, ok := inProject[h.ID]; project != nil && !ok {
				continue
			}
			groupID := deref(h.Group)
			name, cached := groupNames[groupID]
			if !cached && groupID != "" {
				name = m.machineGroupLabel(h)
				groupNames[groupID] = name
			}
			rows = append(rows, m.machineFactsOf(h, name))
		}
	}
	return rows, nil
}

// ownHostNamed is a machine as a caller names it: by its id, or by the name of one of the
// caller's own, as a script or an agent saw it listed (#3426). A name that is no machine
// of the caller's comes back as it was, for the call to refuse.
func (m *Methods) ownHostNamed(from Caller, named string) (string, error) {
	if m.records.Host(named) != nil || strings.TrimSpace(named) == "" {
		return named, nil
	}
	found := ""
	hosts := m.records.Hosts()
	for i := range hosts {
		h := &hosts[i]
		if !strings.EqualFold(h.Name, strings.TrimSpace(named)) || !m.owns(from, h.ID) {
			continue
		}
		if found != "" {
			return "", fail(invalidParams, "More than one machine is called %s. Name it by its id.", named)
		}
		found = h.ID
	}
	if found == "" {
		return named, nil
	}
	return found, nil
}

// removeHost takes a machine off the control plane: machines/remove, or with its person.
func (m *Methods) removeHost(ctx context.Context, host string, from Caller) (bool, error) {
	return m.removeHostIf(ctx, host, from, nil)
}

// removeHostIf is removeHost for a machine that still passes still, when there is one.
func (m *Methods) removeHostIf(ctx context.Context, host string, from Caller, still func(records.MachineRecord) bool) (bool, error) {
	if err := m.refuseControlCopy(ctx, host); err != nil {
		return false, err
	}
	owner, name := m.s.ownerOf(host), host
	var held []wire.OrgRouteVersion
	if h := m.records.Host(host); h != nil {
		if h.Name != "" {
			name = h.Name
		}
		held = appliedOrgRoutes(h)
	}
	gone, err := m.records.RemoveHostIf(ctx, host, still)
	if err != nil || !gone {
		return gone, err
	}
	if err := m.s.forgetReleaseHost(ctx, host); err != nil {
		m.s.log("release key cleanup for " + host + " failed: " + err.Error())
	}
	// No more secrets go to it, and its person hears which it had (FR-026); its person
	// and the admins hear which org routes it held (#999).
	defer m.s.machineLeft(host, owner, name)
	defer m.s.orgRoutesLeft(host, owner, name, held)
	m.router.ForgetHost(host)
	m.s.copies.forget(host)
	// What it said it had from a catalogue (#2019, M5).
	_ = m.s.cfg.Store.Delete(ctx, governanceHostKey(host))
	// Its folders, which no list shows again (#3125); the sweep deletes one this misses.
	_ = m.s.cfg.Store.Delete(ctx, projectFoldersKey(host))
	// Its Agents versions (#5272).
	_ = m.s.cfg.Store.Delete(ctx, machineVersionsKey(host))
	// Its set-up (#5355).
	_ = m.s.cfg.Store.Delete(ctx, machineSetupKey(host))
	m.s.forgetCapacity(host)
	if m.s.providers != nil && m.s.providers.Kept() != nil {
		m.s.providers.Kept().Forget(host)
	}
	m.s.announce("hostRemoved", host, from.Client)
	m.s.log("host " + host + " removed")
	return true, nil
}

// hostRow is one machines/list row, as it stands now.
func (m *Methods) hostRow(h *records.MachineRecord) wire.ControlMachine {
	automatic := autoLabels(h, m.machineGroupLabel(h))
	return m.hostRowWithLabels(h, machineLabels(h, automatic), automatic)
}

func (m *Methods) hostRowWithLabels(h *records.MachineRecord, labels, automatic []string) wire.ControlMachine {
	described := m.router.Described(h.ID)
	state, _ := described["state"].(string)
	row := wire.ControlMachine{ID: wire.MachineRef(h.ID), Name: h.Name, Platform: h.Platform, Version: h.Version, State: state,
		Reach: "dialOut", MachineID: h.MachineID,
		Owner: optional(m.s.ownerOf(h.ID))}
	row.Roles = machineRoles(h)
	// The count of the last note, read with its state (#9035): a client keeps the newest.
	if seq, ok := described["seq"].(int64); ok {
		from, _ := described["seqFrom"].(string)
		row.Seq, row.SeqFrom = &seq, &from
	}
	row.Group, row.Environment = h.Group, h.Environment
	machineOS, machineArch := h.OSArch()
	row.Os, row.Arch = optional(wire.MachineOS(machineOS)), optional(wire.MachineArch(machineArch))
	row.Provider = optional(machineProvider(h))
	if raw, ok := h.Extra["implementation"]; ok {
		var impl string
		// An implementation that is not a string is not said.
		_ = json.Unmarshal(raw, &impl)
		row.Implementation = optional(impl)
	}
	row.Maturity = hostMaturity(h)
	if list := hostCapabilities(h); list != nil {
		row.Capabilities, row.Missing = list, wire.Missing(list, requiredNow(m.router.Team()).Host)
	} else if m.router.Team() {
		row.Missing = []string{wire.CapHostTeam1}
	}
	if !h.ControlOnly() {
		row.UpdateTo = updateTo(h.Version, m.s.cfg.Version)
	}
	if n, ok := m.s.capacityOf(h.ID); ok {
		level, at := n.level, wire.DateOf(n.at)
		row.Capacity, row.LoadPerCore5, row.CapacityAt = &level, n.load5, &at
	}
	row.Labels, row.AutoLabels = labels, automatic
	row.Workspace = m.router.Workspace(h.ID)
	row.Setup = m.s.machineSetup(context.Background(), h.ID)
	if m.s.tunnels != nil {
		row.Tunnel = m.s.tunnels.State(h.ID)
	}
	return row
}

// machineRoles is a machine's roles as the wire says them: always set, agents when none.
func machineRoles(h *records.MachineRecord) []string {
	if h.ControlOnly() || len(h.Roles) > 0 {
		return records.RolesOf(h)
	}
	return []string{records.RoleAgents}
}

// forget writes a client's tombstone, then ends its sessions and tells every window.
func (m *Methods) forget(ctx context.Context, id string, after time.Duration) error {
	if err := m.records.ForgetClient(ctx, id); err != nil {
		return err
	}
	m.forgotten(id, after)
	return nil
}

// forgotten ends the sessions of a client whose tombstone is written, and tells every window.
func (m *Methods) forgotten(id string, after time.Duration) {
	go func() {
		time.Sleep(after)
		m.router.ForgetClient(id)
		m.router.BroadcastControl("control/clientChanged", map[string]any{"client": id, "removed": true})
		m.s.tellHostClients()
	}()
}

// Admit is ControlMethods.admit: a client that has paired, saved over its tombstone when
// the same id was forgotten. Only a client that is new or renamed is said (#172). One that
// only connected again is NoteSeen's.
func (m *Methods) Admit(ctx context.Context, client *records.ClientRecord) error {
	said, err := m.admitOnce(ctx, *client)
	if err != nil {
		if err := m.records.Load(ctx); err != nil {
			return err
		}
		if said, err = m.admitOnce(ctx, *client); err != nil {
			return err
		}
	}
	if said {
		m.router.BroadcastControl("control/clientChanged", map[string]any{"client": client.ID})
		go m.s.tellHostClients()
	}
	return nil
}

// NoteSeen notes that a known client connected again. lastSeen is written at most hourly
// (R4): a connect is not a write. One forgotten meanwhile, here or at another copy, stays
// forgotten: unlike Admit, this never writes over its tombstone (#7308).
func (m *Methods) NoteSeen(ctx context.Context, id string) error {
	err := m.noteSeenOnce(ctx, id)
	if store.IsConflict(err) {
		if err = m.records.Load(ctx); err == nil {
			err = m.noteSeenOnce(ctx, id)
		}
	}
	return err
}

func (m *Methods) noteSeenOnce(ctx context.Context, id string) error {
	return m.records.ChangeClient(ctx, id, func(known *records.ClientRecord) bool {
		if known.LastSeen != nil && time.Since(known.LastSeen.Time) <= time.Hour {
			return false
		}
		now := records.Now()
		known.LastSeen = &now
		return true
	})
}

func (m *Methods) admitOnce(ctx context.Context, client records.ClientRecord) (bool, error) { //nolint:gocritic // hugeParam: it changes its own copy
	if m.records.Client(client.ID) != nil {
		renamed := false
		err := m.records.ChangeClient(ctx, client.ID, func(known *records.ClientRecord) bool {
			// Paired again after its key expired (#997): the new pairing's key and life.
			if client.Expires != nil && keyExpired(known.Expires, time.Now()) {
				known.PublicKey, known.Paired, known.Expires, known.Owner = client.PublicKey, client.Paired, client.Expires, client.Owner
				known.Name = client.Name
				renamed = true
				return true
			}
			stale := known.LastSeen == nil || time.Since(known.LastSeen.Time) > time.Hour
			renamed = known.Name != client.Name
			if !stale && !renamed {
				return false
			}
			now := records.Now()
			known.LastSeen = &now
			known.Name = client.Name
			return true
		})
		return renamed, err
	}
	if client.LastSeen == nil {
		now := records.Now()
		client.LastSeen = &now
	}
	return true, m.records.SaveClient(ctx, client)
}

// NoteEpoch is what a member said it holds of the endpoints (R16), written only when
// it changes. A member can stay connected for days, so a conflict with another copy's
// write is tried once more on the record as it is now (#7122); another failure is let go
// until the next connection says the epoch again.
func (m *Methods) NoteEpoch(ctx context.Context, id controllink.Identity, epoch int) {
	err := m.noteEpochOnce(ctx, id, epoch)
	if store.IsConflict(err) {
		if err = m.records.Load(ctx); err == nil {
			err = m.noteEpochOnce(ctx, id, epoch)
		}
	}
	if err != nil {
		m.s.log(fmt.Sprintf("could not note the epoch of %c:%s: %v", id.Kind, id.ID, err))
	}
}

func (m *Methods) noteEpochOnce(ctx context.Context, id controllink.Identity, epoch int) error {
	note := func(known **int) bool {
		if *known != nil && **known == epoch {
			return false
		}
		*known = &epoch
		return true
	}
	switch id.Kind {
	case 'c':
		return m.records.ChangeClient(ctx, id.ID, func(c *records.ClientRecord) bool { return note(&c.KnownEpoch) })
	case 'h':
		return m.records.ChangeHost(ctx, id.ID, func(h *records.MachineRecord) bool { return note(&h.KnownEpoch) })
	}
	return nil
}

// setPushToken is clients/setPushToken (#1460): a device's own APNs token, kept in its
// own record. Only the device itself sets it, over its own session: there is no client
// to name. A window or a browser has nothing to push to.
func (m *Methods) setPushToken(ctx context.Context, client string, request wire.PushToken) error {
	var token *records.PushToken
	if request.Token != nil && *request.Token != "" {
		hex := strings.ToLower(*request.Token)
		if !apns.ValidToken(hex) {
			return fail(invalidParams, "That is not a push token.")
		}
		if request.Environment != wire.PushEnvironmentDevelopment && request.Environment != wire.PushEnvironmentProduction {
			return fail(invalidParams, "A push token is from development or production.")
		}
		token = &records.PushToken{Token: hex, Environment: string(request.Environment)}
	}
	for try := 0; ; try++ {
		record := m.records.Client(client)
		if record == nil {
			return fail(invalidParams, "This client is not paired.")
		}
		if !record.IsDevice() {
			return fail(notSupported, "Only an iPhone or an iPad gets pushes.")
		}
		if samePushToken(record.PushToken, token) {
			return nil
		}
		err := m.records.ChangeClient(ctx, client, func(c *records.ClientRecord) bool {
			c.PushToken = token
			return true
		})
		var conflict *store.ConflictError
		if !errors.As(err, &conflict) || try > 0 {
			return err
		}
		// Another copy wrote it first: read it again and try once more.
		if err := m.records.Load(ctx); err != nil {
			return err
		}
	}
}

// setActivityToken is clients/setActivityToken (#1744): the push token of one session's
// Live Activity on the device, kept in its own record beside its APNs token, as only it
// may set. A new token for the session takes the old one's place; no token takes it away.
// Those older than an activity lives, and the oldest past MostActivityTokens, go.
func (m *Methods) setActivityToken(ctx context.Context, client string, request wire.ActivityToken) error {
	agent := strings.ToUpper(string(request.AgentID))
	if !records.IsUUID(agent) {
		return fail(invalidParams, "That is not a session.")
	}
	var token *records.ActivityToken
	if request.Token != nil && *request.Token != "" {
		hex := strings.ToLower(*request.Token)
		if !apns.ValidToken(hex) {
			return fail(invalidParams, "That is not a push token.")
		}
		if request.Environment != wire.PushEnvironmentDevelopment && request.Environment != wire.PushEnvironmentProduction {
			return fail(invalidParams, "A push token is from development or production.")
		}
		token = &records.ActivityToken{Agent: agent, Token: hex, Environment: string(request.Environment),
			StartedAt: request.StartedAt, SetAt: records.Now()}
	}
	for try := 0; ; try++ {
		record := m.records.Client(client)
		if record == nil {
			return fail(invalidParams, "This client is not paired.")
		}
		if !record.IsDevice() {
			return fail(notSupported, "Only an iPhone or an iPad shows Live Activities.")
		}
		next := withActivityToken(record.ActivityTokens, agent, token, time.Now())
		if slices.Equal(next, record.ActivityTokens) {
			return nil
		}
		err := m.records.ChangeClient(ctx, client, func(c *records.ClientRecord) bool {
			c.ActivityTokens = withActivityToken(c.ActivityTokens, agent, token, time.Now())
			return true
		})
		var conflict *store.ConflictError
		if !errors.As(err, &conflict) || try > 0 {
			return err
		}
		if err := m.records.Load(ctx); err != nil {
			return err
		}
	}
}

// activityLife is the longest a Live Activity shows: eight hours, and four more ended.
const activityLife = 12 * time.Hour

// withActivityToken is the list with the session's token put last (or taken out when
// nil), and the old and the extra ones dropped.
func withActivityToken(list []records.ActivityToken, agent string, token *records.ActivityToken, now time.Time) []records.ActivityToken {
	var out []records.ActivityToken
	for _, t := range list {
		if t.Agent != agent && now.Sub(t.SetAt.Time) < activityLife {
			out = append(out, t)
		}
	}
	if token != nil {
		// The same token for the same session is not news: it keeps its first SetAt.
		for _, t := range list {
			if t.Agent == agent && t.Token == token.Token && t.Environment == token.Environment && t.StartedAt == token.StartedAt {
				token = &t
			}
		}
		out = append(out, *token)
	}
	if len(out) > records.MostActivityTokens {
		out = out[len(out)-records.MostActivityTokens:]
	}
	return out
}

// setWebPush is clients/setWebPush (#1486): a browser's own Web Push subscription, kept
// in its own record, as setPushToken keeps a device's APNs token. Only the browser itself
// sets it, over its own session.
func (m *Methods) setWebPush(ctx context.Context, client string, request wire.WebPushSubscription) error {
	var subscription *records.WebPushSubscription
	if request.Endpoint != nil && *request.Endpoint != "" {
		if m.s.webPush == nil {
			return fail(notSupported, "This control plane sends no Web Push: it has no VAPID key.")
		}
		if len(*request.Endpoint) > 2048 || !webpush.KnownService(*request.Endpoint) {
			return fail(invalidParams, "A push endpoint is an https address at a browser's push service.")
		}
		var p256dh, auth []byte
		if request.P256dh != nil {
			p256dh, _ = base64.RawURLEncoding.DecodeString(strings.TrimRight(*request.P256dh, "="))
		}
		if request.Auth != nil {
			auth, _ = base64.RawURLEncoding.DecodeString(strings.TrimRight(*request.Auth, "="))
		}
		subscription = &records.WebPushSubscription{Endpoint: *request.Endpoint, P256dh: p256dh, Auth: auth}
		if _, err := webpush.Seal(webPushOf(subscription), nil); err != nil {
			return fail(invalidParams, "Those are not a browser's push keys.")
		}
	}
	for try := 0; ; try++ {
		record := m.records.Client(client)
		if record == nil {
			return fail(invalidParams, "This client is not paired.")
		}
		if record.Kind != records.KindBrowser {
			return fail(notSupported, "Only a browser gets Web Push.")
		}
		if sameWebPush(record.WebPush, subscription) {
			return nil
		}
		err := m.records.ChangeClient(ctx, client, func(c *records.ClientRecord) bool {
			c.WebPush = subscription
			return true
		})
		var conflict *store.ConflictError
		if !errors.As(err, &conflict) || try > 0 {
			return err
		}
		// Another copy wrote it first: read it again and try once more.
		if err := m.records.Load(ctx); err != nil {
			return err
		}
	}
}

func sameWebPush(a, b *records.WebPushSubscription) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Endpoint == b.Endpoint && bytes.Equal(a.P256dh, b.P256dh) && bytes.Equal(a.Auth, b.Auth)
}

func samePushToken(a, b *records.PushToken) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// startsWork is what a machine says that starts work or uses its person's access, refused
// while its person is suspended (D13). What it says to stop their work still goes. One a
// line, sorted (#2020).
var startsWork = methodSet(
	"backups/commit",
	"backups/upload",
	"links/check",
	"machine/offerSecret",
	"machine/pairWebPage",
	"workflows/claimRun",
	"workflows/trigger",
)

func (m *Methods) HostSaid(host, method string, params json.RawMessage) (any, error) {
	ctx := context.Background()
	if startsWork[method] && m.s.suspended(m.s.ownerOf(host)) {
		return nil, fail(personSuspended, "This machine's person was suspended by their organisation.")
	}
	if answer, ok, err := m.hostReported(ctx, host, method, params); ok {
		return answer, err
	}
	switch method {
	case "control/ping":
		return map[string]any{}, nil
	case "user/setAgentConfigFile":
		return nil, agentConfigFileRefused()
	case "machine/hello":
		hello, err := require[wire.MachineHello](params, "MachineHello")
		if err != nil {
			return nil, err
		}
		// What this control plane can do, so the host asks only what it answers (#4100), and
		// the public address its uplink comes from (#7493).
		if err := m.hello(ctx, host, hello); err != nil {
			return nil, err
		}
		m.s.forgetProjectWaits(host)
		return m.helloAnswer(host), nil
	case "attention/need":
		m.s.heard(host, params)
		return map[string]any{}, nil
	case "notices/take":
		return m.takeNotice(ctx, host, params)
	case "user/setPolicy":
		return m.setYourPolicy(ctx, host, params)
	case "machine/orgRoutesAgain":
		m.s.orgRoutesAgain(host)
		return map[string]any{}, nil
	case wire.CallMachinePairWebPage.Name:
		return m.pairWebPage(ctx, host)
	case "machine/lockAdd", "machine/lockAgain", "machine/lockJoin", "machine/lockJoinReveal":
		return m.hostLockMethod(ctx, host, method, params)
	case wire.CallMachineSecretKey.Name, wire.CallMachineSecretRelease.Name:
		return m.secretReleaseMethod(ctx, host, method, params)
	case "multiplier/count":
		return m.countMultiplier(ctx, host, params)
	case "usage/rollup":
		return m.keepUsageRollup(ctx, host, params)
	case wire.CallApprovalsList.Name:
		person := m.s.ownerOf(host)
		return m.s.listApprovals(ctx, person)
	case wire.CallApprovalsPut.Name:
		// A person's approvals (#5462): signed by the machine, sent to the person's others.
		put, err := require[wire.PersonApprovalsPut](params, "PersonApprovalsPut")
		if err != nil {
			return nil, err
		}
		return m.s.putApprovals(ctx, host, put)
	case wire.CallBusPublish.Name:
		// The event bus (#4729): events this machine recorded, envelope only.
		publish, err := require[wire.BusPublish](params, "BusPublish")
		if err != nil {
			return nil, err
		}
		return m.s.busPublish(ctx, host, publish, time.Now())
	case wire.CallBusProjectLease.Name, wire.CallBusProjectPolls.Name, wire.CallBusProjectCommit.Name,
		wire.CallBusProjectSubscribe.Name, wire.CallWorkflowsSyncProjectEvents.Name:
		return m.hostProjectEvents(ctx, host, method, params)
	case wire.CallProjectsRecordUserRefusal.Name:
		// The project leader says it refused a call to a user connector (#10276).
		return m.hostRecordUserRefusal(ctx, host, params)
	case wire.CallProjectsUserGrants.Name, wire.CallProjectsOwnerLock.Name:
		// A machine of the project's owner reads the grants before it calls a user connector (#10246);
		// a machine that an owner's grant names reads its own grants and the owner's lock (#10307).
		return m.hostUserGrantRead(ctx, host, method, params)
	case wire.CallProjectsMemberLock.Name:
		// A machine of the project owner reads another member's lock, to show the owner that
		// member's machines and key fingerprints (#10308).
		request, err := require[wire.UserConnectorMemberMachinesRequest](params, "UserConnectorMemberMachinesRequest")
		if err != nil {
			return nil, err
		}
		return m.s.hostMemberLock(ctx, host, &request)
	case wire.CallProjectsRecordCallApproval.Name:
		// The leader machine's call approval for a user connector tool that needs Ask (#10284).
		return m.s.recordCallApprovalFrom(ctx, host, params)
	case wire.CallProjectsLeaderCall.Name:
		// A sealed user connector call for the project leader machine (#10246): relayed, never read.
		relay, err := require[wire.UserConnectorRelay](params, "UserConnectorRelay")
		if err != nil {
			return nil, err
		}
		return m.s.leaderCall(ctx, host, &relay)
	case wire.CallBusLease.Name:
		// Producer leases (#4731): which machine polls each server's poll.
		lease, err := require[wire.BusLease](params, "BusLease")
		if err != nil {
			return nil, err
		}
		return m.s.busLeaseCall(ctx, host, lease, time.Now())
	case wire.CallBusWant.Name:
		// Wanted polls (#8311): the polls this machine cannot make, for another to make.
		want, err := require[wire.BusWant](params, "BusWant")
		if err != nil {
			return nil, err
		}
		return m.s.busWantCall(ctx, host, want, time.Now())
	case wire.CallConnectorsWhatsAppPlatformPrepare.Name, wire.CallConnectorsWhatsAppPlatformRegister.Name, wire.CallConnectorsWhatsAppPlatformAccess.Name, wire.CallConnectorsSlackPlatformPrepare.Name, wire.CallConnectorsSlackPlatformRegister.Name, wire.CallConnectorsGithubPlatformAccess.Name, wire.CallConnectorsGithubPlatformPrepare.Name, wire.CallConnectorsGithubPlatformRegister.Name:
		return m.hostPlatformConnection(ctx, host, method, params)
	case wire.CallBusSubscribe.Name:
		sub, err := require[wire.BusSubscribe](params, "BusSubscribe")
		if err != nil {
			return nil, err
		}
		return m.s.busSubscribe(host, sub)
	case "workflows/claimRun":
		claim, err := require[wire.WorkflowClaim](params, "WorkflowClaim")
		if err != nil {
			return nil, err
		}
		return m.s.claimRun(ctx, host, claim, time.Now())
	case "workflows/trigger":
		return m.triggerWorkflow(ctx, host, params)
	case "links/check":
		// May a channel message start work (#1762, FR-037)?
		sender, err := require[wire.ChannelSender](params, "ChannelSender")
		if err != nil {
			return nil, err
		}
		return m.s.links.check(ctx, sender)
	case "machine/accounts":
		return m.machineAccounts(ctx, host, params)
	case wire.CallMachineOfferSecret.Name:
		return m.offerSecret(ctx, host, params)
	case wire.CallMachineSecretClients.Name:
		return m.secretClients(host)
	case "machine/secretOps":
		// What the machine's agents did with its person's secrets (#4156): the audit keeps each.
		request, err := require[wire.MachineSecretOpsCall](params, "MachineSecretOpsCall")
		if err != nil {
			return nil, err
		}
		owner := m.s.ownerOf(host)
		m.s.auditSecretOps(host, owner, request.Ops)
		m.s.noteSecretInfo(host, owner, request.Ops, request.Held, request.Held != nil)
		return wire.Empty{}, nil
	case wire.CallMachineSessionAdmission.Name:
		request, err := require[sessionadmission.Request](params, "SessionAdmission")
		if err != nil {
			return nil, err
		}
		return m.s.projectAdmission(ctx, host, &request)
	case "machine/machines", "machine/status", "machine/installProgress":
		return m.machineProviders(host, method, params)
	case "backups/stored", "backups/upload", "backups/commit", "backups/download":
		return m.backupsSaid(host, method, params)
	}
	return nil, notFound(method)
}

// hostReported answers what a machine reports for the control plane to keep: its capacity,
// set-up, applied policy and routes, turns, catalogue, projects, builds, deploys and lineage.
// ok is false for any other method.
func (m *Methods) hostReported(ctx context.Context, host, method string, params json.RawMessage) (answer any, ok bool, err error) {
	switch method {
	case wire.CallMachineCapacity.Name:
		report, err := require[wire.CapacityReport](params, "CapacityReport")
		if err != nil {
			return nil, true, err
		}
		m.s.noteCapacity(host, report, time.Now())
		return wire.Empty{}, true, nil
	case wire.CallMachineSetupStep.Name:
		// A step of the installer on the machine (#5355).
		report, err := require[wire.MachineSetupReport](params, "MachineSetupReport")
		if err != nil {
			return nil, true, err
		}
		return map[string]any{}, true, m.s.setupStep(ctx, host, report)
	case wire.CallMachineSetupScript.Name:
		p, err := require[wire.MachineSetupScriptRead](params, "MachineSetupScriptRead")
		if err != nil {
			return nil, true, err
		}
		result, err := m.s.setupScript(ctx, host, p)
		return result, true, err
	case wire.CallMachineStoreSetupScript.Name:
		p, err := require[wire.SetupScriptDelivery](params, "SetupScriptDelivery")
		if err != nil {
			return nil, true, err
		}
		return wire.Empty{}, true, m.s.storeSetupScript(ctx, host, p)
	case wire.CallMachineSetupWork.Name:
		work, err := m.s.setupWork(ctx, host)
		return work, true, err
	case "machine/policyApplied":
		applied, err := require[wire.PolicyApplied](params, "PolicyApplied")
		if err != nil {
			return nil, true, err
		}
		return map[string]any{}, true, m.s.policyApplied(ctx, host, applied)
	case "machine/orgRoutesApplied":
		applied, err := require[wire.OrgRoutesApplied](params, "OrgRoutesApplied")
		if err != nil {
			return nil, true, err
		}
		return map[string]any{}, true, m.s.orgRoutesApplied(ctx, host, applied)
	case "attention/turn":
		turn, err := require[wire.AttentionTurn](params, "AttentionTurn")
		if err != nil {
			return nil, true, err
		}
		m.s.turnMoved(turn)
		return map[string]any{}, true, nil
	case "governance/report":
		report, err := require[wire.MachineCatalog](params, "MachineCatalog")
		if err != nil {
			return nil, true, err
		}
		return map[string]any{}, true, m.s.keepGovernanceReport(ctx, host, report, time.Now())
	case wire.CallProjectsChatQuestion.Name:
		return wire.Empty{}, true, m.s.postProjectChatQuestionReport(ctx, host, params)
	case wire.CallProjectsCheckAction.Name:
		request, err := require[wire.ConnectorActionCheck](params, "ConnectorActionCheck")
		if err != nil {
			return nil, true, err
		}
		level, err := m.s.checkProjectConnectorAction(ctx, host, &request)
		return level, true, err
	case "projects/connectors":
		request, err := require[wire.ProjectScope](params, "ProjectScope")
		if err != nil {
			return nil, true, err
		}
		answer, err := m.s.machineProjectConnectors(ctx, host, deref(request.Project))
		return answer, true, err
	case "projects/joined":
		joined, err := require[wire.ProjectsJoined](params, "ProjectsJoined")
		if err != nil {
			return nil, true, err
		}
		answer, err := m.s.keepJoined(ctx, host, joined)
		return answer, true, err
	case wire.CallBuildsSync.Name:
		sync, err := require[wire.BuildsSync](params, "BuildsSync")
		if err != nil {
			return nil, true, err
		}
		answer, err := m.s.keepBuildsSync(ctx, host, sync, m.s.now())
		return answer, true, err
	case wire.CallArtifactsDocument.Name:
		answer, err := m.artifactDocument(ctx, host, params)
		return answer, true, err
	case wire.CallArtifactsAgent.Name:
		answer, err := m.artifactAgent(ctx, host, params)
		return answer, true, err
	case wire.CallDeploysPinArtifacts.Name:
		answer, err := m.pinDeployArtifacts(ctx, host, params)
		return answer, true, err
	case wire.CallDeploysSync.Name:
		sync, err := require[wire.DeploysSync](params, "DeploysSync")
		if err != nil {
			return nil, true, err
		}
		answer, err := m.s.keepDeploysSync(ctx, host, sync, time.Now())
		return answer, true, err
	case "lineage/sync":
		sync, err := require[wire.LineageSync](params, "LineageSync")
		if err != nil {
			return nil, true, err
		}
		answer, err := m.s.keepLineageSync(ctx, host, sync, time.Now())
		return answer, true, err
	}
	return nil, false, nil
}

// takeNotice is notices/take: the person's one bucket of notices, for every machine of
// theirs (#2859).
func (m *Methods) takeNotice(ctx context.Context, host string, params json.RawMessage) (any, error) {
	limits, err := require[wire.NoticeLimits](params, "NoticeLimits")
	if err != nil {
		return nil, err
	}
	if m.s.users == nil {
		return nil, fail(notSupported, "This control plane keeps no user settings.")
	}
	return m.s.users.TakeNotice(ctx, m.s.ownerOf(host), limits)
}

// setYourPolicy is user/setPolicy. Your layer changed on its keeper (#2957, research R11):
// stored as the part policy, and pushed on to the person's other machines. Only the keeper
// may set it: a machine named elsewhere in the signed layer is refused notKeeper.
func (m *Methods) setYourPolicy(ctx context.Context, host string, params json.RawMessage) (any, error) {
	signed, err := require[wire.SignedYourPolicy](params, "SignedYourPolicy")
	if err != nil {
		return nil, err
	}
	if m.s.users == nil {
		return nil, fail(notSupported, "This control plane keeps no user settings.")
	}
	decoded, derr := base64.StdEncoding.DecodeString(signed.Policy)
	var policy wire.YourPolicy
	if derr != nil || json.Unmarshal(decoded, &policy) != nil {
		return nil, fail(invalidParams, "The policy is not a signed YourPolicy.")
	}
	if policy.Keeper != host {
		return nil, fail(notKeeper, "Only %s keeps your policy.", policy.Keeper)
	}
	user := m.s.ownerOf(host)
	changed, err := m.s.users.SetPolicy(ctx, user, signed)
	if err != nil {
		return nil, userFailure(err)
	}
	if changed {
		m.s.userChanged(user, []wire.UserSettingsPartName{wire.UserSettingsPartNamePolicy}, false, host)
	}
	return map[string]any{}, nil
}

// countMultiplier is multiplier/count. An older host sends {}: its weeks are UTC's, and its
// baseline is 1.4.
func (m *Methods) countMultiplier(ctx context.Context, host string, params json.RawMessage) (any, error) {
	var count wire.MultiplierCountParams
	if len(params) > 0 {
		_ = json.Unmarshal(params, &count)
	}
	var prs float64
	if count.PrsPerWeek != nil {
		prs = *count.PrsPerWeek
	}
	return m.s.multiplierCount(ctx, host, zoneOf(count.TimeZone), lineage.BaselineOf(prs, ""), time.Now())
}

// keepUsageRollup is usage/rollup: it keeps the machine's usage, and weighs a bot's spend
// against its caps.
func (m *Methods) keepUsageRollup(ctx context.Context, host string, params json.RawMessage) (any, error) {
	rollup, err := require[wire.UsageRollup](params, "UsageRollup")
	if err != nil {
		return nil, err
	}
	if err := m.s.keepRollup(ctx, host, rollup, time.Now()); err != nil {
		return nil, err
	}
	// A bot's spend against its caps (#1761, FR-033).
	if owner := m.s.ownerOf(host); m.s.isBot(owner) {
		go m.s.checkCaps(owner)
	}
	// Everyone's spend against the Stop budgets (#5522), at most once a minute.
	m.s.checkBudgetsNow(ctx, time.Now())
	return map[string]any{}, nil
}

// triggerWorkflow is workflows/trigger: a team event, sent once by the control plane
// (#2011, FR-035).
func (m *Methods) triggerWorkflow(ctx context.Context, host string, params json.RawMessage) (any, error) {
	trigger, err := require[wire.TeamTrigger](params, "TeamTrigger")
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(trigger.Workflow) == "" || strings.TrimSpace(trigger.Trigger) == "" {
		return nil, fail(invalidParams, "Say the workflow and the trigger.")
	}
	return m.s.teamTrigger(ctx, host, trigger, time.Now())
}

// machineAccounts is machine/accounts, for an agent on the machine (#3967): it adds and
// removes the accounts, which are its person's, as their secrets are.
func (m *Methods) machineAccounts(ctx context.Context, host string, params json.RawMessage) (any, error) {
	request, err := require[wire.MachineAccountsCall](params, "MachineAccountsCall")
	if err != nil {
		return nil, err
	}
	user := m.s.ownerOf(host)
	listed, changed, err := m.s.users.AddAccounts(ctx, user, request.Add, time.Now())
	if err != nil {
		return nil, userFailure(err)
	}
	if len(request.Remove) > 0 {
		// Only an agent the person said yes to, or one that added them, gets here (#5253): agentsd asks.
		var removed int
		if listed, removed, err = m.s.users.RemoveAccounts(ctx, user, request.Remove); err != nil {
			return nil, userFailure(err)
		}
		changed = changed || removed > 0
	}
	m.s.auditAccountOps(host, user, request.Ops)
	m.s.noteAccountOps(user, request.Ops, wire.DateOf(time.Now()))
	if changed {
		m.s.userChanged(user, []wire.UserSettingsPartName{wire.UserSettingsPartNameAccounts}, false, host)
	}
	return listed, nil
}

// machineProviders is what a machine says to the machine providers. With none, a status or
// install progress is let go and the rest are refused.
func (m *Methods) machineProviders(host, method string, params json.RawMessage) (any, error) {
	if m.s.providers == nil {
		if method == "machine/status" || method == "machine/installProgress" {
			return map[string]any{}, nil
		}
		return nil, m.s.providersOff()
	}
	return m.s.providers.HostSaid(host, method, params)
}

// backupsSaid is a machine's backups call. An upload or a commit is refused while the
// control plane moves to another machine.
func (m *Methods) backupsSaid(host, method string, params json.RawMessage) (any, error) {
	m.mu.Lock()
	frozen := m.frozen
	m.mu.Unlock()
	if frozen && (method == "backups/upload" || method == "backups/commit") {
		return nil, fail(storeUnavailable, "The control plane is moving to another machine. Back up again in a minute.")
	}
	return m.s.backups.said(method, host, params)
}

// hello is machine/hello: what the host says it is now, written only when it changed
// something, and the home host settled.
func (m *Methods) hello(ctx context.Context, host string, hello wire.MachineHello) error { //nolint:gocritic // hugeParam: a closure or goroutine keeps its copy
	known := m.records.Host(host)
	if err := m.s.refuseMovedHello(known, hello.MachineID); err != nil {
		return err
	}
	changed := known == nil
	if known == nil {
		record := records.MachineRecord{ID: host, Name: host}
		applyHello(&record, &hello)
		if err := m.records.SaveHost(ctx, record); err != nil {
			return err
		}
	} else {
		// Changed on the record as it is when written: a connect noting its epoch at the
		// same moment is kept (#1763).
		err := m.records.ChangeHost(ctx, host, func(record *records.MachineRecord) bool {
			before := *record
			applyHello(record, &hello)
			changed = !sameHost(&before, record)
			return changed
		})
		if err != nil {
			return err
		}
	}
	moved, err := m.settleHomeHost(ctx, host, &hello)
	if err != nil {
		return err
	}
	if moved {
		changed = true
	}
	// A suspended person's machine that cannot stop their work is refused (#1002, FR-018).
	if err := m.s.refuseSuspendedHost(host, hello.Capabilities); err != nil {
		return err
	}
	m.noteCapabilities(host, hello.Capabilities, hello.Version)
	m.router.SetControlAddress(host, validControlAddress(hello.Control))
	// A new version is an observed deploy (#5272); a store that does not take it costs the
	// hello nothing.
	if err := m.s.noteVersion(ctx, host, hello.Version, time.Now()); err != nil {
		m.s.log("could not keep " + host + "'s version: " + err.Error())
	}
	if changed {
		m.router.HostChanged(host, nil)
	}
	m.s.tellHostClients(host)
	m.s.sendMachineEnvironment(host)
	m.sendAtJoin(host)
	return nil
}

// applyHello writes what a host's hello says onto its record.
func applyHello(record *records.MachineRecord, hello *wire.MachineHello) {
	record.Version = hello.Version
	record.Platform = hello.Platform
	record.SetOSArch(hello.Os, hello.Arch)
	mid := hello.MachineID
	record.MachineID = &mid
	if hello.Name != nil {
		record.Name = *hello.Name
	}
	// Which language the host is written in (#1134), kept beside the record's own fields
	// so a Swift copy keeps it too.
	setHelloExtra(record, "implementation", deref(hello.Implementation))
	// The key its ssh signs in with, shown with a provider it carries (#8093).
	setHelloExtra(record, records.SSHPublicKeyExtra, deref(hello.SshPublicKey))
	*record = withCapabilities(*record, hello.Capabilities, hello.Maturity)
}

// setHelloExtra keeps a string a hello said in the record's Extra, or takes it out when the
// hello said none. The map is copied: the record read may be shared.
func setHelloExtra(record *records.MachineRecord, key, value string) {
	if _, had := record.Extra[key]; value == "" && !had {
		return
	}
	extra := records.Extra{}
	for k, v := range record.Extra {
		if k != key {
			extra[k] = v
		}
	}
	if value != "" {
		raw, _ := json.Marshal(value)
		extra[key] = raw
	}
	record.Extra = extra
}

// settleHomeHost makes the host the home host when it should be, and says whether it did.
// The home host is where a device's plain connection goes: the host on the control
// plane's own machine, or, on a control plane with none, the first host to join until
// one on its machine does.
func (m *Methods) settleHomeHost(ctx context.Context, host string, hello *wire.MachineHello) (bool, error) {
	settings := m.records.Settings()
	if settings == nil {
		return false, nil
	}
	onThisMachine := hello.MachineID == settings.MachineID
	homeIsHere := false
	if settings.HomeHost != nil {
		if h := m.records.Host(*settings.HomeHost); h != nil && h.MachineID != nil && *h.MachineID == settings.MachineID {
			homeIsHere = true
		}
	}
	if settings.HomeHost == nil || (onThisMachine && *settings.HomeHost != host && !homeIsHere) {
		if _, err := m.records.ChangeSettings(ctx, func(s *records.Settings) { s.HomeHost = &host }); err != nil {
			return false, err
		}
		m.router.SetHomeHost(host)
		return true, nil
	}
	return false, nil
}

// sendAtJoin sends a host what it gets at every join, after its hello.
func (m *Methods) sendAtJoin(host string) {
	// Whether its person is suspended, before anything they set (#1002, FR-018).
	m.s.sendUserSuspended(host)
	// Its person's settings and secrets, at every join (#1760, FR-024).
	go m.s.sendUserSettings(host, true)
	// Its person's machine lock, at every join (#3399).
	go m.s.sendLock(host, true)
	// The organisation's policy, or none, at every join (#998, FR-006).
	go m.s.sendPolicy(host, true)
	// The organisation's routes it may use, or none, at every join (#999, FR-005).
	go m.s.sendOrgRoutes(host, true)
	// The release it names, for a Mac's Agents Host to update itself to (#2178).
	go m.s.sendRelease(host)
	// Its user, their kind and labels (#1761); a bot's cap is weighed again.
	go func() {
		m.s.sendHostUser(host)
		if owner := m.s.ownerOf(host); m.s.isBot(owner) {
			m.s.checkCaps(owner)
			// What waited for a bot's machine (#2011, FR-034).
			m.s.botMachineJoined(host)
		}
	}()
}

func sameHost(a, b *records.MachineRecord) bool {
	x, _ := records.Encode(*a)
	y, _ := records.Encode(*b)
	return bytes.Equal(x, y)
}

// readJoinFile is HostJoinFile.read: how this Mac's host's join stands, from its root's
// control-join.json, while the process that wrote it lives.
func readJoinFile(file string) *MachineJoinStatus {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil
	}
	var read struct {
		PID    int `json:"pid"`
		Status struct {
			Member    bool      `json:"member"`
			Connected bool      `json:"connected"`
			Problem   *string   `json:"problem"`
			At        time.Time `json:"at"`
		} `json:"status"`
	}
	if json.Unmarshal(data, &read) != nil {
		return nil
	}
	if err := syscall.Kill(read.PID, 0); err != nil && err != syscall.EPERM {
		return nil
	}
	return &MachineJoinStatus{Member: read.Status.Member, Connected: read.Status.Connected, Problem: read.Status.Problem,
		At: dateOf(read.Status.At)}
}

// pairWebPage is a one-time browser code for the agent browser that host's agentsd launched
// (#4214), as the web page's address with #code=, so an agent can use the web page with no
// person. Only the machine on this control plane's own Mac may ask, while the page is
// served: its browser is the one that reaches localhost. The code is the machine's
// person's, as a code from Open in Browser is, and like any browser code it pairs only
// from the page.
func (m *Methods) pairWebPage(ctx context.Context, host string) (*wire.WebPagePairing, error) {
	settings, record := m.records.Settings(), m.records.Host(host)
	if m.s.cfg.Hosted || settings == nil || record == nil || record.MachineID == nil || *record.MachineID != settings.MachineID {
		return nil, fail(notSupported, "Only the machine this control plane runs on pairs its browser with the web page.")
	}
	port := m.s.WebPort()
	if port == 0 {
		return nil, fail(notSupported, "This control plane serves no web page: turn on Serve Agents to browsers on this Mac in Settings ▸ Control plane.")
	}
	shown, err := m.s.codes.Issue(withCodeOwner(ctx, m.s.ownerOf(host)), false, true, webPageCodeLifetime)
	if err != nil {
		return nil, err
	}
	return &wire.WebPagePairing{URL: web.OriginFor(port) + "/#code=" + url.QueryEscape(shown.Text)}, nil
}

// webPageCodeLifetime is how long pairWebPage's code works: the agent browser opens it at once.
const webPageCodeLifetime = 2 * time.Minute

func (m *Methods) hostPlatformConnection(ctx context.Context, host, method string, params json.RawMessage) (any, error) {
	switch method {
	case wire.CallConnectorsWhatsAppPlatformPrepare.Name:
		return m.s.prepareWhatsAppPlatform(host)
	case wire.CallConnectorsWhatsAppPlatformRegister.Name:
		request, err := require[wire.WhatsAppPlatformRegister](params, "WhatsAppPlatformRegister")
		if err != nil {
			return nil, err
		}
		return m.s.registerWhatsAppPlatform(ctx, host, &request)
	case wire.CallConnectorsWhatsAppPlatformAccess.Name:
		request, err := require[wire.WhatsAppPlatformAccess](params, "WhatsAppPlatformAccess")
		if err != nil {
			return nil, err
		}
		return wire.Empty{}, m.s.whatsAppPlatformAccess(ctx, host, request)
	case wire.CallConnectorsSlackPlatformPrepare.Name:
		return m.s.prepareSlackPlatform(host)
	case wire.CallConnectorsSlackPlatformRegister.Name:
		request, err := require[wire.SlackPlatformRegister](params, "SlackPlatformRegister")
		if err != nil {
			return nil, err
		}
		return m.s.registerSlackPlatform(ctx, host, &request)
	case wire.CallConnectorsGithubPlatformAccess.Name:
		request, err := require[wire.GitHubPlatformAccess](params, "GitHubPlatformAccess")
		if err != nil {
			return nil, err
		}
		return m.s.gitHubPlatformAccess(ctx, host, request)
	case wire.CallConnectorsGithubPlatformPrepare.Name:
		return m.s.prepareGitHubPlatform(host)
	case wire.CallConnectorsGithubPlatformRegister.Name:
		register, err := require[wire.GitHubPlatformRegister](params, "GitHubPlatformRegister")
		if err != nil {
			return nil, err
		}
		return m.s.registerGitHubPlatform(ctx, host, &register)
	default:
		return nil, fail(methodNotFound, "This is not a project connector method.")
	}
}

func (m *Methods) hostProjectEvents(ctx context.Context, host, method string, params json.RawMessage) (any, error) {
	switch method {
	case wire.CallBusProjectLease.Name:
		request, err := require[wire.ProjectEventLeaseRequest](params, "ProjectEventLeaseRequest")
		if err != nil {
			return nil, err
		}
		return m.s.projectEventLease(ctx, host, request)
	case wire.CallBusProjectPolls.Name:
		request, err := require[wire.ProjectEventLeaseRequest](params, "ProjectEventLeaseRequest")
		if err != nil {
			return nil, err
		}
		return m.s.projectConnectorPolls(ctx, host, request)
	case wire.CallBusProjectCommit.Name:
		request, err := require[wire.ProjectEventBatch](params, "ProjectEventBatch")
		if err != nil {
			return nil, err
		}
		if !m.s.cfg.ProjectEvents {
			return nil, fail(storeUnavailable, "Project events are unavailable.")
		}
		project, err := m.s.readEventProject(ctx, request.Scope.ProjectId)
		if err != nil {
			return nil, err
		}
		if !m.s.canHearProjectEvents(host, project, request.Scope.OrganisationId) {
			return nil, fail(notPermitted, "This machine cannot commit events for the project.")
		}
		joined, err := m.s.eventFolderIsOnHost(ctx, host, request.Scope.ProjectId, request.FolderId)
		if err != nil {
			return nil, err
		}
		if !joined {
			return nil, fail(notPermitted, "This folder is not registered in the project.")
		}
		return m.s.commitProjectEventBatch(ctx, host, &request)
	case wire.CallBusProjectSubscribe.Name:
		sub, err := require[wire.ProjectEventSubscribe](params, "ProjectEventSubscribe")
		if err != nil {
			return nil, err
		}
		return m.s.subscribeProjectWaits(ctx, host, sub)
	case wire.CallWorkflowsSyncProjectEvents.Name:
		sync, err := require[wire.ProjectWorkflowSync](params, "ProjectWorkflowSync")
		if err != nil {
			return nil, err
		}
		return wire.Empty{}, m.s.syncProjectWorkflows(ctx, host, sync)
	default:
		return nil, fail(methodNotFound, "This is not a project connector method.")
	}
}

func (m *Methods) hostRecordUserRefusal(ctx context.Context, host string, params json.RawMessage) (any, error) {
	request, err := require[wire.UserConnectorRefusalSet](params, "UserConnectorRefusalSet")
	if err != nil {
		return nil, err
	}
	return wire.Empty{}, m.s.recordUserConnectorRefusal(ctx, host, &request)
}
