import AgentsKitCore
import SwiftUI

/// The same two groups as the Mac's Sessions list (#9838, #9968): Pinned, then Recent, which starts with
/// the device cards and the rows that wait on you, and lists every other session once.
struct RemoteSessionRows: View {
    @Environment(RemoteModel.self) private var model
    let folders: [DaemonAPI.FolderSummary]
    let query: String
    let folds: SidebarFolds
    var showsDeviceCards = true
    /// The iPad's sidebar has no Needs You cards (#10256): a session that waits is a row with a dot.
    var showsNeedsYou = true
    /// The iPhone and iPad first screen draws Needs you and Recent apart, with Places between (#10368).
    var part = Part.all
    /// Group by (#10376): kept by this client, as the Mac's (#10374).
    @State private var grouping = SessionGroupingStore.remote

    enum Part { case all, needsYou, recent }

    /// The loading rows' bar widths, so they do not look like one block.
    private static let loadingShares: [CGFloat] = [0.8, 0.55, 0.7, 0.45, 0.75, 0.6]

    var body: some View {
        let keys = folders.map(\.key)
        let labels = Dictionary(folders.map { ($0.key, $0.name) }, uniquingKeysWith: { first, _ in first })
        let places = labels.count > 1 ? labels : [:]
        let list = SessionsRailList(keys, labels: labels, in: model.work, query: query)
        let cards = query.isEmpty && showsNeedsYou ? RemoteNeedsYouCard.items(in: model, folders: keys, showsDeviceCards: showsDeviceCards) : []
        let pinned = list.pinned.flatMap { list.pinnedRows[$0.folder] ?? [] }

        quiet(list, cards: cards, pinned: pinned, places: places)
        ForEach(list.archived, id: \.self) { id in
            RemoteSessionListRow(id: id, places: places, folds: folds)
        }
    }

    /// Pinned and Recent (#9838): grey bars while the first list loads, a line with no session.
    @ViewBuilder
    private func quiet(_ list: SessionsRailList, cards: [RemoteNeedsYouCard], pinned: [SidebarTree.Row],
                       places: [FolderKey: String]) -> some View {
        let loading = cards.isEmpty && list.isEmpty && !model.needsPairing
            && (model.sessionsSnapshot == .loading || (model.sessionsSnapshot == .waiting && !model.isStale))
        let rowCards = cards.filter(\.isRow)
        if part == .needsYou {
            // Needs you (#10368): the group first, with its count, in words.
            if !rowCards.isEmpty {
                needsYouHeader(count: rowCards.count)
                ForEach(rowCards) { card in
                    RemoteNeedsYouCardRow(card: card, places: places)
                        .listRowInsets(EdgeInsets())
                        .listRowSeparator(.hidden)
                }
            }
        } else if loading {
            ForEach(Self.loadingShares.indices, id: \.self) { index in
                PaperRowSkeleton(share: Self.loadingShares[index])
                    .listRowInsets(EdgeInsets())
                    .listRowSeparator(.hidden)
                    .selectionDisabled()
            }
        } else {
            if !pinned.isEmpty {
                groupHeader(SessionsRailList.pinnedTitle)
                section(pinned, in: .smart(.pinned), places: places, title: SessionsRailList.pinnedTitle)
            }
            // Grouped, the group headers stand alone; the first holds the Group by icon (#10510).
            if grouping.grouping == .none, !folders.isEmpty || !cards.isEmpty {
                recentHeader
            }
            // What waits that is not a session: a device's ask stays a card; a request, an
            // approval or a pull request is a row with a yellow dot (#9832).
            RemoteNeedsYouCards(cards: cards.filter { !$0.isRow }, places: places)
            if part == .all {
                ForEach(rowCards) { card in
                    RemoteNeedsYouCardRow(card: card, places: places)
                        .listRowInsets(EdgeInsets())
                        .listRowSeparator(.hidden)
                }
            }
            section(list.recentRows, in: .sessions, places: places, title: SessionsRailList.recentTitle)
            if cards.isEmpty, !list.isSearching, list.pinned.isEmpty, list.recentRows.isEmpty, !folders.isEmpty,
               !model.isStale, model.sessionsSnapshot == .ready {
                Text(SessionsRailList.emptyWords)
                    .appText(.supporting)
                    .foregroundStyle(Paper.tertiary)
                    .listRowSeparator(.hidden)
                    .selectionDisabled()
            } else if list.isSearching, list.isEmpty {
                ContentUnavailableView("No matching sessions", icon: "magnifyingglass")
                    .listRowSeparator(.hidden)
            }
        }
    }

    /// "Needs you · 2" in the attention tint, with the words, so the state is never colour alone (#10358, problem 6).
    private func needsYouHeader(count: Int) -> some View {
        Text("Needs you · \(count)")
            .appText(.fine)
            .fontWeight(.semibold)
            .foregroundStyle(Paper.rowDotAttention)
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(.horizontal, Paper.Space.m)
            .padding(.top, Paper.Space.s)
            .accessibilityAddTraits(.isHeader)
            .listRowInsets(EdgeInsets())
            .listRowSeparator(.hidden)
            .listRowBackground(Color.clear)
            .selectionDisabled()
    }

