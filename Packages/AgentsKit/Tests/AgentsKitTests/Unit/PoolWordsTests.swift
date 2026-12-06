import Foundation
import Testing
@testable import AgentsKit
@testable import AgentsKitCore

/// The sentences the Pool page, the notes and the phone share (052).
@Suite("What the pool says")
struct PoolWordsTests {
    private let now = Date(timeIntervalSince1970: 1_790_000_000)

    @Test func eachStateReadsInWords() {
        var state = AllowanceState(credentialKey: "k", entryID: UUID(), since: now)
        #expect(PoolWords.state(state, now: now) == "Available")
        state.markOut(.allowanceSpent, until: now.addingTimeInterval(3600), payment: .allowance(label: nil), now: now, from: .typedFailure)
        #expect(PoolWords.state(state, now: now).hasPrefix("Out · reset "))
        state.markOut(.allowanceSpent, until: nil, payment: .allowance(label: nil), now: now, from: .words)
        #expect(PoolWords.state(state, now: now).contains("checking again in 4 hours"))
        #expect(PoolWords.state(state, now: now).contains("allowance spent"))
        #expect(PoolWords.state(state, now: now).hasPrefix("Out for under a minute "))
        state.markOut(.creditUsedUp, until: nil, payment: .prepaid(amount: nil, expires: nil), now: now, from: .ledger)
        #expect(PoolWords.state(state, now: now).hasPrefix("Credit used up · checking again in "))
        state.markAvailable(now: now)
        state.rateLimited(now: now, retryAt: now.addingTimeInterval(30))
        #expect(PoolWords.state(state, now: now).hasPrefix("Rate limited · trying again at "))
    }

    /// Out late one evening, read the next morning and two days on: the line says how long,
    /// never a bare clock time that reads as today (#7959).
    @Test func outTimesAreRelativeAcrossMidnight() {
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = TimeZone(identifier: "America/Los_Angeles")!
        let evening = calendar.date(from: DateComponents(year: 2026, month: 12, day: 3, hour: 23, minute: 30))!
        var state = AllowanceState(credentialKey: "k", entryID: UUID(), since: evening)
        state.markOut(.allowanceSpent, until: nil, payment: .allowance(label: nil), now: evening, from: .words)
        // Read at 01:00: the check is due at 03:30, four hours after it went out.
        let morning = calendar.date(from: DateComponents(year: 2026, month: 12, day: 4, hour: 1, minute: 0))!
        #expect(PoolWords.state(state, now: morning) == "Out for 1 hour · checking again in 2 hours · allowance spent")
        let later = calendar.date(byAdding: .day, value: 2, to: morning)!
        #expect(PoolWords.state(state, now: later) == "Out for 2 days · check was due 1 day ago · allowance spent")

        let model = AllowanceState(credentialKey: "k", entryID: UUID(), since: evening, modelsOut: [
            .init(model: "ling", name: nil, since: evening, retryAfter: evening.addingTimeInterval(4 * 3600)),
        ])
        #expect(PoolWords.modelsOut(model, now: morning) == "Model ling out for 1 hour · checking again in 2 hours")
    }

    @Test func spansSayTheLargestWholeUnit() {
        #expect(PoolWords.span(30) == "under a minute")
        #expect(PoolWords.span(60) == "1 minute")
        #expect(PoolWords.span(125 * 60) == "2 hours")
        #expect(PoolWords.span(86400) == "1 day")
        #expect(PoolWords.span(-5) == "under a minute")
    }

    @Test func eachPaymentHasItsCapsule() {
        #expect(PoolWords.payment(.allowance(label: "ChatGPT plan")) == "Allowance · ChatGPT plan")
        #expect(PoolWords.payment(.freeTier(reset: .dailyAt(hour: 0, timeZone: "America/Los_Angeles"))) == "Free tier · resets daily")
        #expect(PoolWords.payment(.prepaid(amount: Cost(amount: 10, currency: "USD"), expires: nil),
                                  spent: .known(Cost(amount: Decimal(string: "3.2")!, currency: "USD")))
                .hasPrefix("Prepaid credit · ≈ "))
        #expect(PoolWords.payment(.freeCredit(amount: nil, expires: nil), spent: .unknown) == "Free credit · spending not known")
    }

    @Test func theNotesNameTheRuntime() {
        #expect(PoolWords.ranOut("claude", returnsAt: nil, now: now) == "Claude’s allowance ran out.")
        #expect(PoolWords.ranOut("codex", returnsAt: now.addingTimeInterval(60), now: now).hasPrefix("Codex’s allowance ran out. Its provider says it resets at "))
        // The app's own retry is never passed off as a return time.
        var retrying = AllowanceState(credentialKey: "codex:sign-in", entryID: UUID(), since: now)
        retrying.markOut(.allowanceSpent, until: nil, payment: .allowance(label: nil), now: now, from: .typedFailure)
        #expect(PoolWords.ranOut("codex", state: retrying, now: now).hasPrefix("Codex’s allowance ran out. It is tried again after "))
        var told = AllowanceState(credentialKey: "codex:sign-in", entryID: UUID(), since: now)
        told.markOut(.allowanceSpent, until: now.addingTimeInterval(60), payment: .allowance(label: nil), now: now, from: .typedFailure)
        #expect(PoolWords.ranOut("codex", state: told, now: now).hasPrefix("Codex’s allowance ran out. Its provider says it resets at "))
        #expect(PoolWords.creditGone("cursor") == "Cursor’s credit is used up.")
    }
}
