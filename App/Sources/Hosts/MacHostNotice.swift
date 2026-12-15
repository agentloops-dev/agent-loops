import AgentsKitCore
import Foundation
import SwiftUI

/// Why this Mac's host is quiet, as the window says it (#303).
///
/// The control plane being unreachable is its own strip. This is only the host: the
/// process is down, it is up and has no membership, it enrolled and its uplink is down,
/// or all of that is fine and this window lost its own way to it.
enum MacHostNotice: Equatable {
    /// The process is not reporting a join. Settings ▸ Machines ▸ This Mac says why.
    case notRunning
    /// The process is up and has no membership. `problem` is the reason it gave.
    case notJoined(problem: String?)
    /// It enrolled, and its uplink is down. Try Again redials.
    case notAnswering
    /// It is running and enrolled, and says why its uplink keeps failing (#678): the
    /// control plane or the way to it, not the host process.
    case uplinkFailing(problem: String)
    /// The host is up at the control plane, and this window is not reaching it (#445):
    /// the window's own connection, not the host. Try Again dials a fresh one.
    case windowLost
    /// The Mac slept, and the window has not reached this Mac's host since it woke (#6570):
    /// the sleep, not a connection that broke while the Mac was awake.
    case wasAsleep(woke: Date)

    /// `macState` is this Mac's row in `machines/list` (`online`, `offline`, …), or nil when
    /// it has no row. `join` is `control/status.thisMacHost`. A plane that is not on this
    /// Mac does not read that file, so a missing join there is not "the process is down".
    /// `windowMissed` is a try of the window's own that failed, so a host that is up is
    /// the window's connection, not "still connecting". `afterSleep` is whether the drop
    /// came with a sleep (#6570): for a moment after the wake a reconnect says nothing, as
    /// the other reconnects do (#6227), and after that the notice says the sleep.
    static func decide(planeOnThisMac: Bool, macState: String?, join: DaemonAPI.MachineJoinStatus?,
                       windowMissed: Bool = false, afterSleep: AfterSleep.Verdict = .awake) -> MacHostNotice? {
        let notice = decideAwake(planeOnThisMac: planeOnThisMac, macState: macState, join: join,
                                 windowMissed: windowMissed)
        // Only the ways a reconnect looks are the sleep's: a host that has not joined, is
        // not running or names why its uplink fails says its own reason.
        guard notice == .windowLost || notice == .notAnswering else { return notice }
        switch afterSleep {
        case .awake: return notice
        case .quiet: return nil
        case .wasAsleep(let woke): return .wasAsleep(woke: woke)
        }
    }

    private static func decideAwake(planeOnThisMac: Bool, macState: String?, join: DaemonAPI.MachineJoinStatus?,
                                    windowMissed: Bool) -> MacHostNotice? {
        let up: MacHostNotice? = windowMissed ? .windowLost : nil
        if let join {
            if !join.member { return .notJoined(problem: join.problem) }
            if !join.connected {
                if let problem = join.problem, !problem.isEmpty { return .uplinkFailing(problem: problem) }
                return .notAnswering
            }
            // The join says connected and the control plane's list says otherwise.
            if let macState, !DaemonAPI.ControlMachine.answers(macState) { return .notAnswering }
            return up
        }
        guard planeOnThisMac else { return macState == nil ? nil : (DaemonAPI.ControlMachine.answers(macState) ? up : .notAnswering) }
        // Beside this Mac, a live host writes its join. No report, and not online, means
        // the process is down. Online with no report yet is the window still connecting.
        return DaemonAPI.ControlMachine.answers(macState) ? up : .notRunning
    }

    var title: String {
        switch self {
        case .notRunning: "This Mac is not running as a machine"
        case .notJoined: "This Mac has not joined"
        case .notAnswering: "This Mac is not answering"
        case .uplinkFailing: "This Mac cannot reach the control plane"
        case .windowLost: "This window lost its connection to this Mac"
        case .wasAsleep: "This Mac was asleep"
        }
    }

    var detail: String {
        switch self {
        case .notRunning:
            "See Settings ▸ Machines ▸ This Mac for the cause and diagnostics."
        case .notJoined(let problem):
            if let problem, !problem.isEmpty {
                "It is running, and it has no membership. \(Self.sentence(problem)) Press Retry in Settings ▸ Machines ▸ This Mac."
            } else {
                "It is running, and it still needs to join. Press Retry in Settings ▸ Machines ▸ This Mac."
            }
        case .notAnswering:
            "What is listed is what it last said. The window is trying again by itself."
        case .uplinkFailing(let problem):
            "It is running, and its link to the control plane keeps failing. \(Self.sentence(problem)) It is trying again by itself; Help ▸ Diagnostics says more."
        case .windowLost:
            "This Mac and the control plane are both up. What is listed is what the window last heard, and it is reconnecting by itself."
        case .wasAsleep(let woke):
            "It woke at \(Self.time(woke)), and the window is reconnecting by itself. What is listed is what the window last heard."
        }
    }

