import AgentsKitCore
import SwiftUI

/// The same chat and inspector in a project or a detached session window.
struct ChatWithInspector: View {
    @Environment(SidebarFrame.self) private var frame
    let chat: PoppedChat
    let width: CGFloat
    let overChat: Bool

    var body: some View {
        let showsInspector = frame.isOpen && SidebarFrame.fits(inWindowOf: width)
        // The inspector with its resize handle, beside the chat or over it.
        let inspectorWidth = SidebarFrame.drawnWidth(frame.width, inWindowOf: width) + 8
        HStack(spacing: 0) {
            ChatView()
                .sessionMachineLinks(chat.id)
                .frame(maxWidth: .infinity)
            // In a chat column from 800 pt (#10366) the chat leaves the inspector its room.
            if showsInspector, !overChat {
                Color.clear
                    .frame(width: inspectorWidth)
                    .accessibilityHidden(true)
            }
        }
        // One inspector, in one place in the tree at every width (#9205): only its
        // room beside the chat and Esc change at 800 pt of column, so crossing it
        // does not build every pane again. Under 800 pt (#8748, #10366) it is over the chat
        // at level 1 and Esc puts it away.
        .overlay(alignment: .trailing) {
            if showsInspector {
                AboveAppKit {
                    SidebarView(windowWidth: width)
                        .sessionMachineLinks(chat.id)
                }
                .frame(width: inspectorWidth)
                .background {
                    Paper.ground
                        .opacity(overChat ? 1 : 0)
                }
                .transition(.move(edge: .trailing))
            }
        }
        .onExitCommand(perform: showsInspector && overChat ? { frame.isOpen = false } : nil)
        .environment(\.poppedChat, chat)
        .paperGround()
    }
}

/// The column on the right of the conversation.
///
/// It is the user's, not the agent's. What it shows follows the selected agent, and
/// when it is closed none of it is running: no folder watch, no web view, no shell
/// attached. Nor is a pane never chosen for the agent (#213). That is FR-006 kept by construction rather than by care, because the whole
/// subtree is absent rather than hidden.
struct SidebarView: View {
    @Environment(AppModel.self) private var model
    @Environment(SidebarFrame.self) private var frame
    @Environment(SidebarStates.self) private var states
    /// A folder's window shows its own session here, not the main window's (#1089).
    @Environment(\.poppedChat) private var popped

    private var agent: Agent? { popped.map { model.work.agent($0.id) } ?? model.selectedAgent }
    private var panes: [SidebarPane] {
        let hasArtifact = agent.map { states.state(for: $0.id).publishedArtifact != nil } ?? false
        return SidebarPane.allCases.filter { $0 != .storedArtifact || hasArtifact || frame.pane == .storedArtifact }
    }

    /// The width of the whole window, so the column can refuse to take more than its
    /// share.
    let windowWidth: Double

    var body: some View {
        HStack(spacing: 0) {
            ResizeHandle(windowWidth: windowWidth)
            // Held inside the room's limits here as well as when it opens and is dragged:
            // the window narrows and widens under a width kept, and the session and the
            // inspector each keep their third whatever was stored (#8903).
            content
                .frame(width: SidebarFrame.drawnWidth(frame.width, inWindowOf: windowWidth))
                .clipped()
        }
        .background(Paper.ground)
        .environment(\.chatSharpened, true)
        .accessibilityElement(children: .contain)
        .accessibilityLabel(InspectorWords.name)
    }

    @ViewBuilder
    private var content: some View {
        VStack(spacing: 0) {
            InspectorPaneRow(panes: panes, badges: badges)
            Divider()
            if let agent {
                pane(for: agent)
                    // Rebuilt per agent: switching agents switches what the sidebar
                    // shows, which is FR-002. The state each pane returns to is kept
                    // in SidebarStates and outlives this identity change.
                    .id(agent.id)
            } else {
                NoAgent()
            }
        }
    }

    /// A tab's badge, for what changed in a pane the person is not looking at: the Tasks
    /// pane's when the plan changed (#9094). Nothing opens on its own.
    private var badges: [SidebarPane: String] {
        guard let agent, frame.pane != .tasks else { return [:] }
        let seen = states.state(for: agent.id).seenPlan
        return agent.tasksBadge(seen: seen).map { [.tasks: $0] } ?? [:]
    }

