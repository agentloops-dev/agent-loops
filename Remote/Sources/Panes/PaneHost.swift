import AgentsKitCore
import SwiftUI

/// The conversation, with its panes in a sheet on iPhone and an inspector on iPad.
struct PaneHost<Chat: View>: View {
    @Environment(RemoteModel.self) private var model
    let agent: Agent
    @ViewBuilder var chat: Chat

    @State private var width: Double = 0
    /// The iPad's columns place the inspector (#9240): a column, or over the chat at 360.
    @Environment(\.padInspector) private var padInspector
    @Environment(\.padInspectorWidth) private var padInspectorWidth
    @Environment(\.horizontalSizeClass) private var sizeClass

    private var state: PaneState { model.panes.state(for: agent.id) }
    private var placement: PanePlacement {
        switch padInspector {
        case .column(let paneWidth): .column(paneWidth: paneWidth)
        // Over the chat, not pushed: the iPad's inspector is never a page of its own.
        case .overlay, .closed: .column(paneWidth: 0)
        case nil: PanePlacement.decide(width: width, preferredPaneWidth: model.panes.preferredColumnWidth)
        }
    }

    var body: some View {
        Group {
            if sizeClass == .compact {
                chat.sheet(isPresented: isOpen) {
                    NavigationStack {
                        PaneView(agent: agent, isColumn: false, isPhoneSheet: true)
                    }
                    .machineLinks(open: openOnMachine)
                    .paperSheet(.question)
                    .presentationDragIndicator(.visible)
                }
            } else {
                padChat
            }
        }
        // A link in a pane (a page, a file, the terminal) to a server on the session's
        // machine opens in the Browser pane (#8881); the chat says the same of its own.
        .machineLinks(open: openOnMachine)
    }

    private var openOnMachine: (URL) -> Void {
        { [model, agent] url in model.openOnMachine(url, for: agent.id) }
    }

    private var isOpen: Binding<Bool> {
        Binding(get: { state.pane != nil }, set: { if !$0 { state.pane = nil } })
    }

    private var padChat: some View {
        HStack(spacing: 0) {
            chat
            if case .column(let paneWidth) = placement, paneWidth > 0, state.pane != nil {
                ColumnHandle(width: paneWidth, preferredWidth: padInspectorWidth)
                PaneView(agent: agent, isColumn: true)
                    .frame(width: paneWidth)
                    .transition(.move(edge: .trailing))
            }
        }
        // When the chat and the inspector cannot each have 320, it opens over the chat (#9126).
        .overlay(alignment: .trailing) {
            if case .overlay(let paneWidth) = padInspector, state.pane != nil {
                PaneView(agent: agent, isColumn: true)
                    .frame(width: paneWidth)
                    .background(Paper.ground)
                    .overlay(alignment: .leading) { Rectangle().fill(Paper.rule).frame(width: 1) }
                    .transition(.move(edge: .trailing))
            }
        }
        .animation(ResponseMotion.snappy, value: state.pane)
        .onGeometryChange(for: Double.self) { $0.size.width } action: { width = $0 }
        .navigationDestination(isPresented: fullScreen) {
            PaneView(agent: agent, isColumn: false)
                .paperGround()
        }
    }

    /// Pushed when there is no room for a column. Setting it false is the Back button,
    /// which closes the pane; the next Panes tap opens it where it was.
    private var fullScreen: Binding<Bool> {
        Binding(get: { placement == .fullScreen && state.pane != nil },
                set: { if !$0 && placement == .fullScreen { state.pane = nil } })
    }
}

/// The rule between the conversation and the column, which can be dragged to size it.
private struct ColumnHandle: View {
    @Environment(RemoteModel.self) private var model
    let width: Double
    let preferredWidth: Binding<Double>?
    @State private var start: Double?

    var body: some View {
        Rectangle()
            .fill(.separator)
            .frame(width: PanePlacement.divider)
            .overlay {
                // Wider than it looks, so a finger finds it.
                Color.clear
                    .frame(width: 24)
                    .contentShape(Rectangle())
                    .gesture(
                        DragGesture(coordinateSpace: .global)
                            .onChanged { value in
                                let from = start ?? width
                                start = from
                                let preferred = max(1, from - value.translation.width)
                                if let preferredWidth { preferredWidth.wrappedValue = preferred }
                                else { model.panes.preferredColumnWidth = preferred }
                            }
                            .onEnded { _ in start = nil }
                    )
            }
            .accessibilityHidden(true)
    }
}

/// One pane, with the switch between them at its top.
struct PaneView: View {
    @Environment(RemoteModel.self) private var model
    let agent: Agent
    let isColumn: Bool
    var isPhoneSheet = false

    @Environment(\.dynamicTypeSize) private var dynamicTypeSize
    @Environment(\.poppedChat) private var popped
    @Environment(\.scenePhase) private var scenePhase
    @State private var backgroundStep: String?
    @State private var scrolledPane: Pane?

