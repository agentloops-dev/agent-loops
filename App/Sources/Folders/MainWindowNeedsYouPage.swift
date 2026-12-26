import AgentsKitCore
import SwiftUI

/// One ask on the Needs you page (#10430): the row the list draws and what answers it.
struct NeedsYouAsk: Identifiable {
    enum Source {
        case card(AccountCardItem)
        case approval(Approval, FolderKey)
        case permission(PermissionRequest)
        case elicitation(ElicitationRequest)
        case request(NeedRequest)
    }

    let row: MainWindowNeedsYou.Row
    let source: Source
    /// The session that asked, for Open chat.
    var agent: UUID?
    var id: String { row.id }
}

extension AppModel {
    /// Every ask that waits on the person, oldest first (#10430): the machine and account cards,
    /// each folder's approvals, and the agents' permission asks and questions. A project's folders
    /// only, with a project picked; the cards belong to no project.
    func needsYouAsks(groups: [SidebarProjects.Group], includeCards: Bool = true) -> [NeedsYouAsk] {
        var asks: [NeedsYouAsk] = []
        if includeCards {
            for kind in AccountCardKind.allCases {
                for item in accountCardItems(kind, showsOffer: { _ in true }) {
                    asks.append(NeedsYouAsk(row: Self.row(item), source: .card(item)))
                }
            }
        }
        let folders = Set(AllProjectsSidebar.folders(groups))
        for key in AllProjectsSidebar.folders(groups) {
            for approval in SidebarSmartRow.waiting(in: work, key) {
                asks.append(NeedsYouAsk(row: row(approval, in: key), source: .approval(approval, key), agent: approval.agentID))
            }
        }
        let elicited = Set(work.elicitations.map(\.id))
        let permitted = Set(work.permissions.map(\.id))
        for request in work.permissions {
            guard let agent = work.agent(request.agentID), MainWindowNeedsYou.canAnswer(askerState: agent.state),
                  folders.contains(FolderKey(host: agent.host, folder: agent.folderPath)) else { continue }
            asks.append(NeedsYouAsk(row: .init(
                id: "permission:\(request.id)", kind: .agentQuestions, title: "Permission: \(request.toolCall.title)",
                line2: place(of: agent), preview: request.subagent.map { "Asked by subagent \u{201C}\($0)\u{201D}." }
                    ?? "Waiting for your answer.", since: request.askedAt),
                source: .permission(request), agent: request.agentID))
        }
        for request in work.elicitations {
            guard let agent = work.agent(request.agentID), MainWindowNeedsYou.canAnswer(askerState: agent.state),
                  folders.contains(FolderKey(host: agent.host, folder: agent.folderPath)) else { continue }
            asks.append(NeedsYouAsk(row: .init(
                id: "elicitation:\(request.id)", kind: request.secret != nil ? .secrets : .agentQuestions,
                title: request.title, line2: place(of: agent), preview: request.message ?? "Waiting for your answer.",
                since: request.askedAt), source: .elicitation(request), agent: request.agentID))
        }
        for request in work.requests where !elicited.contains(request.id) && !permitted.contains(request.id) {
            // A request of a session this window does not hold is of one archived or gone (#10621).
            let agent = work.agent(request.askedBy)
            guard MainWindowNeedsYou.showsRequest(asker: request.askedBy, held: agent) else { continue }
            if let agent, !folders.contains(FolderKey(host: agent.host, folder: agent.folderPath)) { continue }
            asks.append(NeedsYouAsk(row: .init(
                id: "request:\(request.id)", kind: request.secretUse != nil || request.kind == .secret ? .secrets : .agentQuestions,
                title: request.title(asker: nil), line2: agent.map(place(of:)) ?? request.kindWord,
                preview: request.line(asker: agent?.title), since: request.askedAt),
                source: .request(request), agent: request.askedBy))
        }
        let now = Date()
        let ordered = MainWindowNeedsYou.ordered(asks.map(\.row).filter { MainWindowNeedsYou.answerable($0, now: now) })
        let byID = Dictionary(asks.map { ($0.id, $0) }, uniquingKeysWith: { first, _ in first })
        return ordered.compactMap { byID[$0.id] }
    }

    /// The rows only, for the sidebar's count.
    func needsYouRows(groups: [SidebarProjects.Group]) -> [MainWindowNeedsYou.Row] {
        needsYouAsks(groups: groups).map(\.row)
    }

