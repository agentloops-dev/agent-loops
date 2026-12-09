import Foundation
import Testing
@testable import AgentsKitCore

/// The Mac's New Session forms, parked per folder when a window goes to the back (#8888).
@Suite("Parked New Session forms")
struct ParkedFormsTests {
    let start = Date(timeIntervalSince1970: 1_000_000)

    @Test("A form parked is taken back once, with nothing dropped")
    func takeBack() {
        var parked = ParkedForms<String, Int>()
        #expect(parked.park(1, under: "a", at: start).isEmpty)
        let taken = parked.take("a", at: start.addingTimeInterval(10))
        #expect(taken.form == 1)
        #expect(taken.dropped.isEmpty)
        #expect(parked.take("a", at: start.addingTimeInterval(11)).form == nil)
    }

    @Test("A form too old is not taken: it is dropped, so its draft can be let go")
    func tooOld() {
        var parked = ParkedForms<String, Int>(keptFor: 60)
        _ = parked.park(1, under: "a", at: start)
        let taken = parked.take("a", at: start.addingTimeInterval(60))
        #expect(taken.form == nil)
        #expect(taken.dropped == [1])
        #expect(parked.isEmpty)
    }

    @Test("A second form for the same folder drops the first")
    func replaced() {
        var parked = ParkedForms<String, Int>()
        _ = parked.park(1, under: "a", at: start)
        #expect(parked.park(2, under: "a", at: start) == [1])
        #expect(parked.take("a", at: start).form == 2)
    }

    @Test("Over the limit, the oldest form is dropped")
    func limit() {
        var parked = ParkedForms<String, Int>(limit: 2)
        _ = parked.park(1, under: "a", at: start)
        _ = parked.park(2, under: "b", at: start.addingTimeInterval(1))
        #expect(parked.park(3, under: "c", at: start.addingTimeInterval(2)) == [1])
        #expect(parked.count == 2)
        #expect(parked.take("a", at: start.addingTimeInterval(3)).form == nil)
    }

    @Test("An update changes the parked form, not the time it was parked")
    func update() {
        var parked = ParkedForms<String, Int>(keptFor: 60)
        _ = parked.park(1, under: "a", at: start)
        parked.update(where: { $0 == 1 }) { $0 = 5 }
        #expect(parked.take("a", at: start.addingTimeInterval(59)).form == 5)
        _ = parked.park(1, under: "a", at: start)
        parked.update(where: { $0 == 1 }) { $0 = 6 }
        #expect(parked.take("a", at: start.addingTimeInterval(60)).dropped == [6])
    }

    @Test("Remove all gives back every form")
    func removeAll() {
        var parked = ParkedForms<String, Int>()
        _ = parked.park(1, under: "a", at: start)
        _ = parked.park(2, under: "b", at: start)
        #expect(parked.removeAll().sorted() == [1, 2])
        #expect(parked.isEmpty)
    }
}
