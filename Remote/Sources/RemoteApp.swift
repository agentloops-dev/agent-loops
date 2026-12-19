import AgentsKitCore
import SwiftUI
import UIKit

/// The remote: the same app, laid out for the screen it is on.
///
/// Scene-based from the first commit, with no `UIApplicationDelegate` anywhere, because
/// iOS 27 will not launch an app without the UIScene lifecycle and nothing about a
/// layout can be judged until it launches.
@main
struct RemoteApp: App {
    /// For pushes only. See `PushDelegate`.
    @UIApplicationDelegateAdaptor(PushDelegate.self) private var push

    /// The real control plane, unless `-fake` says otherwise.
    ///
    /// Nothing above this line knows which it got. That was the point of making the
    /// fake a `DaemonLink` rather than a fake model: the whole app moved from canned
    /// data to a live daemon by changing what it is handed.
    ///
    /// The fake is kept for the layout work — it holds a question waiting and a
    /// conversation long enough to page, neither of which a real Mac reliably has when
    /// somebody wants to look at a screen.
    ///
    /// The real one is the control plane this phone paired with (058, US5), at its
    /// address. Until it pairs, there is nothing to reach.
    @State private var scenes = RemoteScenes()

    init() {
        // Paper v2's faces (#4992), before the first view draws.
        PaperFonts.register()
        #if DEBUG && targetEnvironment(simulator)
        // The walk simulator's socket (#1182), for run-app's `walk.py remote`; only with -walk.
        WalkServer.startIfWalking()
        #endif
    }

    static func link() -> any DaemonLink {
        // The canned daemon speaks bare JSON-RPC; the Remote wraps its lines for a control
        // plane (#3234), so one is put in front of it (#4126).
        let arguments = ProcessInfo.processInfo.arguments
        // The same, gone quiet after its first read, for a walk of the stale pages (#5147).
        if arguments.contains("-fake-drop") { return OneHostPlane(DroppingLink(FakeDaemon())) }
        if arguments.contains("-fake") { return OneHostPlane(FakeDaemon()) }
        return RemoteControl.link() ?? NotPairedLink()
    }

    var body: some Scene {
        // The main scene, which takes the project it is opened with (#9521): none at launch,
        // for the last pick; a project from Open in New Window, in a scene of its own, at its
        // four columns. One scene per project: opening one already open brings it forward.
        WindowGroup(id: RemoteScenes.sceneID, for: ProjectWindowKey.self) { $project in
            RemoteMainScene(scenes: scenes, push: push, project: $project)
        }
        .commands { RemotePadCommands() }
        // The widget kept true with the app shut and no push coming (#1046).
        .backgroundTask(.appRefresh(RemoteModel.widgetRefreshTask)) { [scenes] in
            RemoteModel.scheduleWidgetRefresh()
            await scenes.device.refreshInBackground()
        }

        // A session in a scene of its own on an iPad (#888), from a row's menu or a drag
        // out of the sidebar. One scene per session: opening one already open brings it
        // forward. The drag is the only thing this scene handles from outside.
        WindowGroup(id: PoppedChat.sceneID, for: UUID.self) { $id in
            FromFrontScene(scenes: scenes) { PoppedChatScene(id: $id) }
        }
        .handlesExternalEvents(matching: [PoppedChat.activityType])

        // A folder in a scene of its own on an iPad (#1089), from its heading's menu. One
        // scene per folder: opening one already open brings it forward.
        WindowGroup(id: RemoteFolderState.sceneID, for: FolderKey.self) { $key in
            FromFrontScene(scenes: scenes) { RemoteFolderScene(key: key) }
        }

        // A Work page in a scene of its own on an iPad (#5475), keyed by its kind and ref, from
        // Open in New Window or a drag out of a Work list. One scene per page.
        WindowGroup(id: OpenWorkWindow.sceneID, for: WorkWindowKey.self) { $key in
            FromFrontScene(scenes: scenes) { RemoteWorkScene(key: $key) }
        }
        .handlesExternalEvents(matching: [OpenWorkWindow.activityType])

        // The agent browser or a simulator taken over on an iPad (#4141), from Open on a live
        // tile or Open the page on a hand-off. One scene per session and source: opening one
        // already open brings it forward.
        WindowGroup(id: TakeOverKey.sceneID, for: TakeOverKey.self) { $key in
            FromFrontScene(scenes: scenes) { TakeOverView(key: key) }
        }
    }
}

