import AgentsKitCore
import SwiftUI

extension EnvironmentValues {
    /// Drawn in the iPad's list column, beside the rail (#9240): the Sessions list leaves out what
    /// the rail's other sections have, as an iPhone's Sessions tab does.
    @Entry var onRail = false
    /// How a section's list opens a page, when not by pushing it on its own stack: on an iPad,
    /// in the chat's column (#9240). Nil on an iPhone, where a row is a `NavigationLink`.
    @Entry var openPlace: OpenPlace?
    /// Where the iPad's columns put the inspector (#9240), for the chat's panes. Nil outside them:
    /// a session's own scene and an iPhone decide by `PanePlacement`.
    @Entry var padInspector: PadColumns.Inspector? = nil
    /// Drag width for this window. Zero means the inspector uses half the space.
    @Entry var padInspectorWidth: Binding<Double>?
    /// Search presentation in this iPad window's Sessions list.
    @Entry var padSessionSearch: Binding<Bool>?
}

/// How a section's list opens a page in the chat's column on an iPad (#9240).
struct OpenPlace {
    let open: @MainActor (PhoneTabs.Place) -> Void

    @MainActor func callAsFunction(_ place: PhoneTabs.Place) { open(place) }
}

/// The iPad's four columns at a regular width (#9240, gate #9126): the **rail** (72, never
/// hides), the section's **list** (320), the **chat** (the detail), and the **inspector**, which
/// the chat's `PaneHost` draws where `PadColumns` says. The list hides first, when the chat would
/// be under 380; a press on the chosen rail item, or ⌃⌘S, then slides it over the chat. A compact
/// width draws the iPhone's tabs instead (`RemotePhoneTabs`).
struct RemotePadColumns<Detail: View>: View {
    @Environment(RemoteModel.self) private var model
    @ViewBuilder let detail: () -> Detail
    @SceneStorage("remote.padSection") private var section = SectionRail.first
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
            model: model, section: $section, list: $list, listFits: layout.showsList,
            searching: $searchingSessions, settings: $showsSettings)
        HStack(alignment: .top, spacing: 0) {
            RemoteRail(sections: PadColumns.railSections(), chosen: section,
                       badges: model.projectBadges(),
                       press: { press($0, listIsColumn: listIsColumn) },
                       home: { model.allProjectsAsked = true },
                       sidebarTitle: actions.sidebarToggleTitle, toggleSidebar: actions.toggleList,
                       settings: { showsSettings = true })
            if listIsColumn {
                listColumn
                    .frame(width: Paper.Size.listWidthTouch)
                    .transition(.move(edge: .leading))
                Rectangle().fill(Paper.rule).frame(width: 1).ignoresSafeArea()
            }
            detail()
                .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
                .overlay(alignment: .topLeading) {
                    if !listIsColumn, list.over {
                        listColumn
                            .frame(width: Paper.Size.listWidthTouch)
                            .overlay(alignment: .trailing) { Rectangle().fill(Paper.rule).frame(width: 1) }
                            .transition(.move(edge: .leading))
                    }
                }
        }
        .animation(Paper.Motion.quick, value: listIsColumn)
        .animation(Paper.Motion.quick, value: list.over)
        .environment(\.padInspector, list.hidden ? inspectorWithoutList(preferred: preferred) : layout.inspector)
        .environment(\.padInspectorWidth, $preferredInspectorWidth)
        .onGeometryChange(for: Double.self) { $0.size.width } action: { width = $0 }
        .focusedSceneValue(\.remotePad, actions)
        // A pick from here or from outside (a notification, the widget): its section on the rail,
        // and the list over the chat goes, so the pick is in view.
        .onChange(of: model.sidebarItem) { _, pick in
            if let home = PadColumns.section(of: pick), home != section { section = home }
            list.over = false
        }
        // There is room again: the list is a column, not over the chat.
        .onChange(of: layout.showsList) { _, fits in
            if fits { list.over = false }
        }
        .sheet(isPresented: $showsSettings) { RemoteSettings() }
    }

    private static var sizes: PadColumns.Sizes { PadColumns.Sizes(
        rail: Paper.Size.railWidthTouch, list: Paper.Size.listWidthTouch, chatMin: Paper.Size.chatWidthMinTouch,
        inspectorMin: Paper.Size.inspectorWidthMinTouch, overlay: Paper.Size.inspectorOverlayWidthTouch) }

    private func inspectorWithoutList(preferred: Double?) -> PadColumns.Inspector {
        var sizes = Self.sizes
        sizes.list = 0
        sizes.chatMin = sizes.inspectorMin
        return PadColumns.layout(width: width, inspectorOpen: inspectorOpen,
                                 preferredInspector: preferred, sizes: sizes).inspector
    }

    private func press(_ pressed: PadColumns.Section, listIsColumn: Bool) {
        let next = PadColumns.press(pressed, chosen: section, showsList: listIsColumn, listOver: list.over)
        section = next.section
        list.over = next.listOver
    }

    /// The chosen section's list, on a stack of its own for its title bar. A row opens its page
    /// in the chat's column, never on this stack.
    private var listColumn: some View {
        NavigationStack {
            sectionList
        }
        .frame(maxHeight: .infinity, alignment: .top)
        .background(Paper.sidebar)
        .focusedValue(\.remotePadList, true)
        .environment(\.padSessionSearch, $searchingSessions)
        .environment(\.onRail, true)
        .environment(\.openPlace, OpenPlace { [model] place in
            if case .page(let item) = place { model.sidebarItem = item }
        })
    }

    @ViewBuilder
    private var sectionList: some View {
        switch section {
        case .sessions: RemoteSidebar()
        case .work:
            RemoteWorkRoot { item in
                if case .work(let kind) = item { model.openWorkList(kind) }
                model.sidebarItem = item
            }
        case .workflows: RemoteWorkflowsList().id(model.shownProject)
        case .machines: RemoteMachinesRoot()
        case .reports: RemotePagesList(section: .reports, items: PhoneTabs.reportPages)
        case .status: RemotePagesList(section: .status, items: PhoneTabs.appStatusPages)
        case .artifacts: RemoteArtifactsRoot()
        case .connectors: RemoteStatusConnectors(personal: false).id(model.shownProject)
        }
    }
}

