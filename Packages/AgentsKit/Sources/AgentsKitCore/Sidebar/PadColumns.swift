import Foundation

/// The iPad's three columns (#9240, #10256): the **sidebar** (the Mac main window's, one for all
/// projects, #10005), the **chat** and the **inspector**. The rail is gone. What the columns
/// decide, from the window's width alone, apart from how they are drawn
/// (`docs/reference/design-system.md`, "iPhone and iPad"). A compact width draws the iPhone's
/// tabs instead (`PhoneTabs`).
///
/// - The sidebar (`list` below) hides first: it stays while the chat keeps `chatMin`. Hidden, ⌃⌘S
///   slides it over the chat.
/// - Then the inspector stops being a column: when the chat and the inspector cannot each have
///   `inspectorMin`, it opens over the chat, `overlayWidth` wide.
/// - The inspector takes half when it opens, each of the two keeps at least a third (#8903), and
///   a drag stays for that window.
public enum PadColumns {
    public typealias Section = ProjectWindowTitle.Section

    /// The widths the columns are laid out by: the touch tokens (`Paper.Size.*Touch`).
    public struct Sizes: Equatable, Sendable {
        public var list: Double
        public var chatMin: Double
        public var inspectorMin: Double
        public var overlay: Double

        public init(list: Double = 320, chatMin: Double = 380,
                    inspectorMin: Double = 320, overlay: Double = 360) {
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
        let withList = width - sizes.list
        let listFits = withList >= sizes.chatMin
        guard inspectorOpen else { return Layout(showsList: listFits, inspector: .closed) }
        // The list stays while the chat keeps its least width beside the inspector.
        if let column = column(room: withList, chatMin: sizes.chatMin, preferred: preferredInspector, sizes: sizes) {
            return Layout(showsList: true, inspector: .column(width: column))
        }
        // Then the list hides, and the chat and the inspector each need their least width.
        if let column = column(room: width, chatMin: sizes.inspectorMin, preferred: preferredInspector,
                               sizes: sizes) {
            return Layout(showsList: false, inspector: .column(width: column))
        }
        // Then the inspector opens over the chat; the list is a column again if the chat keeps its least.
        return Layout(showsList: listFits, inspector: .overlay(width: min(sizes.overlay, max(0, width))))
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

    /// The sections the Remote draws today.
    public static func remoteHas(_ section: Section) -> Bool {
        true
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
}
