package agentsd

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"sort"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// register is every method this host serves. One it does not answers -32601, which the
// window copes with: a pane that needs it stays empty (#1125, stage 5).
func (d *Daemon) register() {
	On(d, wire.CallDaemonPing, func(context.Context, *Client, wire.Empty) (wire.PingResponse, error) {
		return wire.PingResponse{Ok: true}, nil
	})
	d.registerWarmPool()
	d.registerRequests()
	d.registerFiles()
	d.registerFeatures()
	d.registerStoreSizes()
	d.registerMac()
	d.registerAgents()
	d.registerAdmission()
	d.registerPins()
	d.registerReviews()
	d.registerSettings()
	d.registerMeetings()
	d.registerHost()
	d.registerProblemReport()
	d.registerBackups()
	d.registerLockHello()
	d.registerSetupScripts()
	d.registerUserSetup()
	d.registerRootSetup()
	d.registerLockReset()
	d.registerReceive()
	d.registerSend()
	On(d, wire.CallSetupPullWork, func(ctx context.Context, c *Client, _ wire.Empty) (wire.MachineSetupWork, error) {
		_, socket := c.conn.(*sockConn)
		_, host := c.conn.(ownConn)
		if c.Role != RoleControl || !socket && !host {
			return wire.MachineSetupWork{}, Invalid("Only the local installer can read this machine's pull work.")
		}
		return d.askSetupWork(ctx)
	})
	d.registerFolderBringBack()
	d.registerExports()
	d.registerBringBack()
	d.registerLeases()
	d.registerAttention()
	d.registerWorktrees()
	d.registerChanges()
	d.registerTurnUndo()
	d.registerBrowserWatch()
	d.registerBrowserWindow()
	d.registerFolders()
	d.registerGuarded()
	d.registerEvents()
	d.registerEventWaits()
	d.registerCost()
	d.registerLineage()
	d.registerLineageSessions()
	d.registerSessionPriority()
	d.registerLineageFigures()
	d.registerBuilds()
	d.registerDeploysDelivery()
	d.registerForge()
	d.registerMessages()
	d.registerWorkTimeline()
	d.registerWorkGoalStrip()
	d.registerWorkLaneBoard()
	d.registerDeployTargets()
	d.registerLeadTargets()
	d.registerDocs()
	d.registerDevices()
	d.registerAllowances()
	d.registerAccounts()
	d.sweepOrgAccountFolders()
	d.registerContinueWhenBack()
	d.registerContinueOnAccount()
	d.registerMCP()
	d.registerOptions()
	d.registerSummary()
	d.registerInstall()
	d.registerSandbox()
	d.registerDesktopControl()
	d.registerBrowserControl()
	d.registerBrowserSettings()
	d.registerSessionSecrets()
	d.registerSealedSecrets()
	d.registerLocalSecrets()
	d.registerSecretUse()
	d.registerSecretTerminal()
	d.registerTerminalPairing()
	d.registerSecretSignIn()
	d.registerDesktopControlPause()
	d.registerAuto()
	d.registerMoves()
	d.registerMoveIn()
	d.registerRuntimeSessions()
	d.registerRuntimeAuth()
	d.registerHeadlessSignIn()
	d.registerWorkflows()
	d.registerShells()
	d.registerSkills()
	d.registerAgentConfigEditor()
	d.registerShared()
	d.registerPlugins()
	d.registerWake()
	d.registerSelfUpdate()
	d.registerCatalog()
	d.registerPersonaCatalog()
	d.registerSimulators()
	d.registerLanguageServers()
	d.registerMCPCatalog()
	d.registerMCPVerify()
	d.registerMCPSignIn()
	d.registerConnections()
	d.registerGitHubBot()
	d.registerGitHubBotCopies()
	d.registerConnectorSetup()
	d.registerAssess()
	d.registerHostedMCP()
	d.registerViews()
	d.registerPolicy()
	d.registerGitTrailers()
	d.registerEnvironment()
	d.registerPolicyYours()
	d.registerPolicyFolder()
	d.registerMCPTools()
	// Person settings sync across machines, but local edits remain allowed (#2410).
	d.registerUserScope()
	d.registerQuestionsAndRuntimes()
	d.registerAgentCalls()
	d.refuseStartLabels()
	d.refuseWorkflowSettingsLabels()
	// Last: it wraps the handlers above of the methods that name a record (#8959).
	d.checkRecordsInProject()
	// And of the methods that name a session (#8958).
	d.checkSessionsInProject()
	// And those that name a folder (#8957).
	d.checkFoldersInProject()
}

