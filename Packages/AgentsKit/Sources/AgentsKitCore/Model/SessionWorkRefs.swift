import Foundation

/// The identity and display text of a session's work refs.
public enum SessionWorkRefs {
    /// The ref of a cached issue or pull request: its provider, its forge host, its scope and
    /// its item, as the daemon makes it from the same item. Nil for an item the daemon cannot
    /// key (no URL, another kind, a Linear URL with no workspace).
    public static func input(of item: DaemonAPI.ForgeItem) -> SessionRefInput? {
        guard item.node.kind == "issue" || item.node.kind == "pr",
              let ref = WireRef(lineageKind: item.node.kind, ref: item.node.ref) else { return nil }
        let url = item.url.flatMap(URL.init(string:))
        // The host and its port, as Go's url.URL.Host has them.
        var instance = (url?.host(percentEncoded: false)?.lowercased() ?? "") + (url?.port.map { ":\($0)" } ?? "")
        if instance.isEmpty { instance = publicInstance(ref.provider) }
        guard !instance.isEmpty else { return nil }
        var key = SessionRefKey(provider: ref.provider, instance: instance, scopeKind: "repository",
                                scopeID: ref.topic, itemKind: item.node.kind == "pr" ? "pullRequest" : "issue",
                                itemID: ref.id)
        switch ref.provider {
        case "jira", "azureboards":
            key.scopeKind = "project"
        case "linear":
            // The workspace is in Linear's issue URL; a team key alone can repeat.
            let path = url?.path() ?? ""
            let trimmed = path.hasPrefix("/") ? String(path.dropFirst()) : path
            guard let mark = trimmed.range(of: "/issue/") else { return nil }
            let workspace = String(trimmed[..<mark.lowerBound])
            let tail = trimmed[mark.upperBound...].split(separator: "/", maxSplits: 1).first.map(String.init) ?? ""
            guard !workspace.isEmpty, !workspace.contains("/"), tail == ref.id else { return nil }
            key.scopeKind = "team"
            key.scopeID = workspace + "/" + ref.topic
        default:
            break
        }
        return SessionRefInput(key: key)
    }

    /// The node a forge item of this ref is cached under in Work's cache: the full lineage form
    /// of a repository's or a project's item. Nil for a scope a cached item does not have
    /// (a group or a team): such a row shows its coordinate.
    public static func node(of ref: SessionRefInput) -> DaemonAPI.LineageNode? {
        let k = ref.key
        guard k.scopeKind == "repository" || k.scopeKind == "project" else { return nil }
        // As the daemon's refNode: a pull request's node, a release's (#9856), else an issue's.
        let (kind, type) = switch k.itemKind {
        case "pullRequest": ("pr", WireRef.pullType(k.provider))
        case "release": ("release", "release")
        default: ("issue", "issue")
        }
        let r = WireRef(provider: k.provider, type: type, topic: k.scopeID.lowercased(), id: k.itemID)
        guard r.check() == nil else { return nil }
        return DaemonAPI.LineageNode(kind: kind, ref: r.description)
    }

    /// The forge host a provider's public site has; "" for one with no single host.
    public static func publicInstance(_ provider: String) -> String {
        switch provider {
        case "github": "github.com"
        case "bitbucket": "bitbucket.org"
        default: ""
        }
    }

    /// The forge's name: "GitHub", "GitLab".
    public static func forgeName(_ provider: String) -> String {
        switch provider.lowercased() {
        case "github": "GitHub"
        case "gitlab": "GitLab"
        case "bitbucket": "Bitbucket"
        case "forgejo": "Forgejo"
        case "gitea": "Gitea"
        case "jira": "Jira"
        case "linear": "Linear"
        case "azuredevops", "azureboards": "Azure DevOps"
        default: provider.isEmpty ? "Forge" : provider.prefix(1).uppercased() + provider.dropFirst()
        }
    }