/// One main scene (#9521): the model it draws, from `RemoteScenes`, and the screens on it.
private struct RemoteMainScene: View {
    let scenes: RemoteScenes
    let push: PushDelegate
    /// The project the scene was opened with, and is restored with. Nil in the scene that
    /// shows the last pick.
    @Binding var project: ProjectWindowKey?
    /// This scene, among the app's main scenes.
    @State private var scene = UUID()
    @State private var held: RemoteModel?

    var body: some View {
        Group {
            if let held {
                screens(held)
            } else {
                Paper.ground.ignoresSafeArea()
            }
        }
        .onAppear { held = scenes.open(scene, with: project) }
        // A new pairing: a new model on a new link, for every scene.
        .onChange(of: scenes.generation) { held = scenes.open(scene, with: project) }
        .onDisappear {
            scenes.close(scene)
            held = nil
        }
        .onKeyWindowChange { isKey in
            if isKey { scenes.becameFront(scene) }
        }
    }

    private func screens(_ model: RemoteModel) -> some View {
        Group {
            // The organisation turned this person's access off: only that (#1002, FR-029),
            // in place of the screens, so VoiceOver reaches nothing under it and their
            // sheets close (#2439).
            if model.signIn.suspended {
                SuspendedPage(device: UIDevice.current.userInterfaceIdiom == .pad ? "iPad" : "iPhone")
            } else {
                RemoteView()
            }
        }
        .background(Paper.ground)
        // The scene's toast (#4737): a failure, or Undo after Archive (#1534), above
        // the prompt bar.
        .modifier(RemoteToasts())
        .modifier(BudgetAskPresentation { [model] ask in
            try await PolicyLayersWords.askForMore(on: model.controlPlane, ask)
        })
        .modifier(MoveToMachineAsk())
        .modifier(RuntimeSignInAsk())
        .modifier(ProjectSettingsAsk())
        .environment(model)
        // A new model on a new link once the phone pairs with a control plane.
        .id(ObjectIdentifier(model))
        // A push is the device's (#9521): its model takes it, whichever scene is open.
        .task(id: scenes.generation) {
            push.received = { [device = scenes.device] userInfo in await device.receivedPush(userInfo) }
            push.registered = { [device = scenes.device] token in device.pushTokenArrived(token) }
            // With only scenes of their own open, nothing else starts the device's link.
            if model !== scenes.device { await scenes.connectDevice() }
        }
        #if DEBUG && targetEnvironment(simulator)
        // The walk simulator pairs with a scratch control plane's code (#1287): its
        // Paste control takes no press but a finger's. Only with -walk.
        .task {
            let args = ProcessInfo.processInfo.arguments
            guard args.contains("-walk"), let at = args.firstIndex(of: "-pair"), at + 1 < args.count,
                  !model.pairedWithControlPlane, RemoteControl.link() == nil else { return }
            await model.pair(scanned: args[at + 1])
        }
        // A link as a widget row or a banner opens it (#1367), without the system's
        // "Open in Agents?" that `simctl openurl` raises and no walk can press.
        .task {
            let args = ProcessInfo.processInfo.arguments
            guard args.contains("-walk"), let at = args.firstIndex(of: "-open"), at + 1 < args.count,
                  let url = URL(string: args[at + 1]) else { return }
            model.openedFromTheWidget(url)
        }
        // A folder alone (#2191), as its heading's long press opens it: a menu no walk
        // can open. Named as its heading is, once the folders have come.
        .task {
            let args = ProcessInfo.processInfo.arguments
            guard args.contains("-walk"), let at = args.firstIndex(of: "-alone"), at + 1 < args.count else { return }
            for _ in 0..<50 {
                if let folder = model.folders.first(where: { $0.name == args[at + 1] }) {
                    model.phoneFolder = folder.key
                    return
                }
                try? await Task.sleep(for: .milliseconds(200))
            }
        }
        // A folder's Project Settings… (2026-11-09), from the same long press.
        .task {
            let args = ProcessInfo.processInfo.arguments
            guard args.contains("-walk"), let at = args.firstIndex(of: "-projectSettings"),
                  at + 1 < args.count else { return }
            for _ in 0..<50 {
                if let folder = model.folders.first(where: { $0.name == args[at + 1] }) {
                    model.projectSettingsFolder = folder.key
                    return
                }
                try? await Task.sleep(for: .milliseconds(200))
            }
        }
        #endif
        .onAppear { StartDraftKeeper.shared.refused = { [model] in model.report($0) } }
        // An agent archived, here or anywhere, or more of them arrived: its draft goes,
        // as on the Mac (#3749). Only the drafts that exist are looked at.
        .onChange(of: model.work.archivals) { StartDraftKeeper.shared.sweep(agents: model.work) }
        .onChange(of: model.work.agentCount) { StartDraftKeeper.shared.sweep(agents: model.work) }
        .onChange(of: model.pairedWithControlPlane) { _, paired in
            // The old pairing's connections end with it rather than dialling on (#175).
            if paired { scenes.renew(after: model, forgot: false) }
        }
        // Forget This iPhone (#344): an unpaired model, so nothing of the old
        // pairing stays on screen, and the one thing offered is a new code.
        .onChange(of: model.forgotItself) { _, forgot in
            if forgot { scenes.renew(after: model, forgot: true) }
        }
        .environment(\.openedProject, project)
        // A scene opened with a project names the project picked in it, so Open in New
        // Window for that project brings this scene forward.
        .onChange(of: model.pickedProject) { _, picked in
            let next = ProjectScenes<UUID>.value(opened: project, picked: picked)
            if next != project { project = next }
        }
    }
}