    private func place(of agent: Agent) -> String {
        let key = FolderKey(host: agent.host, folder: agent.folderPath)
        return ["Agent \u{201C}\(agent.title ?? "Session")\u{201D}", key.folder.lastPathComponent,
                agent.host == .mac ? nil : hosts.label(agent.host)].compactMap { $0 }.joined(separator: " \u{00B7} ")
    }

    private func row(_ approval: Approval, in key: FolderKey) -> MainWindowNeedsYou.Row {
        let kind: MainWindowNeedsYou.Kind = approval.kind == .mcpServer ? .connectors : .approvals
        let line2 = [approval.kindWord, key.folder.lastPathComponent, key.host == .mac ? nil : hosts.label(key.host)]
            .compactMap { $0 }.joined(separator: " \u{00B7} ")
        return .init(id: "approval:\(key.host.rawValue):\(key.folder.path):\(approval.id)", kind: kind, title: approval.title,
                     line2: line2, preview: approval.line, since: approval.since)
    }

    private static func row(_ item: AccountCardItem) -> MainWindowNeedsYou.Row {
        switch item {
        case .join(let request):
            .init(id: item.id, kind: .machines, title: "Machine \u{201C}\(request.name)\u{201D} wants to join",
                  line2: "Machines \u{00B7} \(request.platform)", preview: "Code \(request.code). It lasts 10 minutes.",
                  since: request.expires.addingTimeInterval(-600), ends: request.expires)
        case .capReached(let reached):
            .init(id: item.id, kind: .approvals, title: "\(reached.name) reached the daily cap",
                  line2: "Accounts \u{00B7} \(reached.group ?? "People")",
                  preview: String(format: "Spent $%.2f of $%.2f.", reached.spentUSD, reached.capUSD), since: nil)
        case .channelLink(let request):
            .init(id: item.id, kind: .signIns, title: "\(request.name ?? request.identity) asks to act as you",
                  line2: "Sign-ins \u{00B7} \(request.channel)", preview: "Choose who it is, then approve or deny.",
                  since: nil)
        case .secretOffer(let offer):
            .init(id: item.id, kind: .secrets, title: "Secret offer: \(offer.name)",
                  line2: "Secrets \u{00B7} saved on \(offer.machineName)",
                  preview: offer.description ?? "An agent saved a secret. Use the agent\u{2019}s, or keep yours.", since: nil)
        case .signIn(let request):
            .init(id: item.id, kind: .signIns, title: "New sign-in from \(request.name)",
                  line2: "Sign-ins \u{00B7} \(request.provider)" + (request.login.map { " as \($0)" } ?? ""),
                  preview: "Compare the code, then approve or deny.", since: request.expires.addingTimeInterval(-600), ends: request.expires)
        case .thisDevice:
            .init(id: item.id, kind: .machines, title: "This Mac is not in your machine lock",
                  line2: "Machines \u{00B7} lock", preview: "Ask another device to let it in, or use a recovery key.", since: nil)
        case .recoveryKey:
            .init(id: item.id, kind: .machines, title: "Make a recovery key",
                  line2: "Machines \u{00B7} lock", preview: "It lets you back in if you lose every device.", since: nil)
        case .lockJoin(let request):
            .init(id: item.id, kind: .machines, title: "\(request.name) asks to join your machine lock",
                  line2: "Machines \u{00B7} lock", preview: "Compare the code, then approve or deny.",
                  since: request.expires.addingTimeInterval(-600), ends: request.expires)
        }
    }
}

/// The Needs you row of the sidebar (#10430): its title, the hand and a grey count.
struct NeedsYouSidebarRow: View {
    let count: Int

    var body: some View {
        PaperRow(MainWindowNeedsYou.title) {
            PaperRowIcon(icon: "hand.raised")
        } trailing: {
            Text("\(count)")
                .appText(.fine).monospacedDigit()
                .foregroundStyle(Paper.tertiary)
                .accessibilityLabel("\(count) need you")
        }
    }
}