    /// The item's kind and key: "Issue #421", "PR #428", "MR !12", "Issue ENG-4", "Release v1.24.0".
    public static func item(_ ref: SessionRefInput) -> String {
        let k = ref.key
        let shown = ref.itemKey ?? k.itemID
        switch k.itemKind {
        case "pullRequest": return k.provider == "gitlab" ? "MR !\(shown)" : "PR #\(shown)"
        case "release": return "Release \(shown)"
        default: return shown.allSatisfy(\.isNumber) ? "Issue #\(shown)" : "Issue \(shown)"
        }
    }

    /// The saved coordinate of a ref, the row's second line, which names it when no forge title
    /// is cached: "GitHub · northstar/search · Issue #421". A ref on another host than the
    /// forge's public one, or in a group or team, says it.
    public static func coordinate(_ ref: SessionRefInput) -> String {
        let k = ref.key
        var parts = [forgeName(k.provider)]
        if k.instance != publicInstance(k.provider) { parts.append(k.instance) }
        let scope = ref.scopePath ?? k.scopeID
        switch k.scopeKind {
        case "group": parts.append("Group \(scope)")
        case "team": parts.append("Team \(scope)")
        case "project": parts.append(scope.isEmpty ? "Project" : "Project \(scope)")
        default: parts.append(scope)
        }
        parts.append(item(ref))
        return parts.joined(separator: " · ")
    }

    /// The item's page on its saved forge instance.
    public static func url(_ ref: SessionRefInput) -> URL? {
        let key = ref.key
        let scope = (ref.scopePath ?? key.scopeID).components(separatedBy: "/")
        let id = key.itemID
        let path: [String]
        switch (key.provider, key.scopeKind, key.itemKind) {
        case ("github", "repository", "pullRequest"):
            path = scope + ["pull", id]
        case ("forgejo", "repository", "pullRequest"), ("gitea", "repository", "pullRequest"):
            path = scope + ["pulls", id]
        case ("github", "repository", "issue"), ("forgejo", "repository", "issue"),
             ("gitea", "repository", "issue"), ("bitbucket", "repository", "issue"):
            path = scope + ["issues", id]
        case ("github", "repository", "release"), ("forgejo", "repository", "release"),
             ("gitea", "repository", "release"):
            path = scope + ["releases", "tag", id]
        case ("gitlab", "repository", "issue"):
            path = scope + ["-", "issues", id]
        case ("gitlab", "repository", "pullRequest"):
            path = scope + ["-", "merge_requests", id]
        case ("gitlab", "repository", "release"):
            path = scope + ["-", "releases", id]
        case ("bitbucket", "repository", "pullRequest"):
            path = scope + ["pull-requests", id]
        case ("jira", "project", "issue"):
            path = ["browse", ref.itemKey ?? id]
        case ("linear", "team", "issue") where scope.count == 2:
            path = [scope[0], "issue", ref.itemKey ?? id]
        case ("azuredevops", "repository", "pullRequest") where scope.count == 3 && key.instance == "dev.azure.com":
            path = Array(scope.prefix(2)) + ["_git", scope[2], "pullrequest", id]
        case ("azureboards", "project", "issue"):
            path = scope + ["_workitems", "edit", id]
        default:
            return nil
        }
        guard key.instance.range(of: #"^[a-zA-Z0-9.\[\]:-]+$"#, options: .regularExpression) != nil,
              var address = URLComponents(string: "https://\(key.instance)"),
              let host = address.host, !host.isEmpty,
              path.allSatisfy({ !$0.isEmpty && $0 != "." && $0 != ".." }) else { return nil }
        let allowed = CharacterSet.urlPathAllowed.subtracting(CharacterSet(charactersIn: "/%"))
        let encoded = path.compactMap { $0.addingPercentEncoding(withAllowedCharacters: allowed) }
        guard encoded.count == path.count else { return nil }
        address.percentEncodedPath = "/" + encoded.joined(separator: "/")
        return address.url
    }

    /// The words a session shows when it waits for a place (`Agent.capacityWait`, the
    /// daemon's reason), as a sentence: "Waiting for a working place."
    public static func waitWords(_ reason: String) -> String {
        let r = reason.trimmingCharacters(in: .whitespacesAndNewlines)
        guard let first = r.first else { return "" }
        let sentence = first.uppercased() + r.dropFirst()
        return sentence.hasSuffix(".") ? sentence : sentence + "."
    }

}

/// A project's session limits in words (#7938): the Capacity group of Project Settings ▸ Work
/// at Once, the same on each client.
public enum ProjectCapacityWords {
    public static let title = "Session capacity"
    public static let total = "Session limit"
    public static let projectSource = "Set by the project."
    public static let totalNote = "The total counts sessions until they are archived. At the limit, agents and automation cannot start a session. You can still start one."
    public static let pendingStarts = "Pending starts"
    public static let pendingStartsNote = "These requests have no admitted session yet."
    public static let pendingTurns = "Pending turns"
    public static let pendingTurnsNote = "These sessions already use a total place."
    public static let noQueue = "No pending starts or turns."
    public static let startNowNote = "Start now moves an eligible request ahead."
    public static let unavailable = "The project cannot confirm capacity. Start and resume wait."
    public static let preparing = "Before project limits take effect, each machine of the project reports its sessions."
    public static let notActive = "The project has no shared session limits yet. Applying them counts all sessions "
        + "across the project's machines, of every role, from the tightest policy of its folders."
    public static let saveLimits = "Save Limits"
    public static let turnOn = "Apply Project Limits"
    public static let cancelStart = "Cancel Start"

