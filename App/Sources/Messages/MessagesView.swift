import AgentsKitCore
import SwiftUI

/// The list's state (#4344), kept by the model while the window is open, so a conversation's page
/// goes back to the list as it was left.
@MainActor @Observable
final class MessagesListState {
    /// The window's project (#8766): only its folders' messaging connectors, on the machines it has a folder on.
    /// Nil for the app's own Messages, which has every machine's.
    var project: WorkList.Project? {
        didSet { if project != oldValue { asked += 1 } }
    }
    var lists: [MessagesList.HostConversations]? { didSet { merge() } }
    /// A service's word (slack, email), or "" for All.
    var source = "" { didSet { if source != oldValue { merge() } } }
    var unreadOnly = false
    /// The conversation open over the list.
    var open: MessagesList.Row?
    var asked = 0
    /// A read of the list runs, and when the last one that worked ended (#7095): the footer says Loading… and how old
    /// the list is.
    var reading = false
    var readAt: Date?
    private var listedUnreadOnly: Bool?
    var moreProblem: String?
    var loadingMore = false
    /// Goes up each time a conversation or all of them were marked read (#5137), so the sidebar row reads its count
    /// again at once.
    var marked = 0
    var markingAll = false
    var markProblems: [String] = []

    /// The conversation last opened in a window of its own (#5482), and how many were: its window starts from this row,
    /// and one already open reads its messages again, as opening it in place does.
    private(set) var windowRow: MessagesList.Row?
    private(set) var windowAsks = 0
    /// The lookup of the conversations that windows opened again at launch show (#7075), one for all of them.
    @ObservationIgnored let lookup = ConversationLookup()

    func openInWindow(_ row: MessagesList.Row, _ window: OpenWorkWindow) {
        windowRow = row
        windowAsks += 1
        window(WorkWindowKey(conversation: row.id))
    }

    /// The conversation `key` as this window knows it now.
    func known(_ key: String) -> MessagesList.Row? {
        if let windowRow, windowRow.id == key { return windowRow }
        return MessagesList.merged(lists ?? []).first { $0.id == key }
    }

    init(project: WorkList.Project? = nil) {
        self.project = project
    }

    var ask: [String] { [String(asked), String(unreadOnly)] }
    /// The rows the list shows (#9469): merged once when the lists or the source change, not in `body` on each redraw.
    private(set) var rows: [MessagesList.Row] = []

    private func merge() {
        let merged = MessagesList.merged(lists ?? [], source: source)
        // The same rows again (a Refresh that read alike) change nothing the list draws.
        if merged != rows { rows = merged }
    }
    /// Where the next page of messages/conversationsAll starts (#5571); none at the end.
    var nextCursor: String?
    /// The pages the list keeps (#9470): at most `MessagesList.Pages.mostKept`; one more drops the oldest.
    private var pages = MessagesList.Pages()
    var hasMore: Bool { lists != nil && nextCursor != nil }

    func load(model: AppModel) async {
        let asked = asked
        let unread = unreadOnly
        if listedUnreadOnly != unread {
            lists = nil
            nextCursor = nil
            readAt = nil
        }
        moreProblem = nil
        reading = true
        let (read, cursor) = await Self.read(model: model, unread: unread, project: project)
        // A newer Refresh wins.
        guard asked == self.asked, unread == unreadOnly, !Task.isCancelled else { return }
        if read.contains(where: { $0.host.rawValue.isEmpty && $0.problem != nil }) {
            lists = (lists ?? []).filter { !$0.host.rawValue.isEmpty } + read
        } else {
            lists = read
            pages.first(read)
            nextCursor = cursor
            readAt = .now
        }
        listedUnreadOnly = unread
        reading = false
    }

    /// A read marked the conversation `key` read (#5137): its count goes to 0 here, and the sidebar's is read again.
    func markedRead(_ key: String) {
        if let lists { self.lists = MessagesList.markedRead(lists, key: key) }
        marked += 1
    }

