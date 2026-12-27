import Foundation

/// The runtime's **Reaches the Model By** and **Continue in New** (#999), on every client.
public extension OrgAccountWords {
    /// The runtime's account for new sessions (spec FR-016, FR-024).
    static let reachesTheModelBy = "Reaches the Model By"
    /// The runtime's own sign-in, as a choice of **Reaches the Model By**.
    static let ownSignIn = "Your Own Sign-In"
    static let reachesFoot = "New sessions use this account. You can still choose another when you start one."
    /// The chat's button on a session whose account is gone or the organisation refuses.
    static let continueInNew = "Continue in New"
}
