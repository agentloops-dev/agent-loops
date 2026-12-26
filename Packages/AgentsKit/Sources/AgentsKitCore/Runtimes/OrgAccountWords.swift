import Foundation

/// The words of the policy's ways to the model (#999), on the Mac and the Remote. Org keys and
/// gateways (org routes) are removed (#10658); a runtime reaches the model by its own sign-in
/// or an added account.
public enum OrgAccountWords {
    /// What a way to the model is called, in a policy.
    public static func reachName(_ reach: String) -> String {
        switch reach {
        case "signIn": "own sign-in"
        case "orgKey": "org key"
        case "gateway": "gateway"
        default: reach
        }
    }

    /// A runtime's `reach` rule in words: "Org key or gateway only".
    public static func reachWords(_ reach: [String]) -> String {
        let order = ["signIn", "orgKey", "gateway"]
        let ways = order.filter(Set(reach).contains)
        if ways.count == order.count { return "Any way" }
        let named = ways.map(reachName).joined(separator: " or ")
        return named.prefix(1).uppercased() + named.dropFirst() + " only"
    }

    /// The policy refuses a runtime's own sign-in: "Your organisation does not allow Claude to
    /// reach the model this way." (agentsd's `reachRefusal`).
    public static func signInRefused(runtime: String) -> String {
        "Your organisation does not allow \(OrgPolicyWords.runtimeName(runtime)) to reach the model this way."
    }

    public static let antigravityRefused = "Your organisation does not allow Antigravity, because of Google’s terms on third-party tools."
    public static let antigravityAccepted = "Your organisation has reviewed Google’s terms for Antigravity."
    /// A session on an org route's account, which is gone (#10658).
    public static let routeRemoved = "Organisation keys and gateways are removed. Continue in New on another account."
}
