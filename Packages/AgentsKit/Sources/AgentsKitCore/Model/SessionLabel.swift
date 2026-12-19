import Foundation

/// What is left of session labels after #9848 took them off sessions: who added a work ref, and
/// what an old label's word names, which a work ref made from it still says.
public enum SessionLabel {
    /// Who added a work ref: the person, or the agent of the session.
    public enum Owner: String, Codable, Hashable, Sendable {
        case person
        case agent
    }

    /// What a word names, by its text alone, so a chip can be coloured by it (#2958).
    /// No tracker is asked: `#12` is an issue and `P#12` a pull request whatever they hold.
    public enum Kind: String, Codable, Hashable, Sendable {
        /// `#123`, or a tracker key such as `ENG-4`: an issue.
        case issue
        /// `P#123`: a pull request.
        case pullRequest
        /// `merged`, `closed` or `archived`: the work is over.
        case finished
        /// Anything else.
        case plain
    }

    public static func kind(of value: String) -> Kind {
        let text = value.trimmingCharacters(in: .whitespacesAndNewlines)
        if text.wholeMatch(of: /#[0-9]+/) != nil || text.wholeMatch(of: /[A-Z][A-Z0-9]*-[0-9]+/) != nil { return .issue }
        if text.wholeMatch(of: /[Pp]#[0-9]+/) != nil { return .pullRequest }
        if ["merged", "closed", "archived"].contains(text.lowercased()) { return .finished }
        return .plain
    }
}
