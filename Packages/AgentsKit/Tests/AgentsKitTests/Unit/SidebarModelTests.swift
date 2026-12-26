import Foundation
import Testing
@testable import AgentsKitCore

/// The sidebar's rules, which the Mac's window and the Remote both draw (#226): what goes
/// under which heading of a folder's fold, in what order, what a search leaves, and
/// which folds start open.
@MainActor
@Suite("The sidebar's model")
struct SidebarModelTests {
    private let api = URL(filePath: "/tmp/work/api")
    private let web = URL(filePath: "/tmp/work/web")
    private let devbox = MachineRef(rawValue: "devbox01")
    private let t0 = Date(timeIntervalSince1970: 1_800_000_000)

    private func agent(_ folder: URL, _ state: AgentState, _ title: String, at offset: Double,
                       host: MachineRef = .mac) -> Agent {
        var agent = Agent(runtimeID: "claude", cwd: folder, title: title, state: state,
                          lastActivityAt: t0.addingTimeInterval(offset))
        agent.host = host
        if state == .finished { agent.endedReason = .endTurn }
        return agent
    }

    private func summary(_ folder: URL, host: MachineRef = .mac, archived: Int = 0) -> DaemonAPI.FolderSummary {
        var summary = DaemonAPI.FolderSummary(folder: Folder(folder: folder), name: folder.lastPathComponent,
                                               exists: true, lastActivityAt: t0,
                                               counts: archived > 0 ? [.archived: archived] : [:])
        summary.host = host
        return summary
    }

    private var key: FolderKey { FolderKey(host: .mac, folder: api) }

    @Test func aFoldedFolderFilesNothingButIsStillShown() {
        let model = AgentsModel()
        model.replaceAgents([agent(api, .running, "build", at: 1)])
        let fold = SidebarFolderFold(key, label: "api", in: model, isOpen: false)
        #expect(fold.isShown)
        #expect(fold.groups.isEmpty)
        #expect(fold.pinned.isEmpty)
    }

    /// A folded folder holds no rows of any kind (#356): an Archived fold, pinned pages or
    /// "No sessions yet" coming and going under it left NSOutlineView's count of its
    /// children apart from SwiftUI's, and Apple Intelligence reading the list crashed.
    /// #2032: a server's list views come with the pins, apart from them, and a Hide is
    /// shown at once; a selected row finds a view as it finds a pin.
    @Test func aServersListViewsAreHeldApartFromThePins() {
        let model = AgentsModel()
        let server = PinnerView(kind: .server, id: "github", name: "GitHub")
        let pulls = PinView(path: "ui://github/pulls", title: "GitHub · Pull requests", kind: .view, missing: false,
                            pinnedBy: server, view: ViewPin(server: "github", uri: "ui://github/pulls", tool: "show_pull_requests"))
        let issues = PinView(path: "ui://github/issues", title: "GitHub · Issues", kind: .view, missing: false,
                             pinnedBy: server, view: ViewPin(server: "github", uri: "ui://github/issues", tool: "show_issues"),
                             hidden: true)
        model.replacePins([FolderPins(folder: api, pins: [], views: [pulls, issues])])
        #expect(model.pins(in: api).isEmpty)
        #expect(model.serverViews(in: api).map(\.title) == ["GitHub · Pull requests", "GitHub · Issues"])
        #expect(model.pinOrView("ui://github/pulls", in: api)?.isServerView == true)
        model.setViewHidden("ui://github/pulls", true, in: api)
        model.setViewHidden("ui://github/issues", false, in: api)
        #expect(model.serverViews(in: api).map(\.hidden) == [true, nil])
    }

    /// #2033: a view row's count and when it was read, decoded from the host's answer.
    @Test func aViewRowsCountIsDecodedWithItsTime() throws {
        let json = #"{"path":"ui://github/issues","title":"GitHub · Issues","kind":"view","missing":false,"#
            + #""pinnedBy":{"kind":"server","id":"github","name":"GitHub"},"count":23,"attention":1,"#
            + #""countAt":800000000,"countStale":true}"#
        let view = try JSONDecoder().decode(PinView.self, from: Data(json.utf8))
        #expect(view.count == 23 && view.attention == 1 && view.countStale == true)
        #expect(view.countHelp?.contains("did not answer") == true)
    }

    @Test func aFoldedFolderHasNothingUnderItsRow() {
        let model = AgentsModel()
        model.replaceAgents([agent(api, .archived, "old", at: 1)])
        model.replacePins([FolderPins(folder: api, pins: [], sessions: [])])
        let held = summary(api, archived: 12)
        let folded = SidebarFolderFold(key, label: "api", in: model, isOpen: false)
        #expect(!folded.isUnfolded)
        #expect(!folded.showsArchivedFold(held))
        #expect(!folded.showsPinnedPages)
        #expect(!folded.showsNoSessions)
        #expect(folded.groups.isEmpty && folded.pinned.isEmpty && folded.archived.isEmpty)
        #expect(folded.workflows.isEmpty && folded.archivedWorkflows.isEmpty)

        let open = SidebarFolderFold(key, label: "api", in: model, isOpen: true)
        #expect(open.isUnfolded)
        #expect(open.showsArchivedFold(held))
        #expect(open.showsPinnedPages)
        #expect(open.showsNoSessions)

        // A search unfolds it, and the search is for sessions, not pages.
        let searched = SidebarFolderFold(key, label: "api", in: model, query: "old", isOpen: false)
        #expect(searched.isUnfolded)
        #expect(!searched.showsPinnedPages)
        #expect(!searched.showsNoSessions)
    }

    @Test func pinnedComeFirstInTheirOrderAndStayInTheirGroups() {
        let model = AgentsModel()
        let working = agent(api, .running, "working", at: 1)
        let done = agent(api, .finished, "done", at: 2)
        let other = agent(api, .finished, "other", at: 3)
        let asking = agent(api, .waitingOnUser, "asking", at: 4)
        let gone = agent(api, .archived, "gone", at: 5)
        let elsewhere = agent(api, .running, "elsewhere", at: 6, host: devbox)
        model.replaceAgents([working, done, other, asking, gone, elsewhere])
        model.replacePins([FolderPins(folder: api, pins: [], sessions: [done.id, gone.id, working.id, elsewhere.id])])

        let fold = SidebarFolderFold(key, label: "api", in: model, isOpen: true)
        // In the order they were put in; never an archived one, nor another host's.
        #expect(fold.pinned.map(\.id) == [done.id, working.id])
        #expect(Set(fold.groups.flatMap(\.agents).map(\.id)) == [asking.id, working.id, done.id, other.id])
        #expect(fold.archived.map(\.id) == [gone.id])
        #expect(fold.hasLive)
    }

