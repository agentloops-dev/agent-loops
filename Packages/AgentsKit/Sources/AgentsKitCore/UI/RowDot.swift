import Foundation

/// The coloured dot that leads a row with status (#9832, flag `dot-rows`): states from the
/// epic's table. The row shows the dot and the title, and nothing else; the help tag and
/// VoiceOver say the rest. With "Differentiate without colour" the row draws its state glyph
/// in place of the dot (WCAG 1.4.1).
public enum RowDot: String, Hashable, Sendable, CaseIterable {
    /// Yellow (`tint.attention`): a question, a permission, a request, an approval, a session
    /// that asks to be archived.
    case attention
    /// Blue (`accent`), with a slow pulse (still with Reduce Motion): working, running a tool,
    /// listening.
    case working
    /// Grey (tertiary): waiting on a PR, checks or agents, queued, paused, stopped.
    case idle
    /// Green (`tint.vouched`): done.
    case done
    /// Red (`tint.failure`): a failed turn or workflow, a folder that is missing.
    case failed
    /// A grey ring: archived, or its machine is offline (the title is grey too).
    case gone
    /// A grey ring for a workflow with its switch off.
    case disabled

    /// What the dot says, for the help tag.
    public var words: String {
        switch self {
        case .attention: "Needs you"
        case .working: "Working"
        case .idle: "Idle"
        case .done: "Done"
        case .failed: "Failed"
        case .gone: "Not there"
        case .disabled: "Disabled"
        }
    }

    /// The endings that are a failure, not a stop that a person or an agent chose.
    static let failedEndings: Set<EndedReason> = [
        .processDied, .refusal, .unrecognised, .runtimeError, .signInRefused, .sandboxFailed,
    ]

    /// A session's dot, from its group (`AgentsModel.group(of:)`) and what the row knows.
    public static func session(_ agent: Agent, group: AgentGroup, isOffline: Bool = false,
                               isListening: Bool = false) -> RowDot {
        if agent.state == .archived || group == .archived || isOffline { return .gone }
        if agent.missingFolder != nil { return .failed }
        if agent.state == .stopped, let reason = agent.endedReason, failedEndings.contains(reason) { return .failed }
        if agent.asksToArchive { return .attention }
        switch group {
        case .needsAttention, .blocked: return .attention
        case .running: return .working
        case .finished: return isListening ? .working : .done
        case .waiting, .stopped: return isListening ? .working : .idle
        case .archived: return .gone
        }
    }

    /// A workflow's dot (#9836, #10032): a grey ring when archived or disabled. For enabled
    /// workflows, red for a file problem, yellow for attention, blue for running and grey for idle.
    /// A missed run is yellow (#10034), also on a one-time alarm that archived itself as missed:
    /// the person's own Archive clears the outcome, so only the alarm's archive keeps it.
    public static func workflow(_ summary: WorkflowSummary) -> RowDot {
        if summary.isArchived { return summary.missedRun ? .attention : .gone }
        if !summary.isEnabled { return .disabled }
        if summary.workflow.problem != nil { return .failed }
        if summary.missedRun || summary.needsAPerson { return .attention }
        if summary.isRunning { return .working }
        return .idle
    }

    /// What a workflow row's help tag and VoiceOver say first (#10034): "Missed run" and the
    /// recorded reason for a missed run, then "Archived" for an alarm that archived itself;
    /// "Archived" for any other archived workflow, else the dot's words.
    public static func workflowWords(_ summary: WorkflowSummary) -> String {
        if let missed = summary.missedRunWords { return summary.isArchived ? "\(missed) · Archived" : missed }
        return summary.isArchived ? "Archived" : workflow(summary).words
    }

    /// A machine's dot (#9836): its own state, never its sessions' (#3971). It takes the place
    /// of the machine's icon (reverses #4113). A failed set-up is red; offline is a ring; a
    /// machine that needs you is yellow; starting, stopping or setting up is blue; stopped is
    /// grey; online is green.
    public static func machine(_ dot: MachineDot, failed: Bool, needsYou: Bool) -> RowDot {
        if failed { return .failed }
        switch dot {
        case .offline: return .gone
        case .stopped: return .idle
        case .busy: return .working
        case .attention: return .attention
        case .online: return needsYou ? .attention : .done
        }
    }

    /// A project's dot on Welcome (#9836): its most urgent session. A ring when its machine is
    /// offline, yellow when a session needs you, blue when one works, else grey.
    public static func project(working: Int, needsYou: Int, isOffline: Bool) -> RowDot {
        if isOffline { return .gone }
        if needsYou > 0 { return .attention }
        if working > 0 { return .working }
        return .idle
    }
}
