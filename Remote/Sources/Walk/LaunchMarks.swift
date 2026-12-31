import Foundation
#if DEBUG && targetEnvironment(simulator)
import Darwin
#endif

/// Milestones from process start to the first session list (#10121), in the Remote's own log as
/// `perf <step> N ms since launch`, so a walk can split a launch into start-up, connection and the
/// list. Only a Debug simulator build launched with `-walk` writes them; elsewhere this is nothing.
enum LaunchMarks {
    static func mark(_ step: String) {
#if DEBUG && targetEnvironment(simulator)
        guard isWalking else { return }
        guard let started else {
            note("perf \(step) unavailable (process start time)")
            return
        }
        note("perf \(step) \(Int(Date().timeIntervalSince(started) * 1000)) ms since launch")
#endif
    }

#if DEBUG && targetEnvironment(simulator)
    private static let isWalking = ProcessInfo.processInfo.arguments.contains("-walk")

    /// When the kernel started this process: the clock a launch is measured from.
    private static let started: Date? = {
        var info = kinfo_proc()
        var size = MemoryLayout<kinfo_proc>.stride
        var name: [Int32] = [CTL_KERN, KERN_PROC, KERN_PROC_PID, getpid()]
        guard sysctl(&name, 4, &info, &size, nil, 0) == 0 else { return nil }
        let start = info.kp_proc.p_un.__p_starttime
        return Date(timeIntervalSince1970: Double(start.tv_sec) + Double(start.tv_usec) / 1_000_000)
    }()
#endif
}
