import AgentsKitCore
import Foundation
import Observation

/// Which pane the column is showing: seven, plus Meeting when its flag is on, and Tasks on
/// the approved design (`chat-sharpened`, #9094).
///
/// One column, panes taking turns. The spec's assumption, and the reason a pane
/// is a single case rather than a set.
enum SidebarPane: String, CaseIterable, Identifiable, Sendable {
    case files, changes, terminal, browser, meeting, artifacts, background, simulator, tasks

    var id: String { rawValue }

    /// The panes in the row and the View menu, in order: Meeting only with its flag, Tasks only
    /// on the approved design (#9094), last, so the keys of the others stay where they were.
    static func shown(meeting: Bool, sharpened: Bool) -> [SidebarPane] {
        allCases.filter { pane in
            switch pane {
            case .meeting: meeting
            case .tasks: sharpened
            default: true
            }
        }
    }

    var title: String {
        switch self {
        case .files: return "Files"
        case .changes: return "Changes"
        case .terminal: return "Terminal"
        case .browser: return "Browser"
        case .meeting: return "Meeting"
        case .artifacts: return "Exchanged"
        case .background: return "Background"
        case .simulator: return "Simulator"
        case .tasks: return "Tasks"
        }
    }

    var symbol: String {
        switch self {
        case .files: return "folder"
        case .changes: return "plusminus"
        case .terminal: return "apple.terminal"
        case .browser: return "globe"
        case .meeting: return "waveform"
        case .artifacts: return "tray.full"
        case .background: return "person.crop.circle.badge.clock"
        case .simulator: return "iphone"
        case .tasks: return "checklist"
        }
    }
}

/// Where the column is: open or not, how wide, which pane.
///
/// The width and the pane are one person's preference about a window, the same
/// whichever agent is selected, so they are the window's and written to `UserDefaults`.
/// It is not the daemon's: the daemon owns things that outlive windows, and a chosen
/// width does not. Open or not is about the chat on screen, so it is not kept (#358).
@MainActor
@Observable
final class SidebarFrame {
    /// The session and the inspector share the room by `InspectorSplit` (#8903): the
    /// inspector opens on half, and neither drops below a third.

    /// Where the width and the pane are kept: `sidebar.width`, `sidebar.pane` for the
    /// main window, and a key of its own for each folder's window (#1089).
    private let widthKey: String
    private let paneKey: String

    private let defaults: UserDefaults

    /// Closed until asked for. Feature 001 is what you get until you want more, which
    /// is FR-006 expressed as a default rather than as a promise. Not stored: a window
    /// opens with it shut, and so does a chat just started (#358), whatever the last
    /// one had open.
    var isOpen = false

    var width: Double {
        didSet {
            guard hasRoom(widthKey) else { return }
            // store-bounds: kind=key-value; count=2000; age=until-deleted; action=refuse; record=2KiB; applied=on write, and when a machine lists its folders or leaves
            defaults.set(width, forKey: widthKey)
        }
    }

    var pane: SidebarPane {
        didSet {
            guard hasRoom(paneKey) else { return }
            // store-bounds: not a store: one of the entries that `width` declares
            defaults.set(pane.rawValue, forKey: paneKey)
        }
    }

    /// Whether a width or a pane can be kept: one past the limit holds while the window is open (#7252).
    private func hasRoom(_ key: String) -> Bool {
        key.utf8.count <= KeyValueBounds.folds.bytes
            && defaults.hasRoom(forKey: key, most: KeyValueBounds.folderWindows) {
                $0.hasPrefix("sidebar.") && ($0.hasSuffix(".width") || $0.hasSuffix(".pane"))
            }
    }

    /// How wide the room beside the folder list is, which the session and the inspector
    /// share. Measured by the window as it lays out and never stored: it is a fact about now.
    var windowWidth: Double = 0

    /// `keyedBy` names a folder's window, whose inspector is its own (#1089, Alex).
    init(defaults: UserDefaults = WindowDefaults.store, keyedBy window: String? = nil) {
        self.defaults = defaults
        let prefix = window.map { "sidebar.\($0)" } ?? "sidebar"
        widthKey = "\(prefix).width"
        paneKey = "\(prefix).pane"
        // Kept through #358, and read back into every launch since.
        defaults.removeObject(forKey: "sidebar.isOpen")
        // A width kept from before is held inside the room's limits where it is drawn, so
        // one kept on a larger screen does not leave the session too little on a smaller one.
        width = max(0, (defaults.object(forKey: widthKey) as? Double) ?? 0)
        pane = (defaults.string(forKey: paneKey).flatMap(SidebarPane.init(rawValue:))) ?? .files
        if pane == .meeting, !FeatureFlag.meetingMode.isOn(in: WindowDefaults.store) { pane = .files }
        if pane == .tasks, !FeatureFlag.chatSharpened.isOn(in: WindowDefaults.store) { pane = .files }
    }

