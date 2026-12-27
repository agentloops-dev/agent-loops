import Foundation
import Testing
@testable import AgentsKitCore

/// Status (#8774): a project's window shows only its folders' events.
struct StatusSectionTests {
    @Test func aProjectsConnectorsInWords() {
        #expect(StatusSection.connectorWords(nil) == "No connectors yet")
        #expect(StatusSection.projectPages == ["Connectors", "Events"])
    }

    @Test func aProjectsEventsAreItsFoldersOnly() {
        let shop = URL(fileURLWithPath: "/tmp/shop")
        let ops = URL(fileURLWithPath: "/tmp/ops")
        let at = Date(timeIntervalSince1970: 0)
        let inShop = Event(position: 1, name: "agent.ended", at: at, scope: .folder(folder: shop), sentence: "")
        let inOps = Event(position: 2, name: "agent.ended", at: at, scope: .folder(folder: ops), sentence: "")
        let onMac = Event(position: 3, name: "mac.wake", at: at, scope: .mac, sentence: "")
        let filter = EventFilter(folders: [URL(fileURLWithPath: "/tmp/shop/")])
        #expect(filter.matches(inShop))
        #expect(!filter.matches(inOps))
        #expect(!filter.matches(onMac))
        #expect(EventFilter().matches(onMac))
    }
}