    @ViewBuilder
    private func pane(for agent: Agent) -> some View {
        let state = states.state(for: agent.id)
        // Each pane is built the first time it is chosen for this agent, and kept alive
        // hidden from then on, so moving between panes does not lose a page, a folder or
        // a shell (FR-022, FR-031). Only the chosen one is on screen. One never chosen is
        // never built: no shell attached, no web view made (#213).
        ZStack {
            if shows(.files, state) {
                FilesPane(agent: agent, state: state)
                    .opacity(frame.pane == .files ? 1 : 0)
                    .allowsHitTesting(frame.pane == .files)
            }
            if shows(.changes, state) {
                ChangesPane(agent: agent, state: state)
                    .opacity(frame.pane == .changes ? 1 : 0)
                    .allowsHitTesting(frame.pane == .changes)
            }
            if shows(.terminal, state) {
                TerminalPane(agent: agent, state: state, isVisible: frame.pane == .terminal)
                    .opacity(frame.pane == .terminal ? 1 : 0)
                    .allowsHitTesting(frame.pane == .terminal)
            }
            if shows(.browser, state) {
                BrowserPane(agent: agent, state: state)
                    .opacity(frame.pane == .browser ? 1 : 0)
                    .allowsHitTesting(frame.pane == .browser)
            }
            if shows(.artifacts, state) {
                ArtifactsPane(agent: agent, state: state)
                    .opacity(frame.pane == .artifacts ? 1 : 0)
                    .allowsHitTesting(frame.pane == .artifacts)
            }
            if shows(.storedArtifact, state) {
                if let published = state.publishedArtifact, let client = model.controlRequests,
                   let pairing = ControlConfig.client, let store = model.workCache {
                    ProjectArtifactBrowser(
                        project: published.project, title: model.projectNames.name(of: published.project) ?? "this project",
                        client: client,
                        cache: ProjectArtifactCache(store: store, client: pairing, project: published.project),
                        publishedVersion: published.versionRef
                    ) { nil }
                    .id(published.versionRef)
                    .opacity(frame.pane == .storedArtifact ? 1 : 0)
                    .allowsHitTesting(frame.pane == .storedArtifact)
                } else if frame.pane == .storedArtifact {
                    ContentUnavailableView("No artifact open", icon: "archivebox")
                        .frame(maxWidth: .infinity, maxHeight: .infinity)
                }
            }
            if shows(.background, state) {
                BackgroundPane(agent: agent, state: state)
                    .opacity(frame.pane == .background ? 1 : 0)
                    .allowsHitTesting(frame.pane == .background)
            }
            // The agent's plan as it is now (#9094).
            if shows(.tasks, state) {
                TasksPane(plan: agent.planInForce, state: state, isVisible: frame.pane == .tasks)
                    .opacity(frame.pane == .tasks ? 1 : 0)
                    .allowsHitTesting(frame.pane == .tasks)
            }
            // The session's Mac's simulators (#842): its screen is read only while shown.
            if shows(.simulator, state) {
                // Not on a host too old to have them (#1748).
                Group {
                    if model.host(agent.host, has: Capability.simulators1) {
                        SimulatorPaneView(calls: model.simulatorCalls(for: agent.id), isVisible: frame.pane == .simulator)
                    } else {
                        HostNeedsUpdateView()
                    }
                }
                .opacity(frame.pane == .simulator ? 1 : 0)
                .allowsHitTesting(frame.pane == .simulator)
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .onChange(of: frame.pane, initial: true) { _, pane in state.opened.insert(pane) }
        // Choosing the Terminal is choosing to type in it: the shell on top takes the
        // keyboard, without a click into it first (#401). Not on an agent switch, which
        // leaves the keyboard where it was.
        .onChange(of: frame.pane) { _, pane in
            if pane == .terminal { state.shellToFocus = state.frontShell }
        }
    }

    private func shows(_ pane: SidebarPane, _ state: AgentPaneState) -> Bool {
        return frame.pane == pane || state.opened.contains(pane)
    }
}

/// The approved pane row (#8582, #8748): 44 high, an icon-only button of 30 × 28 (icon 16) per
/// pane with its name and a help tag with its key, the chosen one on `selection` with a 2 pt
/// accent line under it. Scroll the row when the tabs need more room.
/// VoiceOver reads it as a tab group: "Changes, tab 2 of 8, selected".
private struct InspectorPaneRow: View {
    @Environment(SidebarFrame.self) private var frame
    let panes: [SidebarPane]
    /// A small count on a pane's tab when something changed there out of sight (#9094).
    var badges: [SidebarPane: String] = [:]

    var body: some View {
        ScrollView(.horizontal) {
            HStack(spacing: 2) {
                ForEach(Array(panes.enumerated()), id: \.element) { index, pane in
                    tab(pane, at: index)
                }
            }
            .padding(.horizontal, Paper.Space.s)
            .frame(height: 44)
            .accessibilityElement(children: .contain)
            .accessibilityLabel("Panes")
        }
        .frame(height: 44)
    }

    private func tab(_ pane: SidebarPane, at index: Int) -> some View {
        let chosen = frame.pane == pane
        return Button {
            frame.pane = pane
        } label: {
            Image(icon: pane.symbol)
                .frame(width: 18, height: 16)
        }
        // `selection` and the accent icon when chosen (#8585), and the 2 pt accent line under it.
        .paperIconButton(isOn: chosen)
        .overlay(alignment: .bottom) {
            if chosen {
                Rectangle().fill(Paper.accent).frame(height: 2).padding(.horizontal, 4)
                    .allowsHitTesting(false)
            }
        }
        .overlay(alignment: .topTrailing) {
            if let badge = badges[pane] {
                Text(badge)
                    .appText(.fine)
                    .monospacedDigit()
                    .foregroundStyle(Paper.onAccent)
                    .padding(.horizontal, 4)
                    .frame(minWidth: 14, minHeight: 14)
                    .background(Paper.accent, in: Capsule())
                    .offset(x: 4, y: -2)
                    .allowsHitTesting(false)
                    .accessibilityHidden(true)
            }
        }
        .help(MenuKeys.pane(at: index).map { "\(pane.title) (\($0.glyphs))" } ?? pane.title)
        .accessibilityLabel(pane.title)
        .accessibilityValue(InspectorWords.tab(index + 1, of: panes.count, badge: badges[pane]))
        .accessibilityAddTraits(chosen ? [.isSelected] : [])
    }
}

/// What the sidebar says when there is no agent to show. Not five blank panes (FR-007).
private struct NoAgent: View {
    var body: some View {
        ContentUnavailableView("No session selected", icon: "square.dashed",
                               description: Text("Select a session to see its files, shell and artifacts."))
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }
}

/// The draggable edge. Dragging left widens the column, which is the direction the
/// pointer moves, so the handle follows the hand rather than the number.
///
/// The grip is laid out as a strip of its own rather than drawn over its neighbours.
/// A shell and a web page are AppKit views, and those sit above anything SwiftUI draws
/// over them, so a grip that overlapped the pane only worked on one side of the line.
/// And the drag is read in the window's coordinates: the handle moves as the column
/// widens, and a distance measured from something that is itself moving is measured
/// twice.
private struct ResizeHandle: View {
    @Environment(SidebarFrame.self) private var frame
    let windowWidth: Double
    @State private var widthWhenDragBegan: Double?

    var body: some View {
        Rectangle()
            .fill(.clear)
            .frame(width: 8)
            .overlay { Divider() }
            .contentShape(Rectangle())
            .pointerStyle(.frameResize(position: .leading))
            .gesture(
                DragGesture(minimumDistance: 1, coordinateSpace: .global)
                    .onChanged { value in
                        let start = widthWhenDragBegan
                            ?? SidebarFrame.drawnWidth(frame.width, inWindowOf: windowWidth)
                        widthWhenDragBegan = start
                        frame.setWidth(start - value.translation.width,
                                       inWindowOf: windowWidth)
                    }
                    .onEnded { _ in widthWhenDragBegan = nil }
            )
            .accessibilityLabel("Resize the inspector")
    }
}

/// The control that opens the column, and says why it cannot when the window is too
/// narrow for the conversation and the sidebar both.
///
/// It reads the measured width itself and is given none (#5947). The width is measured
/// while the window lays out. When the window's toolbar read it, each new width built the
/// whole toolbar again in that layout pass, and each new toolbar asked AppKit for one more
/// Update Constraints pass, until AppKit threw. Now a new width runs only this button's
/// body, and the toolbar changes only when the button changes.
struct SidebarToggle: View {
    @Environment(SidebarFrame.self) private var frame
    @Environment(AppModel.self) private var model

    private var fits: Bool { SidebarFrame.fits(inWindowOf: frame.windowWidth) }

    var body: some View {
        Button {
            guard fits else { return }
            if frame.isOpen { frame.isOpen = false } else { frame.open() }
        } label: {
            Image(toolbarIcon: "sidebar.trailing")
        }
        // Too narrow for it, the inspector is not drawn, so the button is off and shows off
        // (#9205); one left open comes back when the window is wide enough again.
        .disabled(!fits)
        .help(fits
              ? (frame.isOpen ? InspectorWords.hide : InspectorWords.show)
                + " (\(MenuKeys.inspector.glyphs))"
              : "The window is too narrow to show the inspector and the transcript at once. Make it wider.")
        .paperToolbarButton(isOn: fits && frame.isOpen)
    }
}