// registerQuestionsAndRuntimes serves questions and runtime calls.
func (d *Daemon) registerQuestionsAndRuntimes() {
	On(d, wire.CallPermissionsPending, func(ctx context.Context, c *Client, r wire.ProjectScope) ([]wire.PermissionRequest, error) {
		return d.pendingPermissionsOf(projectAsked(r.Project)), nil
	})
	On(d, wire.CallPermissionsAnswer, func(ctx context.Context, c *Client, r wire.AnswerRequest) (wire.Empty, error) {
		d.mu.Lock()
		ls := make([]*live, 0, len(d.lives))
		for _, l := range d.lives {
			ls = append(ls, l)
		}
		d.mu.Unlock()
		for _, l := range ls {
			if l.answer(r.PermissionID, r.OptionID) {
				return wire.Empty{}, nil
			}
		}
		return wire.Empty{}, Invalid("no such question is waiting")
	})
	On(d, wire.CallElicitationsPending, func(ctx context.Context, c *Client, r wire.ProjectScope) ([]wire.ElicitationRequest, error) {
		return d.pendingElicitationsOf(projectAsked(r.Project)), nil
	})
	On(d, wire.CallElicitationsAnswer, func(ctx context.Context, c *Client, r wire.AnswerElicitationRequest) (wire.Empty, error) {
		if !d.once(r.SendID) {
			return wire.Empty{}, nil
		}
		return wire.Empty{}, d.answerElicitation(r)
	})
	On(d, wire.CallRuntimesList, func(ctx context.Context, c *Client, _ wire.Empty) ([]wire.RuntimeStatus, error) {
		return d.markRuntimes(d.runtimeStatuses()), nil
	})
}