    /// Mark All as Read (#5137): every machine that can marks every conversation of its connectors read; then the
    /// list is read again, as the services now say. A window of its own marks only its project's or folder's (#9434).
    func markAllRead(model: AppModel) async {
        guard !markingAll else { return }
        markingAll = true
        markProblems = []
        defer { markingAll = false }
        let hosts = project?.hosts
        let machines = model.messagesMarkMachines.filter { hosts?.contains($0.id) ?? true }
        let project = project
        var answers: [(name: String, marked: DaemonAPI.MessagesMarkedAllRead?, problem: String?)] = []
        await withTaskGroup(of: (String, DaemonAPI.MessagesMarkedAllRead?, String?).self) { group in
            for machine in machines {
                // A folder window names its folder (#9434); only the main window asks for every folder.
                let request = DaemonAPI.MessagesMarkAllReadRequest(project: project?.scope, folder: project?.folder(on: machine.id),
                                                                   all: project == nil ? true : nil)
                group.addTask {
                    // The result first, then the tuple from one place (#5946, `Result.catching`).
                    let got = await Result.catching {
                        try await model.messages(DaemonAPI.Method.messagesMarkAllRead, request,
                                                 returning: DaemonAPI.MessagesMarkedAllRead.self, on: machine.id)
                    }
                    return (machine.name, try? got.get(), got.error?.localizedDescription)
                }
            }
            for await (name, got, problem) in group { answers.append((name: name, marked: got, problem: problem)) }
        }
        markProblems = MessagesList.markProblems(answers.sorted { a, b in
            (machines.firstIndex { $0.name == a.name } ?? 0) < (machines.firstIndex { $0.name == b.name } ?? 0)
        })
        marked += 1
        asked += 1
    }

    /// The read's next page, after the pages before.
    func more(model: AppModel) async {
        guard let lists, let cursor = nextCursor, !loadingMore, !reading else { return }
        loadingMore = true
        defer { loadingMore = false }
        let unread = unreadOnly
        let asked = asked
        let previous = lists.filter { !$0.host.rawValue.isEmpty }
        let (read, next) = await Self.read(model: model, unread: unread, project: project, cursor: cursor, into: previous)
        guard unread == unreadOnly, asked == self.asked else { return }
        moreProblem = read.last(where: { $0.host.rawValue.isEmpty })?.problem
        if moreProblem == nil {
            self.lists = pages.added(read, to: previous)
            nextCursor = next
        }
    }

    /// Every machine's conversations in one call to the control plane (#5571): the first page, or the one after
    /// `cursor`, added to `into`; and where the next page starts. A failed call is a line of its own. With a project
    /// (#8766), only its folders' conversations.
    static func read(model: AppModel, unread: Bool, project: WorkList.Project? = nil, cursor: String? = nil,
                     into: [MessagesList.HostConversations] = [])
        async -> (lists: [MessagesList.HostConversations], cursor: String?) {
        guard !model.messagesMachines.isEmpty else { return (into, nil) }
        // The result first, then the tuple (#5946, `Result.catching`).
        let read = await Result.catching {
            try await model.messagesAll(DaemonAPI.MessagesConversationsAllRequest(project: project?.scope, unread: unread ? true : nil,
                                                                              limit: 50, cursor: cursor))
        }
        switch read {
        case let .success(got):
            let lists = MessagesList.hostConversations(got, into: into, thisMac: model.thisMacHostID)
            return (project.map { MessagesList.inProject(lists, $0) } ?? lists, got.cursor)
        case let .failure(error):
            return (into + [.init(host: MachineRef(rawValue: ""), name: "Control plane", problem: error.localizedDescription)],
                    nil)
        }
    }
}

/// Messages (#4344): the conversations of every messaging connector that follows the messaging
/// contract, on every machine, in one list, the newest first, with Source and Unread filters; a
/// conversation opens to its messages, with a reply field when its connector can send (#4345). The
/// web page's is `Web/src/views/Messages.tsx`.
struct MessagesView: View {
    @Bindable var list: MessagesListState
    /// A project window's Back and Forward go along its conversations (#9471): no Back of its own here.
    var windowBack = false
    /// With All projects in the new main window (#10011): each folder's project by name, keyed as
    /// `WorkList.folderKey`, so each row names its project. Nil names none.
    var projectNames: [String: String]?

    private var next: MessagesList.Row? {
        list.open.flatMap { MessagesList.next(after: $0.id, in: list.rows) }
    }

