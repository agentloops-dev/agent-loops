import AgentsKitCore
import Foundation
import Observation

/// The session's panes. Page opens when a Markdown file is sent to the chat.
enum Pane: String, CaseIterable, Identifiable, Hashable {
    case page, files, changes, terminal, exchanged, simulator, tasks, background, browser, storedArtifact

    static let phonePrimary: [Pane] = [.tasks, .changes, .files, .terminal]
    static let phoneMore: [Pane] = [.page, .exchanged, .background, .simulator]
    static let padPanes: [Pane] = [.files, .changes, .terminal, .browser, .exchanged, .background, .simulator, .tasks]

    var id: String { rawValue }

    var title: String {
        switch self {
        case .page: "Page"
        case .files: "Files"
        case .changes: "Changes"
        case .terminal: "Terminal"
        case .exchanged: "Exchanged"
        case .simulator: "Simulator"
        case .tasks: "Tasks"
        case .background: "Background"
        case .browser: "Browser"
        case .storedArtifact: "Artifact"
        }
    }

    var symbol: String {
        switch self {
        case .page: "doc.text"
        case .files: "folder"
        case .changes: "plusminus"
        case .terminal: "apple.terminal"
        case .browser: "globe"
        case .exchanged: "tray.full"
        case .background: "person.crop.circle.badge.clock"
        case .simulator: "iphone"
        case .tasks: "checklist"
        case .storedArtifact: "shippingbox"
        }
    }

    var needsFilePanes: Bool {
        switch self {
        case .page, .files, .changes, .terminal: true
        case .browser, .exchanged, .background, .simulator, .tasks, .storedArtifact: false
        }
    }

}

/// One agent's pane on this device: which is open and where in it the person was.
///
/// The phone's `AgentPaneState`. Kept for as long as the app runs and no longer, and
/// never told to the Mac: where somebody is reading is not the daemon's business, and a
/// place carried across a relaunch would open on a file that has since moved (FR-026).
@MainActor
@Observable
final class PaneState {
    /// Nil when no pane is open.
    var pane: Pane?
    /// The last pane shown, so the Panes button opens where the person left off.
    var lastPane: Pane?
    /// The plan last shown in the Tasks pane.
    var seenPlan: Plan?
    /// The Markdown file on the Page. Nil until one has been opened, and the Page is
    /// not offered until then.
    var pagePath: String?
    /// The last version opened by a publication from this session.
    var publishedArtifact: DaemonAPI.ArtifactPublishedNotification?
    /// The folder Files is showing. Nil means the agent's own folder.
    var folder: URL?
    /// Folders open in the iPad's Files tree, by `FileTree.key` (#345). The phone shows
    /// a folder at a time and leaves this alone.
    var expanded: Set<String> = []
    /// The file open in Files, if any.
    var openFile: URL?
    /// The file last open, marked in the folder, and whether the list still has to be
    /// scrolled to it (#66).
    var place = FileTreePlace()
    /// The line an agent or a tool call named. Spent once it has been gone to.
    var openLine: Int?
    /// Where the reader was in each file: the passage or line index at the top.
    var scrollAnchor: [String: Int] = [:]
    /// "What the agent did" is over the open file.
    var showingChanges = false
    /// An HTML file shows its source rather than its page (#67). One choice for the
    /// pane; an agent's `show_file` puts the page back.
    var htmlShowsSource = false
    /// HTML files the person let run scripts, by path. Off for every other file.
    var scriptsAllowed: Set<String> = []
    /// A file the Changes pane should open when it appears.
    var changesPath: String?
    var changeCount: Int?
    /// The terminal tabs, by shell number, left to right, as the window has them (055,
    /// #345). Filled from the Mac each time the pane is shown, so the phone opens on
    /// the shells still running rather than only the first.
    var shells: [Int] = [0]
    /// The tab on top.
    var frontShell = 0

    /// Run from a reply types into shell 0 (#1681): its tab goes in front, and back into
    /// the tabs when it was closed, so the command is seen going in.
    func frontShellZero() {
        if !shells.contains(0) { shells.insert(0, at: 0) }
        frontShell = 0
    }
    /// False when the agent's daemon holds only one shell — a server not yet updated.
    var canOpenMoreShells = true

    /// Open a pane, remembering it as the one to come back to.
    func show(_ pane: Pane) {
        self.pane = pane
        lastPane = pane
    }

    func toggleInspector(hasFilePanes: Bool) {
        if pane != nil {
            pane = nil
        } else {
            let preferred = defaultPane
            show(hasFilePanes || !preferred.needsFilePanes ? preferred : .exchanged)
        }
    }

    /// Open a file where it belongs: a Markdown file on the Page, anything else in
    /// Files at the line.
    func open(file url: URL, line: Int?) {
        if ShownFile.isMarkdown(url) {
            pagePath = url.path
            openLine = line
            show(.page)
        } else {
            folder = url.deletingLastPathComponent()
            openFile = url
            openLine = line
            showingChanges = false
            show(.files)
        }
    }

    /// What the Panes button opens: where the person was, else the Page if there is
    /// one, else Files.
    var defaultPane: Pane {
        if let lastPane, lastPane != .page || pagePath != nil { return lastPane }
        return pagePath != nil ? .page : .files
    }
}

/// Every agent's pane on this device, and how wide the person likes the column.
@MainActor
@Observable
final class RemotePanes {
    private var states: [UUID: PaneState] = [:]
    /// What the column was last dragged to. One width for every agent: it is a fact
    /// about the person's screen, not about the work.
    var preferredColumnWidth: Double?

    func state(for agentID: UUID) -> PaneState {
        if let state = states[agentID] { return state }
        let state = PaneState()
        states[agentID] = state
        return state
    }
}

/// Returns once the task it runs in is cancelled: what a `.task` waits on to let go of
/// something it took for as long as its view is shown.
func untilCancelled() async {
    while !Task.isCancelled { try? await Task.sleep(for: .seconds(3_600)) }
}