// registerAgentCalls serves folders/list, folders/add and the agents/ calls.
func (d *Daemon) registerAgentCalls() {
	On(d, wire.CallFoldersList, func(ctx context.Context, c *Client, r wire.FoldersListRequest) ([]wire.FolderSummary, error) {
		return d.foldersList(r), nil
	})
	On(d, wire.CallFoldersAdd, func(ctx context.Context, c *Client, r wire.AddFolderRequest) (wire.FolderSummary, error) {
		// The project picked in the Add Folder sheet (#2671), written as the folder is added,
		// so the control plane never adopts a project of the folder's own name first.
		pick := ""
		if r.Project != nil {
			if !wire.ValidProjectID(*r.Project) {
				return wire.FolderSummary{}, Invalid("%q is not a project id.", *r.Project)
			}
			pick = *r.Project
		}
		return d.addFolderOf(r.Folder, true, pick)
	})

	On(d, wire.CallAgentsList, func(ctx context.Context, c *Client, r wire.ListRequest) ([]wire.Agent, error) {
		return d.agentsList(&r)
	})
	On(d, wire.CallAgentsStart, func(ctx context.Context, c *Client, r wire.StartRequest) (wire.UUID, error) {
		// An agent on another machine asked for it (#2887): its labels are an agent's, and
		// the starter's id stays on the session so the sidebar can put it under that session
		// (#8965). The starter itself is not on this machine.
		if r.StartedFrom != nil {
			starter := r.StartedFrom.Agent
			id, err := d.startFor(r, startedBy{agent: &starter, owner: wire.SessionLabelOwnerAgent, actor: c.actor()})
			if err == nil {
				d.noteStartedHere(id, *r.StartedFrom)
			}
			return id, err
		}
		return d.startAs(&r, c.actor())
	})
	On(d, wire.CallAgentsStartAutopilotLead, func(_ context.Context, _ *Client, r wire.MachineAutopilotLeadStart) (wire.WorkStartLead, error) {
		return d.receiveAutopilotLead(r)
	})
	// Sessions on another machine (#2927), from the control plane.
	On(d, wire.CallAgentsFromStarter, func(ctx context.Context, c *Client, r wire.SessionCall) (wire.SessionCallReply, error) {
		return d.fromStarter(r)
	})
	On(d, wire.CallAgentsEndedElsewhere, func(ctx context.Context, c *Client, r wire.SessionEnded) (wire.Empty, error) {
		return wire.Empty{}, d.endedElsewhere(r)
	})
	On(d, wire.CallAgentsStop, func(ctx context.Context, c *Client, r wire.AgentStopRequest) (wire.Empty, error) {
		if done, err := d.cancelPendingStart(r.AgentID); done {
			return wire.Empty{}, err
		}
		a := d.Store.Agent(r.AgentID)
		if a == nil {
			return wire.Empty{}, &Error{Code: CodeNoSuchAgent, Message: "no agent " + string(r.AgentID)}
		}
		d.actedOn(r.AgentID, c.actor())
		if err := handoffRefusal(a); err != nil {
			return wire.Empty{}, err
		}
		d.noteAdminStop(r.AgentID, r.ByAdmin != nil && *r.ByAdmin)
		d.live(r.AgentID).cancel()
		if a := d.Store.Agent(r.AgentID); a != nil && a.CapacityWait != nil {
			d.change(r.AgentID, func(a *wire.Agent) { a.CapacityWait = nil })
		}
		// It fails only for an agent that is gone, checked above.
		_, _ = d.cancelContinue(r.AgentID)
		d.dropLeases(r.AgentID, "holderStopped")
		d.endWait(r.AgentID, "stopped", false)
		return wire.Empty{}, nil
	})
	On(d, wire.CallAgentsArchive, func(ctx context.Context, c *Client, r wire.AgentRequest) (wire.Empty, error) {
		d.actedOn(r.AgentID, c.actor())
		if done, err := d.cancelPendingStart(r.AgentID); done {
			return wire.Empty{}, err
		}
		return wire.Empty{}, d.archive(r.AgentID)
	})
	On(d, wire.CallAgentsSetUnread, func(ctx context.Context, c *Client, r wire.SetUnreadRequest) (wire.Empty, error) {
		if d.change(r.AgentID, func(a *wire.Agent) {
			a.IsUnread = &r.Unread
			if !r.Unread {
				a.FileToSee = nil // Mark as Read clears the file's mark too (#1802)
			}
		}) == nil {
			return wire.Empty{}, &Error{Code: CodeNoSuchAgent, Message: "no agent " + string(r.AgentID)}
		}
		return wire.Empty{}, nil
	})
	On(d, wire.CallAgentsSetMuted, func(ctx context.Context, c *Client, r wire.SetMutedRequest) (wire.Empty, error) {
		if d.setMuted(r.AgentID, r.Muted) == nil {
			return wire.Empty{}, &Error{Code: CodeNoSuchAgent, Message: "no agent " + string(r.AgentID)}
		}
		return wire.Empty{}, nil
	})
	On(d, wire.CallAgentsTranscript, func(ctx context.Context, c *Client, r wire.TranscriptRequest) (wire.TranscriptPage, error) {
		return d.transcript(r)
	})
	On(d, wire.CallAgentsTurns, func(ctx context.Context, c *Client, r wire.TurnsRequest) (wire.TurnsPage, error) {
		return d.turns(r)
	})
}

// MARK: folders

// folders is the union of every folder an agent is in and every folder kept in
// folders.json (DaemonCore.allFolders), newest activity first.
// folderPaths is every folders(false) lists, undressed: what a caller holding
// workflowMu may ask for, since dressing a summary reads the workflows (#1322).
func (d *Daemon) folderPaths() []string {
	seen := map[string]bool{}
	var out []string
	add := func(f string) {
		if !seen[f] {
			seen[f] = true
			out = append(out, f)
		}
	}
	archived := map[string]bool{}
	for _, p := range d.Store.Folders() {
		f := store.FolderPath(p.Folder)
		if p.ArchivedAt != nil {
			archived[f] = true
			continue
		}
		add(f)
	}
	for _, f := range d.Store.AgentFolders() {
		if !archived[f] && !seen[f] && !isSessionCheckout(f) {
			// As summary names a folder with no record: its links resolved.
			add(store.FolderPath(store.FolderURL(f)))
		}
	}
	return out
}