/// The iPad's section rail (#9126): 72 wide in the `rail` colour, with a rule to the list, an item
/// of 60 × 56 for each section, and Settings at its foot. The chosen item has `selection` and the
/// 3 pt accent bar, as on the Mac (`SectionRailView`). VoiceOver reads it as a tab group.
private struct RemoteRail: View {
    let sections: [PadColumns.Section]
    let chosen: PadColumns.Section
    let badges: [SectionRail.Section: SectionRail.Badge]
    let press: (PadColumns.Section) -> Void
    let home: () -> Void
    let sidebarTitle: String
    let toggleSidebar: () -> Void
    let settings: () -> Void

    var body: some View {
        VStack(spacing: 0) {
            RemoteRailItem(title: "Home", icon: "house", isChosen: false,
                           spokenTitle: "Back to Home", position: nil, press: home)
                .padding(.top, Paper.Space.s)
            // The items scroll when the rail is shorter than they are (AX2, a short window): none is cut.
            ScrollView(.vertical) {
                VStack(spacing: Paper.Space.xs) {
                    ForEach(Array(sections.enumerated()), id: \.element) { index, section in
                        RemoteRailItem(title: section.rawValue, icon: PhoneTabs.icon(of: section),
                                       isChosen: section == chosen, badge: badges[section],
                                       spokenTitle: SectionRail.label(of: section, badge: badges[section], countsAllMachines: true),
                                       position: "tab \(index + 1) of \(sections.count)") { press(section) }
                    }
                }
                .padding(.vertical, Paper.Space.s)
            }
            .scrollIndicators(.never)
            .scrollBounceBehavior(.basedOnSize)
            RemoteRailItem(title: sidebarTitle, icon: "sidebar.left", isChosen: false,
                           position: nil, titleLines: 2, press: toggleSidebar)
            RemoteRailItem(title: "Settings", icon: "gearshape", isChosen: false, position: nil, press: settings)
                .padding(.vertical, Paper.Space.s)
        }
        .frame(width: Paper.Size.railWidthTouch)
        .frame(maxHeight: .infinity)
        .background(Paper.rail.ignoresSafeArea())
        .overlay(alignment: .trailing) {
            Rectangle().fill(Paper.rule).frame(width: 1).ignoresSafeArea()
        }
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Sections")
    }
}

