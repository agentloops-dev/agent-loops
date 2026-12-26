import Foundation
import Testing
@testable import AgentsKitCore

/// The machines a person pinned on this device (#5286, #5287).
@Suite("Pinned machines")
struct MachinePinsTests {
    @Test func pinsAreKeptAndLetGo() throws {
        let box = MachineRef(rawValue: "box"), dev = MachineRef(rawValue: "dev")
        let one = try #require(MachinePins.toggled(box, in: ""))
        #expect(MachinePins.pinned(one) == [box])
        let two = try #require(MachinePins.toggled(dev, in: one))
        #expect(MachinePins.pinned(two) == [box, dev])
        #expect(MachinePins.pinned(try #require(MachinePins.toggled(box, in: two))) == [dev])
        #expect(MachinePins.pinned("").isEmpty)
        #expect(MachinePins.menuTitle(pinned: true) == "Unpin from Sidebar")
    }
}