    /// What an action aimed at this Mac's host says.
    var action: String {
        switch self {
        case .notRunning:
            "This Mac is not running as a machine, so that did not happen. Settings ▸ Machines ▸ This Mac says why."
        case .notJoined:
            "This Mac has not joined the control plane, so that did not happen. Press Retry in Settings ▸ Machines ▸ This Mac."
        case .notAnswering:
            "This Mac is not answering, so that did not happen. The window is trying again by itself; Retry tries now."
        case .uplinkFailing:
            "This Mac cannot reach the control plane, so that did not happen. It is trying again by itself; Retry tries now."
        case .windowLost:
            "This window lost its connection to this Mac, so that did not happen. It is reconnecting by itself; Retry tries now."
        case .wasAsleep:
            "This Mac was asleep, and the window is still reconnecting, so that did not happen. Retry tries now."
        }
    }

    /// The strip over a chat, with since when the window lost it.
    func strip(since: String?) -> String {
        switch self {
        case .notRunning:
            "This Mac is not running as a machine\(Self.since(since)). Settings ▸ Machines ▸ This Mac says why. Nothing here can change until it is."
        case .notJoined:
            "This Mac has not joined the control plane\(Self.since(since)). Press Retry in Settings ▸ Machines ▸ This Mac. Nothing here can change until it has."
        case .notAnswering:
            OfflineWords.line(host: .mac, name: "This Mac", since: since)
        case .uplinkFailing(let problem):
            "This Mac is up and cannot reach the control plane\(Self.since(since)). \(Self.sentence(problem)) It is trying again by itself."
        case .windowLost:
            "This window lost its connection to this Mac\(Self.since(since)). This Mac is up, and the window is reconnecting by itself."
        case .wasAsleep(let woke):
            "This Mac was asleep, and woke at \(Self.time(woke)). The window is reconnecting by itself."
        }
    }

    /// A tooltip's few words.
    var tooltip: String { title }

    private static func time(_ date: Date) -> String {
        date.formatted(date: .omitted, time: .shortened)
    }

    private static func since(_ since: String?) -> String {
        since.map { " since \($0)" } ?? ""
    }

    /// The daemon's reason, as one sentence.
    private static func sentence(_ problem: String) -> String {
        let trimmed = problem.trimmingCharacters(in: .whitespacesAndNewlines)
        guard let first = trimmed.first else { return "" }
        let head = String(first).uppercased() + trimmed.dropFirst()
        return head.hasSuffix(".") ? head : head + "."
    }
}

/// Recovery for this Mac's local login items, using the same host model as Settings.
struct MacHostRepairBanner: View {
    @Environment(AppModel.self) private var model
    @Environment(\.openSettings) private var openSettings
    let host: HostModel

    static func isShown(_ host: HostModel, model: AppModel) -> Bool {
        host.repairing || host.daemonFailure != nil
            || (model.controlPlaneAway && host.controlFailure != nil)
            || (!host.daemonRunning && host.repairProblem != nil)
    }

    var body: some View {
        let title = host.repairing ? (host.busy ?? "") : "This Mac needs attention"
        let detail = host.repairing ? nil : host.repairProblem ?? host.failureReason
        PaneBanner(tone: host.repairProblem == nil ? .neutral : .failure,
                   symbol: MessageTone.offlineSymbol, busy: host.repairing, announcement: title) {
            PaneBannerWords(line: title, detail: detail)
            if host.repairProblem != nil, let repaired = host.repaired {
                Text(repaired).foregroundStyle(.secondary)
            }
        } actions: {
            if host.canRepair || host.repairing {
                Button("Repair") {
                    Task {
                        guard host.busy == nil, host.canRepair else { return }
                        await host.repair()
                        model.macRepairSuccess = host.repaired
                    }
                }
                .disabled(host.busy != nil)
            } else {
                Button("Machine Settings…") {
                    model.settingsPaneAsked = .machines
                    openSettings()
                }
            }
            if host.repairProblem != nil {
                Button("Copy Diagnostics") { Task { await host.copyDiagnostics() } }
                    .disabled(host.busy != nil)
            }
        }
    }
}