/// Needs you in the new main window (#10430): every ask in one flat list, with its card in the detail
/// column, and with nothing picked, how many of each kind wait. The project filter limits the
/// approvals and the agents' asks; the machine and account cards belong to no project.
struct MainWindowNeedsYouPage: View {
    @Environment(AppModel.self) private var model
    let filter: ProjectWindowKey?
    let groups: [SidebarProjects.Group]
    /// Open the chat of the agent that asked.
    let openSession: (UUID) -> Void
    @State private var picked: String?
    /// The ask that was answered while it was picked, shown settled for a few seconds.
    @State private var settled: Settled?
    /// The titles of the asks last listed, for the settled line after one leaves.
    @State private var titles: [String: String] = [:]
    /// When the person last pressed or typed in the detail: an ask that leaves just after was answered here.
    @State private var touchedAt = Date.distantPast

    struct Settled: Equatable {
        let id: String
        let title: String
    }

    private var asks: [NeedsYouAsk] {
        let shown = filter.flatMap { $0.group(in: groups) }.map { [$0] } ?? groups
        return model.needsYouAsks(groups: shown)
    }

    /// Hosts of the shown folders that do not answer, so what was read last may be old.
    private var unreachable: [String] {
        Set(AllProjectsSidebar.folders(groups).map(\.host)).filter { model.hostUnreachable($0) }
            .map { model.hosts.label($0) }.sorted()
    }

    var body: some View {
        let asks = self.asks
        MailListPage(
            rows: asks.map(\.row).map { row in
                MailListRow(id: row.id, dot: .warning, name: row.title,
                            trailing: settled?.id == row.id ? "Answered" : MainWindowNeedsYou.trailing(row),
                            line2: row.line2, preview: row.preview)
            },
            problem: unreachable.isEmpty ? nil
                : "Could not read every ask: \(unreachable.joined(separator: ", ")) not reachable. What shows was read last.",
            isReading: !model.firstListDrawn,
            emptyTitle: MainWindowNeedsYou.emptyTitle, emptyLine: MainWindowNeedsYou.emptyLine,
            selection: $picked,
            placeholder: asks.isEmpty ? nil : AnyView(NeedsYouTiles(counts: MainWindowNeedsYou.counts(asks.map(\.row)),
                                                                    total: asks.count)),
            emptyIcon: "hand.raised",
            swipes: { id in asks.first { $0.id == id }.flatMap(swipes) }
        ) { id in
            if let ask = asks.first(where: { $0.id == id }) {
                detail(ask)
            } else if let settled, settled.id == id {
                settledCard(settled)
            } else {
                Color.clear
            }
        }
        .simultaneousGesture(TapGesture().onEnded { touchedAt = Date() })
        .onKeyPress { _ in touchedAt = Date(); return .ignored }
        .onChange(of: asks.map(\.id), initial: true) { old, new in
            // The picked ask left. Answered here, it just goes; answered on another client, say so for 4 s.
            if let picked, old.contains(picked), !new.contains(picked) {
                if Date().timeIntervalSince(touchedAt) > 3 {
                    settled = Settled(id: picked, title: titles[picked] ?? "This ask")
                } else {
                    self.picked = nil
                }
            }
            titles = Dictionary(asks.map { ($0.id, $0.row.title) }, uniquingKeysWith: { first, _ in first })
        }
        .task(id: settled) {
            guard settled != nil else { return }
            try? await Task.sleep(for: .seconds(MainWindowNeedsYou.settledSeconds))
            if !Task.isCancelled { settled = nil; picked = nil }
        }
    }

    // MARK: Swipe

    /// Approve and Deny by swipe (#10478), for the asks that have both: an approval, a tool
    /// permission and a machine asking to join. A question to answer, a sign-in whose code the
    /// person compares, and the rest have none; their card in the detail stays.
    private func swipes(_ ask: NeedsYouAsk) -> MailSwipes? {
        switch ask.source {
        case .approval(let approval, let key):
            return MailSwipes(
                approve: { _ = await model.answerApproval(approval, .approve, digest: nil, note: nil, for: key) },
                deny: { _ = await model.answerApproval(approval, .deny, digest: nil, note: nil, for: key) })
        case .permission(let request):
            let allow = request.options.first { $0.kind == .allowOnce } ?? request.options.first { $0.kind.allows }
            let reject = request.options.first { $0.kind == .rejectOnce } ?? request.options.first { !$0.kind.allows && $0.kind != .unknown }
            guard allow != nil || reject != nil else { return nil }
            var swipes = MailSwipes()
            if let allow {
                swipes.approve = { _ = await model.answer(request, optionID: allow.optionID) }
            }
            if let reject {
                swipes.deny = { _ = await model.answer(request, optionID: reject.optionID) }
            }
            return swipes
        case .card(.join(let request)):
            return MailSwipes(approve: { await model.answerJoin(request, approve: true) },
                              deny: { await model.answerJoin(request, approve: false) })
        default:
            return nil
        }
    }

