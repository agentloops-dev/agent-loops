import Foundation

/// The coloured dot that leads a row with status (#9832, flag `dot-rows`): six states, from the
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

    /// What the dot says, for the help tag.
    public var words: String {
        switch self {
        case .attention: "Needs you"
        case .working: "Working"
        case .idle: "Idle"
        case .done: "Done"
        case .failed: "Failed"
        case .gone: "Not there"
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
}