    /// Recent's header. #10376 puts its Group by menu at the trailing end, in `recentAccessory`.
    private var recentHeader: some View {
        HStack(spacing: Paper.Space.s) {
            PaperGroupHeader(SessionsRailList.recentTitle, kind: .smart)
            recentAccessory
        }
        .listRowInsets(EdgeInsets())
        .listRowSeparator(.hidden)
        .listRowBackground(Color.clear)
        .selectionDisabled()
    }

    /// Group by, at the trailing end of Recent's header (#10376): None, Project, Machine, State. An icon only (#10500).
    private var recentAccessory: some View {
        Menu {
            Picker(SessionGrouping.menuTitle, selection: Bindable(grouping).grouping) {
                ForEach(SessionGrouping.allCases) { Text($0.title).tag($0) }
            }
        } label: {
            Image(icon: "line.3.horizontal.decrease")
                .glyph(size: 18)
                .foregroundStyle(grouping.grouping == .none ? Paper.secondary : Paper.accent)
                .frame(minWidth: Paper.Size.rowHeightTouch, minHeight: Paper.Size.rowHeightTouch)
                .contentShape(Rectangle())
        }
        .accessibilityLabel(SessionGrouping.menuTitle)
        .accessibilityValue(grouping.grouping.title)
        .padding(.trailing, Paper.Space.s)
    }

    /// A list's rows as they are (None), or in groups, each with a header that folds (#10376).
    /// Worked out in one pass; a folded group is given no rows.
    @ViewBuilder
    private func section(_ all: [SidebarTree.Row], in fold: SidebarFolds.Fold, places: [FolderKey: String],
                         title: String) -> some View {
        if grouping.grouping == .none {
            rows(all, in: fold, places: places)
        } else {
            let made = SessionGrouping.groups(all, by: grouping.grouping, agent: { model.work.agent($0) },
                                              project: { agent in
                                                  places[FolderKey(host: agent.host, folder: agent.folderPath)]
                                                      ?? agent.folderPath.lastPathComponent
                                              },
                                              machine: { model.hostLabel($0.host) })
            ForEach(made) { group in
                let key = title + "/" + group.id
                let open = Binding(get: { grouping.isOpen(key) }, set: { grouping.set(key, open: $0) })
                HStack(spacing: Paper.Space.s) {
                    PaperGroupHeader(group.title, kind: .folder, isExpanded: open, count: group.count)
                    if part != .needsYou, title == SessionsRailList.recentTitle, group.id == made.first?.id {
                        recentAccessory
                    }
                }
                    .listRowInsets(EdgeInsets())
                    .listRowSeparator(.hidden)
                    .listRowBackground(Color.clear)
                    .selectionDisabled()
                if open.wrappedValue {
                    rows(group.rows, in: fold, places: places)
                }
            }
        }
    }

    /// The header of Pinned or Recent (#9838): a group that does not fold.
    private func groupHeader(_ title: String) -> some View {
        PaperGroupHeader(title, kind: .smart)
            .listRowInsets(EdgeInsets())
            .listRowSeparator(.hidden)
            .listRowBackground(Color.clear)
            .selectionDisabled()
    }

    private func rows(_ rows: [SidebarTree.Row], in fold: SidebarFolds.Fold, places: [FolderKey: String]) -> some View {
        ForEach(FoldedRow.rows(rows, in: fold)) { row in
            RemoteSessionListRow(id: row.item.id, places: places, folds: folds, tree: row.item)
        }
    }
}

private struct RemoteSessionListRow: View {
    @Environment(RemoteModel.self) private var model
    let id: UUID
    let places: [FolderKey: String]
    let folds: SidebarFolds
    var tree: SidebarTree.Row?

    var body: some View {
        if let agent = model.work.agent(id) {
            SidebarSessionRow(agent: agent, place: places[FolderKey(host: agent.host, folder: agent.folderPath)],
                              tree: tree, folds: folds, paper: true)
                .listRowInsets(.init())
                .listRowSeparator(.hidden)
                #if DEBUG && targetEnvironment(simulator)
                .onAppear { WalkCommands.markFirstList() }
                #endif
        }
    }
}

enum RemoteNeedsYouCard: Identifiable {
    case join(DaemonAPI.JoinRequest)
    case thisDevice
    case recovery
    case lockJoin(DaemonAPI.LockJoinRequest)
    case offer(DaemonAPI.SecretOffer)
    case signIn(DaemonAPI.SignInRequest)
    case channel(DaemonAPI.ChannelLinkRequest)
    case request(NeedRequest, FolderKey)
    case approval(Approval, FolderKey)
    case review(ReviewPull, FolderKey)

    /// A request, an approval or a pull request: a row, not a card, with quiet rows (#9838).
    var isRow: Bool {
        switch self {
        case .request, .approval, .review: true
        default: false
        }
    }