/// The Mac's layout, for the screen it is on (#226): its one sidebar, and what the
/// sidebar picked beside it.
///
/// On an iPad the sidebar stays beside the detail, as the Mac's does; on an iPhone the
/// split view collapses, the sidebar is the screen the app opens on, and a pick is pushed
/// over it with a way back. What is opened from the detail — a workflow's run — is
/// pushed over it in turn.
struct RemoteView: View {
    @Environment(RemoteModel.self) private var model
    @Environment(\.scenePhase) private var scenePhase
    @Environment(\.horizontalSizeClass) private var sizeClass
    @Environment(\.openWindow) private var openWindow
    /// Which column a phone shows: the detail whenever something is picked.
    @State private var compactColumn = NavigationSplitViewColumn.sidebar
    /// The folder's own shell is up (#418).
    @State private var showsFolderTerminal = false
    /// This scene, among the app's, for where the person is (021, #888).
    @State private var sceneID = UUID()

    /// What is open over the folder, in the order each was opened from the one before:
    /// a pinned page, a workflow, a conversation. The first is the detail's own page, the
    /// one the sidebar lights; the rest are pushed over it. A folder pick opens New Session.
    private var routes: [RemoteRoute] {
        let open = [model.openPin.map(RemoteRoute.page),
                    model.openWorkflow.map(RemoteRoute.workflow), model.selection.map(RemoteRoute.agent),
                    model.openReview.map(RemoteRoute.review)]
            .compactMap { $0 }
        // An explicit folder pick opens its New Session page (#375).
        if open.isEmpty, model.selectedFolder != nil, model.composing { return [.start] }
        return open
    }

    private var pushed: Binding<[RemoteRoute]> {
        Binding(get: { Array(routes.dropFirst()) },
                set: { more in
                    guard let root = routes.first else { return }
                    let all = [root] + more
                    model.openPin = all.lazy.compactMap(\.pinPath).first
                    model.openWorkflow = all.lazy.compactMap(\.workflowID).first
                    model.selection = all.compactMap(\.agentID).last
                    model.openReview = all.lazy.compactMap(\.reviewID).first
                })
    }