    // MARK: Detail

    private func settledCard(_ settled: Settled) -> some View {
        VStack(alignment: .leading, spacing: Paper.Space.s) {
            Text(MainWindowNeedsYou.answeredElsewhere).fontWeight(.semibold)
            Text("\u{201C}\(settled.title)\u{201D} was answered. This card goes in a few seconds.")
                .appText(.supporting).foregroundStyle(Paper.secondary)
        }
        .padding(Paper.Space.l)
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
    }

    @ViewBuilder
    private func detail(_ ask: NeedsYouAsk) -> some View {
        switch ask.source {
        case .approval(let approval, let key):
            ReviewPage(approval: approval, place: key.folder.lastPathComponent,
                       read: { await model.readApproval(approval, for: key) },
                       answer: { action, digest, note in
                           await model.answerApproval(approval, action, digest: digest, note: note, for: key)
                       },
                       isOffline: model.hosts.isOffline(key.host),
                       openAgent: openSession,
                       done: { picked = nil })
                .id(ask.id)
        default:
            VStack(alignment: .leading, spacing: Paper.Space.m) {
                card(ask)
                if let agent = ask.agent {
                    Button("Open Chat") { openSession(agent) }.buttonStyle(.paper)
                }
                Spacer(minLength: 0)
            }
            .padding(Paper.Space.l)
            .frame(maxWidth: 640, maxHeight: .infinity, alignment: .topLeading)
            .frame(maxWidth: .infinity, alignment: .topLeading)
        }
    }

    @ViewBuilder
    private func card(_ ask: NeedsYouAsk) -> some View {
        switch ask.source {
        case .card(let item): AccountCardView(item: item)
        case .permission(let request): PermissionView(request: request).id(request.id)
        case .elicitation(let request): ElicitationView(request: request).id(request.id)
        case .request(let request):
            if let use = request.secretUse {
                SecretUseCard(request: request, use: use, answer: { await model.answerSecretUse(request, $0) })
            } else {
                VStack(alignment: .leading, spacing: Paper.Space.xs) {
                    Text(request.title(asker: nil)).fontWeight(.semibold)
                    Text(request.line(asker: nil)).appText(.supporting).foregroundStyle(Paper.secondary)
                }
            }
        case .approval: EmptyView()
        }
    }
}

/// The big numbers with nothing picked (#10430): how many of each kind wait, and in all.
struct NeedsYouTiles: View {
    let counts: [(kind: MainWindowNeedsYou.Kind, count: Int)]
    let total: Int

    var body: some View {
        VStack(alignment: .leading, spacing: Paper.Space.m) {
            Text(MainWindowNeedsYou.headline(total)).appText(.title)
            LazyVGrid(columns: [GridItem(.adaptive(minimum: 120), spacing: Paper.Space.m)],
                      alignment: .leading, spacing: Paper.Space.m) {
                ForEach(counts, id: \.kind) { tile($0.kind.title, $0.count) }
                tile("In all", total)
            }
            Text(MainWindowNeedsYou.pickOne).appText(.supporting).foregroundStyle(Paper.tertiary)
            Spacer(minLength: 0)
        }
        .padding(Paper.Space.l)
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
    }

    private func tile(_ title: String, _ count: Int) -> some View {
        VStack(alignment: .leading, spacing: 2) {
            Text("\(count)")
                .appText(.title)
                .fontWeight(.semibold)
                .monospacedDigit()
                .foregroundStyle(count == 0 ? Paper.tertiary : (StateTint.warning.color ?? Paper.ink))
            Text(title).appText(.supporting).foregroundStyle(Paper.secondary)
        }
        .padding(Paper.Space.m)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(Paper.raised, in: RoundedRectangle(cornerRadius: Paper.Radius.card))
        .overlay(RoundedRectangle(cornerRadius: Paper.Radius.card).strokeBorder(Paper.rule))
        .accessibilityElement(children: .combine)
    }
}