func (d *Daemon) folders(includeArchived bool) []wire.FolderSummary {
	return d.foldersOf(includeArchived, "")
}

// foldersOf is folders, only those of project when it is not "" (#8955): a folder of
// another project is not summed.
func (d *Daemon) foldersOf(includeArchived bool, project string) []wire.FolderSummary {
	if project == "" {
		return d.foldersWhere(includeArchived, nil)
	}
	return d.foldersWhere(includeArchived, func(f string) bool { return projectOfFolder(f) == project })
}

// foldersList is folders/list: a project's folders, or with unassigned the folders in no
// project, so that Settings can repair them (#8957); with neither, every folder.
func (d *Daemon) foldersList(r wire.FoldersListRequest) []wire.FolderSummary {
	if r.Unassigned != nil && *r.Unassigned {
		return d.unassignedFolders(r.IncludeArchived)
	}
	return d.foldersOf(r.IncludeArchived, projectAsked(r.Project))
}

// unassignedFolders is folders/list {unassigned} (#8957): only the folders in no project, whose
// .agents/folder.json cannot be read or names no valid project id, so that Settings can repair
// them. A list for a project never has them.
func (d *Daemon) unassignedFolders(includeArchived bool) []wire.FolderSummary {
	return d.foldersWhere(includeArchived, func(f string) bool { return projectOfFolder(f) == "" })
}

// foldersWhere is folders, only those keep keeps when it is not nil.
func (d *Daemon) foldersWhere(includeArchived bool, keep func(folder string) bool) []wire.FolderSummary {
	records := map[string]wire.Folder{}
	for _, p := range d.Store.Folders() {
		records[store.FolderPath(p.Folder)] = p
	}
	folders := map[string]bool{}
	for f := range records {
		folders[f] = true
	}
	for _, f := range d.Store.AgentFolders() {
		if !folders[f] && !isSessionCheckout(f) {
			folders[f] = true
		}
	}
	var out []wire.FolderSummary
	for f := range folders {
		if keep != nil && !keep(f) {
			continue
		}
		// Each folder's live records, and its archived ones as the store keeps them summed
		// (#4510), not every record copied.
		agents := d.Store.LiveAgentsIn(f)
		s := summary(f, records, agents, d.Store.ArchivedIn(f))
		if !includeArchived && s.Folder.ArchivedAt != nil {
			continue
		}
		d.dress(&s, agents)
		d.markHelperLimits(&s)
		d.markProjectLimits(&s)
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].LastActivityAt != out[j].LastActivityAt {
			return out[i].LastActivityAt > out[j].LastActivityAt
		}
		return out[i].Folder.Folder < out[j].Folder.Folder
	})
	if out == nil {
		out = []wire.FolderSummary{}
	}
	return out
}

// folderSummary is one folder's summary, built from its own record and agents alone:
// dress and markHelperLimits run once for it, not once for every folder as folders(true)
// would, to throw away all but one (#4504, #4506). An unregistered session checkout
// has no summary, even when it has agents.
func (d *Daemon) folderSummary(folder string) (wire.FolderSummary, bool) {
	var record wire.Folder
	found := false
	for _, p := range d.Store.Folders() {
		if store.FolderPath(p.Folder) == folder {
			record = p
			found = true
			break
		}
	}
	if !found && isSessionCheckout(folder) {
		return wire.FolderSummary{}, false
	}
	agents := d.Store.LiveAgentsIn(folder)
	archived := d.Store.ArchivedIn(folder)
	if !found && len(agents) == 0 && archived.Count == 0 {
		return wire.FolderSummary{}, false
	}
	records := map[string]wire.Folder{}
	if found {
		records[folder] = record
	}
	s := summary(folder, records, agents, archived)
	d.dress(&s, agents)
	d.markHelperLimits(&s)
	d.markProjectLimits(&s)
	return s, true
}

func folderPath(a *wire.Agent) string { return store.AgentFolder(a) }