    /// The ⌘K command menu (#4792), with Folder Terminal when a folder is open.
    private var commandMenu: RemoteCommandMenuOverlay {
        guard model.selectedFolder != nil else { return RemoteCommandMenuOverlay(openTerminal: nil) }
        let shows = $showsFolderTerminal
        return RemoteCommandMenuOverlay { @MainActor in shows.wrappedValue = true }
    }

    var body: some View {
        @Bindable var model = model
        // The iPhone and compact iPad use tabs. A regular-width iPad uses the rail,
        // the section's list, the chat and the inspector (#9240).
        Group {
            // No project (#9241): All Projects, or a new pairing with several projects and none
            // picked yet. Projects, Machines and Status until a project is picked.
            if model.showsNoProject {
                RemoteNoProjectView()
            } else if sizeClass == .compact {
                RemotePhoneTabs { split }
            } else {
                RemotePadColumns { detail }
            }
        }
        // One project at a time (#8961): its ID on each call once the folders say which.
        .task(id: model.featuredProject?.stored) { await model.projectChanged() }
        .onChange(of: model.shownWorkProject, initial: true) { model.syncWorkProject() }
        // ⌘K, the command menu (#4792), over the whole window, as on the Mac.
        .modifier(commandMenu)
        .environment(\.usesPadMenu, sizeClass == .regular)
        // A folder shown alone on an iPhone (#1089), and over either the browser or a
        // simulator taken over (#4141).
        .modifier(PhoneFolderCover())
        // Something picked, here or from a banner, a widget or a start, is shown; back to
        // the list on a phone puts it down, so the same row opens it again.
        .onChange(of: model.sidebarItem, initial: true) { _, item in
            model.startPagesMoved()
            if item != nil {
                compactColumn = .detail
            } else if sizeClass == .compact, model.defaultNewSessionFolder == nil {
                compactColumn = .sidebar
            }
        }
        .onChange(of: model.featuredProject, initial: true) { _, _ in
            if sizeClass == .compact, model.defaultNewSessionFolder != nil { compactColumn = .detail }
        }
        .onChange(of: model.defaultNewSessionFolder) { model.startPagesMoved() }
        .onChange(of: compactColumn) { _, column in
            if column == .sidebar, sizeClass == .compact { model.sidebarItem = nil }
        }
        .sheet(isPresented: $showsFolderTerminal) {
            if let folder = model.selectedFolder {
                FolderTerminalSheet(folder: folder)
                    .environment(model)
            }
        }
        // Where this device is, told to the Mac on every change (021).
        .onChange(of: scenePhase, initial: true) { _, phase in model.scenePhase(phase, of: sceneID) }
        // A tap on the Home-screen widget (068). The one place a URL is taken from
        // outside the app, so it is checked and dropped rather than acted on by shape.
        .onOpenURL { model.openedFromTheWidget($0) }
        // A session dragged out of the sidebar that came here rather than to a scene of
        // its own (#888): it goes on to one.
        .onContinueUserActivity(PoppedChat.activityType) { activity in
            if let id = PoppedChat.agentID(in: activity) { openWindow(id: PoppedChat.sceneID, value: id) }
        }
        // The same for a Work row dragged out of its list (#5475).
        .onContinueUserActivity(OpenWorkWindow.activityType) { activity in
            if let key = OpenWorkWindow.key(in: activity) { openWindow(id: OpenWorkWindow.sceneID, value: key) }
        }
        .background(SceneSessionReader { model.mainScene = $0 }.frame(width: 0, height: 0).accessibilityHidden(true))
        .task {
            await model.connect()
#if DEBUG
            await model.openFromLaunchArguments()
#endif
        }
        // New Machine (#4634): the defaults chosen, Make to confirm; a refused make opens it again.
        .sheet(item: Binding(get: { model.newMachineAsk }, set: { model.newMachineAsk = $0 })) { ask in
            // A PaperSheet with its own bar (#9234): Cancel top left, Create machine top right.
            NewMachineSheet(providers: model.machineProviders, provider: ask.provider, again: ask.again,
                            problem: ask.problem, choices: .init(loadProjects: { await model.machineProjects() }),
                            defaultProject: model.showsNoProject ? nil : ProjectPick.wireProject(model.shownProject),
                            showsMachineOptions: false, load: { await model.newMachineForm($0) }) { draft in
                model.makeMachine(draft)
                return nil
            }
            // A refused make's ask is new: a sheet of its own, with its reason and choices.
            .id(ask.id)
        }
        // Delete from a session's menu (#398), asked here: the menu is gone by now.
        .heldAlert(DeletionWords.confirmTitle(model.askingToDelete?.title),
                   isPresented: Binding(get: { model.askingToDelete != nil },
                                        set: { if !$0 { model.askingToDelete = nil } }),
                   presenting: model.askingToDelete) { agent in
            Button("Delete", role: .destructive) { Task { await model.delete(agent.id) } }
            Button("Cancel", role: .cancel) {}
        } message: { agent in
            Text(DeletionWords.confirmMessage(agent))
        }
        // Rename… from a session's menu or the chat's ··· (#751), asked here as Delete… is.
        .heldAlert({ _ in "Rename Session" }, item: { model.renaming },
                   dismiss: { if model.renaming?.id == $0.id { model.renaming = nil } }) { agent in
            TextField(agent.titleFromRuntime ?? "Title", text: $model.renameText)
            Button("Rename") {
                let title = model.renameText
                guard Agent.cleanedTitle(title) != agent.title else { return }
                Task { await model.rename(agent.id, to: title) }
            }
            Button("Cancel", role: .cancel) {}
        } message: { _ in
            Text("An empty title gives the session the runtime's name again.")
        }
    }

