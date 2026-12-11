import AgentsKitCore
import SwiftUI

/// A project window's ‹ and › (#9314), as Finder's and Safari's: along every page the window
/// showed, with the name of the place Back goes to (*‹ Issues*, *‹ #4536*, *‹ shop*). Go ▸ Back
/// (⌘[) and Forward (⌘]) and the mouse's side buttons do the same (`AppModel.goBack(in:)`).
struct WindowBackForward: View {
    @Environment(AppModel.self) private var model
    let window: FolderWindowState

    var body: some View {
        let isThere: (PagePlace) -> Bool = { model.isThere($0) }
        let back = model.backName(in: window)
        Button { model.goBack(in: window) } label: {
            HStack(spacing: 4) {
                Image(toolbarIcon: "chevron.left")
                if let back {
                    // A long place name is cut in the middle (#9475); the tooltip and
                    // VoiceOver say all of it.
                    Text(back)
                        .lineLimit(1)
                        .truncationMode(.middle)
                        .frame(maxWidth: Paper.Size.toolbarLabelWidthMax)
                }
            }
        }
        .disabled(!window.canGoBack(isThere: isThere))
        .help(back.map { "Back to \($0) (⌘[)" } ?? "Back (⌘[)")
        .accessibilityLabel(back.map { "Back to \($0)" } ?? "Back")
        .paperToolbarButton()
        Button { model.goForward(in: window) } label: { Image(toolbarIcon: "chevron.right") }
            .disabled(!window.canGoForward(isThere: isThere))
            .help("Forward (⌘])")
            .accessibilityLabel("Forward")
            .paperToolbarButton()
    }
}

extension AppModel {
    /// Back in a project's window (#9314): its page before, or the other project's window whose
    /// link opened the page on show.
    func goBack(in window: FolderWindowState) {
        if let other = window.backToOther {
            openProjectWindow?(other.window)
            return
        }
        window.step(back: true) { isThere($0) }
        showPagePlace(in: window)
    }

    func goForward(in window: FolderWindowState) {
        window.step(back: false) { isThere($0) }
        showPagePlace(in: window)
    }

    /// Docs and Messages show the place Back or Forward went to (#9471): a doc or the list, a
    /// conversation or the list. A conversation no longer in the list shows the list.
    private func showPagePlace(in window: FolderWindowState) {
        switch window.pick {
        case .docs?:
            if (docsHistory.current ?? DocsPlace()) != window.history.docs { showDocs(window.history.docs) }
        case .messages?:
            let list = messagesList(for: window)
            let id = window.history.conversation
            if list.open?.id != id { list.open = id.flatMap(list.known) }
        default:
            break
        }
    }

    /// The name of the place Back goes to in a project's window, nil when there is none.
    func backName(in window: FolderWindowState) -> String? {
        if let other = window.backToOther { return other.name }
        return window.history.before { isThere($0) }.map(pageName)
    }

    /// A page's name, for Back's words: a Work item by its number, a list, a session, a machine.
    func pageName(_ place: PagePlace) -> String {
        if let work = WindowHistory.workTitle(place) { return work }
        if let fixed = ProjectWindowTitle.fixedPage(of: place.item) { return fixed }
        switch place.item {
        case .session(let id): return work.agent(id)?.title ?? "Session"
        case .workflow(let id, let key): return work.workflows(in: key.folder).first { $0.workflow.id == id }?.workflow.name ?? "Workflow"
        case .pin(let path, let key): return work.pinOrView(path, in: key.folder)?.title ?? "Page"
        case .machine(let host): return hosts.label(host)
        case .allMachines: return "Machines"
        case .events: return "Events"
        case .runtimes: return "Runtimes"
        case .secretsStatus: return "Secrets"
        case .accountsStatus: return "Accounts"
        case .environmentStatus: return "Environment"
        case .spending, .tokens, .time: return "Cost"
        case .velocity: return "Velocity"
        case .cycletime: return "Cycle time"
        case .achievements: return "Achievements"
        case .docs: return "Docs"
        case .messages: return "Messages"
        default: return ProjectWindowTitle.section(of: place.item).rawValue
        }
    }
}
