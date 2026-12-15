import Foundation

/// Project Settings ▸ Autopilot (#5904, epic #5897): the words and the lines, the same as the web
/// page's `Web/src/model/autopilotSettings.ts`.
public enum AutopilotWords {
    public static let title = "Autopilot"
    public static let off = "Off"
    /// The slider's label (#8978).
    public static let minimum = "Minimum priority"
    public static let askTitle = "Turn on Autopilot?"
    public static let askDetail = "Autopilot starts paid agent work within the project session limit and available machine capacity."
    public static let turnOn = "Turn on"
    public static let changeLimits = "Change limits"
    public static let never = "Autopilot has not run in this folder yet."
    public static let offLine = "Autopilot is off: it starts nothing."
    public static let tooOld = "This machine's agents are too old to run Autopilot. Update them first."

    /// The slider's steps (#8978), from the least work to all work.
    public static let levels: [DaemonAPI.AutopilotMode] = [.urgent, .high, .medium, DaemonAPI.AutopilotMode.none, .low, .lowest]

    /// A step's word: "Urgent" … "Lowest".
    public static func level(_ mode: DaemonAPI.AutopilotMode) -> String {
        switch mode {
        case .off: off
        case .urgent: "Urgent"
        case .high: "High"
        case .medium: "Medium"
        case DaemonAPI.AutopilotMode.none: "None"
        case .low: "Low"
        case .lowest: "Lowest"
        }
    }

    /// "Off", "On, all work", "On, High and above".
    public static func title(of mode: DaemonAPI.AutopilotMode) -> String {
        switch mode {
        case .off: off
        case .lowest: "On, all work"
        default: "On, \(level(mode)) and above"
        }
    }

    /// The line under the slider (#8978): what Autopilot starts at this minimum.
    public static func startsLine(_ mode: DaemonAPI.AutopilotMode) -> String {
        switch mode {
        case .off: "Starts nothing"
        case .urgent: "Starts Urgent work"
        case .high: "Starts High and Urgent work"
        case .medium: "Starts Medium, High and Urgent work"
        case DaemonAPI.AutopilotMode.none: "Starts all work except Low and Lowest"
        case .low: "Starts all work except Lowest"
        case .lowest: "Starts all work"
        }
    }

    /// Enabling Autopilot from off asks once.
    public static func needsConfirm(from: DaemonAPI.AutopilotMode, to: DaemonAPI.AutopilotMode) -> Bool {
        from == .off && to != .off
    }

    /// "Within this folder's limits: 5 in total".
    public static func limitsLine(_ helpers: String) -> String { "Within this folder's limits: \(helpers)" }

    /// "Last run 2 min ago · 1 started, 4 waiting".
    public static func lastRunLine(_ status: DaemonAPI.AutopilotStatus, now: Date = Date()) -> String {
        guard let ran = status.lastRunAt else { return never }
        func count(_ state: DaemonAPI.AutopilotRow.State) -> Int { status.rows.filter { $0.state == state }.count }
        var parts = ["\(count(.started)) started", "\(count(.waiting)) waiting"]
        if count(.paused) > 0 { parts.append("\(count(.paused)) paused") }
        return "Last run \(LastUpdate.age(since: ran, now: now)) · \(parts.joined(separator: ", "))"
    }
}