    /// The sidebar and what it picked (#226). On a phone it collapses to the list, and a pick is
    /// pushed over it; no tab bar is drawn over a pushed page (#9124).
    private var split: some View {
        NavigationSplitView(preferredCompactColumn: $compactColumn) {
            RemoteSidebar()
        } detail: {
            detail
        }
        .navigationSplitViewStyle(.balanced)
    }

    /// What the list picked, with what was opened from it pushed over it: the split view's
    /// detail on a phone, the chat's column on an iPad (#9240).
    private var detail: some View {
        NavigationStack(path: pushed) {
            Group {
                if let root = routes.first {
                    page(root)
                } else if let activity = model.openActivity {
                    activityPage(activity)
                } else if let key = model.defaultNewSessionFolder {
                    StartAgentView(key: key).id(key).paperGround()
                } else {
                    Color.clear.paperGround()
                }
            }
            // The collapsed split view keeps its empty detail too: the tab bar hides only
            // when the detail has a page on screen (#9239).
            .toolbar(sizeClass == .compact && compactColumn == .detail ? .hidden : .automatic,
                     for: .tabBar)
            .navigationDestination(for: RemoteRoute.self) {
                page($0).toolbar(sizeClass == .compact ? .hidden : .automatic, for: .tabBar)
            }
        }
        // The detail's own page changes with the pick, so nothing pushed over the
        // last one is left on top of the next (#226).
        .id(model.sidebarItem)
    }

    /// A page of the folder, with the way to the folder's own shell (#418) on it:
    /// Control-` from an iPad's keyboard, as on the Mac.
    private func page(_ route: RemoteRoute) -> some View {
        let folder = model.selectedFolder
        let opensTerminal = folder != nil
        // On a chat it is in the chat's ··· menu: one menu in the bar, not two (#2808).
        let isChat = if case .agent = route { true } else { false }
        return pageContent(route)
            .environment(\.openFolderTerminal, folder.flatMap { folder in
                isChat ? OpenFolderTerminal(folder: folder) { showsFolderTerminal = true } : nil
            })
            .background {
                if opensTerminal, isChat {
                    Button("Folder Terminal") { showsFolderTerminal = true }
                        .keyboardShortcut("`", modifiers: .control)
                        .opacity(0)
                        .accessibilityHidden(true)
                }
            }
            .toolbar {
                if opensTerminal, !isChat {
                    ToolbarItem(placement: .secondaryAction) {
                        Button {
                            showsFolderTerminal = true
                        } label: {
                            Label("Folder Terminal", icon: "apple.terminal")
                        }
                        .keyboardShortcut("`", modifiers: .control)
                    }
                }
            }
    }

