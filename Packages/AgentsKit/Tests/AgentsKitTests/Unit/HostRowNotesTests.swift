import Foundation
import Testing
@testable import AgentsKitCore

/// A list or a start asked before the latest host note does not put an older row back (#8205).
@Suite("Host notes")
struct HostRowNotesTests {
    private let box = MachineRef(rawValue: "box")

    private func row(_ state: String, name: String = "devbox") -> DaemonAPI.ControlMachine {
        var row = DaemonAPI.ControlMachine(id: box, name: name, platform: "linux", version: "1",
                                           state: state, reach: "direct", machineID: nil)
        row.workspace = DaemonAPI.MachineWorkspace(provider: ProviderID(rawValue: "coder"), providerName: "Coder",
                                                   workspace: "w", workspaceName: "dev", workspaceState: "stopped",
                                                   phase: state == "starting" ? "provider" : nil, canStart: true)
        return row
    }

    @Test func aListAskedBeforeTheNoteKeepsTheNewerState() throws {
        var notes = HostRowNotes()
        var current = row("online")
        current.workspace = nil
        notes.heard(host: box, state: "online")
        let merged = notes.merge(listed: [row("starting", name: "renamed")], current: [current], asked: 0)
        let kept = try #require(merged.first)
        #expect(merged.count == 1)
        #expect(kept.state == "online")
        #expect(kept.name == "renamed")
        #expect(kept.workspace == nil)
    }

    @Test func aListAskedAfterTheNoteSuppliesTheRow() {
        var notes = HostRowNotes()
        notes.heard(host: box, state: "starting")
        let merged = notes.merge(listed: [row("online")], current: [row("starting")], asked: notes.generation)
        #expect(merged.map(\.state) == ["online"])
    }

    @Test func aRemovedHostIsLeftOutAndOneTheListOmitsStays() {
        var notes = HostRowNotes()
        notes.heard(host: box, state: "removed")
        let other = DaemonAPI.ControlMachine(id: MachineRef(rawValue: "other"), name: "other", platform: "linux",
                                             version: "1", state: "online", reach: "direct", machineID: nil)
        notes.heard(host: other.id, state: "online")
        let merged = notes.merge(listed: [row("starting")], current: [row("online"), other], asked: 0)
        #expect(merged.map(\.id) == [other.id])
    }

    @Test func aHostTheNoteNamesThatTheWindowHasNotGotStaysAsListed() {
        var notes = HostRowNotes()
        notes.heard(host: box, state: "online")
        let merged = notes.merge(listed: [row("starting")], current: [], asked: 0)
        #expect(merged.map(\.state) == ["starting"])
    }

    @Test func aStartAskedBeforeTheNoteDoesNotReplaceTheRow() {
        var notes = HostRowNotes()
        #expect(notes.startReplaces(box, asked: 0))
        notes.heard(host: box, state: "online")
        #expect(!notes.startReplaces(box, asked: 0))
        #expect(notes.startReplaces(box, asked: notes.generation))
    }

    @Test func aNoteWithNoWorkspaceClearsIt() throws {
        let params = try JSONValue.parse(Data(#"{"host":"box","state":"online"}"#.utf8))
        let note = try #require(HostChange.read(params))
        #expect(note.clearsWorkspace)
        let applied = HostChange.apply(note, to: row("starting"))
        #expect(applied.state == "online")
        #expect(applied.workspace == nil)
    }

    @Test func aNoteCarriesItsWorkspace() throws {
        let text = #"{"host":"box","state":"starting","workspace":{"provider":"coder","providerName":"Coder","workspace":"w","workspaceName":"dev","workspaceState":"stopped","phase":"connecting","canStart":true,"canStop":false,"startWhenUsed":true,"current":true}}"#
        let note = try #require(HostChange.read(try JSONValue.parse(Data(text.utf8))))
        #expect(!note.clearsWorkspace)
        #expect(note.workspace?.phase == "connecting")
        #expect(HostChange.read(try JSONValue.parse(Data(#"{"host":"box"}"#.utf8))) == nil)
    }
}