    private var state: PaneState { model.panes.state(for: agent.id) }

    private var offered: [Pane] {
        // Page is a document opened by a link. Keep it in reach while that document is open.
        let panes = state.pagePath == nil ? Pane.padPanes : [.page] + Pane.padPanes
        return panes.filter { !model.macLacksPanes || !$0.needsFilePanes } + storedArtifactPane
    }

    var body: some View {
        VStack(spacing: 0) {
            if isPhoneSheet { phoneBar } else { bar }
            Divider()
            content
                .frame(maxWidth: .infinity, maxHeight: .infinity)
        }
        .safeAreaInset(edge: .top, spacing: 0) {
            if !isColumn { StaleBanner(chatHost: agent.host) }
        }
        .navigationTitle(isPhoneSheet ? (agent.title ?? "Agent") : (state.pane?.title ?? ""))
        .navigationBarTitleDisplayMode(.inline)
        .onChange(of: state.pane) { backgroundStep = nil }
        .onChange(of: agent.planInForce) { markPlanSeen() }
        .onChange(of: showsTasks, initial: true) { markPlanSeen() }
        .onChange(of: agent.id) { markPlanSeen() }
        .toolbar {
            if isPhoneSheet {
                ToolbarItem(placement: .topBarTrailing) {
                    Button { state.pane = nil } label: {
                        Label("Close Panes", icon: "xmark").labelStyle(.iconOnly)
                    }
                }
            }
        }
    }

    private var phonePrimary: [Pane] { model.macLacksPanes ? [.tasks] : Pane.phonePrimary }

    private var phoneMore: [Pane] {
        let panes: [Pane] = model.macLacksPanes ? [.exchanged, .background] : Pane.phoneMore
        // Browser is in the phone's menu only while a link has it open (#8881).
        return panes.filter { $0 != .page || state.pagePath != nil }
            + (state.pane == .browser ? [.browser] : []) + storedArtifactPane
    }

    private var storedArtifactPane: [Pane] {
        state.publishedArtifact == nil ? [] : [.storedArtifact]
    }

    private var selected: Pane { state.pane ?? .tasks }

    private var showsTasks: Bool {
        state.pane == .tasks && scenePhase != .background
    }

    private func markPlanSeen() {
        if showsTasks { state.seenPlan = agent.planInForce }
    }

    private var tasksBadge: String? {
        selected == .tasks ? nil : agent.tasksBadge(seen: state.seenPlan)
    }

    private var phoneBar: some View {
        HStack(spacing: Paper.Space.s) {
            if dynamicTypeSize.isAccessibilitySize {
                Menu {
                    paneChoices(phonePrimary + phoneMore)
                } label: {
                    Label(selected.title, icon: "chevron.down")
                        .frame(minHeight: 44)
                }
                Spacer(minLength: 0)
            } else {
                Picker("Pane", selection: Binding<Pane?>(
                    get: { phonePrimary.contains(selected) ? selected : nil },
                    set: { if let pane = $0 { state.show(pane) } })) {
                    ForEach(phonePrimary) { pane in
                        Text(paneLabel(pane)).tag(Optional(pane))
                    }
                }
                .pickerStyle(.segmented)
                Menu {
                    paneChoices(phoneMore)
                } label: {
                    Label("More", icon: "ellipsis")
                        .labelStyle(.iconOnly)
                        .frame(minWidth: 44, minHeight: 44)
                        .contentShape(.rect)
                        .foregroundStyle(phoneMore.contains(selected) ? Paper.accent : Paper.secondary)
                }
                .accessibilityValue(phoneMore.contains(selected) ? selected.title : "")
            }
        }
        .padding(.horizontal, Paper.Space.m)
    }

    private func paneLabel(_ pane: Pane) -> String {
        if pane == .tasks, let plan = agent.planInForce {
            return "\(pane.title) \(plan.stripDone)/\(plan.entries.count)"
        }
        if pane == .changes, let count = state.changeCount {
            return "\(pane.title) \(count)"
        }
        return pane.title
    }

    private func paneChoices(_ panes: [Pane]) -> some View {
        ForEach(panes) { pane in
            Button {
                state.show(pane)
            } label: {
                if selected == pane { Label(paneLabel(pane), icon: "checkmark") }
                else { Text(paneLabel(pane)) }
            }
        }
    }

