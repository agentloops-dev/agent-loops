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

    // A host matched these sessions by what was said (#9212), past the lines agents/said sent:
    // they list as matches. A label's or an issue's search is the client's to match.
    @Test func aHostsPlainMatchesListAsMatches() {
        let work = AgentsModel()
        let said = Agent(id: UUID(), runtimeID: "claude", cwd: URL(filePath: "/tmp/atlas"), title: "Other work",
                         state: .archived, lastActivityAt: .now)
        SessionSearch.noteFound([said], words: "label:bug zebra3", into: work)
        SessionSearch.noteFound([said], words: "#12", into: work)
        #expect(work.searchFound.isEmpty)
        #expect(!SessionLabelQuery("zebra3", said: work.saidLines, found: work.searchFound).matches(said))
        SessionSearch.noteFound([said], words: "zebra3", into: work)
        #expect(work.searchFound == [said.id])
        #expect(SessionLabelQuery("zebra3", said: work.saidLines, found: work.searchFound).matches(said))
    }
}