    @Test func groupsFollowTheLiveOrderAndCountUnread() {
        let model = AgentsModel()
        var unread = agent(api, .finished, "unread", at: 1)
        unread.isUnread = true
        var asking = agent(api, .finished, "asking", at: 2)
        asking.archiveRequest = .requested(at: t0)
        model.replaceAgents([asking, unread, agent(api, .running, "working", at: 3),
                             agent(api, .waitingOnUser, "asking", at: 4)])
        let fold = SidebarFolderFold(key, label: "api", in: model, isOpen: true)
        #expect(fold.groups.map(\.group) == AgentGroup.live.filter { [.needsAttention, .running, .finished].contains($0) })
        #expect(fold.groups.first { $0.group == .finished }?.unread == 1)
    }

    @Test func aSearchKeepsWhatMatchesAndHidesAFolderWithNothing() {
        let model = AgentsModel()
        let match = agent(api, .running, "fix the login page", at: 1)
        model.replaceAgents([match, agent(api, .finished, "write docs", at: 2), agent(web, .running, "deploy", at: 3)])
        let found = SidebarFolderFold(key, label: "api", in: model, query: " login ", isOpen: false)
        #expect(found.isSearching)
        #expect(found.query == "login")
        #expect(found.groups.flatMap(\.agents).map(\.id) == [match.id])
        #expect(found.isShown)

        let none = SidebarFolderFold(FolderKey(host: .mac, folder: web), label: "web", in: model,
                                      query: "login", isOpen: true)
        #expect(!none.isShown)
        let byName = SidebarFolderFold(FolderKey(host: .mac, folder: web), label: "web", in: model,
                                        query: "WE", isOpen: false)
        #expect(byName.isShown, "the folder's own name matches")
    }

    @Test func theArchivedFoldCountsWhatTheHostSaysUntilASearch() {
        let model = AgentsModel()
        let gone = agent(api, .archived, "old login work", at: 1)
        model.replaceAgents([gone])
        let held = summary(api, archived: 12)
        let fold = SidebarFolderFold(key, label: "api", in: model, isOpen: true)
        #expect(fold.archivedCount(held) == 12)
        #expect(fold.showsArchivedFold(held))
        #expect(fold.showsArchivedFold(summary(api)), "one is held, so there is a fold")

        let empty = SidebarFolderFold(FolderKey(host: .mac, folder: web), label: "web", in: model, isOpen: true)
        #expect(!empty.showsArchivedFold(summary(web)))
        // The host's count may not have arrived (#227): what is held still shows the fold.
        #expect(empty.archivedCount(nil) == 0)

        let searched = SidebarFolderFold(key, label: "api", in: model, query: "login", isOpen: false)
        #expect(searched.archivedCount(held) == 1)
    }

    @Test func archivedMatchesShowAFewUntilShowAll() {
        let model = AgentsModel()
        model.replaceAgents((0..<15).map { agent(api, .archived, "login \($0)", at: Double($0)) })
        let searched = SidebarFolderFold(key, label: "api", in: model, query: "login", isOpen: false)
        #expect(searched.archivedShown(showingAll: false).count == SidebarFolderFold.matchesShown)
        #expect(searched.archivedShown(showingAll: true).count == 15)
        let open = SidebarFolderFold(key, label: "api", in: model, isOpen: true)
        #expect(open.archivedShown(showingAll: false).count == 15)
    }