// summary is a folder's summary from its record, its live agents and its archived ones
// summed (store.ArchivedIn, #4510).
func summary(folder string, records map[string]wire.Folder, agents []wire.Agent, archived store.ArchivedTally) wire.FolderSummary {
	p, ok := records[folder]
	if !ok {
		p = wire.Folder{Folder: store.FolderURL(folder)}
		if archived.Count > 0 {
			p.AddedAt = archived.FirstCreatedAt
		}
		for i := range agents {
			a := &agents[i]
			if i == 0 && archived.Count == 0 || a.CreatedAt < p.AddedAt {
				p.AddedAt = a.CreatedAt
			}
		}
	}
	newest := p.AddedAt
	if archived.LastActivityAt > newest {
		newest = archived.LastActivityAt
	}
	counts := map[string]int64{}
	if archived.Count > 0 {
		counts["archived"] = archived.Count
	}
	cost := map[string]float64{}
	for cur, v := range archived.CostToDate {
		cost[cur] += v
	}
	for _, a := range agents { //nolint:gocritic // rangeValCopy: the body passes the address of its own copy
		if a.LastActivityAt > newest {
			newest = a.LastActivityAt
		}
		counts[Group(&a)]++
		for cur, v := range a.CostToDate {
			cost[cur] += v
		}
	}
	fi, err := os.Stat(folder)
	return wire.FolderSummary{
		Folder:         p,
		Name:           filepath.Base(folder),
		Exists:         err == nil && fi.IsDir(),
		LastActivityAt: newest,
		Counts:         countsOf(counts),
		CostToDate:     cost,
	}
}

func countsOf(m map[string]int64) wire.FolderSummaryCounts {
	n := func(k string) *int64 {
		if v, ok := m[k]; ok {
			return &v
		}
		return nil
	}
	return wire.FolderSummaryCounts{NeedsAttention: n("needsAttention"), Waiting: n("waiting"), Running: n("running"),
		Finished: n("finished"), Stopped: n("stopped"), Archived: n("archived")}
}

func (d *Daemon) addFolder(folder wire.URL) (wire.FolderSummary, error) {
	return d.addFolderOf(folder, true, "")
}

// addFolderOf adds a folder; with project, one that names no project gets one of its own
// (#2317), or the one picked (#2671). A folder sent from another machine does not: its
// project comes with it.
func (d *Daemon) addFolderOf(folder wire.URL, project bool, pick string) (wire.FolderSummary, error) {
	path := store.FolderPath(folder)
	if r, err := store.Resolve(path); err == nil {
		path = r
	}
	if fi, err := os.Stat(path); err != nil || !fi.IsDir() {
		return wire.FolderSummary{}, &Error{Code: CodeFolderGone, Message: path + " is not there any more."}
	}
	ps := d.Store.Folders()
	found := false
	for _, p := range ps {
		if store.FolderPath(p.Folder) == path {
			found = true
		}
	}
	if !found {
		ps = append(ps, wire.Folder{Folder: store.FolderURL(path), AddedAt: wire.DateOf(nowFunc())})
		if err := d.saveFolders(ps); err != nil {
			return wire.FolderSummary{}, err
		}
	}
	if pick != "" {
		d.putInProject(path, pick)
	} else if project {
		d.ensureProject(path)
	}
	d.sendJoinedSoon()
	items := d.folders(true)
	for i := range items {
		s := &items[i]
		if store.FolderPath(s.Folder.Folder) == path {
			tellFolderChanged(d, s)
			// A pins.json already in the folder is said now (#1622): a client reads pins/list only
			// when it connects, and the watcher says pins/changed only when the file changes.
			if pp := d.folderPins(path); len(pp.Pins) > 0 || len(pp.Sessions) > 0 || len(pp.Workflows) > 0 {
				BroadcastIn(d, projectOfFolder(path), wire.NotifyPinsChanged, wire.PinsChangedNotification{Folder: pp.Folder, Pins: pp.Pins,
					Sessions: pp.Sessions, Workflows: pp.Workflows})
			}
			return *s, nil
		}
	}
	return wire.FolderSummary{}, &Error{Code: CodeNoSuchFolder, Message: path + " could not be added."}
}

// MARK: agents

