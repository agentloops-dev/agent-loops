import AgentsKitCore
import AppKit
import SwiftUI

/// The main window's content (#10019): first run, a suspended person's page, or the main
/// window of every project, under the strips that are the whole app's.
struct ContentView: View {
    @Environment(AppModel.self) private var model
    @Environment(\.openWindow) private var openWindow
    /// The app's, so the menu bar can reach them too. Passed in rather than set on the
    /// scene's content: see the note in `AgentsApp`.
    let requests: WindowRequests
    let frame: SidebarFrame

    var body: some View {
        @Bindable var model = model
        // Today's set-up, offered the move to a control plane, never moved on its own
        // (058, frame I). Above the columns, not an inset: a split view's columns run
        // under an inset and hide their first rows behind it.
        VStack(spacing: 0) {
        if model.controlPlaneAway { ControlAwayStrip() }
        if !model.needsFirstRun, let host = HostScenes.model, MacHostRepairBanner.isShown(host, model: model) {
            MacHostRepairBanner(host: host)
                .padding(.horizontal, 16)
                .padding(.vertical, 8)
        }
        // The control plane moving to another machine, or just moved, for an admin (#6614).
        ControlMoveStrip()
        // The organisation stopped all agent work, or this Mac follows no policy it can trust (#998).
        OrgPolicyStrip(state: model.policyState)
        Group {
            if model.needsFirstRun {
                // No control plane yet: the first open sets one up on this Mac and pairs
                // the window, with no sidebar or toolbar until it has (#4226).
                FirstOpenView()
            } else if model.signIn.suspended {
                // The organisation turned this person's access off: only that (#1002, FR-029).
                SuspendedPage(device: "Mac")
            } else {
                // One sidebar for every project (#10019, epic #10005).
                AllProjectsWindow(requests: requests)
            }
        }
        }
        // No part of the window, the sidebar's foot or a page that does not scroll, can
        // make the window taller than the person made it, or than the screen (#5739).
        .windowFloor(height: 420)
        .hostLooking(model.needsFirstRun ? nil : HostScenes.recoveryModel)
        .environment(frame)
        .environment(requests)
        // A link in Markdown text is drawn in the tint, and with none set macOS draws it in
        // the system's link blue rather than the app's accent (#156).
        .tint(Paper.accent)
        // The model keeps it: every window can close and the app stays connected (#8733).
        .task { model.keepConnected() }
        // What opens a window from outside a view: a notification, the global ⇧⌘N.
        .onAppear {
            BackgroundStartShortcut.shared.openWindow = { [openWindow] in
                openWindow(id: BackgroundStartScene.id)
            }
            AgentsAppDelegate.model = model
            model.keepWindowOpeners(openWindow)
        }
        // A fix on Work ▸ Next (#8278): the folder's Project Settings at a pane, over the window.
        .onChange(of: model.projectSettingsAsked) {
            guard let ask = model.projectSettingsAsked else { return }
            model.projectSettingsAsked = nil
            if model.selectedFolderKey != ask.folder { model.select(ask.folder) }
            requests.folderSettings = nil
            requests.projectSettings = ask.pane
        }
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
        .sheet(isPresented: Binding(get: { model.chargingSession != nil },
                                    set: { if !$0 { model.chargingSession = nil } })) {
            if let id = model.chargingSession, let agent = model.work.agent(id) {
                SessionChargeSheet(agent: agent)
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
        MachinePage(host: host).id(host).paperGround()
    }
}

/// Charge to for a session that has run (#8970): the picker, charging the session to the
/// issue chosen. The main window's sheet and the chat's Unassigned pill (#10002) open it.
struct SessionChargeSheet: View {
    @Environment(AppModel.self) private var model
    let agent: Agent

    var body: some View {
        let id = agent.id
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