    @ViewBuilder
    private func pageContent(_ route: RemoteRoute) -> some View {
        switch route {
        case .agent:
            RemoteChatView().paperGround()
        case .workflow(let id): WorkflowPage(workflowID: id).id(id).paperGround()
        case .review(let id):
            if let summary = model.selectedSummary {
                RemoteReviewDestination(id: id, folder: summary.key).paperGround()
            }
        case .start:
            if let key = model.selectedKey {
                // Held open while it is on screen: the runtime behind its choices is let
                // go when it is not (029).
                StartAgentView(key: key)
                    .paperGround()
            }
        case .page(let path):
            if let folder = model.selectedFolder {
                if let pin = model.work.pinOrView(path, in: folder), let view = pin.view {
                    // A pinned view (#189), or a server's list view (#2032), fed afresh,
                    // through the host a chat's views use.
                    PinnedViewPage(folder: folder, pin: pin, view: view,
                                   call: { method, params in try await model.viewCall(method, params) },
                                   unpin: {
                                       if pin.isServerView {
                                           await model.setViewHidden(path, true, in: folder)
                                       } else {
                                           await model.unpin(path, in: folder)
                                       }
                                   },
                                   startAgent: { start in
                                       guard let key = model.work.folder(folder)?.key else {
                                           return "This folder is not one the phone knows."
                                       }
                                       return model.offerStart(start, in: key)
                                   },
                                   recipient: { message in
                                       model.work.folder(folder).flatMap { model.recipient(of: message, in: $0.key) }
                                   },
                                   sendTo: { id, text in await model.send(text, to: id) },
                                   connected: model.isConnected)
                        // One page per pin, so another pin gets its own store and place (#872).
                        .id(pin.path)
                        .paperGround()
                } else {
                    PinnedPage(folder: folder, path: path).paperGround()
                }
            }
        }
    }

    private func activityPage(_ item: SidebarItem) -> some View {
        RemoteActivityPage(item: item)
    }
}

/// One of the pages about all the work (#226): Work, Status's and Reports' pages, a machine.
/// The split view's detail draws it, and so do the iPhone's tabs, each in its own stack (#9239).
struct RemoteActivityPage: View {
    @Environment(RemoteModel.self) private var model
    let item: SidebarItem

    var body: some View {
        switch item {
        case .events:
            EventsListView().id(model.shownProject).staleBanner().paperGround()
        case .autopilotStatus:
            RemoteAutopilotStatus().id(model.shownProject)
        case .projectConnectorsStatus:
            RemoteStatusConnectors(personal: false).id(model.shownProject)
        case .personalConnectorsStatus:
            RemoteStatusConnectors(personal: true)
        // Resources are a section of This Mac's page (#4027).
        case .resources: RemoteMachinePage(host: .mac).staleBanner().paperGround()
        case .runtimes: RuntimesView().paperGround()
        case .secretsStatus: RemoteStatusSecretsPage(kind: .secrets).staleBanner().paperGround()
        case .accountsStatus: RemoteStatusSecretsPage(kind: .accounts).staleBanner().paperGround()
        case .environmentStatus: RemoteEnvironmentPage().staleBanner().paperGround()
        case .machine(let host): RemoteMachinePage(host: host).id(host).paperGround()
        case .achievements, .velocity, .cycletime:
            if let project = ProjectPick.wireProject(model.featuredProject), let name = model.shownProjectName {
                RemoteProjectReportPage(item: item, project: project, name: name).id(project)
            } else {
                PageEmpty("Choose a project", icon: "folder", line: "Reports show one project at a time.")
            }
        case .spending:
            if let project = model.shownProject, let name = model.shownProjectName, !model.showsNoProject {
                RemoteProjectCostPage(project: project, name: name).id(project)
            } else {
                NothingPickedPage()
            }
        case .work:
            if model.hasWorkProject {
                WorkView(model: model).id(model.workLists.project?.id).staleBanner().paperGround()
            }
        case .projectArtifact(let project, let ref, let name):
            if project == ProjectPick.wireProject(model.featuredProject) {
                RemoteArtifactPage(project: project, ref: ref, name: name).id(item)
            } else {
                NothingPickedPage().paperGround()
            }
        case .docs: RemoteWorkTeamPage(row: .docs)
        case .messages: RemoteWorkTeamPage(row: .messages)
        // Tokens and Time are tabs within Cost.
        default: NothingPickedPage()
        }
    }
}