// archive puts an agent away, then stops its turn and ends its runtime.
// cancelPendingStart is Stop, Archive and Delete on a start that waits for a project place
// (#8344): it cancels the start, which never runs, and its row goes from every client.
// done is false when id has no pending start, or when it has a session too (it started
// while this was asked, or a record from before #8018): the caller acts on that session.
func (d *Daemon) cancelPendingStart(id wire.UUID) (done bool, err error) {
	if d.findAdmissionStart(id) == nil {
		return false, nil
	}
	err = d.cancelAdmissionStart(id, "")
	if d.Store.Agent(id) != nil {
		return false, nil
	}
	return true, err
}

func (d *Daemon) archive(id wire.UUID) error {
	return d.archiveBy(id, wire.AgentArchivedReasonByUser)
}

// archiveBy archives an agent, by the person or by an agent (Agent.ArchivedReason).
func (d *Daemon) archiveBy(id wire.UUID, by wire.AgentArchivedReason) error {
	return d.archiveSweeping(id, by, sweepArchived)
}

// archiveSweeping is archiveBy, with its worktree then removed on the terms of sweep
// (#3726).
func (d *Daemon) archiveSweeping(id wire.UUID, by wire.AgentArchivedReason, sweep worktreeSweep) error {
	a := d.Store.Agent(id)
	if a == nil {
		return &Error{Code: CodeNoSuchAgent, Message: "no agent " + string(id)}
	}
	if err := d.movingRefusal(a); err != nil {
		return err
	}
	d.admission.mu.Lock()
	t := now()
	var refused error
	archived := d.change(id, func(a *wire.Agent) {
		if state := handoffStatus(a); state == wire.AllowanceHandoffStatusPending || state == wire.AllowanceHandoffStatusReview {
			refused = handoffRefusal(a)
			return
		}
		a.State, a.ArchivedAt, a.ArchivedReason = wire.AgentStateArchived, &t, &by
		if r := a.ArchiveRequest; a.ArchiveWhy == nil && r != nil && r.Requested != nil {
			a.ArchiveWhy = r.Requested.Reason // why it asked, for the archived record (#6067)
		}
		a.ArchiveRequest, a.AfterTurn, a.ContinueWhenBack, a.RunningTool = nil, nil, nil, nil
	})
	if refused == nil && archived != nil {
		d.reconcileAdmission(folderPath(archived), id, false)
	}
	d.admission.mu.Unlock()
	if refused != nil {
		return refused
	}
	if archived == nil {
		return &Error{Code: wire.FailureCouldNotSave, Message: "Could not archive the session."}
	}
	d.record(id, stateChanged(wire.AgentStateArchived, nil))
	// Its secrets for this session only go now (#3548): its agent is told they expired.
	d.expireSessionSecrets(id)
	// Archived first, then its turn and runtime ended: the turn's ending finds it archived
	// and leaves it so (#1611).
	d.live(id).halt()
	d.archiveUnacceptedReplacement(id)
	d.dropRequestsOf(id, wire.RequestEndedWhyAskerEnded) // a lost form too (#4990)
	if a := d.Store.Agent(id); a != nil {
		details := map[string]string{"by": "you"}
		if by == wire.AgentArchivedReasonByAgent {
			details["by"] = "agent"
		}
		if a.Report != nil {
			details["outcome"] = string(a.Report.Outcome)
		}
		d.raiseAgentEvent("agent.archived", id, "was archived.", details)
	}
	d.dropLeases(id, "holderArchived")
	d.endWait(id, "archived", false)
	if a := d.Store.Agent(id); a != nil {
		d.checkQueueSoon(folderPath(a))
		d.admissionReleased(folderPath(a), id)
	}
	d.agentEnded(id)
	d.forgetAgentInMemory(id)
	// An archived session is not kept pinned (unpinArchived).
	if a := d.Store.Agent(id); a != nil {
		if err := d.unpinSession(folderPath(a), id); err != nil {
			log.Printf("archive %s: could not unpin it: %v", id, err)
		}
		d.sweepWorktreeSoon(*a, sweep)
	}
	return nil
}

