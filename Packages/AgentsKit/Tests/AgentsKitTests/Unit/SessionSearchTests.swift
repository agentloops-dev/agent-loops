import Foundation
import Testing
@testable import AgentsKitCore

/// Records which hosts a search asked, and holds one host's answer until it is let go.
@MainActor
private final class Asked {
    var hosts: [MachineRef] = []
    var answered: [MachineRef] = []
    var queries: [MachineRef: String] = [:]
    let gate: AsyncStream<Void>
    let release: AsyncStream<Void>.Continuation

    init() {
        (gate, release) = AsyncStream.makeStream(of: Void.self)
    }
}

@MainActor
@Suite("Session search on every host (#5572)")
struct SessionSearchTests {
    private let slow = MachineRef(rawValue: "slow")
    private let fast = MachineRef(rawValue: "fast")

    // The fast host answers only after the slow one is asked, so the order of the two
    // child tasks does not matter (#5861). A search that asks one host at a time never
    // gets there, and the time limit fails it.
    @Test(.timeLimit(.minutes(1))) func asksEveryHostAtOnceAndKeepsEachAnswerAsItComes() async {
        let asked = Asked()
        let slow = slow
        let search = Task { @MainActor in
            await SessionSearch.askEveryHost([slow, fast], words: "parser", into: AgentsModel(),
                                             has: { _, _ in true }, client: { _ in nil },
                                             page: { host in
                asked.hosts.append(host)
                if host == slow { for await _ in asked.gate { break } }
                while !asked.hosts.contains(slow) { await Task.yield() }
                asked.answered.append(host)
            })
        }
        // The fast host answers while the slow one still holds its page.
        while asked.answered.isEmpty { await Task.yield() }
        #expect(Set(asked.hosts) == [slow, fast])
        #expect(asked.answered == [fast])
        asked.release.yield()
        await search.value
        #expect(asked.answered == [fast, slow])
    }

    @Test func asksEveryHostWithMoreForItsNextPage() async {
        let asked = Asked()
        let next: [MachineRef: DaemonAPI.ListRequest] = [
            slow: .init(archivedCommands: false, limit: 10, lean: true, query: "a"),
            fast: .init(archivedCommands: false, limit: 10, lean: true, query: "b"),
        ]
        await SessionSearch.askMore(next) { request, host in
            asked.hosts.append(host)
            asked.queries[host] = request.query
        }
        #expect(Set(asked.hosts) == [slow, fast])
        #expect(asked.queries == [slow: "a", fast: "b"])
    }

    /// #9213: each window searches on its own. A search in window B leaves window A's
    /// matches, its said lines and its More matches…; the finds go when no window searches
    /// for their words, and only the archived sessions no other search lists are let go.
    @Test func aSearchInOneWindowLeavesAnothersMatches() {
        let work = AgentsModel()
        var searches = SessionSearchWindows()
        let windowA = UUID(), windowB = UUID()
        let found = UUID(), shared = UUID(), other = UUID()
        let more = DaemonAPI.ListRequest(archivedCommands: false, limit: 10, lean: true, query: "parser")

        let none = searches.begin(windowA, words: "parser", in: work)
        #expect(none.isEmpty)
        work.noteSaid([.init(agentID: found, line: "the parser fails")], for: "parser")
        let taken = searches.took([found, shared], fresh: [found, shared], next: more, on: fast,
                                  for: windowA, words: "parser")
        #expect(taken)

        let noneB = searches.begin(windowB, words: "lexer", in: work)
        #expect(noneB.isEmpty)
        work.noteSaid([.init(agentID: other, line: "the lexer")], for: "lexer")
        searches.took([other, shared], fresh: [other], next: nil, on: fast, for: windowB, words: "lexer")

        #expect(work.finds(for: "parser").saidLines == [found: "the parser fails"])
        #expect(work.finds(for: "lexer").saidLines == [other: "the lexer"])
        #expect(searches.hasMore(windowA) && !searches.hasMore(windowB))
        // A page for words the window no longer searches for is not taken.
        let stale = searches.took([found], fresh: [], next: nil, on: slow, for: windowB, words: "parser")
        #expect(!stale)
        // An answer for words no search holds is dropped.
        work.noteSaid([.init(agentID: found, line: "late")], for: "gone")
        #expect(work.searchFinds["gone"] == nil)

        // Window A's next search lets go of what it brought, but not what B lists too.
        let letGo = searches.begin(windowA, words: "", in: work)
        #expect(letGo == [found])
        #expect(work.searchFinds["parser"] == nil)
        #expect(work.finds(for: "lexer").saidLines == [other: "the lexer"])

        // Two windows on the same words share them until the last one ends.
        _ = searches.begin(windowA, words: "lexer", in: work)
        let endedB = searches.end(windowB, in: work)
        #expect(endedB == [other])
        #expect(work.finds(for: "lexer").saidLines == [other: "the lexer"])
        _ = searches.end(windowA, in: work)
        #expect(work.searchFinds.isEmpty)
    }

    // A host matched these sessions by what was said (#9212), past the lines agents/said sent:
    // they list as matches. A label's or an issue's search is the client's to match.
    @Test func aHostsPlainMatchesListAsMatches() {
        let work = AgentsModel()
        var searches = SessionSearchWindows()
        let said = Agent(id: UUID(), runtimeID: "claude", cwd: URL(filePath: "/tmp/atlas"), title: "Other work",
                         state: .archived, lastActivityAt: .now)
        _ = searches.begin(UUID(), words: "zebra3", in: work)
        SessionSearch.noteFound([said], words: "label:bug zebra3", into: work)
        SessionSearch.noteFound([said], words: "#12", into: work)
        #expect(work.finds(for: "zebra3").found.isEmpty)
        #expect(work.searchMatcher(for: "zebra3")?.matches(said) == false)
        SessionSearch.noteFound([said], words: "zebra3", into: work)
        #expect(work.finds(for: "zebra3").found == [said.id])
        #expect(work.searchMatcher(for: "zebra3")?.matches(said) == true)
        // Words no search holds note nothing.
        SessionSearch.noteFound([said], words: "gone", into: work)
        #expect(work.searchFinds["gone"] == nil)
    }
}
