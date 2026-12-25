import AgentsKitCore
import SwiftUI

extension EnvironmentValues {
    @Entry var usesPadMenu = false
}

/// What the command menu can ask the open chat to do (#4792): the chat's own sheets and
/// fields, which only the chat holds.
enum RemoteChatAsk: Equatable {
    case findInChat, openFile, prompts
}

/// The ⌘K command menu on the Remote (#4792), from the Mac's (#4787): the same view and the same
/// finder (`CommandMenuView`, `CommandFinder`), with the Remote's own items. ⌘K with an iPad's
/// keyboard opens it; on a phone with none it opens from the sidebar's search.
@MainActor
enum RemoteCommandMenu {
    typealias Action = CommandMenuAction

    /// The keys the Remote already has for the actions the menu lists, so a row says the key.
    enum Keys {
        static let commandMenu = KeyboardShortcut("k")
        static let findInChat = KeyboardShortcut("f")
        static let openFile = KeyboardShortcut("p")
        static let prompts = KeyboardShortcut("p", modifiers: [.command, .shift])
    }

    /// The actions that can be done now, from what is open: the chat's, the folder's, Work.
    static func actions(_ model: RemoteModel) -> [Action] {
        var actions: [Action] = []
        if let key = model.selectedKey ?? model.newSessionFolder {
            actions.append(Action("New Session", keywords: ["Start"]) { model.sidebarItem = .folder(key) })
        }
        if let agent = model.selectedAgent {
            if model.agent(agent.id, has: Capability.agentsFind1) {
                actions.append(Action("Find in Chat", key: Keys.findInChat) { model.chatAsk = .findInChat })
            }
            actions.append(Action("Open File…", key: Keys.openFile) { model.chatAsk = .openFile })
            actions.append(Action("Prompts", key: Keys.prompts) { model.chatAsk = .prompts })
            // With the list's keys (#4796), which work while the sidebar has the keyboard.
            actions.append(Action("Rename Session…", listKey: .rename) { model.askToRename(agent) })
            actions.append(Action("Archive Session", listKey: .archive) { Task { await model.archive(agent.id) } })
        }
        // Through the open folder's sessions, as j and k go (#4796).
        let order = model.sessionsInFront
        if let next = ListKey.step(from: model.selectedAgent?.id, in: order, forward: true) {
            actions.append(Action("Next Session", listKey: .next) { model.sidebarItem = .session(next) })
        }
        if let previous = ListKey.step(from: model.selectedAgent?.id, in: order, forward: false) {
            actions.append(Action("Previous Session", listKey: .previous) { model.sidebarItem = .session(previous) })
        }
        // Work (#6572, always on since #8902).
        actions.append(Action("Issues", keywords: ["Work"]) { model.showWork(WorkPlace(kind: .issue)) })
        actions.append(Action("Pull Requests", keywords: ["Work", "PRs"]) { model.showWork(WorkPlace(kind: .pr)) })
        return actions
    }

    /// The menu's items: the open folder's sessions, the actions, each other folder's sessions,
    /// the folders, the person's secrets, accounts and environment variables (#5261), and the Work
    /// lists' issues and pull requests, the nearest first. Only the project in view's (#9243), as
    /// the Mac's project window has only its own (#8739).
    static func items(_ model: RemoteModel, actions: [Action]) -> [CommandFinder.Item] {
        let servers = model.hostSections.map(\.id).filter { $0 != .mac }
        let folders = model.shownFolders
        let here = model.selectedKey
        func sessions(_ summaries: [DaemonAPI.FolderSummary]) -> [CommandFinder.Item] {
            summaries.flatMap { summary in
                AgentGroup.live.flatMap { model.work.agents(in: summary.key, group: $0) }.map { agent in
                    CommandFinder.Item(id: "session:\(agent.id.uuidString)", kind: .session,
                                       title: agent.title ?? "Untitled", detail: summary.name,
                                       keywords: ["Find Session"])
                }
            }
        }
        let folderItems = folders.map { summary in
            CommandFinder.Item(id: "folder:\(folderID(summary.key))", kind: .folder, title: summary.name,
                               detail: servers.isEmpty ? "" : model.machineName(summary.host))
        }
        return sessions(folders.filter { $0.key == here }) + actions.map(\.item)
            + sessions(folders.filter { $0.key != here }) + folderItems + model.userScope.commandMenuItems
            + CommandMenuWork.items(model.workLists, .issue, projectOnly: true)
            + CommandMenuWork.items(model.workLists, .pr, projectOnly: true)
    }

