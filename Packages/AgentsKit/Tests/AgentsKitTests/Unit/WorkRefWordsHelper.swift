import Foundation
@testable import AgentsKitCore

extension Agent {
    /// The session's fields from the words its labels had before #9848: "lead" is the Lead
    /// persona, #n an issue ref, P#n a pull request ref, a tracker key (ENG-5) an issue ref with
    /// that key; any other word is dropped.
    mutating func workOn(_ words: [String]) {
        var refs: [SessionWorkRef] = []
        for word in words {
            if word == "lead" { persona = "lead"; continue }
            let kind: String, id: String, key: String?
            if word.hasPrefix("P#") {
                (kind, id, key) = ("pullRequest", String(word.dropFirst(2)), nil)
            } else if word.hasPrefix("#") {
                (kind, id, key) = ("issue", String(word.dropFirst()), nil)
            } else if SessionLabel.kind(of: word) == .issue {
                (kind, id, key) = ("issue", word, word)
            } else {
                continue
            }
            let tracker = key != nil
            let input = SessionRefInput(key: SessionRefKey(provider: tracker ? "linear" : "github",
                                                           instance: tracker ? "linear.app" : "github.com",
                                                           scopeKind: tracker ? "workspace" : "repository",
                                                           scopeID: tracker ? "acme" : "alexec/Agents",
                                                           itemKind: kind, itemID: id), itemKey: key)
            refs.append(SessionWorkRef(ref: input, owner: .agent, addedAt: Date(timeIntervalSinceReferenceDate: 0), legacyLabel: nil))
        }
        worksOn = refs
    }
}