    var body: some View {
        Group {
            if let row = list.open {
                ConversationPage(row: row) { list.markedRead(row.id) }.id(row.id)
            } else {
                MessagesListPane(list: list, projectNames: projectNames)
            }
        }
        .navigationTitle(list.open?.conversation.title ?? MessagesList.title)
        .toolbar {
            ToolbarItemGroup(placement: .navigation) {
                if !windowBack {
                    Button { list.open = nil } label: { Image(toolbarIcon: "chevron.left") }
                        .disabled(list.open == nil)
                        .help("Back to Messages")
                        .accessibilityLabel("Back")
                        .paperToolbarButton()
                }
                // Next (#5137): the next conversation in the list as it is filtered and sorted now.
                Button { list.open = next } label: { Image(toolbarIcon: "chevron.down") }
                    .keyboardShortcut(.downArrow, modifiers: [.command, .option])
                    .disabled(next == nil)
                    .help(MessagesList.nextHelp)
                    .accessibilityLabel(MessagesList.nextConversation)
                    .paperToolbarButton()
            }
            .paperToolbarBackground()
        }
        .modifier(WorkWindows())
    }
}

/// **Open in New Window** in a conversation's row's menu (#5482); its page has none (#7255): Messages' row in the
/// sidebar has it.
private struct ConversationWindowButton: View {
    @Environment(\.openWorkWindow) private var openWorkWindow
    let row: MessagesList.Row
    let list: MessagesListState

    var body: some View {
        if let openWorkWindow {
            Button(OpenWorkWindow.words) { list.openInWindow(row, openWorkWindow) }
        }
    }
}

/// A conversation in a window of its own (#5482), as Messages shows it. One opened again at launch is found by its key
/// in the machines' lists, with the same read as the list's, in one lookup for all the windows (#7075).
struct ConversationWindow: View {
    @Environment(AppModel.self) private var model
    let conversation: String
    let list: MessagesListState
    @State private var row: MessagesList.Row?
    /// What the lookup read when it did not find the conversation; nil before.
    @State private var missing: ConversationLookup.Sweep?
    @State private var tries = 0
    @State private var asks = 0

    private struct Ask: Equatable {
        let machines: [MachineRef]
        let tries: Int
    }

    var body: some View {
        Group {
            if let row {
                ConversationPage(row: row, asks: asks) { list.markedRead(row.id) }
            } else if let missing {
                notFound(missing.lists)
            } else if model.controlPlaneListed, model.messagesMachines.isEmpty {
                ContentUnavailableView(MessagesList.noMachine, icon: "bubble.left.and.bubble.right")
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
            } else {
                List { WorkPlaceholderRows(count: 4) }.listStyle(.inset).disabled(true)
            }
        }
        .navigationTitle(row?.conversation.title ?? MessagesList.title)
        .task(id: Ask(machines: model.messagesMachines.map(\.id), tries: tries)) { await find() }
        .onChange(of: list.windowAsks) {
            guard let opened = list.windowRow, opened.id == conversation else { return }
            row = opened
            asks += 1
        }
    }

    private func notFound(_ read: [MessagesList.HostConversations]) -> some View {
        VStack(spacing: 12) {
            ForEach(MessagesList.problems(read), id: \.self) { line in
                Label(line, icon: "exclamationmark.triangle")
            }
            if MessagesList.problems(read).isEmpty { Text(MessagesList.notInList) }
            Button("Retry") { tries += 1 }.linkStyle()
        }
        .appText(.supporting)
        .foregroundStyle(.secondary)
        .padding(24)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }

    private func find() async {
        guard row == nil else { return }
        let before = missing
        missing = nil
        row = list.known(conversation)
        let machines = model.messagesMachines
        guard row == nil, !machines.isEmpty else { return }
        let model = model
        let answer = await list.lookup.find(conversation, machines: machines.map(\.id), after: before,
                                            known: { row ?? list.known(conversation) },
                                            read: { await MessagesListState.read(model: model, unread: false, cursor: $0, into: $1) })
        guard !Task.isCancelled, row == nil else { return }
        switch answer {
        case let .found(found): row = found
        case let .missing(sweep): missing = sweep
        case .cancelled: break
        }
    }
}

private struct MessagesListPane: View {
    @Environment(AppModel.self) private var model
    @Environment(\.openWorkWindow) private var openWorkWindow
    @Bindable var list: MessagesListState
    var projectNames: [String: String]?

