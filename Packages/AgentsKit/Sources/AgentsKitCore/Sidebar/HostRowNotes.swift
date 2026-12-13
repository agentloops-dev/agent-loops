import Foundation

/// The control plane's count of host notes when it said a row (#9035), and the run that
/// counted it. Only a count from the same run is compared: one from another run (a restart,
/// another copy) is taken as newer.
public struct HostSeq: Equatable, Sendable {
    public var count: Int
    public var from: String

    public init(count: Int, from: String) {
        self.count = count
        self.from = from
    }

    /// The row's count, nil from a control plane older than #9035.
    public init?(_ row: DaemonAPI.ControlMachine) {
        guard let count = row.seq, let from = row.seqFrom else { return nil }
        self.init(count: count, from: from)
    }

    /// Whether this was said before `kept`, so it must not replace it.
    public func isOlder(than kept: HostSeq?) -> Bool {
        guard let kept, kept.from == from else { return false }
        return count < kept.count
    }
}

/// One `control/hostChanged`, as far as a row shows it at once (#8205).
public enum HostChange {
    /// The host, the state word, and whether the note carried a workspace.
    public struct Note: Equatable, Sendable {
        public var host: MachineRef
        public var state: String
        public var workspace: DaemonAPI.MachineWorkspace?
        /// The note named no workspace, so the row's workspace goes, as the web page does.
        public var clearsWorkspace: Bool
        /// Its count (#9035); nil from an older control plane.
        public var seq: HostSeq?
        public var setup: DaemonAPI.MachineSetup?

        public init(host: MachineRef, state: String, workspace: DaemonAPI.MachineWorkspace? = nil, clearsWorkspace: Bool,
                    seq: HostSeq? = nil, setup: DaemonAPI.MachineSetup? = nil) {
            self.host = host
            self.state = state
            self.workspace = workspace
            self.clearsWorkspace = clearsWorkspace
            self.seq = seq
            self.setup = setup
        }
    }

    /// Nil when the note names no host or no state.
    public static func read(_ params: JSONValue?) -> Note? {
        guard let host = params?["host"]?.stringValue, let state = params?["state"]?.stringValue else { return nil }
        let carried = params?["workspace"] != nil
        let workspace = try? params?["workspace"]?.decode(DaemonAPI.MachineWorkspace.self)
        var seq: HostSeq?
        if let count = params?["seq"]?.intValue, let from = params?["seqFrom"]?.stringValue {
            seq = HostSeq(count: count, from: from)
        }
        let setup = try? params?["setup"]?.decode(DaemonAPI.MachineSetup.self)
        return Note(host: MachineRef(rawValue: host), state: state, workspace: workspace, clearsWorkspace: !carried,
                    seq: seq, setup: setup)
    }

    /// `note` laid over `row`: the state, and the workspace when the note carried one.
    public static func apply(_ note: Note, to row: DaemonAPI.ControlMachine) -> DaemonAPI.ControlMachine {
        var next = row
        next.state = note.state
        if note.clearsWorkspace { next.workspace = nil }
        else if let workspace = note.workspace { next.workspace = workspace }
        if let setup = note.setup { next.setup = setup }
        return next
    }
}

/// The host notes a window has heard, so a list or a start asked before the latest one
/// does not put an older row back (#8205). A machine that came up can otherwise stay
/// "Starting" until the window is opened again.
///
/// A row or note with a count (`HostSeq`, #9035) is kept only when it is not older than the
/// newest the window has for that host, as `tla/MachineRows.tla` (config `MachineRowsVersion`)
/// checks: a list answer can come before a note sent earlier, and the note then must not put
/// the older state back. Without a count (an older control plane), the generation rule of #8205.
public struct HostRowNotes: Sendable {
    public struct Mark: Equatable, Sendable {
        public var generation: Int
        public var state: String
        public var removed: Bool { state == "removed" }
    }

    public private(set) var generation = 0
    private var marks: [MachineRef: Mark] = [:]
    /// The newest count shown for each host. One entry for each host the window heard of.
    private var seqs: [MachineRef: HostSeq] = [:]

    public init() {}

    /// Counts a note, and says whether the row takes it: false when its count is older than
    /// the row's (#9035).
    @discardableResult
    public mutating func heard(host: MachineRef, state: String, seq: HostSeq? = nil) -> Bool {
        if let seq {
            guard !seq.isOlder(than: seqs[host]) else { return false }
            seqs[host] = seq
        }
        generation += 1
        marks[host] = Mark(generation: generation, state: state)
        return true
    }

    /// `heard(host:state:seq:)` for a note read with `HostChange.read`.
    @discardableResult
    public mutating func heard(_ note: HostChange.Note) -> Bool {
        heard(host: note.host, state: note.state, seq: note.seq)
    }

    /// The latest accepted state for a host, when it changed after this read began.
    public func state(of host: MachineRef, after asked: Int) -> String? {
        guard let mark = marks[host], mark.generation > asked else { return nil }
        return mark.state
    }

    /// Whether `machines/start`'s row, asked at `asked`, is still the newest word.
    /// A note heard since then already shows, and the start's snapshot is older.
    public func startReplaces(_ host: MachineRef, asked: Int) -> Bool {
        guard let mark = marks[host] else { return true }
        return mark.generation <= asked
    }

    /// `startReplaces` for the start's row: by its count when it has one (#9035), kept
    /// as the newest when it replaces.
    public mutating func startReplaces(_ row: DaemonAPI.ControlMachine, asked: Int) -> Bool {
        guard let seq = HostSeq(row) else { return startReplaces(row.id, asked: asked) }
        guard !seq.isOlder(than: seqs[row.id]) else { return false }
        seqs[row.id] = seq
        return true
    }

    /// `listed` is a list asked when the generation was `asked`. A host heard since
    /// then keeps the state and workspace it has now; the list still supplies the
    /// rest (its name, its labels). A host the note said was removed is left out.
    /// One the list omits stays only when a newer note says it is still there.
    /// A row with a count is newer unless the window shows a newer count for it (#9035).
    public mutating func merge(listed: [DaemonAPI.ControlMachine], current: [DaemonAPI.ControlMachine], asked: Int) -> [DaemonAPI.ControlMachine] {
        let kept = Dictionary(uniqueKeysWithValues: current.map { ($0.id, $0) })
        var seen = Set<MachineRef>()
        var out: [DaemonAPI.ControlMachine] = []
        for row in listed {
            seen.insert(row.id)
            let older: Bool
            if let seq = HostSeq(row) {
                older = seq.isOlder(than: seqs[row.id])
                if !older { seqs[row.id] = seq }
            } else {
                older = (marks[row.id]?.generation ?? 0) > asked
            }
            guard older else {
                out.append(row)
                continue
            }
            if marks[row.id]?.removed == true { continue }
            guard let fresh = kept[row.id] else {
                out.append(row)
                continue
            }
            var merged = row
            merged.state = fresh.state
            merged.workspace = fresh.workspace
            merged.setup = fresh.setup
            out.append(merged)
        }
        for row in current where !seen.contains(row.id) {
            if let mark = marks[row.id], mark.generation > asked, !mark.removed { out.append(row) }
        }
        return out
    }
}
