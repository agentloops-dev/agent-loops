import Foundation
import Testing
@testable import AgentsKitCore

/// The Mac's Machines page (#5567), as the web page's tests check its `machineList.ts` (#5285): the
/// query of a page, the chips, the selected machines' actions and Delete's question.
@Suite("Machine list choice")
struct MachineListChoiceTests {
    private func made(_ id: String, _ state: String, canStart: Bool = true, canStop: Bool = true,
                      version: String = "0.18.1") -> DaemonAPI.ControlMachine {
        var row = DaemonAPI.ControlMachine(id: MachineRef(rawValue: id), name: id, platform: "darwin", version: version,
                                           state: state, reach: "direct", machineID: nil)
        row.workspace = DaemonAPI.MachineWorkspace(provider: ProviderID(rawValue: "do"), providerName: "DigitalOcean",
                                                   workspace: id, workspaceName: id, workspaceState: state,
                                                   canStart: canStart, canStop: canStop)
        return row
    }

    @Test func aPageAsksOnlyForWhatIsChosenThenTheCursor() {
        #expect(MachineListChoice().query() == DaemonAPI.MachineListQuery(sort: .lastSeen, limit: 50))
        let choice = MachineListChoice(search: " box ").toggled(.state, "online").toggled(.labels, "gpu")
        #expect(choice.query(cursor: "c1") == DaemonAPI.MachineListQuery(query: "box", state: "online", labels: ["gpu"],
                                                                          sort: .lastSeen, limit: 50, cursor: "c1"))
    }

    @Test func theQueryIsWrittenAsTheWireSaysIt() throws {
        let json = try JSONValue.encoding(MachineListChoice(sort: .lastSeen).query())
        #expect(json == .object(["sort": .string("lastSeen"), "limit": .int(50)]))
    }

    @Test func aChipTogglesAnotherValueReplacesItLabelsAddUp() {
        var choice = MachineListChoice().toggled(.state, "online")
        #expect(choice.state == "online")
        choice = choice.toggled(.state, "stopped")
        #expect(choice.state == "stopped")
        #expect(choice.toggled(.state, "stopped").state == nil)
        choice = MachineListChoice().toggled(.labels, "a").toggled(.labels, "b")
        #expect(choice.labels == ["a", "b"])
        #expect(choice.toggled(.labels, "a").labels == ["b"])
        #expect(!MachineListChoice().narrowed)
        #expect(choice.narrowed)
        #expect(MachineListChoice(search: "x", state: "online", sort: .version).cleared == MachineListChoice(sort: .version))
    }

    @Test func chipsComeFromTheCountsBiggestFirstAndKeepAChosenValueAtZero() throws {
        let counts = DaemonAPI.MachineCounts(state: ["online": 3, "stopped": 7], labels: ["gpu": 2], os: ["darwin": 1])
        let chips = MachineListChoice(state: "failed").chips(counts)
        #expect(chips.map { "\($0.filter.rawValue):\($0.value):\($0.count):\($0.on)" }
            == ["state:stopped:7:false", "state:online:3:false", "state:failed:0:true", "os:darwin:1:false", "labels:gpu:2:false"])
        #expect(try #require(chips.first).words == "stopped 7")
        #expect(try #require(chips.last).words == "# gpu 2")
        #expect(MachineListChoice().chips(nil).isEmpty)
    }

    @Test func machineFactsUseWireValuesAndDisplayNames() throws {
        let choice = MachineListChoice(os: "darwin", arch: "arm64", sort: .provider)
        #expect(try JSONValue.encoding(choice.query()) == .object([
            "os": .string("darwin"), "arch": .string("arm64"), "sort": .string("provider"), "limit": .int(50),
        ]))
        let counts = DaemonAPI.MachineCounts(os: ["darwin": 1], arch: ["unknown": 1])
        #expect(choice.chips(counts).first { $0.filter == .os }?.words == "macOS 1")
        #expect(choice.chips(counts).first { $0.filter == .arch }?.words == "Unknown 1")
    }

    /// #10462: the machine seen last on top; one with no time after them, by name, then id.
    @Test func machinesAreNewestFirstThenByNameThenID() {
        func seen(_ id: String, _ name: String, _ at: Double?) -> DaemonAPI.ControlMachine {
            var row = made(id, "online")
            row.name = name
            row.lastSeen = at.map { Date(timeIntervalSince1970: $0) }
            return row
        }
        let all = [seen("m1", "Zed", nil), seen("m2", "box10", 100), seen("m3", "box2", 100), seen("m4", "old", 50),
                   seen("m5", "new", 200), seen("m6", "Abe", nil), seen("m0", "box2", 100)]
        #expect(MachineListChoice.newestFirst(all).map(\.id.rawValue) == ["m5", "m0", "m3", "m2", "m4", "m6", "m1"])
        #expect(MachineListChoice().filtered(all).map(\.id.rawValue) == ["m5", "m0", "m3", "m2", "m4", "m6", "m1"])
    }

    /// #10619: the main window's Machines lists every machine, newest first, whatever the project
    /// filter (it takes none): one with no folder in the filtered project, or none at all, and one
    /// that only runs the control plane, which offers no start, stop, delete or remove.
    @Test func machinesPageListsEveryMachine() throws {
        func seen(_ id: String, _ at: Double, roles: [String]? = nil) -> DaemonAPI.ControlMachine {
            var row = made(id, "online")
            row.lastSeen = Date(timeIntervalSince1970: at)
            row.roles = roles
            return row
        }
        let all = [seen("in-project", 100), seen("no-folder", 300), seen("other-project", 200),
                   seen("control", 400, roles: ["control"]), seen("both", 50, roles: ["agents", "control"])]
        #expect(MachineListChoice.machinesPage(all).map(\.id.rawValue)
            == ["control", "no-folder", "other-project", "in-project", "both"])
        #expect(ControlPlaneMachine.listed(all).map(\.id.rawValue) == ["in-project", "no-folder", "other-project", "both"])
        let control = try #require(all.first { $0.id.rawValue == "control" })
        let both = try #require(all.first { $0.id.rawValue == "both" })
        #expect(MachineRowActions.of(control, isThisMac: false) == MachineRowActions())
        #expect(MachineRowActions.of(both, isThisMac: false).delete)
    }

    @Test func aControlPlaneWithNoPagesIsFilteredSortedAndCountedHere() {
        let all = [made("b", "online"), made("a", "stopped"), made("c", "online", version: "0.17.0")]
        #expect(MachineListChoice().filtered(all).map(\.name) == ["a", "b", "c"])
        #expect(MachineListChoice(state: "online", sort: .version).filtered(all).map(\.name) == ["c", "b"])
        #expect(MachineListChoice(search: "B").filtered(all).map(\.name) == ["b"])
        #expect(MachineListChoice.counts(of: all).state == ["online": 2, "stopped": 1])
        #expect(MachineListChoice.counts(of: all).provider == ["DigitalOcean": 3])
    }

    @Test func theFootSaysHowManyAreShown() {
        #expect(MachineListChoice.countWords(shown: 50, total: 120) == "50 of 120 machines")
        #expect(MachineListChoice.countWords(shown: 1, total: 1) == "1 machine")
        #expect(MachineListChoice.showMoreWords(shown: 50, total: 120) == "Show More (50 of 120)")
        #expect(MachineListChoice.stateWords(made("a", "needsUpdate")) == "Needs an update")
        #expect(MachineListChoice.stateWords(made("a", "online")) == "Online")
    }

    @Test func aStateChangePatchesOnlyItsRowAndKeepsEveryPage() throws {
        let rows = (0..<120).map { made("m\($0)", "online") }
        var now = made("m100", "stopped")
        now.workspace?.phase = "backing up"
        let patched = try #require(MachineListChoice.patched(rows, from: [now.id: now, MachineRef(rawValue: "gone"): made("gone", "stopped")]))
        #expect(patched.count == 120)
        #expect(patched[100].state == "stopped")
        #expect(patched[100].workspace?.phase == "backing up")
        #expect(patched[99] == rows[99])
        #expect(MachineListChoice.patched(rows, from: [rows[3].id: rows[3]]) == nil)
    }
}
