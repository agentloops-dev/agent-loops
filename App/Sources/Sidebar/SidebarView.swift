import AgentsKitCore
import SwiftUI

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
    @AppStorage(FeatureFlag.meetingMode.key, store: WindowDefaults.store) private var meetingModeOn = false
    /// The inspector on the approved design (#8748, epic #8741): `chat-sharpened`.
    @AppStorage(FeatureFlag.chatSharpened.key, store: WindowDefaults.store) private var sharpenedOn = false

    private var agent: Agent? { popped.map { model.work.agent($0.id) } ?? model.selectedAgent }
    private var panes: [SidebarPane] {
        SidebarPane.shown(meeting: meetingModeOn, sharpened: sharpenedOn)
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
        }
        .background(Paper.ground)
        .environment(\.chatSharpened, sharpenedOn)
        .accessibilityElement(children: .contain)
        .accessibilityLabel(InspectorWords.name)
    }

    @ViewBuilder
    private var content: some View {
        VStack(spacing: 0) {
            if sharpenedOn {
                InspectorPaneRow(panes: panes, rail: model.flags.isOn(.sectionRail), badges: badges)
            } else {
                header
            }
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

    private var header: some View {
        HStack(spacing: 6) {
            // Words rather than glyphs: a folder, a terminal, a globe and a tray
            // had to be learnt, and "Exchanged" has no glyph that says it. Glyphs
            // only when the column is too narrow for the words, which is when the
            // words would be cut to "Fi…" and "Ex…" and say nothing either.
            ViewThatFits(in: .horizontal) {
                panePicker(iconsOnly: false)
                panePicker(iconsOnly: true)
            }
            // No close button here. The toolbar's toggle already closes it, and two
            // identical icons a few inches apart are one too many.
        }
        .padding(.horizontal, 8)
        .padding(.vertical, 6)
    }

    private func panePicker(iconsOnly: Bool) -> some View {
        Picker("", selection: Binding(get: { frame.pane },
                                      set: { frame.pane = $0 })) {
            ForEach(Array(panes.enumerated()), id: \.element) { index, pane in
                Group {
                    if iconsOnly {
                        Image(icon: pane.symbol)
                            .accessibilityLabel(pane.title)
                    } else {
                        Text(pane.title)
                    }
                }
                // With its key, as the View menu has it: ⌥⌘1… with the section rail (#8740).
                .help(MenuKeys.pane(at: index, rail: model.flags.isOn(.sectionRail))
                    .map { "\(pane.title) (\($0.glyphs))" } ?? pane.title)
                .tag(pane)
            }
        }
        .pickerStyle(.segmented)
        .labelsHidden()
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
            if shows(.meeting, state) {
                MeetingPane(agent: agent)
                    .opacity(frame.pane == .meeting ? 1 : 0)
                    .allowsHitTesting(frame.pane == .meeting)
            }
            if shows(.artifacts, state) {
                ArtifactsPane(agent: agent, state: state)
                    .opacity(frame.pane == .artifacts ? 1 : 0)
                    .allowsHitTesting(frame.pane == .artifacts)
            }
            if shows(.background, state) {
                BackgroundPane(agent: agent, state: state)
                    .opacity(frame.pane == .background ? 1 : 0)
                    .allowsHitTesting(frame.pane == .background)
            }
            // The agent's plan as it is now (#9094), on the approved design.
            if sharpenedOn, shows(.tasks, state) {
                TasksPane(agent: agent, state: state, isVisible: frame.pane == .tasks)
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
        .onChange(of: meetingModeOn) { _, on in
            if !on {
                state.opened.remove(.meeting)
                if frame.pane == .meeting { frame.pane = .files }
            }
        }
        .onChange(of: sharpenedOn) { _, on in
            if !on {
                state.opened.remove(.tasks)
                if frame.pane == .tasks { frame.pane = .files }
            }
        }
    }

    private func shows(_ pane: SidebarPane, _ state: AgentPaneState) -> Bool {
        guard pane != .meeting || meetingModeOn else { return false }
        return frame.pane == pane || state.opened.contains(pane)
    }
}

/// The approved pane row (#8582, #8748): 44 high, an icon-only button of 30 × 28 (icon 16) per
/// pane with its name and a help tag with its key, the chosen one on `selection` with a 2 pt
/// accent line under it, and Hide Inspector at the right. A pane whose flag is off is not in it.
/// VoiceOver reads it as a tab group: "Changes, tab 2 of 8, selected".
private struct InspectorPaneRow: View {
    @Environment(SidebarFrame.self) private var frame
    let panes: [SidebarPane]
    /// The section rail is on, so the keys are ⌥⌘1… and ⌥⌘0 (#8740).
    let rail: Bool
    /// A small count on a pane's tab when something changed there out of sight (#9094).
    var badges: [SidebarPane: String] = [:]

    var body: some View {
        HStack(spacing: 2) {
            HStack(spacing: 2) {
                ForEach(Array(panes.enumerated()), id: \.element) { index, pane in
                    tab(pane, at: index)
                }
            }
            .accessibilityElement(children: .contain)
            .accessibilityLabel("Panes")
            Spacer(minLength: Paper.Space.s)
            Button(InspectorWords.hide, icon: "sidebar.trailing") { frame.isOpen = false }
                .labelStyle(.iconOnly)
                .paperIconButton()
                .help("\(InspectorWords.hide) (\(MenuKeys.inspector(rail: rail).glyphs))")
        }
        .padding(.horizontal, Paper.Space.s)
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
        .help(MenuKeys.pane(at: index, rail: rail).map { "\(pane.title) (\($0.glyphs))" } ?? pane.title)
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
    @AppStorage(FeatureFlag.chatSharpened.key, store: WindowDefaults.store) private var sharpenedOn = false

    private var fits: Bool { SidebarFrame.fits(inWindowOf: frame.windowWidth) }

    var body: some View {
        Button {
            guard fits else { return }
            if frame.isOpen { frame.isOpen = false } else { frame.open() }
        } label: {
            Image(toolbarIcon: "sidebar.trailing")
        }
        .disabled(!fits && !frame.isOpen)
        .help(fits
              ? (sharpenedOn ? (frame.isOpen ? InspectorWords.hide : InspectorWords.show)
                             : (frame.isOpen ? "Hide inspector" : "Show inspector"))
                + " (\(MenuKeys.inspector(rail: model.flags.isOn(.sectionRail)).glyphs))"
              : "The window is too narrow to show the inspector and the transcript at once. Make it wider.")
        .paperToolbarButton(isOn: frame.isOpen)
    }
}