    var body: some View {
        VStack(spacing: 0) {
            filters.padding(.horizontal, 16).padding(.vertical, 8)
            Divider()
            content
            // How old the list is (#7095).
            if !model.messagesMachines.isEmpty {
                WorkPageBar(state: WorkLook.pageFooterState(drawn: list.lists != nil, reading: list.reading,
                                                            fromDevice: false, lines: []),
                            count: nil, read: list.readAt) { list.asked += 1 }
            }
        }
        .task(id: list.ask) { await list.load(model: model) }
        // Refresh (⌘R) in the toolbar, as every Work page has it (#9471).
        .toolbar {
            ToolbarItem(placement: .primaryAction) { WorkRefreshButton(running: list.reading) { list.asked += 1 } }
                .paperToolbarBackground()
        }
    }

    /// The row's project by name, with All projects (#10011); nil for a connector in no folder of a project.
    private func project(of row: MessagesList.Row) -> String? {
        projectNames?[WorkList.folderKey(host: row.host, path: row.item.folder)]
    }

    /// The conversation here, or with ⌘ held in a window of its own (#5482).
    private func open(_ row: MessagesList.Row) {
        if let openWorkWindow, OpenWorkWindow.commandHeld {
            list.openInWindow(row, openWorkWindow)
        } else {
            list.open = row
        }
    }

    private var filters: some View {
        HStack(spacing: 12) {
            Picker("Source", selection: $list.source) {
                Text("All").tag("")
                ForEach(MessagesList.sources(list.lists ?? []), id: \.self) { Text(ChannelLinkWords.channel($0)).tag($0) }
            }
            .fixedSize()
            Toggle("Unread", isOn: $list.unreadOnly)
                .toggleStyle(.switch)
                .accessibilityLabel("Unread")
            Spacer()
            if !model.messagesMarkMachines.isEmpty {
                Button(list.markingAll ? MessagesList.markingAllRead : MessagesList.markAllRead) {
                    Task { await list.markAllRead(model: model) }
                }
                .linkStyle()
                .disabled(list.markingAll || !(MessagesList.hasUnread(list.lists ?? []) || list.hasMore))
                .help(MessagesList.markAllHelp)
            }
        }
    }

    @ViewBuilder
    private var content: some View {
        if model.messagesMachines.isEmpty {
            ContentUnavailableView(MessagesList.noMachine, icon: "bubble.left.and.bubble.right")
                .frame(maxWidth: .infinity, maxHeight: .infinity)
        } else if let lists = list.lists {
            if MessagesList.noConnector(lists), !list.unreadOnly {
                noConnector
            } else {
                let rows = list.rows
                List {
                    let problems = MessagesList.problems(lists)
                    if !problems.isEmpty {
                        PaneBanner(tone: .failure, "Could not read sessions.", detail: problems.joined(separator: "\n")) {
                            Button("Retry") { list.asked += 1 }
                        }
                    }
                    ForEach(list.markProblems, id: \.self) { line in
                        PaneBanner(tone: .failure, line)
                    }
                    if rows.isEmpty, problems.isEmpty {
                        ContentUnavailableView(list.unreadOnly ? MessagesList.noUnread : MessagesList.noConversations,
                                               icon: "bubble.left.and.bubble.right")
                    }
                    ForEach(rows) { row in
                        Button { open(row) } label: { ConversationRow(row: row, project: project(of: row)) }
                            .paperRowButton()
                            .contextMenu { ConversationWindowButton(row: row, list: list) }
                    }
                    if let problem = list.moreProblem {
                        PaneBanner(tone: .failure, "Could not read more sessions.", detail: problem) {
                            Button("Retry") { Task { await list.more(model: model) } }
                                .disabled(list.loadingMore || list.reading)
                        }
                    } else if list.hasMore {
                        Button("More") { Task { await list.more(model: model) } }
                            .linkStyle()
                            .disabled(list.loadingMore || list.reading)
                    }
                }
                .listStyle(.inset)
            }
        } else {
            // The first read: placeholder rows, as Work draws them, no spinner in the middle.
            List { WorkPlaceholderRows() }.listStyle(.inset).disabled(true)
        }
    }

