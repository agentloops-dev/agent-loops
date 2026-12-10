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

    private func row(_ state: String, seq: Int, from: String = "run") -> DaemonAPI.ControlMachine {
        var row = row(state)
        row.seq = seq
        row.seqFrom = from
        return row
    }

    /// The trace `MachineRowsNotes` finds (#9035): the list served with version 2 comes before
    /// note 1, and note 1 must not put version 1 back. `MachineRowsVersion` checks the rule.
    @Test func aNoteOlderThanTheListedRowChangesNothing() throws {
        var notes = HostRowNotes()
        var shown = notes.merge(listed: [row("online", seq: 2)], current: [row("starting", seq: 0)], asked: 0)
        #expect(shown.map(\.state) == ["online"])
        let one = HostSeq(count: 1, from: "run")
        let olderTaken = notes.heard(host: box, state: "starting", seq: one)
        #expect(!olderTaken)
        let newerTaken = notes.heard(host: box, state: "online", seq: HostSeq(count: 2, from: "run"))
        #expect(newerTaken)
        // An older list after the newer note keeps the note's row.
        shown = notes.merge(listed: [row("starting", seq: 1)], current: shown, asked: 0)
        #expect(shown.map(\.state) == ["online"])
    }

    /// With counts, a list asked before a note it is newer than still replaces the row: the
    /// generation rule alone would keep the older note's state.
    @Test func aNewerListReplacesAnOlderNoteHeardAfterTheAsk() {
        var notes = HostRowNotes()
        let asked = notes.generation
        notes.heard(host: box, state: "starting", seq: HostSeq(count: 1, from: "run"))
        let shown = notes.merge(listed: [row("online", seq: 2)], current: [row("starting", seq: 1)], asked: asked)
        #expect(shown.map(\.state) == ["online"])
    }

    @Test func aCountFromAnotherRunIsTaken() {
        var notes = HostRowNotes()
        _ = notes.merge(listed: [row("online", seq: 9, from: "old")], current: [], asked: 0)
        let newRunTaken = notes.heard(host: box, state: "starting", seq: HostSeq(count: 1, from: "new"))
        #expect(newRunTaken)
        // Counts of two runs are not compared: the last word is taken, as before #9035.
        let oldRunTaken = notes.heard(host: box, state: "online", seq: HostSeq(count: 9, from: "old"))
        #expect(oldRunTaken)
    }

    @Test func aStartOlderThanTheRowDoesNotReplaceIt() {
        var notes = HostRowNotes()
        notes.heard(host: box, state: "online", seq: HostSeq(count: 3, from: "run"))
        let olderStart = notes.startReplaces(row("starting", seq: 2), asked: notes.generation)
        #expect(!olderStart)
        let sameStart = notes.startReplaces(row("online", seq: 3), asked: 0)
        #expect(sameStart)
    }

    @Test func aNoteReadsItsCount() throws {
        let params = try JSONValue.parse(Data(#"{"host":"box","state":"online","seq":4,"seqFrom":"run"}"#.utf8))
        #expect(HostChange.read(params)?.seq == HostSeq(count: 4, from: "run"))
        let older = try JSONValue.parse(Data(#"{"host":"box","state":"online"}"#.utf8))
        #expect(HostChange.read(older)?.seq == nil)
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