    var id: String {
        switch self {
        case .join(let request): "join-\(request.id)"
        case .thisDevice: "this-device"
        case .recovery: "recovery"
        case .lockJoin(let request): "lock-\(request.id)"
        case .offer(let offer): "offer-\(offer.id)"
        case .signIn(let request): "sign-in-\(request.id)"
        case .channel(let request): "channel-\(request.id)"
        case .request(let request, _): "request-\(request.id)"
        case .approval(let approval, _): "approval-\(approval.id)"
        case .review(let pull, let folder): "review-\(folder)-\(pull.id)"
        }
    }

    @MainActor
    static func items(in model: RemoteModel, folders: [FolderKey], showsDeviceCards: Bool) -> [Self] {
        let needsYou = SidebarSmartRow.needsYou
        var cards: [Self] = []
        if showsDeviceCards {
            cards += model.people.open().map(Self.join)
            if model.lock.showsThisDevice { cards.append(.thisDevice) }
            if model.lock.recoveryCard != .none { cards.append(.recovery) }
            cards += model.lock.open().map(Self.lockJoin)
            cards += model.userScope.offers.map(Self.offer)
            cards += model.signIn.open().map(Self.signIn)
            cards += model.people.openLinks().map(Self.channel)
        }
        cards += needsYou.requests(in: model.work, folders: folders).compactMap { item in
            guard item.request.askedBy != nil || item.request.isTerminal else { return nil }
            return .request(item.request, item.folder)
        }
        cards += needsYou.approvals(in: model.work, folders: folders).map { .approval($0.approval, $0.folder) }
        cards += SidebarSmartRow.forReview.pulls(in: model.work, folders: folders).map { .review($0.pull, $0.folder) }
        return cards
    }
}

struct RemoteNeedsYouCards: View {
    let cards: [RemoteNeedsYouCard]
    let places: [FolderKey: String]
    var showsAll = false
    @State private var expanded = false

    var body: some View {
        ForEach(showsAll || expanded ? cards[...] : cards.prefix(1)) { card in
            RemoteNeedsYouCardRow(card: card, places: places)
                .listRowSeparator(.hidden)
                .listRowBackground(Color.clear)
                .listRowInsets(EdgeInsets(top: Paper.Space.xs, leading: Paper.Space.m,
                                         bottom: Paper.Space.xs, trailing: Paper.Space.m))
        }
        if !showsAll, cards.count > 1 {
            Button {
                expanded.toggle()
            } label: {
                if expanded { Text("Show less") } else { Text("\(cards.count - 1) more") }
            }
            .paperLink()
            .appText(.supporting)
            .listRowSeparator(.hidden)
        }
    }
}

private struct RemoteNeedsYouCardRow: View {
    @Environment(RemoteModel.self) private var model
    let card: RemoteNeedsYouCard
    let places: [FolderKey: String]

    var body: some View {
        switch card {
        case .join(let request):
            JoinRequestCard(request: request, you: model.people.you?.id,
                            isAnswering: model.people.answering.contains(request.request),
                            answer: { approve in Task { await model.answerJoin(request, approve: approve) } })
        case .thisDevice:
            ThisDeviceLockCard(place: model.lock.place, isBusy: model.lock.recoveryBusy,
                               askAgain: { Task { await model.askLockAgain() } },
                               useRecovery: { await model.useLockRecovery($0) },
                               startNewLock: { Task { await model.startNewLock() } })
        case .recovery:
            RecoveryKeyCard(card: model.lock.recoveryCard, isBusy: model.lock.recoveryBusy,
                            make: { Task { await model.makeLockRecovery() } },
                            dismiss: { model.dismissLockRecovery() })
        case .lockJoin(let request):
            LockJoinCard(request: request, step: model.lock.step(request),
                         isAnswering: model.lock.answering.contains(request.request),
                         failure: model.lock.failures[request.request],
                         compare: { Task { await model.compareLock(request) } },
                         approve: { Task { await model.approveLock(request) } },
                         deny: { Task { await model.denyLock(request) } })
        case .offer(let offer):
            SecretOfferCard(offer: offer, isAnswering: false, failure: nil, choose: nil)
        case .signIn(let request):
            SignInRequestCard(request: request, isAnswering: model.signIn.answering.contains(request.request),
                              answer: { approve, code in Task { await model.answerSignIn(request, approve: approve, code: code) } })
        case .channel(let request):
            ChannelLinkCard(request: request, people: model.people.linkPeople,
                            isAnswering: model.people.answering.contains(request.request),
                            answer: { approve, to in Task { await model.answerLink(request, approve: approve, to: to) } })
        case .request(let request, let folder):
            RemoteRequestRow(request: request, place: places[folder])
        case .approval(let approval, let folder):
            if approval.opensItsSubject {
                RemoteFailedWorkflowRow(approval: approval, folder: folder, place: places[folder])
            } else {
                RemoteApprovalRow(approval: approval, folder: folder, place: places[folder])
            }
        case .review(let pull, let folder):
            RemoteReviewPullRow(pull: pull, folder: folder, place: places[folder])
        }
    }
}
