import AgentsKitCore
import AppKit
import SwiftUI

struct ContentView: View {
    @Environment(AppModel.self) private var model
    @Environment(\.openWindow) private var openWindow
    /// The app's, so the menu bar can reach them too. Passed in rather than set on the
    /// scene's content: see the note in `AgentsApp`.
    let requests: WindowRequests
    let frame: SidebarFrame
    /// The folder's own shell under the page (#418).
    let terminal: FolderTerminalFrame
    @State private var sidebarStates = SidebarStates()
    @State private var webHolders = WebHolders()

    /// Put the file the selected agent asked about in front of the user.
    ///
    /// Only for the agent on screen. An agent working in another conversation keeps
    /// its request until that conversation is opened, rather than pulling the window
    /// away from what is being read: the file is the agent's suggestion, and the
    /// window is still the user's.
    private func showWhatWasAskedFor() {
        guard let agentID = model.selection,
              let file = model.takeFileToShow(for: agentID) else { return }
        let state = sidebarStates.state(for: agentID)
        state.folder = file.url.deletingLastPathComponent()
        state.openFile = file.url
        state.openLine = file.line
        // An agent showing a page means the page (#67).
        if HTMLPageScope.isHTML(file.url) { state.htmlShowsSource = false }
        frame.pane = .files
        if !frame.isOpen { frame.open() }
    }

