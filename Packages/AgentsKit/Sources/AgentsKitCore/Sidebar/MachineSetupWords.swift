import Foundation

/// A machine's set-up in words (#5357, epic #5353): the header chip, the sidebar's grey line and
/// each step's line, from the control plane's record of the steps: the eight, and Root set-up
/// and Your set-up when the machine runs the person's scripts (#7154).
public enum MachineSetupWords {
    public struct Status: Equatable, Sendable {
        public let text: String
        public let kind: Kind

        public enum Kind: String, Sendable {
            case offline, failed, stuck, settingUp, online
            /// Ready in a warm pool, for a claim (#10625).
            case pooled
        }

        public var isFailure: Bool { kind == .offline || kind == .failed }

        public func dot(online: MachineDot) -> MachineDot {
            switch kind {
            case .offline, .failed: .offline
            case .stuck: .attention
            case .settingUp: .busy
            case .online, .pooled: online
            }
        }
    }

    /// The status of a machine on its page and in the sidebar. Provider power alone
    /// does not tell whether the client can reach the machine.
    public static func status(_ setup: DaemonAPI.MachineSetup?, online: Bool,
                              warmPool: DaemonAPI.MachineWarmPool? = nil) -> Status {
        if let warmPool { return status(warmPool) }
        guard online else { return Status(text: "Offline", kind: .offline) }
        if let setup {
            if failedStep(setup) != nil { return Status(text: chip(setup), kind: .failed) }
            if stuckStep(setup) != nil { return Status(text: chip(setup), kind: .stuck) }
            if !isReady(setup) { return Status(text: chip(setup), kind: .settingUp) }
        }
        return Status(text: "Online", kind: .online)
    }

    /// A machine a warm pool holds (#10625): how it stands in its pool, never the claim's steps
    /// (#7110). A ready one is `pooled`, not online: only a claim gives it to the person.
    public static func status(_ pool: DaemonAPI.MachineWarmPool) -> Status {
        switch pool.state {
        case "making": Status(text: "Being made for warm pool \(pool.name)", kind: .settingUp)
        case "setting-up": Status(text: "Setting up in warm pool \(pool.name)", kind: .settingUp)
        case "ready": Status(text: "Ready in warm pool \(pool.name)", kind: .pooled)
        default: Status(text: "Set-up failed in warm pool \(pool.name)", kind: .failed)
        }
    }

    /// The steps' names, as the page lists them, by the wire's id.
    public static let names: [String: String] = [
        "create": "Create machine", "join": "Join machine", "install": "Install Agents",
        "compare": "Compare digits", "root": "Root set-up", "runtimes": "Install runtimes", "user": "Your set-up",
        "projects": "Pull projects", "signIn": "Sign in to runtimes", "smoke": "Smoke session",
    ]

    public static func name(_ step: DaemonAPI.MachineSetupStep) -> String { names[step.id] ?? step.id }

    /// The script a step runs, by its name: `root` for Root set-up, `setup` for Your set-up; nil for
    /// the others. Its step links to it for editing (#7929).
    public static func script(_ step: DaemonAPI.MachineSetupStep) -> String? {
        switch step.id {
        case "root": "root"
        case "user": "setup"
        default: nil
        }
    }

    /// How many steps are done.
    public static func doneCount(_ setup: DaemonAPI.MachineSetup) -> Int {
        setup.steps.filter { $0.state == .done }.count
    }

    /// Whether the run is over and well: every step done. A machine is ready then, and `New Session` turns on.
    public static func isReady(_ setup: DaemonAPI.MachineSetup) -> Bool {
        setup.readyAt != nil || (!setup.steps.isEmpty && setup.steps.allSatisfy { $0.state == .done })
    }

    /// Whether a step is done with a warning (#7154): a provider that can't run root set-up.
    public static func isWarned(_ step: DaemonAPI.MachineSetupStep) -> Bool {
        step.state == .done && step.warning == true
    }

    /// What a failed Root set-up says to do (#7154, gate 2's *page root failed*): root.sh runs
    /// once, on the first boot, so a fixed one needs a new machine.
    public static func rootFailedAdvice(_ machine: String) -> String {
        "Fix root.sh, then make a new machine: \(machine) can’t run it again by itself. "
            + "Or copy a command that you run as root there, then press Re-run. You can start sessions here."
    }

    /// The root command sheet (#7159, gate 2's *own server*): why the person runs it, for a machine
    /// that no provider made, or one whose root.sh failed.
    public static func rootCommandLead(_ machine: String, failed: Bool) -> String {
        failed
            ? "Run this as root, or with sudo, on \(machine):"
            : "No provider makes \(machine), so Agent Loops can’t be root there. Run this as root, or with sudo, on \(machine):"
    }