// listed is one agent as agents/list gives it: lean when asked, and an archived agent's
// commands left out unless asked for.
func (d *Daemon) listed(a wire.Agent, r wire.ListRequest) wire.Agent { //nolint:gocritic // hugeParam: the body changes its own copy
	if r.Lean {
		return leaned(a)
	}
	// The store holds an archived agent without its commands (#4653): read when asked for.
	if a.State == wire.AgentStateArchived {
		a.AvailableCommands = []wire.SlashCommand{}
		if r.ArchivedCommands {
			a.AvailableCommands = d.Store.Commands(a.ID)
		}
	}
	return a
}

// archivedOrder is what an archived-only list is in order of (#2153): when the agent was
// archived, or its last activity for a record from before archivedAt.
func archivedOrder(a *wire.Agent) wire.Date {
	if a.ArchivedAt != nil {
		return *a.ArchivedAt
	}
	return a.LastActivityAt
}

// agentsList is agents/list: a point the store cannot vouch for is refused (#4785), and the
// client asks for the whole list.
func (d *Daemon) agentsList(r *wire.ListRequest) ([]wire.Agent, error) {
	if r.ChangedSince != nil && !d.Store.Vouches(*r.ChangedSince) {
		return nil, &Error{Code: wire.FailureRevisionGone, Message: "This host cannot say what changed since then. Ask for the whole list."}
	}
	return d.listAgents(*r), nil
}

// listAgents is agents/list: newest activity first, a page after a cursor. An archived-only
// list is newest archived first (#2153), as the Archive shows it, so the page holds the ones
// put away last.
func (d *Daemon) listAgents(r wire.ListRequest) []wire.Agent { //nolint:gocritic // hugeParam: the body takes the address of its own copy
	if r.AgentID != nil {
		if a := d.Store.Agent(*r.AgentID); a != nil {
			return []wire.Agent{withProject(d.listed(*a, r), projectOfFolder(folderPath(a)))}
		}
		if pending := d.findAdmissionStart(*r.AgentID); pending != nil {
			row := pending.compatibilityRow()
			return []wire.Agent{withProject(row, projectOfFolder(folderPath(&row)))}
		}
		return []wire.Agent{}
	}
	limit := int64(-1)
	if r.Limit != nil && *r.Limit > 0 && r.ChangedSince == nil {
		limit = *r.Limit
	}
	after := r.After
	if r.ChangedSince != nil {
		after = nil
	}
	out := []wire.Agent{}
	query := ""
	if r.Query != nil {
		query = *r.Query
	}
	read := 0
	issue := d.issueSearchOf(query)
	projects := projectsOfFolders{}
	agents := d.listAgentsRecords(&r)
	for _, a := range agents { //nolint:gocritic // rangeValCopy: the body passes the address of its own copy
		if !listAgentsKeeps(&a, &r, after, projects) {
			continue
		}
		// A search (#165) asks for the sessions it matches; what was said is read for the
		// most recently active saidSessions only (#1585).
		if issue != nil {
			if !issue.matches(&a) {
				continue
			}
		} else if query != "" {
			if read++; read > saidSessions && !d.titleMatches(&a, query) || read <= saidSessions && !d.queryMatches(&a, query) {
				continue
			}
		}
		out = append(out, withProject(d.listed(a, r), projects.of(&a)))
		if int64(len(out)) == limit {
			break
		}
	}
	return out
}

// listAgentsRecords is the records agents/list reads, archived-only ones newest archived
// first.
func (d *Daemon) listAgentsRecords(r *wire.ListRequest) []wire.Agent {
	var agents []wire.Agent
	switch {
	// Only what changed since (#4785), every one and archived ones too, whatever the list
	// asked: a client sees a session archived or brought back. No page.
	case r.ChangedSince != nil:
		agents = d.Store.AgentsChangedSince(r.ChangedSince.Revision)
	// A project's list reads only the records of its folders (#8955).
	case projectAsked(r.Project) != "":
		archived := r.IncludeArchived || r.ArchivedOnly
		for f := range d.projectFolders(projectAsked(r.Project)) {
			if archived {
				agents = append(agents, d.Store.AgentsIn(f)...)
			} else {
				agents = append(agents, d.Store.LiveAgentsIn(f)...)
			}
		}
		latestFirst(agents)
	case r.IncludeArchived || r.ArchivedOnly:
		agents = d.Store.Agents()
	// A list with no archived agent in it reads only the live records (#4510).
	default:
		agents = d.Store.LiveAgents()
	}
	if !r.ArchivedOnly && r.ChangedSince == nil {
		changed := false
		items := d.admissionPendingStarts()
		for i := range items {
			pending := &items[i]
			if d.Store.Agent(pending.ID) == nil {
				agents = append(agents, pending.compatibilityRow())
				changed = true
			}
		}
		if changed {
			latestFirst(agents)
		}
	}
	if r.ArchivedOnly && r.ChangedSince == nil {
		sort.SliceStable(agents, func(i, j int) bool {
			if a, b := archivedOrder(&agents[i]), archivedOrder(&agents[j]); a != b {
				return a > b
			}
			return agents[i].ID < agents[j].ID
		})
	}
	return agents
}