/// One item of the iPad's rail: an icon of 20 and a one-word label in `fine`.
private struct RemoteRailItem: View {
    let title: String
    let icon: String
    let isChosen: Bool
    var badge: SectionRail.Badge?
    var spokenTitle: String?
    /// What VoiceOver says after its name: "tab 1 of 6". Nil for Settings, which is not a section.
    let position: String?
    var titleLines = 1
    let press: () -> Void

    var body: some View {
        VStack(spacing: 2) {
            Image(icon: icon)
                .glyph(size: 20)
                .overlay(alignment: .topTrailing) {
                    if let badge {
                        SectionRailBadge(badge: badge)
                            // The rail cell has a fixed height. Keep the ring clear of the label.
                            .dynamicTypeSize(...DynamicTypeSize.large)
                            .alignmentGuide(.top) { $0[VerticalAlignment.center] }
                            .alignmentGuide(.trailing) { $0[HorizontalAlignment.center] }
                    }
                }
            Text(title)
                .appText(.fine)
                .lineLimit(titleLines)
                .multilineTextAlignment(.center)
                .minimumScaleFactor(0.6)
        }
        .foregroundStyle(isChosen ? Paper.ink : Paper.secondary)
        .frame(width: Paper.Size.railItemWidthTouch, height: Paper.Size.railItemHeightTouch)
        .background(RoundedRectangle(cornerRadius: Paper.Radius.row).fill(isChosen ? Paper.selection : Color.clear))
        .contentShape(.hoverEffect, RoundedRectangle(cornerRadius: Paper.Radius.row))
        .contentShape(Rectangle())
        .hoverEffect(.highlight)
        // A tap target, not a `Button`: it draws its own chosen state, as the Mac's rail does.
        .onTapGesture(perform: press)
        .frame(maxWidth: .infinity)
        .overlay(alignment: .leading) {
            if isChosen {
                Rectangle().fill(Paper.accent).frame(width: 3, height: Paper.Size.railItemHeightTouch)
            }
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(spokenTitle ?? title)
        .accessibilityValue(position ?? "")
        .accessibilityAddTraits(isChosen ? [.isButton, .isSelected] : .isButton)
        .accessibilityAction(.default, press)
    }
}

/// A row of a section's list that opens a page: pushed on the tab's stack on an iPhone, shown in
/// the chat's column on an iPad, where the row keeps the Mac's grey and accent bar while its page
/// is on show (#9126).
struct PlaceLink<Label: View>: View {
    @Environment(RemoteModel.self) private var model
    @Environment(\.openPlace) private var openPlace
    let place: PhoneTabs.Place
    @ViewBuilder let label: () -> Label

    var body: some View {
        if let openPlace {
            let chosen = isChosen
            Button { openPlace(place) } label: {
                label().contentShape(Rectangle())
            }
            .paperRowButton(pressed: true)
            .listRowBackground(chosen ? Paper.selection : nil)
            .overlay(alignment: .leading) {
                if chosen {
                    Rectangle().fill(Paper.accent).frame(width: 3)
                        .padding(.leading, -Paper.Space.l)
                }
            }
            .accessibilityAddTraits(chosen ? .isSelected : [])
        } else {
            NavigationLink(value: place, label: label)
        }
    }

    private var isChosen: Bool {
        guard case .page(let item) = place else { return false }
        return model.sidebarItem == item
    }
}