    /// Under the command (#7159).
    public static let rootCommandAfter = "It runs the root.sh that you approved, once. Then press Check."

    /// The spec's "left as they are" (#7151, section 8): sudo on the machine is root for its agents.
    public static func rootSudoWarning(_ machine: String) -> String {
        "Where your user on \(machine) has sudo, agents there can become root too."
    }

    /// The step that stopped the run, if one failed.
    public static func failedStep(_ setup: DaemonAPI.MachineSetup) -> DaemonAPI.MachineSetupStep? {
        setup.steps.first { $0.state == .failed }
    }

    /// Whether the machine still sets itself up or stopped on a failure; false once it is ready.
    public static func isSettingUp(_ setup: DaemonAPI.MachineSetup?) -> Bool {
        guard let setup else { return false }
        return !isReady(setup)
    }

    /// Why a new session on `name` cannot be sent yet, in a tooltip.
    public static func noSessionYet(_ name: String) -> String { "\(name) is still setting up" }

    /// A failed Root set-up or Your set-up (#7558; #7151, gate 1, section 1, "Failure"): the
    /// person's own script failed, and a person can still start sessions there, with a warning.
    public static func failedScript(_ setup: DaemonAPI.MachineSetup?) -> DaemonAPI.MachineSetupStep? {
        guard let setup, let failed = failedStep(setup), failed.id == "root" || failed.id == "user" else { return nil }
        return failed
    }

    /// The warning above a new session on a machine whose script failed (#7558): which step,
    /// and that the session starts all the same.
    public static func startsDespiteFailure(_ step: DaemonAPI.MachineSetupStep, machine: String) -> String {
        let script = step.id == "root" ? "root.sh" : "setup.sh"
        return "\(name(step)) failed on \(machine). The session starts, but what \(script) installs can be missing."
    }

    /// 7 of 8: the step that is on, which is the number of the first step not done.
    public static func position(_ setup: DaemonAPI.MachineSetup) -> Int {
        min(doneCount(setup) + 1, max(setup.steps.count, 1))
    }

    /// The step the run is at: the failed one, else the one that needs the person, else the first running.
    public static func current(_ setup: DaemonAPI.MachineSetup) -> DaemonAPI.MachineSetupStep? {
        failedStep(setup)
            ?? setup.steps.first { $0.state == .needsYou }
            ?? setup.steps.first { $0.state == .running }
    }

    /// The step that said nothing for 30 minutes (#9034), if one is stuck: it still runs, so it is not
    /// an end, and Re-run runs it again.
    public static func stuckStep(_ setup: DaemonAPI.MachineSetup) -> DaemonAPI.MachineSetupStep? {
        setup.steps.first { $0.state == .running && $0.stuckSince != nil }
    }

    /// The chip in the page's header: *Setting up · 7 of 8*, *Ready · 3 min 42 s*, *Set-up failed · 6 of 8*,
    /// or *Set-up stuck · 5 of 8*.
    public static func chip(_ setup: DaemonAPI.MachineSetup, now: Date = Date()) -> String {
        let total = setup.steps.count
        // A failed step first: Re-run of your set-up can fail on a machine that was ready (#7155).
        if let failed = failedStep(setup) {
            let at = (setup.steps.firstIndex { $0.id == failed.id } ?? 0) + 1
            return "Set-up failed · step \(at) of \(total)"
        }
        if let stuck = stuckStep(setup) {
            let at = (setup.steps.firstIndex { $0.id == stuck.id } ?? 0) + 1
            return "Set-up stuck · step \(at) of \(total)"
        }
        if isReady(setup) {
            let end = setup.readyAt ?? setup.steps.compactMap(\.endedAt).max() ?? now
            return "Ready · \(duration(end.timeIntervalSince(setup.startedAt)))"
        }
        return "Setting up · \(position(setup)) of \(total)"
    }

    /// The sidebar row's grey line: *Setting up · 7 of 8 · Sign in*; *Set-up failed · Install Agents*;
    /// *Set-up stuck · Install runtimes*.
    public static func sidebarLine(_ setup: DaemonAPI.MachineSetup) -> String {
        if let failed = failedStep(setup) { return "Set-up failed · \(name(failed))" }
        if let stuck = stuckStep(setup) { return "Set-up stuck · \(name(stuck))" }
        var line = "Setting up · \(position(setup)) of \(setup.steps.count)"
        if let step = current(setup) ?? setup.steps.first(where: { $0.state == .waiting }) {
            line += " · \(shortName(step))"
        }
        return line
    }

