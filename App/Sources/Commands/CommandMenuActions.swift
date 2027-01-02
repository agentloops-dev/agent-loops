import AgentsKitCore
import SwiftUI

/// The keys of the menu bar's items that the command menu lists too, in one place, so the
/// shortcut a row shows is the menu's own.
enum MenuKeys {
    static let commandMenu = KeyboardShortcut("k")
    static let newSession = KeyboardShortcut("n")
    static let newWorktreeSession = KeyboardShortcut("n", modifiers: [.command, .option])
    /// New Session in Background (#5798): a window of its own, and the main window stays.
    static let newBackgroundSession = KeyboardShortcut("n", modifiers: [.command, .shift])
    /// Add Folder…: ⇧⌘A (#8736, the design system's keys).
    static let addFolder = KeyboardShortcut("a", modifiers: [.command, .shift])
    static let cloneFolder = KeyboardShortcut("o", modifiers: [.command, .shift])
    /// Window ▸ Main Window (#10019).
    static let mainWindow = KeyboardShortcut("1", modifiers: [.command, .shift])
    static let findInChat = KeyboardShortcut("f")
    /// Show or hide the inspector: ⌥⌘0 (#8740), beside its panes' ⌥⌘1…, as the sidebar's pages
    /// have ⌘1–⌘7.
    static let inspector = KeyboardShortcut("0", modifiers: [.command, .option])
    /// Open Terminal: ⌃` opens the inspector at its Terminal pane (#10773), as VS Code's
    /// terminal key. Not ⌘`, which macOS uses to go to the app's next window.
    static let terminal = KeyboardShortcut("`", modifiers: .control)
    static let resources = KeyboardShortcut("l", modifiers: [.command, .option])
    static let runtimes = KeyboardShortcut("r", modifiers: [.command, .option])
    static let stop = KeyboardShortcut(".")
    static let archive = KeyboardShortcut(.delete, modifiers: [.command, .option])
    static let branch = KeyboardShortcut("b", modifiers: [.command, .option])
    static let openFile = KeyboardShortcut("p")
    static let nextNeedingAttention = KeyboardShortcut("j")
    /// Go ▸ Back and Forward along every page (#5784), as Finder and Safari.
    static let back = KeyboardShortcut("[")
    static let forward = KeyboardShortcut("]")

    /// A sidebar page's key (#10019): ⌘1 for Messages to ⌘7 for Artifacts, in the sidebar's order,
    /// as the section rail's sections had them (#8740). Nil after the ninth.
    static func page(at index: Int) -> KeyboardShortcut? {
        guard (0..<9).contains(index) else { return nil }
        return KeyboardShortcut(KeyEquivalent(Character("\(index + 1)")))
    }

    /// An inspector pane's key by its place: ⌥⌘1… (#8740), as the sidebar's pages have ⌘1–⌘7.
    /// Nil after the ninth.
    static func pane(at index: Int) -> KeyboardShortcut? {
        guard (0..<9).contains(index) else { return nil }
        return KeyboardShortcut(KeyEquivalent(Character("\(index + 1)")), modifiers: [.command, .option])
    }

    /// A chat question's option by its place (#8740): ⌥1…⌥9 on a question of 3 or more options
    /// (`AskOptionKeys`). Nil for none.
    static func option(at index: Int, of count: Int) -> KeyboardShortcut? {
        guard AskOptionKeys.hasKey(index: index, of: count) else { return nil }
        return KeyboardShortcut(KeyEquivalent(Character("\(index + 1)")), modifiers: .option)
    }
}

/// The command menu's items on the Mac: the actions the menu bar gave, then the sessions, the
/// folders, the person's secrets, accounts and environment variables (#5261), and the Work lists'
/// issues and pull requests, the nearest first.
@MainActor
enum CommandMenuItems {
    static func items(_ model: AppModel, actions: [CommandMenuAction], here: FolderKey?) -> [CommandFinder.Item] {
        let folders = model.foldersInListOrder
        func sessions(_ summaries: [DaemonAPI.FolderSummary]) -> [CommandFinder.Item] {
            summaries.flatMap { summary in
                AgentGroup.live.flatMap { model.agents(in: summary.key, group: $0) }.map { agent in
                    CommandFinder.Item(id: "session:\(agent.id.uuidString)", kind: .session,
                                     title: agent.title ?? "Untitled", detail: summary.name,
                                     keywords: ["Find Session"])
                }
            }
        }
        let folderItems = folders.map {
            CommandFinder.Item(id: "folder:\(folderID($0.key))", kind: .folder, title: $0.name,
                             detail: model.hosts.isEmpty ? "" : model.hosts.label($0.host))
        }
        // The open folder's sessions first, then the actions, then each other folder's sessions.
        return sessions(folders.filter { $0.key == here }) + actions.map(\.item)
            + sessions(folders.filter { $0.key != here }) + folderItems + model.userScope.commandMenuItems
            + workItems(model, .issue) + workItems(model, .pr)
    }

    private static func folderID(_ key: FolderKey) -> String { "\(key.host)|\(key.folder.path)" }

    static func workItems(_ model: AppModel, _ kind: WorkList.Kind) -> [CommandFinder.Item] {
        CommandMenuWork.items(model.workLists, kind)
    }

    static func repos(_ model: AppModel) -> [String] {
        CommandMenuWork.repos(model.workLists)
    }

    /// What choosing an item that is not an action does: open it. An issue or a pull request
    /// opens on the window's Work, at its list (#9314, #10019).
    static func open(_ item: CommandFinder.Item, _ model: AppModel, window: AllProjectsWindowState? = nil,
                     openSettings: () -> Void) {
        if let place = CommandMenuWork.place(of: item) {
            if let window { window.showWork(place) } else { model.showWork(place) }
            return
        }
        // A secret, an account or a variable opens on its Settings pane, selected (#5261, #10025).
        if let place = CommandMenuSetup.place(of: item) {
            switch place.page {
            case .secrets: model.showSecrets(item: place.id)
            case .accounts: model.showAccounts(item: place.id)
            case .environment: model.showEnvironment(item: place.id)
            }
            openSettings()
            return
        }
        let (prefix, rest) = CommandMenuID.split(item.id)
        switch prefix {
        case "session":
            guard let id = UUID(uuidString: rest) else { break }
            if let window { window.show(.session(id)) } else { model.showInProjectWindow(id) }
        case "folder":
            if let summary = model.foldersInListOrder.first(where: { folderID($0.key) == rest }) {
                model.showInProjectWindow(folder: summary.key)
            }
        default:
            break
        }
    }
}

extension AppModel {
    /// The folder list's order: this Mac's folders, then each server's (037).
    var foldersInListOrder: [DaemonAPI.FolderSummary] {
        let live = liveFolders
        guard !hosts.isEmpty else { return live }
        return live.filter { $0.host == .mac }
            + hosts.servers.flatMap { host in live.filter { $0.host == host } }
    }
}