    /// "3 of 3 in use".
    public static func use(_ used: Int, of limit: Int) -> String { "\(used) of \(limit) in use" }

    /// The last confirmed total.
    public static func lastConfirmed(_ s: DaemonAPI.ProjectAdmissionSummary) -> String {
        "Last confirmed · Total \(s.total) of \(s.limits.total)"
    }

    /// The line when use is over a limit that was lowered: what still runs and what waits.
    public static func over(_ s: DaemonAPI.ProjectAdmissionSummary) -> String? {
        guard s.total > s.limits.total else { return nil }
        return "Total \(s.total) of \(s.limits.total) · Agents and automation can start sessions when the total falls below "
            + "\(s.limits.total). Running sessions can finish."
    }

    /// Why a pending start waits, with its machine: "Mac Studio · Waiting for a total place".
    public static func row(machine: String, wait: String) -> String {
        let w = SessionWorkRefs.waitWords(wait)
        return [machine, w.hasSuffix(".") ? String(w.dropLast()) : w].filter { !$0.isEmpty }.joined(separator: " · ")
    }

    public static func startsHeading(_ n: Int) -> String { "\(pendingStarts) · \(n)" }
    public static func turnsHeading(_ n: Int) -> String { "\(pendingTurns) · \(n)" }

    public static func refusal(total: Int) -> String? {
        if total < 1 || total > 1000 { return "Enter a limit from 1 to 1,000." }
        return nil
    }
}

public extension Agent {
    var canAssignCharge: Bool {
        state != .archived && purpose == nil && startedByWorkflow == nil && chargeAssignment == nil
            && !(worksOn ?? []).contains { $0.ref.key.itemKind == "issue" }
            && !LeadProgress.isLead(self)
    }

    var showsUnassignedCharge: Bool {
        canAssignCharge && costToDate.values.contains { $0 > 0 }
    }
}

public extension SessionWorkRefs {
    /// What a new session will be charged to: the chosen issue or epic, an issue linked in the
    /// prompt, else its cost centre's name (#8970), else "Unassigned".
    static func chargePreview(refs: [SessionRefInput]?, prompt: String, costCentre: String? = nil) -> String {
        if let ref = refs?.first(where: { $0.key.itemKind == "issue" }) {
            return ref.itemKey ?? (Int(ref.key.itemID) == nil ? ref.key.itemID : "#" + ref.key.itemID)
        }
        if let range = prompt.range(of: #"https?://[^\s/]+/[^\s]+/(?:issues|workitems/edit)/\d+"#, options: .regularExpression),
           let number = prompt[range].split(separator: "/").last {
            return "#" + number
        }
        if let costCentre, !costCentre.isEmpty { return costCentre }
        return "Unassigned"
    }
}