    /// The sessions the hosts found for the words typed in the menu (#10506), as items: archived
    /// ones a search brought in, and live ones a host matched by what was said.
    static func serverItems(_ model: RemoteModel, words: String) -> [CommandFinder.Item] {
        let words = words.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !words.isEmpty else { return [] }
        let found = model.work.finds(for: words).found.union(model.searched)
        let names = Dictionary(model.folders.map { ($0.key, $0.name) }, uniquingKeysWith: { first, _ in first })
        return model.work.agents.filter { found.contains($0.id) }.map { agent in
            CommandFinder.Item(id: "session:\(agent.id.uuidString)", kind: .session,
                               title: agent.title ?? "Untitled",
                               detail: names[FolderKey(host: agent.host, folder: agent.folderPath)] ?? "",
                               keywords: ["Find Session"])
        }
    }

    private static func folderID(_ key: FolderKey) -> String { "\(key.host)|\(key.folder.path)" }

    /// What choosing an item that is not an action does: open it.
    static func open(_ item: CommandFinder.Item, _ model: RemoteModel) {
        if let place = CommandMenuWork.place(of: item) {
            model.showWork(place)
            return
        }
        // A secret, an account or a variable opens on its page, selected (#5261), as a link between the pages does.
        if let place = CommandMenuSetup.place(of: item) {
            switch place.page {
            case .secrets: model.secretsSelection = place.id; model.settingsDestination = .secrets
            case .accounts: model.accountsSelection = place.id; model.settingsDestination = .accounts
            case .environment: model.environmentSelection = place.id; model.settingsDestination = .environment
            }
            return
        }
        let (prefix, rest) = CommandMenuID.split(item.id)
        switch prefix {
        case "session":
            if let id = UUID(uuidString: rest) { model.sidebarItem = .session(id) }
        case "folder":
            if let summary = model.folders.first(where: { folderID($0.key) == rest }) {
                model.sidebarItem = .folder(summary.key)
            }
        default:
            break
        }
    }
}

/// The menu over the Remote's window while it is open, and ⌘K, which opens it, with a keyboard.
struct RemoteCommandMenuOverlay: ViewModifier {
    @Environment(RemoteModel.self) private var model
    @Environment(\.usesPadMenu) private var usesPadMenu

    func body(content: Content) -> some View {
        content
            .background {
                // A button no one sees, so the key is there whatever has focus, as ⌘F is.
                if !usesPadMenu {
                    Button(CommandMenuWords.menuItem) { model.commandMenu = model.commandMenu == nil ? "" : nil }
                        .keyboardShortcut(RemoteCommandMenu.Keys.commandMenu)
                        .opacity(0)
                        .accessibilityHidden(true)
                }
            }
            .overlay {
                if let term = model.commandMenu {
                    let actions = RemoteCommandMenu.actions(model)
                    CommandMenuView(items: RemoteCommandMenu.items(model, actions: actions),
                                    repos: CommandMenuWork.repos(model.workLists), term: term,
                                    serverItems: RemoteCommandMenu.serverItems(model, words: model.commandSearchWords),
                                    hasMore: model.searchHasMore,
                                    askMore: { [model] in Task { await model.searchMore() } },
                                    termChanged: { [model] in model.commandSearchWords = $0 },
                                    choose: { [model] item in
                                        model.commandMenu = nil
                                        if let action = actions.first(where: { $0.item.id == item.id }) {
                                            action.perform()
                                        } else {
                                            RemoteCommandMenu.open(item, model)
                                        }
                                    },
                                    dismiss: { [model] in model.commandMenu = nil })
                        // The Mac's files of variables, so the menu finds a repo's too (#5261).
                        .task { await model.userScope.readMenuFiles(model) }
                        // The hosts search for the typed words, a moment after the last key (#10506).
                        .task(id: model.commandSearchWords) {
                            let words = model.commandSearchWords.trimmingCharacters(in: .whitespacesAndNewlines)
                            if !words.isEmpty { try? await Task.sleep(for: .milliseconds(250)) }
                            guard !Task.isCancelled else { return }
                            await model.searchSessions(words)
                        }
                        // Shut, it lets go of what the search brought in.
                        .onDisappear {
                            model.commandSearchWords = ""
                            Task { await model.searchSessions("") }
                        }
                }
            }
    }
}
