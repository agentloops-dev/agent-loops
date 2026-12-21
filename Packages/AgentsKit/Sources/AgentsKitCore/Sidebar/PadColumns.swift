import Foundation

/// The iPad's four columns (#9240, design gate #9126): the **rail**, the section's **list**, the
/// **chat** and the **inspector**, as the Mac's project window has them (#8558, #8586). What the
/// columns decide, from the window's width alone, apart from how they are drawn
/// (`docs/reference/design-system.md`, "iPhone and iPad"). A compact width draws the iPhone's
/// tabs instead (`PhoneTabs`).
///
/// - The rail never hides.
/// - The list hides first: it stays while the chat keeps `chatMin`. Hidden, a press on the
///   chosen rail item, or ⌃⌘S, slides it over the chat.
/// - Then the inspector stops being a column: when the chat and the inspector cannot each have
///   `inspectorMin`, it opens over the chat, `overlayWidth` wide.
/// - The inspector takes half when it opens, each of the two keeps at least a third (#8903), and
///   a drag stays for that window.
public enum PadColumns {
    public typealias Section = ProjectWindowTitle.Section

    /// The widths the columns are laid out by: the touch tokens (`Paper.Size.*Touch`).
    public struct Sizes: Equatable, Sendable {
        public var rail: Double
        public var list: Double
        public var chatMin: Double
        public var inspectorMin: Double
        public var overlay: Double

        public init(rail: Double = 72, list: Double = 320, chatMin: Double = 380,
                    inspectorMin: Double = 320, overlay: Double = 360) {
            self.rail = rail
            self.list = list
            self.chatMin = chatMin
            self.inspectorMin = inspectorMin
            self.overlay = overlay
        }

        /// The design system's touch sizes (#9129).
        public static let touch = Sizes()
    }

    /// Where the inspector is.
    public enum Inspector: Equatable, Sendable {
        /// Not open.
        case closed
        /// A column beside the chat, this wide.
        case column(width: Double)
        /// Over the chat at its trailing edge, this wide.
        case overlay(width: Double)

        public var width: Double? {
            switch self {
            case .closed: nil
            case .column(let width), .overlay(let width): width
            }
        }
    }

    /// The columns for one width.
    public struct Layout: Equatable, Sendable {
        /// The list is a column. When false, it slides over the chat on a press.
        public let showsList: Bool
        public let inspector: Inspector

        public init(showsList: Bool, inspector: Inspector) {
            self.showsList = showsList
            self.inspector = inspector
        }
    }

    /// The columns of a window `width` wide.
    /// - Parameters:
    ///   - inspectorOpen: a pane of the inspector is open.
    ///   - preferredInspector: what the person dragged the inspector to in this window, if they did.
    public static func layout(width: Double, inspectorOpen: Bool, preferredInspector: Double? = nil,
                              sizes: Sizes = .touch) -> Layout {
        let withList = width - sizes.rail - sizes.list
        let listFits = withList >= sizes.chatMin
        guard inspectorOpen else { return Layout(showsList: listFits, inspector: .closed) }
        // The list stays while the chat keeps its least width beside the inspector.
        if let column = column(room: withList, chatMin: sizes.chatMin, preferred: preferredInspector, sizes: sizes) {
            return Layout(showsList: true, inspector: .column(width: column))
        }
        // Then the list hides, and the chat and the inspector each need their least width.
        if let column = column(room: width - sizes.rail, chatMin: sizes.inspectorMin, preferred: preferredInspector,
                               sizes: sizes) {
            return Layout(showsList: false, inspector: .column(width: column))
        }
        // Then the inspector opens over the chat; the list is a column again if the chat keeps its least.
        return Layout(showsList: listFits, inspector: .overlay(width: min(sizes.overlay, max(0, width - sizes.rail))))
    }

    /// The inspector's width beside a chat in `room` (the two of them), or nil when the chat
    /// cannot keep `chatMin` and the inspector its least. Half at first; each keeps a third.
    static func column(room: Double, chatMin: Double, preferred: Double?, sizes: Sizes) -> Double? {
        guard room >= chatMin + sizes.inspectorMin else { return nil }
        let least = max(sizes.inspectorMin, room / 3)
        let most = room - max(chatMin, room / 3)
        guard most >= least else { return nil }
        return min(most, max(least, preferred ?? room / 2))
    }

    /// The rail's items: the sections the Remote has a page for, in the rail's order (#8909).
    /// Connectors comes with its page (#9270), as on More (`PhoneTabs`).
    public static func railSections(has: (Section) -> Bool = remoteHas) -> [Section] {
        Section.allCases.filter(has)
    }

    /// The next or previous section the iPad can open. The numbered keys keep
    /// their places in the Mac's rail even before all its sections have pages here.
    public static func stepSection(from section: Section, forward: Bool) -> Section {
        let offset = forward ? 1 : -1
        for distance in 1...Section.allCases.count {
            let next = SectionRail.section(from: section, by: distance * offset)
            if remoteHas(next) { return next }
        }
        return section
    }

    /// The sections the Remote draws today.
    public static func remoteHas(_ section: Section) -> Bool {
        true
    }

    /// What is on show after a press on a rail item.
    public struct Press: Equatable, Sendable {
        public let section: Section
        /// The list slides over the chat.
        public let listOver: Bool

        public init(section: Section, listOver: Bool) {
            self.section = section
            self.listOver = listOver
        }
    }

    /// A press on `pressed` while `chosen` is on show. With the list a column, it shows the
    /// section. With the list hidden, another section slides its list over the chat, and the
    /// chosen one slides it in or out (#9126, decision 2).
    public static func press(_ pressed: Section, chosen: Section, showsList: Bool, listOver: Bool) -> Press {
        guard !showsList else { return Press(section: pressed, listOver: false) }
        return Press(section: pressed, listOver: pressed == chosen ? !listOver : true)
    }

    /// What ⌃⌘S does: hides the list column, shows it again when there is room, or with no room
    /// slides it over the chat and back.
    public struct ListState: Equatable, Sendable {
        /// The person hid the list (⌃⌘S) though it fits.
        public var hidden: Bool
        /// The list is over the chat.
        public var over: Bool

        public init(hidden: Bool = false, over: Bool = false) {
            self.hidden = hidden
            self.over = over
        }
    }

    public static func toggleList(_ state: ListState, fits: Bool) -> ListState {
        if state.over { return ListState(hidden: state.hidden, over: false) }
        if fits, !state.hidden { return ListState(hidden: true, over: false) }
        if fits { return ListState(hidden: false, over: false) }
        return ListState(hidden: state.hidden, over: true)
    }

    /// The section to show for a pick from outside the list (a notification, the widget, a
    /// link), or nil to stay: a session or a folder's page is Sessions'.
    public static func section(of pick: SidebarItem?) -> Section? {
        // The Mac moved Docs to Artifacts (#10024); the Remote keeps it in Work until #10005.
        if pick == .docs { return .work }
        guard let home = SectionRail.home(of: pick) else { return nil }
        return remoteHas(home) ? home : nil
    }
}