    /// No connector yet: a way to the Messaging slot, in the folder's Connectors.
    private var noConnector: some View {
        ContentUnavailableView(MessagesList.noConnector, icon: "bubble.left.and.bubble.right") {
            if let key = model.selectedFolderKey ?? model.folders.first.map({ FolderKey(host: $0.host, folder: $0.folder.folder) }) {
                Button(MessagesList.setUp) { model.sidebarItem = .folderMCPServers(key) }
                    .linkStyle()
                    .help("The folder’s Connectors, with its Messaging slot")
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }
}

/// A row: the service's icon, who sent the newest message (when the service says), the conversation's title,
/// its unread count, its project with All projects (#10011) and when it last moved.
private struct ConversationRow: View {
    let row: MessagesList.Row
    var project: String?

    var body: some View {
        let c = row.conversation
        HStack(alignment: .firstTextBaseline, spacing: 8) {
            Image(icon: MessagesList.symbol(c.source))
                .foregroundStyle(.secondary)
                .frame(width: 18)
                .help(ChannelLinkWords.channel(c.source))
                .accessibilityLabel(ChannelLinkWords.channel(c.source))
            if let sender = c.sender {
                Text(verbatim: MessagesList.sender(sender)).fontWeight(row.isUnread ? .semibold : .regular).lineLimit(1)
                    .frame(maxWidth: 180, alignment: .leading)
                    .help(sender.identity)
            }
            Text(verbatim: c.title).fontWeight(row.isUnread ? .semibold : .regular).lineLimit(1)
                .foregroundStyle(c.sender == nil ? .primary : .secondary)
            if let unread = MessagesList.unread(c) {
                Text(unread).appText(.fine).foregroundStyle(.tint)
            }
            Spacer(minLength: 8)
            if let project {
                Text(verbatim: project).appText(.fine).foregroundStyle(.secondary).lineLimit(1)
                    .help("Project")
            }
            if let at = c.lastActivityDate {
                Text(at, format: .relative(presentation: .named)).appText(.fine).monospacedDigit().foregroundStyle(.secondary)
            }
        }
        .padding(.vertical, 2)
        .contentShape(Rectangle())
    }
}

/// A conversation's messages, the newest first, each with its sender, time, text (outside content,
/// drawn as Markdown that loads nothing) and a link to the original; older pages with More. Under them, the reply
/// field (#4345), when the connector can send: the person's own reply, which says who it goes as. The footer says how
/// old the messages are, and Refresh (⌘R) reads them again (#7076).
private struct ConversationPage: View {
    @Environment(AppModel.self) private var model
    @Environment(\.openURL) private var openURL
    let row: MessagesList.Row
    /// Goes up when the person opens the conversation again while it is shown (#5482): it is read again.
    var asks = 0
    /// The read marked the conversation read on its service (#5137).
    var markedRead: () -> Void = {}

    @State private var messages: [DaemonAPI.MessagingMessage]?
    @State private var cursor: String?
    @State private var problem: String?
    @State private var loading = false
    /// When the newest page was read.
    @State private var readAt: Date?
    @State private var refreshes = 0
    /// Goes up with each read of the newest page: an older read that ends after it is dropped.
    @State private var generation = 0
    @State private var draft = ""
    /// The thread the reply answers in; nil: the conversation itself.
    @State private var thread: String?
    @State private var sending = false
    @State private var failedReadingOlder = false
    @State private var sendProblem: String?

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            header.padding(.horizontal, 16).padding(.vertical, 8)
            Divider()
            if let problem {
                PaneBanner(tone: .failure, "Could not read messages.", detail: problem) {
                    Button("Retry") { Task { await read(more: failedReadingOlder) } }
                        .disabled(loading)
                }
                .paneBannerInset()
            }
            if let messages {
                List {
                    Label(MessagesList.outside, icon: "exclamationmark.shield").appText(.fine).foregroundStyle(.secondary)
                    if messages.isEmpty {
                        Text(MessagesList.noMessages).foregroundStyle(.secondary)
                    }
                    ForEach(messages) { m in
                        MessageRow(message: m, replyInThread: row.item.replyAs != nil && m.thread != nil ? { thread = m.thread } : nil)
                    }
                    if cursor != nil {
                        Button(loading ? "Loading…" : "Older") { Task { await read(more: true) } }
                            .linkStyle()
                            .disabled(loading)
                    }
                }
                .listStyle(.inset)
            } else if problem == nil {
                List { WorkPlaceholderRows(count: 4) }.listStyle(.inset).disabled(true)
            } else {
                Spacer()
            }
            if let replyAs = row.item.replyAs, messages != nil {
                Divider()
                replyField(replyAs).padding(.horizontal, 16).padding(.vertical, 8)
            }
            WorkPageBar(state: WorkLook.pageFooterState(drawn: messages != nil, reading: loading, fromDevice: false,
                                                        lines: []),
                        count: nil, read: readAt) { refreshes += 1 }
        }
        .toolbar {
            ToolbarItem(placement: .primaryAction) { WorkRefreshButton(running: loading) { refreshes += 1 } }
                .paperToolbarBackground()
        }
        .workTask(id: [asks, refreshes]) { await read(more: false) }
    }