    var body: some View {
        @Bindable var model = model
        // Today's set-up, offered the move to a control plane, never moved on its own
        // (058, frame I). Above the columns, not an inset: a split view's columns run
        // under an inset and hide their first rows behind it.
        VStack(spacing: 0) {
        if model.controlPlaneAway { ControlAwayStrip() }
        // The control plane near or at capacity, for an admin (#6591).
        ControlCapacityStrip()
        // The control plane moving to another machine, or just moved, for an admin (#6614).
        ControlMoveStrip()
        // The organisation stopped all agent work, or this Mac follows no policy it can trust (#998).
        OrgPolicyStrip(state: model.policyState)
        Group {
            if let firstOpen = HostScenes.firstOpen, firstOpen.step != .elsewhere,
               model.needsFirstRun || model.asksFirstBuild {
                // A newcomer's first open in the one app: the question page, with the
                // set-up behind it (#5050, spec 5048 section 8).
                FirstBuildQuestionView(firstOpen: firstOpen)
            } else if model.needsFirstRun {
                // No control plane yet: the first open sets one up on this Mac and pairs
                // the window, with no sidebar or toolbar until it has (#4226).
                FirstOpenView()
            } else if model.signIn.suspended {
                // The organisation turned this person's access off: only that (#1002, FR-029).
                SuspendedPage(device: "Mac")
            } else if model.asksFirstBuild, model.firstBuildAnother {
                // New App… (#5132): the question page, with Cancel, for a person who is set up.
                FirstBuildQuestionView(firstOpen: nil)
            } else if model.firstBuildPlanning {
                // After Submit: the plan page, with the first-build session's chat, until
                // Open Agents (#5053, spec 5048 section 5).
                FirstBuildPlanView()
            } else {
                // One window per project (#8728): this window is Welcome to Dragon Rider, the
                // no-project window (#8733). A project's sessions are in its own window.
                WelcomeView(requests: requests)
            }
        }
        }
        // No part of the window, the sidebar's foot or a page that does not scroll, can
        // make the window taller than the person made it, or than the screen (#5739).
        .modifier(BudgetAskPresentation { [model] ask in
            try await PolicyLayersWords.askForMore(on: model.controlRequests, ask)
        })
        .windowFloor(height: 420)
        // A label's chip, in a row or the chat, filters the sidebar by it (#3898).
        .environment(\.labelFilter, LabelFilter(query: model.sidebarSearch) { query in
            model.sidebarSearch = query
        })
        .environment(frame)
        .environment(terminal)
        .environment(requests)
        .environment(sidebarStates)
        .environment(webHolders)
        // A link in Markdown text is drawn in the tint, and with none set macOS draws it in
        // the system's link blue rather than the app's accent (#156).
        .tint(Paper.accent)
        // A file a chat links to is on its host: that host opens it (058, US1). Links to
        // the web are the window's own. A session's link, as an agent writes one
        // per line, selects that session (#3353).
        .environment(\.openURL, OpenURLAction { url in
            if case .agent(let id) = AttentionLink.parse(url) {
                model.openAgent(id)
                return .handled
            }
            guard let fileURL = ChatLinkURL.fileURL(from: url) else { return .systemAction }
            model.open(fileURL, on: model.selectedFolderHost)
            return .handled
        })
        // The model keeps it: this window is Welcome to Dragon Rider, which closes when a
        // project window opens (#8733).
        .task { model.keepConnected() }
        // What opens a folder's own window from outside a view: a notification, the
        // Dock's menu (#1089).
        .onAppear {
            BackgroundStartShortcut.shared.openWindow = { [openWindow, model] in
                // The global ⇧⌘N starts in the project window last in front, each time, also
                // while its window is open (#9175), as File ▸ New Session in Background does.
                if let front = model.frontProjectWindow { model.backgroundStartProject = front }
                openWindow(id: BackgroundStartScene.id)
            }
            AgentsAppDelegate.model = model
            model.keepWindowOpeners(openWindow)
        }
        // An agent asking to be looked at is the one thing that opens this column by
        // itself. Here rather than in the sidebar, because the sidebar may be shut,
        // and shut means gone: there would be nothing listening.
        .onChange(of: model.filesToShow) { showWhatWasAskedFor() }
        // Each page the window comes to goes on its history (#5784).
        .onChange(of: model.pagePlace, initial: true) { model.notePagePlace() }
        // The person became an admin (#7364): read
        // the control plane's capacity now, not at the next connect. The first value is false
        // until the people load, so the connect's own read is not done twice at launch.
        .task(id: model.showsControlPlaneMachine) {
            if model.showsControlPlaneMachine, let control = model.controlRequests { await model.controlCapacity.shown(control) }
        }
        .onChange(of: model.selection) {
            // Open File… searches the session it was opened over.
            requests.showsFileSearch = false
            // A chat just started opens on the chat alone (#358); anything it asks
            // to show still opens the column, just below. A meeting opens on its notes (#8016).
            if let id = model.selection, id == model.justStarted {
                model.justStarted = nil
                if model.meetings.meeting(for: id) == nil { frame.isOpen = false }
            }
            showWhatWasAskedFor()
        }
        // A fix on Work ▸ Next (#8278): the folder's Project Settings at a pane, over Work.
        .onChange(of: model.projectSettingsAsked) {
            guard let ask = model.projectSettingsAsked else { return }
            model.projectSettingsAsked = nil
            if model.selectedFolderKey != ask.folder { model.select(ask.folder) }
            requests.folderSettings = nil
            requests.projectSettings = ask.pane
        }
        // The project's settings or one folder's, over whatever the window is showing (066, #3280).
        .settingsSheets(requests)
        // An export or import on its way, with Cancel (#2437).
        .sheet(item: $model.exportImport) { progress in
            ExportImportProgressView(progress: progress).paperSheet()
        }
        // Agents missing at start-up, offered once each (048). Closed any way at all, what
        // was missing counts as offered.
        .sheet(isPresented: $model.isOfferingInstall,
               onDismiss: { model.rememberInstallOffer() }) {
            InstallAgentsSheet().paperSheet()
        }
        // Help ▸ Report a Problem… (#3718).
        .sheet(isPresented: Binding(get: { requests.showsReportProblem },
                                    set: { requests.showsReportProblem = $0 })) {
            ReportProblemSheet().paperSheet()
        }
        // Move Under Lead…, from the row's menu, the Session menu or VoiceOver (#7539).
        .sheet(isPresented: Binding(get: { model.movingUnderLead != nil },
                                    set: { if !$0 { model.movingUnderLead = nil } })) {
            if let id = model.movingUnderLead, let agent = model.work.agent(id) {
                MoveUnderLeadSheet(agent: agent).paperSheet()
            }
        }
        .sheet(isPresented: Binding(get: { model.editingRefs != nil },
                                    set: { if !$0 { model.editingRefs = nil } })) {
            if let id = model.editingRefs, let agent = model.work.agent(id) {
                SessionRefsSheet(agent: agent).paperSheet()
            }
        }
        .sheet(isPresented: Binding(get: { model.chargingSession != nil },
                                    set: { if !$0 { model.chargingSession = nil } })) {
            if let id = model.chargingSession, let agent = model.work.agent(id) {
                ChargePicker(cost: Cost.total(of: agent.costToDate), offersFeatures: true) { query in
                    try await model.forgeList(.issue, .init(folder: agent.folderPath.path, state: "open", query: query, limit: 50),
                                              on: agent.host)
                } choose: { target, _ in
                    let request = DaemonAPI.ChargeSessionRequest(agentID: id, target: target)
                    _ = try await model.client(forAgent: id).call(DaemonAPI.Method.agentsCharge, request, returning: Agent.self)
                }
                .paperSheet()
            }
        }
        // An agent that needs its runtime signed in gets the sign-in, not an error.
        .sheet(isPresented: Binding(get: { model.signInRuntimeID != nil },
                                    set: { if !$0 { model.putAwaySignIn() } })) {
            if let runtimeID = model.signInRuntimeID {
                RuntimeAccountView(runtimeID: runtimeID)
                    .paperSheet()
            }
        }
    }
}

/// A machine's page (#3682), in the main window or a project's (#8735): a page of its own
/// per machine, so one machine's readings never show on another's.
struct MachineDestination: View {
    @Environment(AppModel.self) private var model
    let host: MachineRef

    var body: some View {
        if model.runsControlPlane(host),
           ControlPlaneMachine.controlOnly(model.controlPlaneHosts?.first { $0.id == host }) {
            // A machine that only runs the control plane has its level and figures (#6591).
            ControlPlanePage(host: host).id(host).paperGround()
        } else {
            MachinePage(host: host).id(host).paperGround()
        }
    }
}
