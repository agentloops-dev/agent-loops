import Foundation
import Testing
import AgentsKitCore

@Suite("Machine status on the page and in the sidebar")
struct MachineShownStatusTests {
    private struct Fixture: Decodable {
        struct Case: Decodable {
            let name: String
            let setup: DaemonAPI.MachineSetup?
            let kind: String
            let text: String
        }
        struct Update: Decodable {
            let source: String
            let seq: Int?
            let connected: Bool
            let state: String?
            let setup: DaemonAPI.MachineSetup?
            let text: String
        }
        let dots: [String: String]
        let powerRows: [[String]]
        let stepIDs: [String]
        let stepCases: [[String]]
        let extraCases: [Case]
        let updates: [Update]
    }

    private func fixture() throws -> Fixture {
        let root = URL(filePath: #filePath)
            .deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()
            .deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()
        let data = try Data(contentsOf: root.appending(path: "Packages/AgentsKit/Tests/AgentsKitTests/Fixtures/machine-status.json"))
        return try JSONDecoder().decode(Fixture.self, from: data)
    }

    @Test func statusMatchesTheModelCases() throws {
        let data = try fixture()
        let cases = try data.stepCases.map { row in
            let steps = try zip(data.stepIDs, row).map { id, state in
                try DaemonAPI.MachineSetupStep(id: id, state: #require(DaemonAPI.MachineSetupStep.State(rawValue: state)))
            }
            let setup = DaemonAPI.MachineSetup(steps: steps, startedAt: Date(timeIntervalSinceReferenceDate: 10))
            return Fixture.Case(name: row.prefix(3).joined(separator: ", "), setup: setup, kind: row[3], text: row[4])
        } + data.extraCases
        for item in cases {
            for power in data.powerRows {
                for connected in [false, true] {
                    let online = connected && DaemonAPI.ControlMachine.answers(power[1])
                    let status = MachineSetupWords.status(item.setup, online: online)
                    #expect(status.text == (online ? item.text : "Offline"), "\(power[0]): \(item.name)")
                    #expect(status.kind.rawValue == (online ? item.kind : "offline"))
                    #expect(String(describing: status.dot(online: .online)) == (online ? data.dots[item.kind] : "offline"))
                }
            }
        }
    }

    @Test func lateListsAndNotesDoNotRestoreAnOlderStatus() throws {
        var notes = HostRowNotes()
        var rows: [DaemonAPI.ControlMachine] = []
        let host = MachineRef(rawValue: "box")
        var live = false
        for update in try fixture().updates {
            switch update.source {
            case "list":
                let state = try #require(update.state)
                var row = DaemonAPI.ControlMachine(id: host, name: "Box", platform: "linux", version: "1",
                                                   state: state, reach: "direct", machineID: nil)
                row.seq = update.seq
                row.seqFrom = "run"
                row.setup = update.setup
                rows = notes.merge(listed: [row], current: rows, asked: notes.generation)
                live = update.connected
            case "note":
                let seq = try #require(update.seq)
                let state = try #require(update.state)
                let note = HostChange.Note(host: host, state: state, clearsWorkspace: true,
                                           seq: HostSeq(count: seq, from: "run"), setup: update.setup)
                if notes.heard(note), let row = rows.first {
                    rows[0] = HostChange.apply(note, to: row)
                }
            default: if !update.connected { live = false }
            }
            let row = try #require(rows.first)
            let status = MachineSetupWords.status(row.setup, online: live && row.answers)
            #expect(status.text == update.text)
        }
    }
}