    @Test func foldersAreThisMacsThenEachServersInHostOrder() {
        let gpu = MachineRef(rawValue: "gpu00001")
        let stray = MachineRef(rawValue: "stray001")
        let listed = [summary(api, host: gpu), summary(web), summary(api, host: devbox), summary(api),
                      summary(web, host: stray)]
        let ordered = SidebarOrder.folders(listed, servers: [devbox, gpu])
        #expect(ordered.map(\.key) == [FolderKey(host: .mac, folder: web), FolderKey(host: .mac, folder: api),
                                       FolderKey(host: devbox, folder: api), FolderKey(host: gpu, folder: api)])
        #expect(SidebarOrder.label(summary(api, host: devbox)) { $0 == devbox ? "devbox" : "?" } == "devbox:api")
        #expect(SidebarOrder.label(summary(api)) { _ in "?" } == "api")
    }

    @Test func pinnedFoldersComeFirstFromEveryHost() {
        func pinned(_ summary: DaemonAPI.FolderSummary) -> DaemonAPI.FolderSummary {
            var summary = summary
            summary.folder.pinned = true
            return summary
        }
        let listed = [summary(api), pinned(summary(api, host: devbox)), pinned(summary(web))]
        let ordered = SidebarOrder.folders(listed, servers: [devbox])
        #expect(ordered.map(\.key) == [FolderKey(host: .mac, folder: web), FolderKey(host: devbox, folder: api),
                                       FolderKey(host: .mac, folder: api)])
    }

    @Test func foldersStayInTheOrderTheyWereAddedHoweverBusy() {
        let docs = URL(filePath: "/tmp/work/docs")
        func added(_ folder: URL, at offset: Double, active: Double = 0, host: MachineRef = .mac) -> DaemonAPI.FolderSummary {
            var summary = DaemonAPI.FolderSummary(
                folder: Folder(folder: folder, addedAt: t0.addingTimeInterval(offset)),
                name: folder.lastPathComponent, exists: true, lastActivityAt: t0.addingTimeInterval(active), counts: [:])
            summary.host = host
            return summary
        }
        let model = AgentsModel()
        model.replaceFolders([added(web, at: 20), added(api, at: 10)])
        #expect(model.folders.map(\.folder.folder) == [api, web], "oldest added first")

        // Activity on the newer folder leaves it where it is (#357).
        model.upsert(added(web, at: 20, active: 999))
        #expect(model.folders.map(\.folder.folder) == [api, web])

        model.upsert(added(docs, at: 30))
        #expect(model.folders.map(\.folder.folder) == [api, web, docs], "a new folder lands at the end")

        // A server re-listing keeps the same rule, and the same moment falls back to the folder.
        model.replaceFolders([added(web, at: 5, host: devbox), added(api, at: 5, host: devbox)], from: devbox)
        #expect(model.folders.filter { $0.host == devbox }.map(\.folder.folder) == [api, web])
        #expect(SidebarOrder.folders(model.liveFolders, servers: [devbox]).map(\.key)
                == [api, web, docs].map { FolderKey(host: .mac, folder: $0) }
                + [api, web].map { FolderKey(host: devbox, folder: $0) })
    }

    @Test func foldersAreInAddedOrderWhateverOrderTheyCameIn() {
        // Each window gave its own array order, so a project's main folder (and its
        // fallback name) changed between windows (#8890).
        func added(_ folder: URL, at offset: Double, host: MachineRef = .mac) -> DaemonAPI.FolderSummary {
            var summary = DaemonAPI.FolderSummary(
                folder: Folder(folder: folder, addedAt: t0.addingTimeInterval(offset)),
                name: folder.lastPathComponent, exists: true, lastActivityAt: t0, counts: [:])
            summary.host = host
            return summary
        }
        let listed = [added(web, at: 20), added(api, at: 10), added(web, at: 5, host: devbox), added(api, at: 1, host: devbox)]
        let expected = [FolderKey(host: .mac, folder: api), FolderKey(host: .mac, folder: web),
                        FolderKey(host: devbox, folder: api), FolderKey(host: devbox, folder: web)]
        #expect(SidebarOrder.folders(listed, servers: [devbox]).map(\.key) == expected)
        #expect(SidebarOrder.folders(listed.reversed(), servers: [devbox]).map(\.key) == expected)
    }

    @Test func foldsStartAsTheMacsDidAndAreKeptPerScope() throws {
        let defaults = MemoryDefaults()
        let folds = SidebarFolds(defaults: defaults, scope: "")
        #expect(!folds.isOpen(key), "a folder starts folded")
        #expect(!folds.isOpen(key, .archivedSessions))
        #expect(folds.isOpen(key, .group(.running)), "a group starts open")
        #expect(folds.isOpen(key, .pinned))
        #expect(!folds.isOpen(key, .workflows), "a folder's Workflows starts folded (#885)")
        #expect(folds.isOpen(key, .sessions), "a folder's Sessions starts open (#2312)")

        folds.set(key, open: true)
        folds.set(key, .archivedSessions, open: true)
        folds.set(key, .group(.finished), open: false)
        folds.set(key, .workflows, open: true)
        folds.set(key, .sessions, open: false)
        let again = SidebarFolds(defaults: defaults, scope: "")
        #expect(again.isOpen(key))
        #expect(!again.isOpen(key, .group(.finished)))
        #expect(again.isOpen(key, .workflows), "each folder's Workflows fold is kept")
        #expect(!again.isOpen(key, .sessions), "each folder's Sessions fold is kept")
        #expect(again.openArchivedFolds == [key])
        // The keys the Mac has always kept them under, so nobody's folds are lost.
        #expect(defaults.stringArray(forKey: "sidebar.folds")?.contains(key.stored) == true)
        #expect(defaults.stringArray(forKey: "sidebar.folded") == ["group.finished:\(key.stored)", "sessions:\(key.stored)"])

        let walk = SidebarFolds(defaults: defaults, scope: ".walk:w1")
        #expect(!walk.isOpen(key), "another scope's folds are its own")
    }

    private func started(_ folder: URL, _ state: AgentState, _ title: String, at offset: Double,
                         unread: Bool = false) -> Agent {
        var made = Agent(runtimeID: "claude", cwd: folder, title: title, state: state,
                         createdAt: t0.addingTimeInterval(offset), lastActivityAt: t0.addingTimeInterval(offset),
                         isUnread: unread)
        if state == .finished { made.endedReason = .endTurn }
        return made
    }

    /// A folder folds open straight onto its sessions (#495): every live one, those a
    /// smart group lists too (#5917), newest started first, whatever its state.
    @Test func aFoldersSessionsAreOneListNewestStartedFirst() {
        let model = AgentsModel()
        let asking = started(api, .waitingOnUser, "asking", at: 1)
        let working = started(api, .running, "working", at: 3)
        let done = started(api, .finished, "done", at: 2)
        let pinned = started(api, .finished, "pinned", at: 4)
        let gone = started(api, .archived, "gone", at: 5)
        model.replaceAgents([asking, working, done, pinned, gone])
        model.replacePins([FolderPins(folder: api, pins: [], sessions: [pinned.id])])

        let fold = SidebarFolderFold(key, label: "api", in: model, isOpen: true)
        #expect(fold.sessions.map(\.id) == [pinned.id, working.id, done.id, asking.id])
        #expect(fold.pinned.map(\.id) == [pinned.id])
        #expect(SidebarFolderFold(key, label: "api", in: model, isOpen: false).sessions.isEmpty)
    }

    /// The smart rows gather across every folder (#495), by what each session wants.
    @Test func smartRowsGatherAcrossFolders() {
        let model = AgentsModel()
        let askingAPI = started(api, .waitingOnUser, "asking api", at: 1)
        let askingWeb = started(web, .waitingOnUser, "asking web", at: 2)
        let working = started(web, .running, "working", at: 3)
        let unread = started(api, .finished, "unread", at: 4, unread: true)
        let read = started(api, .finished, "read", at: 5)
        model.replaceAgents([askingAPI, askingWeb, working, unread, read])
        let folders = [key, FolderKey(host: .mac, folder: web)]

        #expect(SidebarSmartRow.needsYou.count(in: model, folders: folders) == 2)
        #expect(SidebarSmartRow.needsYou.agents(in: model, folders: folders).map(\.id) == [askingWeb.id, askingAPI.id])
        #expect(SidebarSmartRow.working.agents(in: model, folders: folders).map(\.id) == [working.id])
        #expect(SidebarSmartRow.unread.agents(in: model, folders: folders).map(\.id) == [unread.id])
        #expect(SidebarSmartRow.needsYou.agents(in: model, folders: folders, query: "web").map(\.id) == [askingWeb.id])
    }

    /// Needs You lists a row per request (#3864): its asker is not a session row too, and the
    /// count and the badge count requests, so two requests from one session are two, and a
    /// request that ended leaves at once.
    @Test func needsYouListsARowPerRequest() {
        let model = AgentsModel()
        let asking = started(api, .waitingOnUser, "asking", at: 1)
        let other = started(api, .waitingOnUser, "other", at: 2)
        model.replaceAgents([asking, other])
        func request(_ title: String, at: TimeInterval) -> NeedRequest {
            NeedRequest(id: UUID(), kind: .decide, source: "question", title: title, folder: api, askedBy: asking.id,
                        waiters: [.init(agent: asking.id, since: Date(timeIntervalSince1970: at)),
                                  .init(agent: other.id, since: Date(timeIntervalSince1970: at))],
                        askedAt: Date(timeIntervalSince1970: at))
        }
        let first = request("Which port?", at: 10)
        let second = request("Which name?", at: 20)
        model.replaceRequests([second, first])

        #expect(SidebarSmartRow.needsYou.requests(in: model, folders: [key]).map(\.request.id) == [first.id, second.id])
        #expect(SidebarSmartRow.needsYou.agents(in: model, folders: [key]).map(\.id) == [other.id])
        #expect(SidebarSmartRow.needsYou.count(in: model, folders: [key]) == 3)
        #expect(model.attentionCount(in: key) + model.requestBadgeShift(in: api) == 3)
        #expect(first.line(asker: "asking") == "Question · asking · blocks 2 sessions")
        #expect(SidebarSmartRow.needsYou.requests(in: model, folders: [key], query: "port").map(\.request.id) == [first.id])

        var answered = first
        answered.state = .answered
        model.apply(.requestChanged(answered))
        #expect(SidebarSmartRow.needsYou.count(in: model, folders: [key]) == 2)
    }

    /// One row per request (#8190): a folder held at the same path on two machines lists
    /// each request once, under its asker's machine, and counts it once.
    @Test func aRequestShowsOnceForAPathOnTwoMachines() {
        let model = AgentsModel()
        let other = MachineRef(rawValue: "devbox")
        let asking = started(api, .waitingOnUser, "asking", at: 1)
        model.replaceAgents([asking])
        let request = NeedRequest(id: UUID(), kind: .decide, source: "question", title: "Which port?", folder: api,
                                  askedBy: asking.id, askedAt: Date(timeIntervalSince1970: 10))
        model.replaceRequests([request])
        let folders = [key, FolderKey(host: other, folder: api)]

        let rows = SidebarSmartRow.needsYou.requests(in: model, folders: folders)
        #expect(rows.map(\.request.id) == [request.id])
        #expect(rows.map(\.folder) == [key])
        #expect(SidebarSmartRow.needsYou.count(in: model, folders: folders) == 1)
        #expect(SidebarSmartRow.needsYou.count(in: model, folders: folders, on: [.needsYou]) == 1)
    }

    /// A request from an older host still decodes as open.
    @Test func aRequestDecodesWithLegacyDeferral() throws {
        let json = #"{"id":"6F9619FF-8B86-D011-B42D-00C04FC964FF","kind":"decide","source":"question","state":"open","title":"t","detail":{},"folder":"file:///tmp/a/","waiters":[],"askedAt":784468800,"deferred":{"atMac":true,"at":784468800,"by":{"user":"alex"}}}"#
        let request = try JSONValue.parse(Data(json.utf8)).decode(NeedRequest.self)
        #expect(request.state == .open)
    }

    /// A terminal's agents-secret (#4179) has no session and no folder of the sidebar: Needs
    /// You lists it and counts it anyway, and a search finds it by its title.
    @Test func needsYouListsATerminalsRequest() throws {
        let model = AgentsModel()
        let terminal = NeedRequest(id: UUID(), kind: .approve, source: "secretUse", title: "Print PLAIN_KEY in a terminal (zsh)",
                                   detail: try JSONValue.parse(Data(#"{"secretUse":{"name":"PLAIN_KEY","use":"terminal","place":"zsh"}}"#.utf8)),
                                   folder: URL(filePath: "/Users/someone/", directoryHint: .isDirectory), askedBy: nil,
                                   askedAt: Date(timeIntervalSince1970: 10))
        model.replaceRequests([terminal])

        #expect(terminal.isTerminal)
        #expect(SidebarSmartRow.needsYou.requests(in: model, folders: [key]).map(\.request.id) == [terminal.id])
        #expect(SidebarSmartRow.needsYou.requests(in: model, folders: []).map(\.request.id) == [terminal.id])
        #expect(SectionRail.projectBadges(work: model, folders: [key], machines: [],
                                          smartRows: SidebarSmartRow.all).isEmpty)
        #expect(SidebarSmartRow.needsYou.count(in: model, folders: [key]) == 1)
        #expect(SidebarSmartRow.needsYou.isShown(in: model, folders: [key], query: "PLAIN_KEY"))
        #expect(SidebarSmartRow.needsYou.requests(in: model, folders: [key], query: "port").isEmpty)
    }

    @Test func projectBadgesFollowCachedFoldersAndMachines() {
        let model = AgentsModel()
        let webKey = FolderKey(host: devbox, folder: web)
        let secondWebKey = FolderKey(host: devbox, folder: web.appending(path: "tools"))
        let waiting = agent(web, .waitingOnUser, "Check the sample build", at: 2, host: devbox)
        model.replaceAgents([waiting])

        func badges(_ keys: [FolderKey], machinesAvailable: Bool = true) -> [SectionRail.Section: SectionRail.Badge] {
            SectionRail.projectBadges(work: model, folders: keys, machines: [.mac, devbox],
                                      smartRows: SidebarSmartRow.all, machinesAvailable: machinesAvailable)
        }

        #expect(badges([]).isEmpty)
        #expect(badges([key]) == [.machines: .count(1)])
        #expect(badges([webKey, secondWebKey]) == [.sessions: .count(1), .machines: .count(1)])
        #expect(badges([webKey], machinesAvailable: false) == [.sessions: .count(1)])
        model.replaceAgents([])
        #expect(badges([webKey]) == [.machines: .count(1)])
    }

    /// Needs You holds everything waiting for an OK (#773): a session asking to be archived
    /// as its own row (Approve Archiving is gone), and every other kind of approval as a row
    /// of its own, counted with the sessions and found by a search.
    @Test func needsYouListsEveryApproval() {
        let model = AgentsModel()
        let asking = started(api, .waitingOnUser, "asking", at: 1)
        var done = started(api, .finished, "done", at: 2)
        done.archiveRequest = .requested(at: t0)
        model.replaceAgents([asking, done])
        var api = summary(self.api)
        api.approvals = [
            Approval(kind: .mcpServer, key: "ci", title: "ci", digest: "d1", line: "New MCP server",
                     since: t0.addingTimeInterval(5), actions: [.approve, .deny]),
            Approval(kind: .workflow, key: "nightly", title: "Nightly", digest: "d2", line: "Changed with the last pull",
                     since: t0.addingTimeInterval(1), actions: [.approve, .deny]),
            Approval(kind: .archive, key: done.id.uuidString, title: "done", digest: nil, line: "Asks to be archived",
                     actions: [.approve, .deny], agentID: done.id),
        ]
        model.replaceFolders([api, summary(web)])
        let folders = [key, FolderKey(host: .mac, folder: web)]

        #expect(!SidebarSmartRow.allCases.map(\.title).contains("Approve Archiving"))
        #expect(SidebarSmartRow.home(of: done, in: model.group(of: done), isPinned: false) == .needsYou)
        #expect(Set(SidebarSmartRow.needsYou.agents(in: model, folders: folders).map(\.id)) == [asking.id, done.id])
        // The archive request is the session's row, not one of its own; oldest first.
        #expect(SidebarSmartRow.needsYou.approvals(in: model, folders: folders).map(\.approval.key) == ["nightly", "ci"])
        #expect(SidebarSmartRow.needsYou.count(in: model, folders: folders) == 4)
        #expect(SidebarSmartRow.working.approvals(in: model, folders: folders).isEmpty)
        #expect(SidebarSmartRow.needsYou.approvals(in: model, folders: folders, query: "mcp").map(\.approval.key) == ["ci"])
        #expect(SidebarSmartRow.needsYou.isShown(in: model, folders: folders, query: "pull"))
        #expect(SidebarSmartRow.unread.agents(in: model, folders: folders).isEmpty)
    }

    /// An archived session needs nothing (#10512): what it asked, a file it changed or a workflow
    /// run of it that failed, is not listed, not counted and not shown on any client.
    @Test func anArchivedSessionNeedsNothing() {
        let model = AgentsModel()
        let live = started(api, .waitingOnUser, "live", at: 1)
        let old = started(api, .archived, "old", at: 2)
        model.replaceAgents([live, old])
        var api = summary(self.api)
        api.approvals = [
            Approval(kind: .file, key: ".agents/pins.json", title: "pins", digest: "d1", line: "Changed by old",
                     since: t0, actions: [.approve, .deny], agentID: old.id),
            Approval(kind: .workflowFailed, key: "nightly", title: "Nightly", digest: "ran:x", line: "Run failed",
                     since: t0, actions: [.dismiss], agentID: old.id),
            Approval(kind: .mcpServer, key: "ci", title: "ci", digest: "d2", line: "New MCP server",
                     since: t0, actions: [.approve, .deny]),
        ]
        model.replaceFolders([api])
        let folders = [key]

        #expect(SidebarSmartRow.needsYou.approvals(in: model, folders: folders).map(\.approval.key) == ["ci"])
        #expect(SidebarSmartRow.waiting(in: model, key).map(\.key) == ["ci"])
        #expect(SidebarSmartRow.needsYou.count(in: model, folders: folders) == 2)
        let on = SidebarSmartRow.all.subtracting([.working])
        #expect(SidebarSmartRow.needsYou.count(in: model, folders: folders, on: on) == 2)
    }

    /// A session the window does not hold is archived or gone (#10621): its approval and its
    /// request are not listed or counted. An approval and a request of no session still are.
    @Test func aSessionNotHeldNeedsNothing() {
        let model = AgentsModel()
        let live = started(api, .waitingOnUser, "live", at: 1)
        model.replaceAgents([live])
        let notHeld = UUID()
        var api = summary(self.api)
        api.approvals = [
            Approval(kind: .file, key: ".agents/pins.json", title: "pins", digest: "d1", line: "Changed by old",
                     since: t0, actions: [.approve, .deny], agentID: notHeld),
            Approval(kind: .mcpServer, key: "ci", title: "ci", digest: "d2", line: "New MCP server",
                     since: t0, actions: [.approve, .deny]),
        ]
        model.replaceFolders([api])
        let asked = NeedRequest(id: UUID(), kind: .approve, source: "agent", title: "Old ask", folder: self.api,
                                askedBy: notHeld, askedAt: t0)
        let forge = NeedRequest(id: UUID(), kind: .account, source: "forge", title: "Sign up", folder: self.api,
                                askedBy: nil, askedAt: t0)
        model.replaceRequests([asked, forge])

        #expect(SidebarSmartRow.waiting(in: model, key).map(\.key) == ["ci"])
        #expect(SidebarSmartRow.ownApprovals(in: model, key).map(\.key) == ["ci"])
        #expect(model.requests(in: key).isEmpty)
        #expect(!MainWindowNeedsYou.showsRequest(asker: asked.askedBy, held: model.agent(asked.askedBy)))
        #expect(MainWindowNeedsYou.showsRequest(asker: forge.askedBy, held: model.agent(forge.askedBy)))
        #expect(MainWindowNeedsYou.showsRequest(asker: live.id, held: model.agent(live.id)))
    }

    /// A failed workflow is a row of Needs You (#989), and its run's agent is that row, not a
    /// session row as well: listed once, and counted once.
    @Test func aFailedWorkflowStandsForItsRunsAgent() {
        let model = AgentsModel()
        let asking = started(api, .waitingOnUser, "asking", at: 1)
        var failed = started(api, .stopped, "nightly run", at: 2)
        failed.endedReason = .runtimeError
        model.replaceAgents([asking, failed])
        var api = summary(self.api)
        api.approvals = [Approval(kind: .workflowFailed, key: "nightly", title: "Nightly", digest: "ran:x",
                                  line: "Run failed — No network", since: t0, actions: [.dismiss], agentID: failed.id)]
        model.replaceFolders([api])
        let folders = [key]

        #expect(SidebarSmartRow.needsYou.agents(in: model, folders: folders).map(\.id) == [asking.id])
        #expect(SidebarSmartRow.needsYou.approvals(in: model, folders: folders).map(\.approval.key) == ["nightly"])
        #expect(SidebarSmartRow.needsYou.count(in: model, folders: folders) == 2)
        #expect(api.hasFailedWorkflow)
        // With Working off, the pass over every session leaves it out the same way (#846).
        let on = SidebarSmartRow.all.subtracting([.working])
        #expect(SidebarSmartRow.needsYou.count(in: model, folders: folders, on: on) == 2)
    }

    /// Pinned gathers every folder's pinned sessions in pin order, never an archived one
    /// (#495), and they are in their folder's own sessions too (#5917).
    @Test func pinnedGathersEveryFoldersPinsInTheirOrder() {
        let model = AgentsModel()
        let first = started(api, .finished, "first", at: 1)
        let second = started(api, .running, "second", at: 2)
        let other = started(web, .finished, "other", at: 3)
        let gone = started(web, .archived, "gone", at: 4)
        model.replaceAgents([first, second, other, gone])
        model.replacePins([FolderPins(folder: api, pins: [], sessions: [second.id, first.id]),
                           FolderPins(folder: web, pins: [], sessions: [gone.id, other.id])])
        let folders = [key, FolderKey(host: .mac, folder: web)]

        #expect(SidebarSmartRow.pinned.agents(in: model, folders: folders).map(\.id) == [second.id, first.id, other.id])
        #expect(SidebarSmartRow.pinned.count(in: model, folders: folders) == 3)
        #expect(SidebarFolderFold(key, label: "api", in: model, isOpen: true).sessions.map(\.id) == [second.id, first.id])
    }

    /// A smart row with nothing in it is not drawn, nor one a search finds nothing in
    /// (#507).
    @Test func anEmptySmartRowIsNotShown() {
        let model = AgentsModel()
        let asking = started(api, .waitingOnUser, "asking api", at: 1)
        model.replaceAgents([asking])
        let folders = [key, FolderKey(host: .mac, folder: web)]

        #expect(SidebarSmartRow.needsYou.isShown(in: model, folders: folders))
        #expect(!SidebarSmartRow.working.isShown(in: model, folders: folders))
        #expect(!SidebarSmartRow.unread.isShown(in: model, folders: folders))
        #expect(!SidebarSmartRow.pinned.isShown(in: model, folders: folders))
        #expect(SidebarSmartRow.needsYou.isShown(in: model, folders: folders, query: "asking"))
        #expect(!SidebarSmartRow.needsYou.isShown(in: model, folders: folders, query: "nothing like it"))
    }

    /// Each live session is in one smart group at most (#587): Pinned, else Needs You, else Working,
    /// else Unread; its folder lists every one (#5917); and every count says what its group lists.
    @Test func aSessionIsInItsFirstGroupAndItsFolder() {
        let model = AgentsModel()
        let pinnedAsking = started(api, .waitingOnUser, "pinned asking", at: 1)
        let asking = started(api, .waitingOnUser, "asking", at: 2)
        let pinnedWorking = started(api, .running, "pinned working", at: 3)
        let working = started(api, .running, "working", at: 4)
        let pinnedUnread = started(api, .finished, "pinned unread", at: 5, unread: true)
        let unread = started(api, .finished, "unread", at: 6, unread: true)
        let read = started(api, .finished, "read", at: 7)
        model.replaceAgents([pinnedAsking, asking, pinnedWorking, working, pinnedUnread, unread, read])
        model.replacePins([FolderPins(folder: api, pins: [],
                                       sessions: [pinnedAsking.id, pinnedWorking.id, pinnedUnread.id])])
        let folders = [key]

        let listed: [SidebarSmartRow: [UUID]] = Dictionary(uniqueKeysWithValues: SidebarSmartRow.allCases.map {
            ($0, $0.agents(in: model, folders: folders).map(\.id))
        })
        #expect(listed[.pinned] == [pinnedAsking.id, pinnedWorking.id, pinnedUnread.id])
        #expect(listed[.needsYou] == [asking.id])
        #expect(listed[.working] == [working.id])
        #expect(listed[.unread] == [unread.id])
        let fold = SidebarFolderFold(key, label: "api", in: model, isOpen: true)
        #expect(fold.sessions.map(\.id) == [read, unread, pinnedUnread, working, pinnedWorking, asking, pinnedAsking].map(\.id))

        for row in SidebarSmartRow.allCases {
            #expect(row.count(in: model, folders: folders) == listed[row]?.count, "\(row)")
        }
        let everyRow = listed.values.flatMap { $0 }
        #expect(everyRow.count == Set(everyRow).count, "no session is in two smart groups")
    }

    /// A failed run's agent and a request's asker have another row in Needs You, and an
    /// archived starter hides no session: each is in its folder's Sessions (#5917).
    @Test func aFoldersSessionsHoldAFailedRunAnAskerAndAStartedSession() {
        let model = AgentsModel()
        var failed = started(api, .finished, "failed run", at: 1)
        failed.startedByWorkflow = "nightly"
        let asking = started(api, .waitingOnUser, "asking", at: 2)
        let starter = started(api, .archived, "starter", at: 3)
        var child = started(api, .finished, "child", at: 4)
        child.startedByAgent = starter.id
        model.replaceAgents([failed, asking, starter, child])
        var held = summary(api)
        held.approvals = [Approval(kind: .workflowFailed, key: "nightly", title: "nightly", digest: nil, line: "failed",
                                   actions: [], agentID: failed.id)]
        model.upsert(held)
        model.replaceRequests([NeedRequest(id: UUID(), kind: .decide, source: "question", title: "Which?", folder: api,
                                           askedBy: asking.id, waiters: [.init(agent: asking.id, since: t0)],
                                           askedAt: t0)])

        #expect(SidebarSmartRow.needsYou.agents(in: model, folders: [key]).isEmpty)
        let sessions = SidebarFolderFold(key, label: "api", in: model, isOpen: true).sessions
        #expect(sessions.map(\.id) == [child.id, asking.id, failed.id])
        #expect(SidebarTree.nest(sessions) { _ in nil }.tops.map(\.id) == [child.id, asking.id, failed.id])
    }

    /// The session opened from Unread, read now, stays in Unread until another is
    /// opened (#495), and in its folder too (#5917).
    @Test func theSessionUnreadKeepsIsUnderItsFolderToo() {
        let model = AgentsModel()
        let opened = started(api, .finished, "opened", at: 2)
        let read = started(api, .finished, "read", at: 1)
        let working = started(api, .running, "working", at: 3)
        let pinned = started(api, .finished, "pinned", at: 4)
        model.replaceAgents([opened, read, working, pinned])
        model.replacePins([FolderPins(folder: api, pins: [], sessions: [pinned.id])])

        #expect(SidebarSmartRow.keptInUnread(opened.id, in: model)?.id == opened.id)
        let fold = SidebarFolderFold(key, label: "api", in: model, isOpen: true)
        #expect(fold.sessions.map(\.id) == [pinned.id, working.id, opened.id, read.id])
        // A search, or a home elsewhere, lets it go too.
        #expect(SidebarSmartRow.keptInUnread(opened.id, in: model, query: "opened") == nil)
        #expect(SidebarSmartRow.keptInUnread(working.id, in: model) == nil)
        #expect(SidebarSmartRow.keptInUnread(pinned.id, in: model) == nil)
    }

    /// For Review (#3194) lists a session done with a file nobody has opened, not Unread;
    /// one asking to be archived stays in Needs You, and a working one in Working. Opened, For
    /// Review keeps it in its place until another is opened, as Unread does (#495).
    @Test func forReviewListsDoneSessionsWithAFileToSee() {
        let model = AgentsModel()
        var report = started(api, .finished, "report", at: 1, unread: true)
        report.fileToSee = ShownFile(path: "/tmp/summary.md")
        var archiving = started(api, .finished, "archiving", at: 2, unread: true)
        archiving.fileToSee = ShownFile(path: "/tmp/a.md")
        archiving.archiveRequest = .requested(at: t0)
        var working = started(api, .running, "working", at: 3)
        working.fileToSee = ShownFile(path: "/tmp/w.md")
        let unread = started(api, .finished, "unread", at: 4, unread: true)
        var pinned = started(api, .finished, "pinned", at: 5, unread: true)
        pinned.fileToSee = ShownFile(path: "/tmp/p.md")
        model.replaceAgents([report, archiving, working, unread, pinned])
        model.replacePins([FolderPins(folder: api, pins: [], sessions: [pinned.id])])
        let folders = [key]

        #expect(SidebarSmartRow.forReview.agents(in: model, folders: folders).map(\.id) == [report.id])
        #expect(SidebarSmartRow.forReview.count(in: model, folders: folders) == 1)
        #expect(SidebarSmartRow.unread.agents(in: model, folders: folders).map(\.id) == [unread.id])
        #expect(SidebarSmartRow.unread.count(in: model, folders: folders) == 1)
        #expect(SidebarSmartRow.needsYou.agents(in: model, folders: folders).map(\.id) == [archiving.id])
        #expect(SidebarSmartRow.working.agents(in: model, folders: folders).map(\.id) == [working.id])
        #expect(SidebarSmartRow.forReview.startsOpen)

        // Off, it goes to Unread, which counts it then.
        let noReview = SidebarSmartRow.all.subtracting([.forReview])
        #expect(Set(SidebarSmartRow.unread.agents(in: model, folders: folders, on: noReview).map(\.id)) == [report.id, unread.id])

        // Opened and read (the host clears the file), For Review keeps it, and its folder has it (#5917).
        var read = report
        read.isUnread = false
        read.fileToSee = nil
        model.replaceAgents([read, archiving, working, unread, pinned])
        #expect(SidebarSmartRow.keeper(fileToSee: true) == .forReview)
        #expect(SidebarSmartRow.keeper(fileToSee: true, on: noReview) == .unread)
        #expect(SidebarSmartRow.keeper(fileToSee: false) == .unread)
        #expect(SidebarSmartRow.keptInUnread(read.id, in: model, keptBy: .forReview)?.id == read.id)
        let fold = SidebarFolderFold(key, label: "api", in: model, isOpen: true)
        #expect(fold.sessions.contains { $0.id == read.id })
        #expect(SidebarSmartRow.keptInUnread(read.id, in: model, on: noReview, keptBy: .forReview) == nil)
    }

    /// For Review lists, after its sessions, each folder's pull requests waiting for the
    /// person's approval (#3330), newest first, and counts them; a search matches their
    /// title, repo and number; Dismiss takes one out at once.
    @Test func forReviewListsPullRequestsWaitingForApproval() {
        let model = AgentsModel()
        let older = ReviewPull(url: URL(string: "https://github.com/alexec/agents/pull/1")!, number: 1,
                               title: "Sidebar: For Review", repo: "alexec/agents", updatedAt: t0)
        let newer = ReviewPull(url: URL(string: "https://github.com/alexec/agents/pull/2")!, number: 2,
                               title: "Chat: a new prompt bar", repo: "alexec/agents", updatedAt: t0.addingTimeInterval(60))
        model.replacePins([FolderPins(folder: api, pins: [], reviews: [older, newer])])
        let folders = [key]

        #expect(SidebarSmartRow.forReview.pulls(in: model, folders: folders).map(\.pull.number) == [2, 1])
        #expect(SidebarSmartRow.forReview.count(in: model, folders: folders) == 2)
        #expect(SidebarSmartRow.forReview.isShown(in: model, folders: folders))
        #expect(SidebarSmartRow.needsYou.pulls(in: model, folders: folders).isEmpty)
        #expect(SidebarSmartRow.forReview.pulls(in: model, folders: folders, query: "prompt").map(\.pull.number) == [2])
        #expect(SidebarSmartRow.forReview.pulls(in: model, folders: folders, query: "#1").map(\.pull.number) == [1])

        model.dismissReview(newer.url, in: api)
        #expect(SidebarSmartRow.forReview.pulls(in: model, folders: folders).map(\.pull.number) == [1])
        #expect(SidebarSmartRow.forReview.count(in: model, folders: folders) == 1)

        // #3464: unread until opened; opened, it is drawn read at once.
        #expect(model.reviewPulls(in: api).first?.isUnread == true)
        model.openReview(older.url, in: api)
        #expect(model.reviewPulls(in: api).first?.isUnread == false)
        #expect(SidebarSmartRow.forReview.count(in: model, folders: folders) == 1)
    }

    /// A smart group turned off (#846) is not drawn, and its sessions go to the next group
    /// they fit, which is one group at most; their folder lists all (#5917).
    @Test func aGroupTurnedOffPassesItsSessionsOn() {
        let model = AgentsModel()
        let pinnedAsking = started(api, .waitingOnUser, "pinned asking", at: 1)
        let asking = started(api, .waitingOnUser, "asking", at: 2)
        let working = started(api, .running, "working", at: 3)
        var archiving = started(api, .finished, "archiving", at: 4, unread: true)
        archiving.archiveRequest = .requested(at: t0)
        let unread = started(api, .finished, "unread", at: 5, unread: true)
        let read = started(api, .finished, "read", at: 6)
        var readArchiving = started(api, .finished, "read archiving", at: 7)
        readArchiving.archiveRequest = .requested(at: t0)
        model.replaceAgents([pinnedAsking, asking, working, archiving, unread, read, readArchiving])
        model.replacePins([FolderPins(folder: api, pins: [], sessions: [pinnedAsking.id])])
        let folders = [key]

        func listing(_ on: Set<SidebarSmartRow>) -> (rows: [SidebarSmartRow: [UUID]], own: [UUID]) {
            let rows = Dictionary(uniqueKeysWithValues: SidebarSmartRow.allCases.map {
                ($0, $0.agents(in: model, folders: folders, on: on).map(\.id))
            })
            for row in SidebarSmartRow.allCases where on.contains(row) {
                #expect(row.count(in: model, folders: folders, on: on) == rows[row]?.count, "\(row) \(on)")
            }
            let own = SidebarFolderFold(key, label: "api", in: model, isOpen: true, on: on).sessions.map(\.id)
            let every = rows.values.flatMap { $0 }
            #expect(every.count == Set(every).count, "\(on): in one group at most")
            #expect(own.count == 7 && Set(own).count == 7, "\(on): the folder lists each once")
            return (rows, own)
        }

        _ = listing(SidebarSmartRow.all)

        // Pinned off: the pinned session that asks is in Needs You.
        let noPins = listing(SidebarSmartRow.all.subtracting([.pinned]))
        #expect(noPins.rows[.pinned] == [])
        #expect(Set(noPins.rows[.needsYou] ?? []) == [pinnedAsking.id, asking.id, archiving.id, readArchiving.id])
        #expect(!SidebarSmartRow.pinned.isShown(in: model, folders: folders, on: SidebarSmartRow.all.subtracting([.pinned])))

        // Needs You off: the unread one asking to be archived goes to Unread.
        let noNeeds = listing(SidebarSmartRow.all.subtracting([.needsYou]))
        #expect(Set(noNeeds.rows[.unread] ?? []) == [archiving.id, unread.id])

        // Working off, and every group off.
        _ = listing(SidebarSmartRow.all.subtracting([.working]))
        _ = listing([])
        #expect(SidebarSmartRow.keptInUnread(read.id, in: model, on: []) == nil)
    }

    /// What a device keeps: the groups turned off, so a new group would start on.
    @Test func theGroupsOnRoundTripThroughDefaults() {
        #expect(SidebarSmartRow.on(off: "") == SidebarSmartRow.all)
        #expect(SidebarSmartRow.off(on: SidebarSmartRow.all) == "")
        #expect(SidebarSmartRow.off(on: [.needsYou, .unread]) == "pinned,working")
        #expect(SidebarSmartRow.on(off: "pinned,working,gone") == [.needsYou, .forReview, .unread])
        // Nothing kept (#979): Pinned, Needs You and For Review (#3194) on.
        #expect(SidebarSmartRow.on(off: SidebarSmartRow.offAtFirst) == [.pinned, .needsYou, .forReview])
    }

    /// Needs You and For Review are always on (#6835): no switch, and a kept value that
    /// names them is passed over on the read and dropped on the next write.
    @Test func needsYouAndForReviewAreAlwaysOn() {
        #expect(SidebarSmartRow.allCases.filter(\.canTurnOff) == [.pinned, .working, .unread])
        #expect(SidebarSmartRow.on(off: "pinned,needsYou,forReview,working,unread") == [.needsYou, .forReview])
        #expect(SidebarSmartRow.off(on: SidebarSmartRow.on(off: "needsYou,forReview,unread")) == "unread")
        #expect(SidebarSmartRow.off(on: []) == "pinned,working,unread")
    }

    // MARK: One group per project (#3278)

    private func inProject(_ summary: DaemonAPI.FolderSummary, _ project: String?) -> DaemonAPI.FolderSummary {
        var summary = summary
        summary.project = project
        return summary
    }

    @Test func aProjectWithOneFolderIsThatFoldersGroupAsBefore() throws {
        let ordered = [inProject(summary(api), "p-api"), summary(web), inProject(summary(api, host: devbox), "p-other")]
        let groups = SidebarProjects.groups(ordered)
        try #require(groups.map(\.id) == ordered.map(\.key))
        #expect(groups.allSatisfy { $0.others.isEmpty })
        let label = SidebarProjects.label(groups[2], projectName: "Other") { _ in "devbox" }
        #expect(label == "devbox:api", "one folder keeps its own name, not the project's")
        #expect(SidebarProjects.sharedProjects(groups).isEmpty)
    }

    @Test func aProjectsFoldersOnEveryMachineAreOneGroupWhereItsFirstFolderStood() throws {
        // A server's folder first in the order (pinned), this Mac's later: one group, in the
        // first one's place, with this Mac's folder as its main one.
        let ordered = [inProject(summary(api, host: devbox), "p"), summary(web), inProject(summary(api), "p")]
        let groups = SidebarProjects.groups(ordered)
        try #require(groups.count == 2)
        #expect(groups[0].main.key == FolderKey(host: .mac, folder: api))
        #expect(groups[0].others.map(\.key) == [FolderKey(host: devbox, folder: api)])
        #expect(groups[0].spansMachines)
        #expect(groups[0].holds(FolderKey(host: devbox, folder: api)))
        #expect(groups[1].main.key == FolderKey(host: .mac, folder: web))
        #expect(SidebarProjects.label(groups[0], projectName: "Agents") { _ in "devbox" } == "Agents")
        #expect(SidebarProjects.label(groups[0], projectName: nil) { _ in "devbox" } == "api",
                "the main folder's name until the project's is read")
        #expect(SidebarProjects.sharedProjects(groups) == ["p"])
    }

    @Test func aSessionOnAnotherMachineOfTheProjectSaysWhich() {
        let model = AgentsModel()
        let here = agent(api, .finished, "here", at: 1)
        let there = agent(api, .finished, "there", at: 2, host: devbox)
        model.replaceAgents([here])
        model.replaceAgents([there], from: devbox)
        let group = SidebarProjects.Group(main: summary(api), others: [summary(api, host: devbox)])
        let fold = SidebarFolderFold(key, label: "Agents", in: model, isOpen: true, on: [],
                                      alsoIn: group.otherKeys)
        #expect(Set(fold.sessions.map(\.title)) == ["here", "there"], "both folders' sessions in the one group")
        let mark: (Agent) -> String? = { SidebarProjects.machineMark(of: $0, in: group) { _ in "devbox" } }
        #expect(fold.sessions.map(mark).compactMap { $0 } == ["devbox"])
        // Two folders on this one machine: no machine to say.
        let local = SidebarProjects.Group(main: summary(api), others: [summary(web)])
        #expect(SidebarProjects.machineMark(of: there, in: local) { _ in "devbox" } == nil)
    }

    // MARK: The project's Connectors row (#3407)

    @Test func theProjectsConnectorsAreThisMachinesFolderElseTheFirstOnline() {
        let elsewhere = MachineRef(rawValue: "cloud001")
        let mac = SidebarProjects.Group(main: summary(api), others: [summary(api, host: devbox)])
        #expect(SidebarProjects.connectorsFolder(mac) { _ in true }.host == .mac)
        let servers = SidebarProjects.Group(main: summary(api, host: devbox), others: [summary(api, host: elsewhere)])
        #expect(SidebarProjects.connectorsFolder(servers) { $0 != devbox }.host == elsewhere,
                "the first folder whose machine answers")
        #expect(SidebarProjects.connectorsFolder(servers) { _ in false }.host == devbox, "none answers: the main one")
    }
}