    private var bar: some View {
        HStack(spacing: 0) {
            ScrollView(.horizontal) {
                HStack(spacing: 0) {
                    ForEach(Array(offered.enumerated()), id: \.element) { index, pane in
                        let badge = pane == .tasks ? tasksBadge : nil
                        PaperIconButton(pane.title, icon: pane.symbol, isOn: selected == pane) {
                            state.show(pane)
                        }
                        .overlay(alignment: .bottom) {
                            if selected == pane {
                                Paper.accent.frame(width: Paper.Space.m, height: 2)
                                    .allowsHitTesting(false)
                            }
                        }
                        .overlay(alignment: .topTrailing) {
                            if let badge {
                                Text(badge)
                                    .appText(.fine)
                                    .monospacedDigit()
                                    .foregroundStyle(Paper.onAccent)
                                    .padding(.horizontal, Paper.Space.xs)
                                    .background(Paper.accent, in: Capsule())
                                    .dynamicTypeSize(...DynamicTypeSize.large)
                                    .allowsHitTesting(false)
                                    .accessibilityHidden(true)
                            }
                        }
                        .accessibilityValue(tabValue(index: index, badge: badge))
                    }
                }
                .scrollTargetLayout()
            }
            .scrollBounceBehavior(.basedOnSize)
            .scrollPosition(id: $scrolledPane)
            .onChange(of: selected, initial: true) { scrolledPane = selected }
            .accessibilityElement(children: .contain)
            .accessibilityLabel("Panes")
            if isColumn {
                PaperIconButton("Hide Inspector", icon: "sidebar.right") { state.pane = nil }
            }
        }
    }

    private func tabValue(index: Int, badge: String?) -> String {
        let position = "tab \(index + 1) of \(offered.count)"
        guard let badge else { return position }
        if badge == "✓" { return "\(position), changed, all tasks done" }
        return "\(position), changed, \(badge) tasks left"
    }

    private var tasks: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: Paper.Space.s) {
                let plan = agent.planInForce
                ViewThatFits(in: .horizontal) {
                    HStack(spacing: Paper.Space.s) { tasksHeading(plan) }
                        .fixedSize(horizontal: true, vertical: false)
                    VStack(alignment: .leading, spacing: Paper.Space.xs) { tasksHeading(plan) }
                }
                if let plan {
                    PlanSteps(plan: plan, whole: true)
                } else {
                    ContentUnavailableView("No plan", icon: "checklist",
                                           description: Text("When the agent makes a plan, its steps are listed here."))
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(Paper.Space.m)
        }
    }

    @ViewBuilder
    private func tasksHeading(_ plan: Plan?) -> some View {
        Text("Tasks")
            .appText(.supporting)
            .fontWeight(.semibold)
            .accessibilityAddTraits(.isHeader)
        if let plan {
            Text(ChatLines.planDone(plan))
                .appText(.fine)
                .monospacedDigit()
                .foregroundStyle(Paper.secondary)
        }
    }

    @ViewBuilder
    private var content: some View {
        if model.macLacksPanes, selected.needsFilePanes || selected == .exchanged {
            VStack(spacing: 0) {
                Text("Update Agent Loops on \(model.macName) to read files and use the terminal here.")
                    .appText(.fine)
                    .foregroundStyle(Paper.secondary)
                    .padding(Paper.Space.m)
                ArtifactsList()
            }
        } else {
            switch state.pane ?? (isPhoneSheet ? .tasks : state.defaultPane) {
            case .tasks:
                tasks
            case .browser:
                if model.host(agent.host, has: Capability.browser1) {
                    AgentBrowserPane(agent: agent)
                        .id(agent.id)
                } else {
                    HostNeedsUpdateView()
                }
            case .background:
                background
            case .page:
                PagePane(agent: agent)
            case .files:
                FilesPane(agent: agent)
            case .changes:
                // Rebuilt per session: its list, open file and folds are that session's (#4020).
                RemoteChangesPane(agent: agent)
                    .id(agent.id)
            case .terminal:
                TerminalPane(agent: agent)
            case .exchanged:
                ArtifactsList()
            case .storedArtifact:
                if let artifact = state.publishedArtifact {
                    RemoteArtifactPage(project: artifact.project, ref: artifact.versionRef, name: "Artifact",
                                       inPane: true)
                        .id(artifact.versionRef)
                }
            case .simulator:
                // The session's Mac's simulators (#842), its screen read while shown; not on a
                // host too old to have them (#1748).
                if model.host(agent.host, has: Capability.simulators1) {
                    SimulatorPaneView(calls: model.simulatorCalls(for: agent.id))
                } else {
                    HostNeedsUpdateView()
                }
            }
        }
    }

    @ViewBuilder
    private var background: some View {
        if let item = agent.background.first(where: { $0.id == backgroundStep }) {
            SubagentStepsView(item: item, entries: model.page(popped).entries) { backgroundStep = nil }
        } else if agent.background.isEmpty {
            ContentUnavailableView("No background work", icon: "clock")
        } else {
            ScrollView {
                VStack(alignment: .leading, spacing: Paper.Space.s) {
                    ForEach(agent.background) { item in
                        BackgroundItemRow(item: item, actions: BackgroundActions(
                            stop: { await model.stopBackground($0, of: agent.id) },
                            steps: { backgroundStep = $0.id },
                            output: { item in
                                if let path = item.outputFilePath {
                                    state.open(file: URL(filePath: path), line: nil)
                                }
                            }), stacked: true)
                    }
                }
                .padding(Paper.Space.m)
            }
        }
    }

}
