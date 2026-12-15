import Foundation
import Testing
@testable import AgentsKitCore

/// One `projects/list` read for many project windows (#8886).
@MainActor
@Suite("Project names, one read for many windows")
struct ProjectNamesTests {
    private final class Clock {
        var now = Date(timeIntervalSince1970: 2_000_000)
    }

    private struct Refused: Error {}

    private let list = DaemonAPI.ProjectList(projects: [.init(id: "a", name: "Alpha"), .init(id: "b", name: "Beta")])

    @Test func windowsThatOpenAtOnceJoinOneRead() async {
        let names = ProjectNames()
        var calls = 0
        let gate = AsyncStream<Void>.makeStream()
        let list = list
        let read: @MainActor () async throws -> DaemonAPI.ProjectList = {
            calls += 1
            for await _ in gate.stream { break }
            return list
        }
        await withTaskGroup(of: Void.self) { group in
            for id in ["a", "b", "a", "b", "a", "b"] {
                group.addTask { await names.load([id], read: read) }
            }
            // Let every window ask before the one read answers.
            for _ in 0..<20 { await Task.yield() }
            gate.continuation.yield()
            gate.continuation.finish()
        }
        #expect(calls == 1)
        #expect(names.reads == 1)
        #expect(names.name(of: "b") == "Beta")
    }

    @Test func aReadThatWorkedAnswersForSomeSeconds() async {
        let clock = Clock()
        let names = ProjectNames(now: { clock.now })
        var calls = 0
        let list = list
        let read: @MainActor () async throws -> DaemonAPI.ProjectList = { calls += 1; return list }
        await names.load(["a"], read: read)
        await names.load(["a", "b"], read: read)
        #expect(calls == 1)
        // Try Again reads.
        await names.load(["a"], force: true, read: read)
        #expect(calls == 2)
        clock.now += ProjectNames.fresh + 1
        await names.load(["a"], read: read)
        #expect(calls == 3)
    }

    @Test func projectsTheListDidNotHaveAreReadForOnceWhenItIsNoLongerFresh() async {
        let clock = Clock()
        var slept: [TimeInterval] = []
        let names = ProjectNames(now: { clock.now }, sleep: { slept.append($0); clock.now += $0 })
        var calls = 0
        let list = list
        var grown = list
        grown.projects.append(.init(id: "c", name: "Gamma"))
        // "c" is made after the first read.
        let read: @MainActor () async throws -> DaemonAPI.ProjectList = { [grown] in
            calls += 1
            return calls == 1 ? list : grown
        }
        await names.load(["a"], read: read)
        clock.now += 2
        // Six windows of projects the list did not have, one after another: no read now.
        for id in ["c", "d", "e", "f", "g", "h"] { await names.load([id], read: read) }
        #expect(calls == 1)
        for _ in 0..<20 { await Task.yield() }
        // One read, when the first list is no longer fresh.
        #expect(slept == [ProjectNames.fresh - 2])
        #expect(calls == 2)
        #expect(names.name(of: "c") == "Gamma")
    }

    @Test func aRefusedReadAfterOneThatWorkedIsNotAFailure() async {
        let clock = Clock()
        let names = ProjectNames(now: { clock.now })
        let list = list
        await names.load(["a"]) { list }
        clock.now += ProjectNames.fresh + 1
        await names.load(["a"]) { throw Refused() }
        #expect(!names.failed)
        #expect(names.name(of: "a") == "Alpha")
        clock.now += ProjectNames.trusted
        await names.load(["a"]) { throw Refused() }
        #expect(names.failed)
        #expect(names.name(of: "a") == "Alpha")
    }

    @Test func aRefusedFirstReadIsAFailure() async {
        let names = ProjectNames()
        await names.load(["a"]) { throw Refused() }
        #expect(names.failed)
        #expect(names.ids == nil)
    }

    /// Project Settings and Move… read the projects through this cache (#9179).
    @Test func itKeepsEveryProjectAndWhyTheLastReadFailed() async {
        let names = ProjectNames()
        let list = list
        // A picker with no project to name still reads the list.
        await names.load([], every: true) { list }
        #expect(names.projects.map(\.id) == ["a", "b"])
        #expect(names.project("b")?.name == "Beta")
        #expect(names.project(nil) == nil)
        #expect(names.failure == nil)

        let failing = ProjectNames()
        await failing.load([], every: true) { throw Refused() }
        #expect(failing.failed)
        #expect(failing.failure is Refused)
        #expect(failing.projects.isEmpty)
    }

    @Test func noIDsAndNotEveryReadsNothing() async {
        let names = ProjectNames()
        var calls = 0
        let list = list
        await names.load([]) { calls += 1; return list }
        #expect(calls == 0)
    }
}

