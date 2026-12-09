import Foundation
import Observation
import Testing
@testable import AgentsKitCore

/// A window that is not in front takes its sessions' changes at most once a second (#8946).
@MainActor
@Suite("A back window's pace")
struct SessionPaceTests {
    private let api = URL(filePath: "/tmp/work/api")

    private func working(_ line: String) -> Agent {
        Agent(runtimeID: "claude", cwd: api, title: line, state: .running)
    }

    /// Counts how often a row reading `id` through `pace` would be drawn again.
    @MainActor
    private final class Draws {
        var count = 0
        func watch(_ pace: SessionPace, _ id: UUID) {
            withObservationTracking { _ = pace.agent(id) } onChange: { [self] in
                Task { @MainActor in
                    self.count += 1
                    self.watch(pace, id)
                }
            }
        }
    }

    /// Lets the waiting take of a burst go when the test says.
    private actor Gate {
        private var waiters: [CheckedContinuation<Void, Never>] = []
        private(set) var asked = 0
        func wait() async {
            asked += 1
            await withCheckedContinuation { waiters.append($0) }
        }
        func open() { waiters.forEach { $0.resume() }; waiters = [] }
    }

    private func settle() async {
        for _ in 0..<20 { await Task.yield() }
    }

    @Test func aBackWindowsRowTakesABurstOfChangesOnce() async {
        let model = AgentsModel()
        var agent = working("line 0")
        model.upsert(agent)
        let gate = Gate()
        let pace = SessionPace(isLive: false, sleep: { _ in await gate.wait() }) { model.agent($0) }
        #expect(pace.agent(agent.id)?.title == "line 0")
        let draws = Draws()
        draws.watch(pace, agent.id)

        for line in 1...30 {
            agent.title = "line \(line)"
            model.upsert(agent)
            await Task.yield()
        }
        await settle()
        // The burst waits: the row still shows the line it had, and was not drawn.
        #expect(draws.count == 0)
        #expect(pace.agent(agent.id)?.title == "line 0")
        #expect(await gate.asked == 1)

        await gate.open()
        await settle()
        #expect(draws.count == 1)
        #expect(pace.agent(agent.id)?.title == "line 30")
    }

    /// Brought to the front, the window's rows read the model; sent back, its copies are
    /// as the sessions are now, so a row never goes back to an older line.
    @Test func behindAgainItsCopiesAreCurrent() async {
        let model = AgentsModel()
        var agent = working("line 0")
        model.upsert(agent)
        let pace = SessionPace(isLive: false, sleep: { _ in }) { model.agent($0) }
        _ = pace.agent(agent.id)
        pace.isLive = true
        agent.title = "line 1"
        model.upsert(agent)
        await settle()
        pace.isLive = false
        #expect(pace.agent(agent.id)?.title == "line 1")
    }

    /// A session that leaves the model leaves the pace's copies.
    @Test func aGoneSessionsCopyGoes() async {
        let model = AgentsModel()
        let agent = working("line 0")
        model.upsert(agent)
        let pace = SessionPace(isLive: false, sleep: { _ in }) { model.agent($0) }
        _ = pace.agent(agent.id)
        #expect(pace.held == 1)
        model.forget([agent.id])
        await settle()
        #expect(pace.held == 0)
    }
}

/// A value worked out once for each change, for every window (#8946).
@MainActor
@Suite("A derived value")
struct DerivedTests {
    @MainActor private final class Draws { var count = 0 }

    @Test func itChangesOnlyWhenTheAnswerChanges() async {
        let model = AgentsModel()
        var agent = Agent(runtimeID: "claude", cwd: URL(filePath: "/tmp/work/api"), title: "line 0", state: .running)
        model.upsert(agent)
        let running = Derived { model.agents.contains { $0.state == .running } }
        let told = Draws()
        withObservationTracking { _ = running.value } onChange: { Task { @MainActor in told.count += 1 } }
        for line in 1...10 {
            agent.title = "line \(line)"
            model.upsert(agent)
            for _ in 0..<5 { await Task.yield() }
        }
        #expect(told.count == 0)
        #expect(running.value)
        agent.state = .finished
        model.upsert(agent)
        for _ in 0..<5 { await Task.yield() }
        #expect(!running.value)
        #expect(told.count == 1)
    }
}