// listAgentsKeeps is whether agents/list keeps a by the request's archived, folder, workflow
// and project, and is after the page's cursor. The search is not checked here.
func listAgentsKeeps(a *wire.Agent, r *wire.ListRequest, after *wire.ListCursor, projects projectsOfFolders) bool {
	archived := a.State == wire.AgentStateArchived
	if r.ChangedSince == nil && (archived && !r.IncludeArchived && !r.ArchivedOnly || r.ArchivedOnly && !archived) {
		return false
	}
	if r.Folder != nil && folderPath(a) != store.FolderPath(*r.Folder) {
		return false
	}
	if r.StartedByWorkflow != nil && (a.StartedByWorkflow == nil || *a.StartedByWorkflow != *r.StartedByWorkflow) {
		return false
	}
	// The project's sessions on this machine (#3276): those whose folder names it.
	if p := projectAsked(r.Project); p != "" && projects.of(a) != p {
		return false
	}
	if c := after; c != nil && !r.ArchivedOnly && (a.LastActivityAt > c.LastActivityAt || a.LastActivityAt == c.LastActivityAt && a.ID <= c.ID) {
		return false
	}
	if c := after; c != nil && r.ArchivedOnly {
		at := c.LastActivityAt
		if c.ArchivedAt != nil {
			at = *c.ArchivedAt
		}
		if o := archivedOrder(a); o > at || o == at && a.ID <= c.ID {
			return false
		}
	}
	return true
}

// maxPage is the most entries one transcript page carries (TranscriptRequest.bounded).
const maxPage = 500

func (d *Daemon) transcript(r wire.TranscriptRequest) (wire.TranscriptPage, error) {
	if !d.Store.Has(r.AgentID) {
		// A start that waits for a place (agents/list shows it queued) has no transcript
		// yet: it is an empty page, so a client can follow it until it runs with the same
		// ID (#8342).
		if d.findAdmissionStart(r.AgentID) != nil {
			return wire.TranscriptPage{Entries: []wire.TranscriptEntry{}}, nil
		}
		return wire.TranscriptPage{}, &Error{Code: CodeNoSuchAgent, Message: "no agent " + string(r.AgentID)}
	}
	if r.Limit < 0 || r.Before != nil && *r.Before < 0 || r.From != nil && *r.From < 0 {
		return wire.TranscriptPage{}, Invalid("a transcript page is counted from zero")
	}
	limit := min(r.Limit, maxPage)
	// Only the page's lines are read and decoded (#91): a long chat costs no more.
	ends, err := d.Store.LineEnds(r.AgentID)
	if err != nil {
		return wire.TranscriptPage{}, err
	}
	total := int64(ends.Total())
	end := total
	if r.Before != nil {
		end = min(*r.Before, total)
	}
	if r.From != nil {
		limit = max(0, min(limit, end-*r.From))
	}
	start := end - min(limit, end)
	// The lines before the first kept are gone (#6706).
	start = max(start, min(int64(ends.First()), end))
	page := wire.TranscriptPage{FirstIndex: start, Total: total, Entries: []wire.TranscriptEntry{}}
	entries, _, err := d.Store.Entries(r.AgentID, ends, int(start), int(end))
	if err != nil {
		return wire.TranscriptPage{}, err
	}
	page.Entries = append(page.Entries, entries...)
	return page, nil
}
