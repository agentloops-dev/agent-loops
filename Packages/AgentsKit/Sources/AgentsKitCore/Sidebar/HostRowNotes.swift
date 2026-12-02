import Foundation

/// One `control/hostChanged`, as far as a row shows it at once (#8205).
public enum HostChange {
    /// The host, the state word, and whether the note carried a workspace.
    public struct Note: Equatable, Sendable {
        public var host: MachineRef
        public var state: String
        public var workspace: DaemonAPI.MachineWorkspace?
        /// The note named no workspace, so the row's workspace goes, as the web page does.
        public var clearsWorkspace: Bool

        public init(host: MachineRef, state: String, workspace: DaemonAPI.MachineWorkspace? = nil, clearsWorkspace: Bool) {
            self.host = host
            self.state = state
            self.workspace = workspace
            self.clearsWorkspace = clearsWorkspace
        }
    }

    /// Nil when the note names no host or no state.
    public static func read(_ params: JSONValue?) -> Note? {
        guard let host = params?["host"]?.stringValue, let state = params?["state"]?.stringValue else { return nil }
        let carried = params?["workspace"] != nil
        let workspace = try? params?["workspace"]?.decode(DaemonAPI.MachineWorkspace.self)
        return Note(host: MachineRef(rawValue: host), state: state, workspace: workspace, clearsWorkspace: !carried)
    }

    /// `note` laid over `row`: the state, and the workspace when the note carried one.
    public static func apply(_ note: Note, to row: DaemonAPI.ControlMachine) -> DaemonAPI.ControlMachine {
        var next = row
        next.state = note.state
        if note.clearsWorkspace { next.workspace = nil }
        else if let workspace = note.workspace { next.workspace = workspace }
        return next
    }
}

/// The host notes a window has heard, so a list or a start asked before the latest one
/// does not put an older row back (#8205). A machine that came up can otherwise stay
/// "Starting" until the window is opened again.
public struct HostRowNotes: Sendable {
    public struct Mark: Equatable, Sendable {
        public var generation: Int
        public var removed: Bool
    }

    public private(set) var generation = 0
    private var marks: [MachineRef: Mark] = [:]

    public init() {}

    public mutating func heard(host: MachineRef, state: String) {
        generation += 1
        marks[host] = Mark(generation: generation, removed: state == "removed")
    }

    /// Whether `machines/start`'s row, asked at `asked`, is still the newest word.
    /// A note heard since then already shows, and the start's snapshot is older.
    public func startReplaces(_ host: MachineRef, asked: Int) -> Bool {
        guard let mark = marks[host] else { return true }
        return mark.generation <= asked
    }

    /// `listed` is a list asked when the generation was `asked`. A host heard since
    /// then keeps the state and workspace it has now; the list still supplies the
    /// rest (its name, its labels). A host the note said was removed is left out.
    /// One the list omits stays only when a newer note says it is still there.
    public func merge(listed: [DaemonAPI.ControlMachine], current: [DaemonAPI.ControlMachine], asked: Int) -> [DaemonAPI.ControlMachine] {
        let kept = Dictionary(uniqueKeysWithValues: current.map { ($0.id, $0) })
        var seen = Set<MachineRef>()
        var out: [DaemonAPI.ControlMachine] = []
        for row in listed {
            seen.insert(row.id)
            guard let mark = marks[row.id], mark.generation > asked else {
                out.append(row)
                continue
            }
            if mark.removed { continue }
            guard let fresh = kept[row.id] else {
                out.append(row)
                continue
            }
            var merged = row
            merged.state = fresh.state
            merged.workspace = fresh.workspace
            out.append(merged)
        }
        for row in current where !seen.contains(row.id) {
            if let mark = marks[row.id], mark.generation > asked, !mark.removed { out.append(row) }
        }
        return out
    }
}
