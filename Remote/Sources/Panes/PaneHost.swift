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
        if PaneView.usesPhoneSheet {
            chat.sheet(isPresented: isOpen) {
                NavigationStack {
                    PaneView(agent: agent, isColumn: false, isPhoneSheet: true)
                }
                .paperSheet(.question)
                .presentationDragIndicator(.visible)
            }
        } else {
            padChat
        }
    }

    private var isOpen: Binding<Bool> {
        Binding(get: { state.pane != nil }, set: { if !$0 { state.pane = nil } })
    }

    private var padChat: some View {
        HStack(spacing: 0) {
            chat
            if case .column(let paneWidth) = placement, paneWidth > 0, state.pane != nil {
                ColumnHandle(width: paneWidth)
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
                    .paperShadow(.floating)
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
                        DragGesture()
                            .onChanged { value in
                                let from = start ?? width
                                start = from
                                model.panes.preferredColumnWidth = from - value.translation.width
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
    @State private var backgroundStep: String?

    static var usesPhoneSheet: Bool { UIDevice.current.userInterfaceIdiom == .phone }

    private var state: PaneState { model.panes.state(for: agent.id) }

    /// What can be switched to. The Page once there is a page; the Terminal while the
    /// Mac can give one; never the Mac's own Browser (FR-030).
    private var offered: [Pane] {
        if model.macLacksPanes { return [.exchanged] }
        return Pane.padPanes.filter { $0 != .page || state.pagePath != nil }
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
        return panes.filter { $0 != .page || state.pagePath != nil }
    }

    private var selected: Pane { state.pane ?? .tasks }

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
        HStack(spacing: 8) {
            Picker("Pane", selection: Binding(get: { state.pane ?? state.defaultPane },
                                              set: { state.show($0) })) {
                ForEach(offered) { pane in
                    Text(pane.title).tag(pane)
                }
            }
            .pickerStyle(.segmented)
            if isColumn {
                Button {
                    state.pane = nil
                } label: {
                    Label("Close", icon: "xmark")
                        .labelStyle(.iconOnly)
                }
                .paperIconButton()
                .accessibilityHint("Closes the pane beside the conversation")
            }
        }
        .padding(.horizontal, Paper.Space.m)
        .padding(.vertical, Paper.Space.s)
    }

    @ViewBuilder
    private var content: some View {
        if model.macLacksPanes, !isPhoneSheet || selected == .exchanged {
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
                if let plan = agent.planInForce, !plan.entries.isEmpty {
                    ScrollView {
                        PlanSteps(plan: plan, whole: true)
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .padding(Paper.Space.m)
                    }
                } else {
                    ContentUnavailableView("No tasks yet", icon: "checklist",
                                           description: Text("Tasks appear when the agent shares a plan."))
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
