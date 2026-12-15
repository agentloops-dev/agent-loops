import Foundation

/// A machine's row and page in a project's window (#8771; `docs/reference/design-system.md`,
/// "Pages (Approved, #8584, #8587, #8588)"): the row's words, the page's head, its four stat
/// tiles, the need card and the scope words. The Mac draws them; the web and the Remote follow
/// in the port epic of #8769.
public enum MachinePageWords {
    // MARK: The row

    /// Whether the row has a second line (#8584): only when the machine needs you, is being
    /// made, or failed. Offline is one line: `cloud-off` and "<name> offline".
    public static func rowHasSecondLine(need: MachineNeed?, status: MachineSetupWords.Status.Kind) -> Bool {
        if need == .offline { return false }
        return need != nil || status != .online
    }

    /// Whether the row says "Waiting for you" (#9498): the machine is online and its need has a
    /// fix, so its page shows the need card. Offline, stopped and set-up steps are states, not
    /// asks. A project window's Machines badge counts only these rows, as its list shows them.
    public static func rowNeedsYou(need: MachineNeed?, status: MachineSetupWords.Status.Kind) -> Bool {
        status == .online && MachineNeedCard.of(need) != nil
    }

    /// The row's right side (#8584): "2 working", "1 waiting" or "idle".
    public static func rowTrailing(_ counts: MachineSessionCounts) -> String {
        if counts.working > 0 { return "\(counts.working) working" }
        if counts.waiting > 0 { return "\(counts.waiting) waiting" }
        return "idle"
    }

    /// The row's place (#8584): the OS, as the machine says it ("macOS 27.0", "Linux"), or nil.
    public static func rowPlace(os: String?, platform: String?) -> String? {
        if let os, !os.isEmpty { return os }
        guard let platform, !platform.isEmpty else { return nil }
        switch platform.lowercased() {
        case "darwin": return "macOS"
        case "linux": return "Linux"
        case "windows": return "Windows"
        default: return platform
        }
    }

    // MARK: The head

    /// The line under the name: "Online · Agent Loops 0.31".
    public static func headLine(status: String, version: String?) -> String {
        guard let version, !version.isEmpty else { return status }
        return "\(status) · \(AgentsVersionWords.title) \(AgentsVersionWords.short(version))"
    }

    // MARK: The tiles

    /// What a tile says with no value yet.
    public static let noValue = "–"

    /// "38%", with one decimal under 10 (#8584).
    public static func cpu(_ percent: Double) -> String {
        percent < 0.05 ? "0%" : percent < 10 ? String(format: "%.1f%%", percent) : "\(Int(percent.rounded()))%"
    }

    /// Memory in the units Activity Monitor uses (1 GB is 1024 MB): "21.4 GB", "36 GB".
    public static func memory(_ bytes: Int64) -> String {
        #if canImport(Darwin)
        return ByteCountFormatter.string(fromByteCount: bytes, countStyle: .memory)
        #else
        let units = ["bytes", "KB", "MB", "GB", "TB"]
        var value = Double(bytes)
        var unit = 0
        while value >= 1024, unit < units.count - 1 {
            value /= 1024
            unit += 1
        }
        if unit == 0 { return "\(bytes) bytes" }
        return "\(value < 10 ? String(format: "%.1f", value) : String(Int(value.rounded()))) \(units[unit])"
        #endif
    }

    /// CPU: "38%", "of 10 cores".
    public static func cpuTile(_ usage: DaemonAPI.MachineUsage?) -> StatTileWords {
        guard let usage else { return StatTileWords(key: "CPU", value: noValue) }
        return StatTileWords(key: "CPU", value: cpu(usage.cpuPercent),
                             detail: "of \(usage.cpuCount) \(usage.cpuCount == 1 ? "core" : "cores")")
    }

    /// Memory: "21.4 GB", "of 36 GB".
    public static func memoryTile(_ usage: DaemonAPI.MachineUsage?) -> StatTileWords {
        guard let usage else { return StatTileWords(key: "Memory", value: noValue) }
        return StatTileWords(key: "Memory", value: memory(usage.memoryUsed), detail: "of \(memory(usage.memoryTotal))")
    }

    /// Disk, the one the page names (`DiskSpace.headline`): "214.0 GB free", "of 1000.0 GB (21%)".
    public static func diskTile(_ disk: DiskAlarm?) -> StatTileWords {
        guard let disk else { return StatTileWords(key: "Disk", value: noValue) }
        return StatTileWords(key: "Disk", value: "\(DiskSpace.words(disk.reading.freeBytes)) free",
                             detail: "of \(DiskSpace.words(disk.reading.totalBytes)) (\(disk.reading.freePercent)%)")
    }

