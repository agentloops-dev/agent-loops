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
    /// Start in (#8746): the new session's folder and machine, in a project's window.
    static let startIn = KeyboardShortcut("p", modifiers: [.command, .control])
    /// New Meeting (#7585): ⇧⌘M is New Machine…, so ⌃⌘M.
    static let newMeeting = KeyboardShortcut("m", modifiers: [.command, .control])
    /// Add Folder…: ⇧⌘A (#8736, the design system's keys), as ⌘O is Open Project… (#8732).
    static let addFolder = KeyboardShortcut("a", modifiers: [.command, .shift])
    static let cloneFolder = KeyboardShortcut("o", modifiers: [.command, .shift])
    /// Window ▸ Welcome to Dragon Rider (#8733).
    static let welcome = KeyboardShortcut("1", modifiers: [.command, .shift])
    /// File ▸ Open Project… (#8732), where Add Folder… is ⇧⌘A.
    static let openProject = KeyboardShortcut("o")
    static let findInChat = KeyboardShortcut("f")
    /// Find Session stays on ⌥⌘F for one release, then goes: ⌘K finds sessions (#4787).
    static let findSession = KeyboardShortcut("f", modifiers: [.command, .option])
    static let inspector = KeyboardShortcut("i", modifiers: [.command, .option])
    static let terminal = KeyboardShortcut("`", modifiers: .control)
    static let events = KeyboardShortcut("e", modifiers: [.command, .option])
    static let resources = KeyboardShortcut("l", modifiers: [.command, .option])
    static let runtimes = KeyboardShortcut("r", modifiers: [.command, .option])
    static let cost = KeyboardShortcut("s", modifiers: [.command, .option])
    static let stop = KeyboardShortcut(".")
    static let archive = KeyboardShortcut(.delete, modifiers: [.command, .option])
    static let prompts = KeyboardShortcut("p", modifiers: [.command, .shift])
    static let branch = KeyboardShortcut("b", modifiers: [.command, .option])
    static let openFile = KeyboardShortcut("p")
    static let nextNeedingAttention = KeyboardShortcut("j")
    static let nextSession = KeyboardShortcut(.downArrow, modifiers: [.command, .option])
    static let previousSession = KeyboardShortcut(.upArrow, modifiers: [.command, .option])
    /// Go ▸ Back and Forward along every page (#5784), as Finder and Safari.
    static let back = KeyboardShortcut("[")
    static let forward = KeyboardShortcut("]")

    /// Show or hide the inspector: ⌥⌘I, or ⌥⌘0 with the section rail (#8740), beside its panes.
    static func inspector(rail: Bool) -> KeyboardShortcut {
        rail ? KeyboardShortcut("0", modifiers: [.command, .option]) : inspector
    }

    /// A rail section's key (#8740): ⌘1 for Sessions to ⌘8 for Status, in the rail's order.
    static func section(_ section: SectionRail.Section) -> KeyboardShortcut {
        KeyboardShortcut(KeyEquivalent(Character("\(SectionRail.keyNumber(of: section))")))
    }

    /// A section's key on Welcome's rail (#9092): ⌘1 for Projects to ⌘3 for Status.
    static func welcomeSection(_ section: WelcomeRail.Section) -> KeyboardShortcut {
        KeyboardShortcut(KeyEquivalent(Character("\(WelcomeRail.keyNumber(of: section))")))
    }

    /// View ▸ Next Section and Previous Section (#8740): on only while the section's list has
    /// the keyboard, so ⌃Tab in the prompt stays the system's.
    static let nextSection = KeyboardShortcut(.tab, modifiers: .control)
    static let previousSection = KeyboardShortcut(.tab, modifiers: [.control, .shift])

    /// An inspector pane's key by its place: ⌘1…, or ⌥⌘1… with the section rail (#8740),
    /// whose sections have ⌘1–⌘8. Nil after the ninth.
    static func pane(at index: Int, rail: Bool) -> KeyboardShortcut? {
        guard (0..<9).contains(index) else { return nil }
        return KeyboardShortcut(KeyEquivalent(Character("\(index + 1)")), modifiers: rail ? [.command, .option] : .command)
    }

    /// A chat question's option by its place (#8740): ⌘1…⌘9, or ⌥1…⌥9 with the section rail
    /// on a question of 3 or more options (`AskOptionKeys`). Nil for none.
    static func option(at index: Int, of count: Int, rail: Bool) -> KeyboardShortcut? {
        guard AskOptionKeys.hasKey(index: index, of: count, rail: rail) else { return nil }
        return KeyboardShortcut(KeyEquivalent(Character("\(index + 1)")), modifiers: rail ? .option : .command)
    }

    /// A folder's key in Go, ⌃⌘1 to ⌃⌘9, by its place in the list; nil after the ninth.
    static func folder(at index: Int) -> KeyboardShortcut? {
        guard (0..<9).contains(index) else { return nil }
        return KeyboardShortcut(KeyEquivalent(Character("\(index + 1)")), modifiers: [.control, .command])
    }
}

/// The command menu's items on the Mac: the actions the menu bar gave, then the sessions, the
/// folders, the person's secrets, accounts and environment variables (#5261), and the Work lists'
/// issues and pull requests, the nearest first.
@MainActor
enum CommandMenuItems {
    static func items(_ model: AppModel, actions: [CommandMenuAction], here: FolderKey) -> [CommandFinder.Item] {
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
        let folderItems = folders.enumerated().map { index, summary in
            CommandFinder.Item(id: "folder:\(folderID(summary.key))", kind: .folder,
                             title: summary.name,
                             detail: model.hosts.isEmpty ? "" : model.hosts.label(summary.host),
                             shortcut: MenuKeys.folder(at: index)?.glyphs ?? "")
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

    /// What choosing an item that is not an action does: open it.
    static func open(_ item: CommandFinder.Item, _ model: AppModel) {
        if let place = CommandMenuWork.place(of: item) {
            model.showWork(place)
            return
        }
        // A secret, an account or a variable opens on its page, selected (#5261).
        if let place = CommandMenuSetup.place(of: item) {
            switch place.page {
            case .secrets: model.showSecrets(item: place.id)
            case .accounts: model.showAccounts(item: place.id)
            case .environment: model.showEnvironment(item: place.id)
            }
            return
        }
        let (prefix, rest) = CommandMenuID.split(item.id)
        switch prefix {
        case "session":
            if let id = UUID(uuidString: rest) { model.showInProjectWindow(id) }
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