    private func replyField(_ replyAs: String) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            if thread != nil {
                HStack(spacing: 8) {
                    Label(MessagesList.inThread, icon: "arrowshape.turn.up.left").appText(.fine).foregroundStyle(.secondary)
                    Button(MessagesList.leaveThread) { thread = nil }
                        .linkStyle()
                }
            }
            HStack(alignment: .bottom, spacing: 8) {
                TextField(MessagesList.replyPlaceholder, text: $draft, axis: .vertical)
                    .lineLimit(1...6)
                    .textFieldStyle(.roundedBorder)
                    .disabled(sending)
                    .accessibilityLabel(MessagesList.reply)
                Button(sending ? MessagesList.sending : MessagesList.send) { Task { await send() } }
                    .keyboardShortcut(.return, modifiers: .command)
                    .disabled(sending || MessagesList.replyText(draft) == nil)
                    .help("Send the reply (⌘↩)")
                    .buttonStyle(.paperProminent)
            }
            Text(MessagesList.sentAs(replyAs)).appText(.fine).foregroundStyle(.secondary)
            if let sendProblem {
                FieldNote(text: sendProblem)
            }
        }
    }

    private func send() async {
        guard let text = MessagesList.replyText(draft), !sending else { return }
        sending = true
        sendProblem = nil
        defer { sending = false }
        do {
            let sent = try await model.messages(
                DaemonAPI.Method.messagesReply,
                DaemonAPI.MessagesReplyRequest(server: row.item.server, folder: row.item.folder, conversation: row.conversation.id,
                                               thread: thread, text: text),
                returning: DaemonAPI.MessagesReplied.self, on: row.host)
            messages = [sent.message] + (messages ?? [])
            draft = ""
        } catch {
            sendProblem = model.describe(error)
        }
    }

    private var header: some View {
        let c = row.conversation
        return HStack(spacing: 8) {
            Image(icon: MessagesList.symbol(c.source)).foregroundStyle(.secondary)
            Text(ChannelLinkWords.channel(c.source)).foregroundStyle(.secondary)
            Text(verbatim: "▸ \(row.item.server)").appText(.fine).foregroundStyle(.secondary)
            Spacer()
            if let link = c.link, let url = URL(string: link) {
                Button("Open in \(ChannelLinkWords.channel(c.source))") { openURL(url) }
                    .linkStyle()
                    .help(link)
            }
        }
    }

    private func read(more: Bool) async {
        if !more { generation += 1 }
        let mine = generation
        loading = true
        defer { if mine == generation { loading = false } }
        do {
            let got = try await model.messages(
                DaemonAPI.Method.messagesRead,
                DaemonAPI.MessagesReadRequest(server: row.item.server, folder: row.item.folder, conversation: row.conversation.id,
                                              cursor: more ? cursor : nil, limit: 50),
                returning: DaemonAPI.MessagesRead.self, on: row.host)
            guard mine == generation else { return }
            messages = (more ? messages ?? [] : []) + got.messages
            cursor = got.cursor
            problem = nil
            if !more { readAt = .now }
            if got.markedRead == true { markedRead() }
        } catch {
            guard mine == generation, !Task.isCancelled else { return }
            failedReadingOlder = more
            problem = model.describe(error)
        }
    }
}

private struct MessageRow: View {
    @Environment(\.openURL) private var openURL
    let message: DaemonAPI.MessagingMessage
    /// Answer in this message's thread; nil when the conversation takes no reply, or it is in none.
    var replyInThread: (() -> Void)?

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            HStack(alignment: .firstTextBaseline, spacing: 8) {
                Text(verbatim: MessagesList.sender(message.sender)).fontWeight(.semibold).lineLimit(1)
                    .help(message.sender.identity)
                if let at = message.date {
                    Text(at, format: .dateTime.month(.abbreviated).day().hour().minute())
                        .appText(.fine).monospacedDigit().foregroundStyle(.secondary)
                }
                Spacer(minLength: 8)
                if let replyInThread {
                    Button(MessagesList.replyInThread, action: replyInThread)
                        .linkStyle()
                }
                if let link = message.link, let url = URL(string: link) {
                    Button("Original") { openURL(url) }
                        .linkStyle()
                        .help(link)
                }
            }
            // Outside content: Markdown with no base and no remote-image loader, so an image
            // stays its alternative text and nothing is fetched (FR-013).
            MarkdownText(markdown: message.text).textSelection(.enabled)
        }
        .padding(.vertical, 4)
    }
}