    /// The Disk tile's meter: it fills with what is used; low is the warning tint and almost
    /// full the failure tint, by the folder's own lines, always with an icon and words.
    public static func diskMeter(_ disk: DiskAlarm) -> AllowanceMeterWords {
        let total = max(disk.reading.totalBytes, 1)
        let used = Double(total - disk.reading.freeBytes) / Double(total)
        let level: AllowanceMeterWords.Level = switch disk.level {
        case .ok: .normal
        case .low: .nearlyOut
        case .critical: .out
        }
        return AllowanceMeterWords(title: disk.reading.volume, used: used, left: DiskSpace.levelWords(disk.level), level: level)
    }

    /// Working: "2", "1 waits for you" or "None waits for you".
    public static func workingTile(_ counts: MachineSessionCounts) -> StatTileWords {
        let waits = counts.waiting == 0 ? "None waits for you"
            : "\(counts.waiting) \(counts.waiting == 1 ? "waits" : "wait") for you"
        return StatTileWords(key: "Working", value: "\(counts.working)", detail: waits)
    }

    // MARK: Scope

    /// Only folders of this project have names on the page. Count the other folders on this machine.
    public static func folders(_ folders: [DaemonAPI.FolderSummary], on host: MachineRef, project: ProjectWindowKey?)
        -> (named: [DaemonAPI.FolderSummary], otherCount: Int) {
        let here = folders.filter { $0.host == host }
        let named = here.filter { project?.holds($0) == true }
        return (named, here.count - named.count)
    }

    /// The project's folders on the machine: "Folders of shop on this Mac".
    public static func foldersTitle(project: String, isThisMac: Bool) -> String {
        "Folders of \(project) on \(isThisMac ? "this Mac" : "this machine")"
    }

    /// The scope of a part that is the same in every window, as Runtimes (#8584).
    public static let sameInEveryWindow = "Same in every window"

    /// A folder of the project with none here.
    public static func noFolders(project: String, name: String) -> String {
        "No folder of \(project) is on \(name)."
    }

    // MARK: Offline

    /// The offline page's banner: what is missing, and that the values are its last ones.
    public static func offlineBanner(name: String, read: Date?, now: Date = Date()) -> String {
        guard let read else { return "\(name) is offline. It has said nothing since this window opened." }
        return "\(name) is offline. These are its last values, \(LastUpdate.line(since: read, now: now).lowercased())."
    }
}

/// The need card on top of a machine's page (#8584): the #8581 Ask card at full size, with
/// one fix. Offline and stopped are not cards: the row and the page's banner say them. A
/// machine being set up shows its steps, not a card.
public struct MachineNeedCard: Equatable, Sendable {
    /// The one fix.
    public enum Fix: Equatable, Sendable {
        /// Run the failed set-up again.
        case tryAgain
        /// Show the Disks or Processes on the page, which say what takes the room.
        case showDisks
        case showProcesses
        /// Show Agent Loops on the page, which updates it.
        case showUpdate
        /// Sign in to the first runtime that needs it.
        case signIn(String)
    }

    public let icon: String
    public let fix: Fix
    public let need: MachineNeed

    public var fixTitle: String {
        switch fix {
        case .tryAgain: "Try Again"
        case .showDisks: "Show Disks"
        case .showProcesses: "Show Processes"
        case .showUpdate: "Show Update"
        case .signIn(let runtime): "Sign In to \(runtime)…"
        }
    }

    /// The working words while the fix runs.
    public var working: String {
        switch fix {
        case .tryAgain: "Setting up again…"
        case .signIn: "Signing in…"
        default: "Updating…"
        }
    }

    /// The card for `need`, or nil when it is not a card.
    public static func of(_ need: MachineNeed?) -> MachineNeedCard? {
        switch need {
        case nil, .offline, .stopped, .settingUp: nil
        case .setupFailed: MachineNeedCard(icon: "exclamationmark.triangle", fix: .tryAgain, need: .setupFailed)
        case .disk(let disk): MachineNeedCard(icon: "internaldrive", fix: .showDisks, need: .disk(disk))
        case .capacity(let level, let reasons):
            MachineNeedCard(icon: "gauge.with.dots.needle.67percent",
                            fix: reasons == [.disk] ? .showDisks : .showProcesses, need: .capacity(level, reasons))
        case .update: MachineNeedCard(icon: "arrow.down.circle", fix: .showUpdate, need: .update)
        case .signIn(let runtimes):
            runtimes.first.map { MachineNeedCard(icon: "person.badge.key", fix: .signIn($0), need: .signIn(runtimes)) }
        }
    }

    /// The settled line, 4 s once the need is gone: "build-01 has room on its disk again".
    public func settled(name: String) -> String {
        switch need {
        case .setupFailed: "\(name) is set up"
        case .disk: "\(name) has room on its disk again"
        case .capacity: "\(name) has room again"
        case .update: "\(name) is up to date"
        case .signIn(let runtimes): "\(ListFormatter.localizedString(byJoining: runtimes)) signed in on \(name)"
        default: "\(name) needs nothing now"
        }
    }
}
