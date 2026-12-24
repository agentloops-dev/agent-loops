import AgentsKitCore
import SwiftUI

extension EnvironmentValues {
    /// Drawn as a page of the iPad's sidebar (#10256): Workflows and Artifacts have a large title.
    @Entry var inPadPage = false
    /// Where the iPad's columns put the inspector (#9240), for the chat's panes. Nil outside them:
    /// a session's own scene and an iPhone decide by `PanePlacement`.
    @Entry var padInspector: PadColumns.Inspector? = nil
    /// Drag width for this window. Zero means the inspector uses half the space.
    @Entry var padInspectorWidth: Binding<Double>?
    /// Search presentation in this iPad window's sidebar.
    @Entry var padSessionSearch: Binding<Bool>?
}

/// The iPad's columns at a regular width (#9240, #10256): the **sidebar** (320), the **chat** (the
/// detail), and the **inspector**, which the chat's `PaneHost` draws where `PadColumns` says. The
/// sidebar is the Mac main window's: one for all projects (#10005), with no rail. It hides first,
/// when the chat would be under 380; ⌃⌘S or the button at the detail's corner then slides it over
/// the chat. A compact width draws the iPhone's tabs instead (`RemotePhoneTabs`).
struct RemotePadColumns<Detail: View>: View {
    @Environment(RemoteModel.self) private var model
    @ViewBuilder let detail: () -> Detail
    @State private var list = PadColumns.ListState()
    @SceneStorage("remote.padInspectorWidth") private var preferredInspectorWidth: Double = 0
    @State private var width: Double = 0
    @State private var showsSettings = false
    @State private var searchingSessions = false

    /// The open session's inspector has a pane open.
    private var inspectorOpen: Bool {
        guard let id = model.selection else { return false }
        return model.panes.state(for: id).pane != nil
    }

    var body: some View {
        let preferred = preferredInspectorWidth > 0 ? preferredInspectorWidth : nil
        let layout = PadColumns.layout(width: width, inspectorOpen: inspectorOpen,
                                       preferredInspector: preferred, sizes: Self.sizes)
        let listIsColumn = layout.showsList && !list.hidden
        let actions = RemotePadActions(
            model: model, list: $list, listFits: layout.showsList,
            searching: $searchingSessions, settings: $showsSettings)
        HStack(alignment: .top, spacing: 0) {
            if listIsColumn {
                sidebar
                    .frame(width: Paper.Size.listWidthTouch)
                    .transition(.move(edge: .leading))
                Rectangle().fill(Paper.rule).frame(width: 1).ignoresSafeArea()
            }
            detail()
                .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
                .overlay(alignment: .topLeading) {
                    if !listIsColumn, list.over {
                        sidebar
                            .frame(width: Paper.Size.listWidthTouch)
                            .overlay(alignment: .trailing) { Rectangle().fill(Paper.rule).frame(width: 1) }
                            .transition(.move(edge: .leading))
                    }
                }
                .overlay(alignment: .topLeading) {
                    if !listIsColumn, !list.over { showSidebarButton(actions) }
                }
        }
        .animation(Paper.Motion.quick, value: listIsColumn)
        .animation(Paper.Motion.quick, value: list.over)
        .environment(\.padInspector, list.hidden ? inspectorWithoutList(preferred: preferred) : layout.inspector)
        .environment(\.padInspectorWidth, $preferredInspectorWidth)
        .onGeometryChange(for: Double.self) { $0.size.width } action: { width = $0 }
        .focusedSceneValue(\.remotePad, actions)
        // A pick from here or from outside (a notification, the widget): the sidebar over the chat
        // goes, so the pick is in view.
        .onChange(of: model.sidebarItem) { list.over = false }
        .onChange(of: model.padPage) { list.over = false }
        // There is room again: the sidebar is a column, not over the chat.
        .onChange(of: layout.showsList) { _, fits in
            if fits { list.over = false }
        }
        .sheet(isPresented: $showsSettings) { RemoteSettings() }
        .onChange(of: model.settingsDestination) { _, asked in if asked != nil { showsSettings = true } }
    }

    private static var sizes: PadColumns.Sizes { PadColumns.Sizes(
        list: Paper.Size.listWidthTouch, chatMin: Paper.Size.chatWidthMinTouch,
        inspectorMin: Paper.Size.inspectorWidthMinTouch, overlay: Paper.Size.inspectorOverlayWidthTouch) }

    private func inspectorWithoutList(preferred: Double?) -> PadColumns.Inspector {
        var sizes = Self.sizes
        sizes.list = 0
        sizes.chatMin = sizes.inspectorMin
        return PadColumns.layout(width: width, inspectorOpen: inspectorOpen,
                                 preferredInspector: preferred, sizes: sizes).inspector
    }

    /// The button that brings the sidebar back while it is hidden.
    private func showSidebarButton(_ actions: RemotePadActions) -> some View {
        Button(action: actions.toggleList) {
            Image(icon: "sidebar.left").glyph(size: 18)
                .frame(width: 44, height: 44)
        }
        .foregroundStyle(Paper.secondary)
        .padding(.leading, Paper.Space.xs)
        .accessibilityLabel(actions.sidebarToggleTitle)
    }

    /// The sidebar, on a stack of its own for its title bar. A row opens its page in the chat's
    /// column, never on this stack.
    private var sidebar: some View {
        NavigationStack {
            RemotePadSidebar(settings: $showsSettings)
        }
        .frame(maxHeight: .infinity, alignment: .top)
        .background(Paper.sidebar)
        .environment(\.padSessionSearch, $searchingSessions)
    }
}

/// A row of a section's list that opens a page, pushed on the stack it is in (#9126).
struct PlaceLink<Label: View>: View {
    let place: PhoneTabs.Place
    @ViewBuilder let label: () -> Label

    var body: some View {
        NavigationLink(value: place, label: label)
    }
}

/// What the iPad's detail column shows before anything is picked (#10373, problem 20 of #10358): what to
/// do next, with the one way to start, never a blank page.
struct RemotePadEmptyDetail: View {
    @Environment(RemoteModel.self) private var model

    var body: some View {
        ContentUnavailableView {
            Label("Pick a session", icon: "bubble.left.and.bubble.right")
        } description: {
            Text("Choose one from the list, or start a new one.")
        } actions: {
            if !model.needsPairing {
                NewFolderMenu(showsMachineActions: false, composes: true)
            }
        }
        .paperGround()
    }
}