/// The sidebar's Messages row (#4934): the title, and under it in grey the unread count and what the newest
/// `message.received` woke, as the Summary and Events rows have a line ("12 unread · woke Fix login bug 4 min ago").
/// The count asks every messaging connector over MCP, so it is read on a timer, and left out while it fails;
/// the events are each machine's newest page. No machine that reads messages: no line.
struct MessagesRow: View {
    @Environment(AppModel.self) private var model
    @State private var unread: Int?
    @State private var last: MessagesList.LastConsequence?

    /// How often the line is read again.
    static let every: Duration = .seconds(60)

    /// What starts the reads again: the machines, a mark as read (#5137), and whether the sessions have been listed.
    private struct Key: Equatable {
        let machines: [String]
        let marked: Int
        let listed: Bool
    }

    var body: some View {
        let machines = model.messagesMachines
        // The time ago moves on between reads.
        TimelineView(.periodic(from: .now, by: 60)) { context in
            let line = machines.isEmpty ? nil : MessagesList.statusLine(unread: unread, last: last, now: context.date)
            VStack(alignment: .leading, spacing: 1) {
                HStack { Text(MessagesList.title).foregroundStyle(.primary); Spacer() }
                if let line {
                    Text(line).appText(.fine).foregroundStyle(.secondary).lineLimit(1)
                }
            }
            .accessibilityValue(line ?? "")
        }
        // Not before the sessions' first list (#5173): the line is no reason to keep the list waiting
        // at launch, and the night's run holds the Mac to 2 calls before it (#4891).
        .task(id: Key(machines: machines.map(\.id.rawValue), marked: model.messagesList.marked,
                      listed: model.hasLoadedAgents || !model.hasMacHost)) {
            guard model.hasLoadedAgents || !model.hasMacHost else { return }
            while !Task.isCancelled {
                await read(machines)
                try? await Task.sleep(for: Self.every)
            }
        }
    }

    private func read(_ machines: [(id: MachineRef, name: String)]) async {
        guard !machines.isEmpty else { unread = nil; last = nil; return }
        let model = model
        // One call for every machine's count (#5571); a failed one leaves the count out. This Mac first, so its copy
        // of a conversation is the one counted, as the page keeps it.
        async let all = try? model.messagesAll(DaemonAPI.MessagesConversationsAllRequest(unread: true, limit: 50))
        async let events = Self.newestEvents(machines, model: model)
        let lists = await all.map { MessagesList.hostConversations($0, thisMac: model.thisMacHostID) }
        unread = lists.map { $0.isEmpty ? 0 : MessagesList.unreadTotal($0) ?? 0 }
        last = MessagesList.lastConsequence(await events)
    }

    /// Each machine's newest page of events: every machine's in one call to the control plane (`events/listAll`, #5592);
    /// with none, a call to each. A machine that did not answer gives none. The plane gives at most 100 a machine.
    private static func newestEvents(_ machines: [(id: MachineRef, name: String)], model: AppModel) async -> [Event] {
        let asked = Set(machines.map(\.id))
        do {
            if let all = try await model.controlAll(DaemonAPI.Method.eventsListAll, DaemonAPI.EventsListAllRequest(limit: 100),
                                                    returning: DaemonAPI.EventsListAll.self) {
                return all.pages.filter { asked.contains($0.machine) }.flatMap(\.page.events)
            }
        } catch {
            return []
        }
        var events: [Event] = []
        await withTaskGroup(of: [Event].self) { group in
            for machine in machines {
                group.addTask {
                    let page = try? await model.client(for: machine.id).call(DaemonAPI.Method.eventsList,
                                                                             DaemonAPI.EventsListRequest(),
                                                                             returning: DaemonAPI.EventsPage.self)
                    return page?.events ?? []
                }
            }
            for await page in group { events += page }
        }
        return events
    }
}