    /// A step's name in the sidebar's one line, where room is short.
    static func shortName(_ step: DaemonAPI.MachineSetupStep) -> String {
        step.id == "signIn" ? "Sign in" : name(step)
    }

    /// A waiting step can show Re-run after it starts or schedules another attempt.
    public static func showsRetry(_ step: DaemonAPI.MachineSetupStep) -> Bool {
        step.state != .waiting || step.startedAt != nil || step.nextAttemptAt != nil
    }

    /// The one line under a step's name: what it is doing, or why it failed, or why it waits.
    /// A step done in a warm pool says so (#5366, board 4): step 1 says since when.
    public static func line(_ step: DaemonAPI.MachineSetupStep, now: Date = Date(),
                            waitingForUserSetup: Bool = false, machineOnline: Bool? = nil) -> String {
        switch step.state {
        case .failed:
            return step.error ?? step.detail ?? "Failed"
        case .waiting:
            if step.retryQueued == true, let machineOnline {
                return machineOnline ? "Re-run queued." : "Re-run queued until the machine reconnects."
            }
            if let due = step.nextAttemptAt {
                let seconds = max(0, ceil(due.timeIntervalSince(now)))
                let words = seconds > 0 ? "Trying again in \(duration(seconds))" : "Trying again…"
                if let detail = step.detail, detail.hasPrefix("Trying again in "),
                   let separator = detail.range(of: ": ") {
                    return "\(words): \(detail[separator.upperBound...])"
                }
                if let reason = step.error ?? step.detail { return "\(words): \(reason)" }
                return words
            }
            if step.id == "projects", waitingForUserSetup { return "Waiting for Your set-up." }
            return step.detail ?? "Not yet"
        case .needsYou:
            return step.detail ?? "Needs you"
        case .running:
            if let since = step.stuckSince { return stuckLine(since, now: now) }
            let words = step.detail ?? "Working…"
            return step.slower == true ? "\(words) · Slower than usual" : words
        case .done:
            if step.id == "projects", step.detail == "No projects to prepare" { return "No projects to pull." }
            guard step.fromPool == true else { return step.detail ?? "Done" }
            if step.id == "create", let made = step.endedAt ?? step.startedAt {
                let since = made.formatted(date: Calendar.current.isDate(made, inSameDayAs: now) ? .omitted : .abbreviated,
                                           time: .shortened)
                return "In the pool since \(since) (\(duration(now.timeIntervalSince(made))) ago)"
            }
            return step.detail ?? "In the pool"
        }
    }

    /// A stuck step's line (#9034): *Stuck: no word from the machine since 14:05. Re-run runs it again.*
    public static func stuckLine(_ since: Date, now: Date = Date()) -> String {
        let at = since.formatted(date: Calendar.current.isDate(since, inSameDayAs: now) ? .omitted : .abbreviated,
                                 time: .shortened)
        return "Stuck: no word from the machine since \(at). Re-run runs it again."
    }

    /// The time a step took (or has taken); nil before it began; *pool* for one done in a warm
    /// pool before the claim (#5366, board 4).
    public static func time(_ step: DaemonAPI.MachineSetupStep, now: Date = Date()) -> String? {
        if step.fromPool == true, step.state == .done { return "pool" }
        // A step done with a warning ran nothing (#7154): no time.
        guard !isWarned(step), let start = step.startedAt else { return nil }
        return duration((step.endedAt ?? now).timeIntervalSince(start))
    }

    /// *42 s*, *3 min 42 s*, *1 h 5 min*.
    public static func duration(_ seconds: TimeInterval) -> String {
        let total = max(0, Int(seconds.rounded()))
        if total < 60 { return "\(total) s" }
        if total < 3600 {
            let rest = total % 60
            return rest == 0 ? "\(total / 60) min" : "\(total / 60) min \(rest) s"
        }
        let minutes = (total % 3600) / 60
        return minutes == 0 ? "\(total / 3600) h" : "\(total / 3600) h \(minutes) min"
    }

    /// After 24 hours the steps fold into one line: *Set up in 3 min 42 s*; nil before that or while not ready.
    public static func foldedLine(_ setup: DaemonAPI.MachineSetup, now: Date = Date()) -> String? {
        guard isReady(setup), let ready = setup.readyAt, now.timeIntervalSince(ready) >= 24 * 3600 else { return nil }
        return "Set up in \(duration(ready.timeIntervalSince(setup.startedAt)))"
    }
}