    /// The most the column may take: what leaves the session its third.
    static func maximumWidth(inWindowOf total: Double) -> Double {
        InspectorSplit.most(inRoomOf: total)
    }

    /// The column's width as drawn: the width kept, inside the room's limits.
    static func drawnWidth(_ width: Double, inWindowOf total: Double) -> Double {
        InspectorSplit.clamp(width, inRoomOf: total)
    }

    /// Whether there is room for the column at all. Below this the control says why
    /// rather than doing nothing, which is the spec's narrow-window edge case.
    static func fits(inWindowOf total: Double) -> Bool {
        InspectorSplit.fits(inRoomOf: total)
    }

    /// Open the column across half the room, the session taking the other half (Alex,
    /// #8903). What opens it is most often an artifact, a page or a diff, which needs the
    /// room as much as the session does. A width dragged to afterwards is kept until the
    /// column is next opened.
    func open() {
        width = InspectorSplit.opening(inRoomOf: windowWidth)
        isOpen = true
    }

    func setWidth(_ proposed: Double, inWindowOf total: Double) {
        width = InspectorSplit.clamp(proposed, inRoomOf: total)
    }
}

/// Where each pane had got to, for one agent, in one window.
///
/// Not persisted. This is where you were looking, not what you decided, and it lasts as
/// long as the window does. Held per agent so that leaving an agent and coming back
/// returns to the same place (FR-005).
@MainActor
@Observable
final class AgentPaneState {
    /// Nil means the agent's own folder. The pane resolves it, so an agent whose folder
    /// moved does not carry a stale path around.
    var folder: URL?
    /// The folders open in the Files tree, by path, so closing the pane and opening it
    /// again finds the tree as it was left.
    var expanded: Set<String> = []
    var openFile: URL?
    /// The file last open, marked in the tree, and whether the tree still has to be
    /// scrolled to it (#66).
    var place = FileTreePlace()
    /// Where in the open file to put the reader, counted from one. Set when the agent
    /// asked for this file by line; nil whenever the user opened it themselves, which
    /// is why it is cleared beside `openFile` rather than left to go stale.
    var openLine: Int?
    /// An HTML file shows its source rather than its page (#67). One choice for the
    /// pane, kept as files are opened and closed; `show_file` puts the page back.
    var htmlShowsSource = false
    /// HTML files the person let run scripts, by path. Off for every other file.
    var scriptsAllowed: Set<String> = []
    var browserURL: URL?
    /// The file open in the Changes pane, and which edit to bring into view. Nil is
    /// the list.
    var changesSelection: ChangesSelection?
    /// Folders closed in the Changes tree, by their path from the top. Folders start
    /// open, so it is the closed ones that are remembered (#63).
    var changesCollapsed: Set<String> = []
    /// The file last open from the Changes tree, marked there so Back shows where it was.
    var changesMarked: String?
    /// The subagent whose steps the Background pane shows (057), by its id. Nil is the
    /// list of everything the agent has had in the background.
    var subagent: String?
    /// The terminal tabs, by shell number, left to right (055). Asked of the daemon
    /// each time the pane comes on screen, so a window finds the shells that are still
    /// running, and the tabs a phone opened or closed meanwhile (#401).
    var shells: [Int] = [0]
    /// The tab on top.
    var frontShell = 0

    /// Run from a reply types into shell 0 (#1681): its tab goes in front, and back into
    /// the tabs when it was closed, so the command is seen going in.
    func frontShellZero() {
        if !shells.contains(0) { shells.insert(0, at: 0) }
        frontShell = 0
    }

    /// A tab the user just chose or opened, whose screen should take the keyboard.
    var shellToFocus: Int?
    /// What the program in each tab calls it, as its screen last read (#401).
    var shellTitles: [Int: String] = [:]
    /// The panes shown for this agent so far. A pane is built the first time it is
    /// chosen and kept from then on, so clicking through agents with the Files pane up
    /// starts no shell and no web view for any of them (#213).
    var opened: Set<SidebarPane> = []
    /// The plan as the person last saw it in the Tasks pane (#9094). The pane's tab shows a
    /// badge while the plan in force is not this one, so a changed plan is seen without
    /// anything opening on its own.
    var seenPlan: Plan?
    /// False when the agent's daemon holds only one shell — a server not yet updated.
    var canOpenMoreShells = true
}

/// Every agent's pane state, for this window.
@MainActor
@Observable
final class SidebarStates {
    private var states: [UUID: AgentPaneState] = [:]

    func state(for agentID: UUID) -> AgentPaneState {
        if let existing = states[agentID] { return existing }
        let fresh = AgentPaneState()
        states[agentID] = fresh
        return fresh
    }
}

/// Where the Changes pane is looking (035).
struct ChangesSelection: Equatable {
    enum View: Equatable { case edits, whole }

    var path: String
    /// The tool call whose edit to bring into view, when the pane was opened from one.
    var toolCallID: String?
    var view: View = .edits
}
