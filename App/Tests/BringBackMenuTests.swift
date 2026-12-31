import AgentsKitCore
import Foundation
import Testing
@testable import Agents

/// Bring Back from a Machine… (#1473, #10545): which folder it comes into, and what a pick asks for.
@MainActor
struct BringBackMenuTests {
    private let server = MachineRef(rawValue: "devbox")

    @Test("The project's folder on this Mac takes the bring-back, not one on a server")
    func targetIsOnThisMac() {
        let there = folder("app", on: server)
        let here = folder("app", on: .mac)
        let target = BringBackMenu.target([there, here]) { $0 == .mac }
        #expect(target?.key == here.key)
    }

    @Test("A project with no folder on this Mac, or one that is missing, has no target")
    func noTarget() {
        #expect(BringBackMenu.target([folder("app", on: server)]) { $0 == .mac } == nil)
        var missing = folder("app", on: .mac)
        missing.exists = false
        #expect(BringBackMenu.target([missing]) { $0 == .mac } == nil)
    }

    @Test("A pick in the machine picker asks for the Bring back sheet from that machine")
    func pickOpensTheSheet() throws {
        let requests = WindowRequests()
        let here = folder("app", on: .mac)
        requests.askBringBack(into: here, from: [server])
        let ask = try #require(requests.machinePicker)
        #expect(ask.title == "Bring back from a machine")
        #expect(requests.bringBackFromHost == nil)
        ask.onPick(server)
        #expect(requests.bringBackFromHost == BringBackFromHostRequest(folder: here.folder.folder, from: .mac, host: server))
    }

    @Test("With no server to bring back from, the model offers no target")
    func noServerNoTarget() {
        let model = AppModel(controlLink: nil, windowCopy: nil)
        #expect(model.bringBackTarget([folder("app", on: .mac)]) == nil)
    }

    private func folder(_ name: String, on host: MachineRef) -> DaemonAPI.FolderSummary {
        var summary = DaemonAPI.FolderSummary(folder: Folder(folder: URL(fileURLWithPath: "/tmp/bring-back-menu/\(name)")),
                                              name: name, exists: true, lastActivityAt: .distantPast, counts: [:])
        summary.host = host
        return summary
    }
}