/// Somewhere to go over the folder: the detail's own page, or one pushed over it.
enum RemoteRoute: Hashable {
    case workflow(Workflow.ID)
    case agent(UUID)
    /// A new session in the folder (#366): its page when nothing is open over it.
    case start
    /// One of the folder's pinned pages (#159), by its path in the folder.
    case page(String)
    /// A change waiting for an OK, on its Review page (#1472), by its `Approval.id`.
    case review(String)

    var reviewID: String? {
        if case .review(let id) = self { return id }
        return nil
    }

    var pinPath: String? {
        if case .page(let path) = self { return path }
        return nil
    }

    var workflowID: Workflow.ID? {
        if case .workflow(let id) = self { return id }
        return nil
    }

    var agentID: UUID? {
        if case .agent(let id) = self { return id }
        return nil
    }
}

/// The folder an iPhone shows alone (#1089), as the cover's item.
private struct PhoneFolder: Identifiable {
    let key: FolderKey
    var id: String { key.stored }
}

/// The folder an iPhone shows alone (#1089), over every folder, with ‹ All; and the
/// agent browser or a simulator taken over (#4141), over either. One modifier: the root's
/// own chain is at the type checker's limit.
private struct PhoneFolderCover: ViewModifier {
    @Environment(RemoteModel.self) private var model

    func body(content: Content) -> some View {
        content.modifier(TakeOverCover()).fullScreenCover(item: Binding(get: { model.phoneFolder.map(PhoneFolder.init) },
                                              set: { model.phoneFolder = $0?.key })) { folder in
            RemoteFolderScene(key: folder.key, back: { model.phoneFolder = nil })
                .modifier(TakeOverCover(overFolder: true))
                .environment(model)
        }
    }
}

/// Move to Machine… from a session's menu (#4037), asked on the scene's root as Undo is: the
/// menu, and perhaps its row, are gone by now.
private struct MoveToMachineAsk: ViewModifier {
    @Environment(RemoteModel.self) private var model

    func body(content: Content) -> some View {
        content.sheet(item: Binding(get: { model.movingToMachine }, set: { model.movingToMachine = $0 })) { agent in
            RemoteMoveToMachineSheet(agent: agent)
                .environment(model)
        }
    }
}

/// A server runtime's Sign In… (#4035), at the root and not on the machine's page (#5203): a
/// sign-in waits on the browser for minutes, so the sheet stays while the person goes to other
/// pages, and at its medium height the page under it takes taps.
private struct RuntimeSignInAsk: ViewModifier {
    @Environment(RemoteModel.self) private var model

    func body(content: Content) -> some View {
        content.sheet(item: Binding(get: { model.signingIn }, set: { model.signingIn = $0 })) { target in
            RuntimeSignInSheet(host: target.host, runtime: target.runtime)
                .environment(model)
                .presentationDetents([.medium, .large])
                .presentationBackgroundInteraction(.enabled(upThrough: .medium))
        }
    }
}

/// The Achievements page used by the activity fallbacks.
struct NothingPickedPage: View {
    var body: some View {
        RemoteAchievementsPage()
    }
}

/// The shared Achievements page (#4116) with the Remote's figures, from the Mac's host.
struct RemoteAchievementsPage: View {
    @Environment(RemoteModel.self) private var model

    var body: some View {
        AchievementsPage(multiplier: model.work.multiplier, read: model.work.multiplierReadAt, achievements: model.work.achievements,
                       agentsWorking: model.agentsWorking, refresh: { await model.refreshMultiplier() })
            .staleBanner()
            .navigationTitle("Achievements")
            .toolbarTitleDisplayMode(.inline)
    }
}
