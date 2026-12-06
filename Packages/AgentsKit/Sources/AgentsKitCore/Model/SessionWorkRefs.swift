import Foundation

/// A session's work refs on a client (#7938, epic #7932): the key of a cached forge item, the
/// words of a ref's row, and the edit that `agents/setRefs` takes. The daemon makes the same
/// keys (`forgeWorkRefs` in `Go/internal/agentsd/coordinationrefs.go`) and is the one that is
/// true: it checks each ref again.
public enum SessionWorkRefs {
    /// The menu item and the sheet's title.
    public static let editTitle = "Edit Work Refs…"
    public static let sheetTitle = "Edit work refs"
    public static let findPrompt = "Find an issue or pull request"
    public static let findNote = "Type a title, number or address. Return searches the folder's forge."
    public static let noneTitle = "No work refs"
    public static let noneNote = "Link an issue or pull request to this session."
    public static let noMatch = "Nothing this Mac has read matches. Press Return to search the folder's forge."
    public static let noMatchSearched = "No issue or pull request matches."
    public static let searching = "Searching the forge…"
    public static let unresolvedHeading = "Unresolved labels"
    public static let keepAsLabel = "Keep as Label"
    public static let save = "Save Refs"
    public static let saving = "Saving…"
    public static let full = "This session has the most work refs it can have. Remove one to add another."

    /// The most refs one session has (the daemon's `maxSessionRefs`).
    public static let most = 32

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
        let pull = k.itemKind == "pullRequest"
        let r = WireRef(provider: k.provider, type: pull ? WireRef.pullType(k.provider) : "issue",
                        topic: k.scopeID.lowercased(), id: k.itemID)
        guard r.check() == nil else { return nil }
        return DaemonAPI.LineageNode(kind: pull ? "pr" : "issue", ref: r.description)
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

    /// The item's kind and key: "Issue #421", "PR #428", "MR !12", "Issue ENG-4".
    public static func item(_ ref: SessionRefInput) -> String {
        let k = ref.key
        let shown = ref.itemKey ?? k.itemID
        guard k.itemKind == "pullRequest" else {
            return shown.allSatisfy(\.isNumber) ? "Issue #\(shown)" : "Issue \(shown)"
        }
        return k.provider == "gitlab" ? "MR !\(shown)" : "PR #\(shown)"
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

    /// Who added a ref, the row's last line.
    public static func addedBy(_ owner: SessionLabel.Owner) -> String {
        owner == .person ? "Added by you" : "Added by a session"
    }

    /// "No work refs", "1 work ref", "3 work refs".
    public static func summary(_ n: Int) -> String {
        n == 0 ? "No work refs" : n == 1 ? "1 work ref" : "\(n) work refs"
    }

    /// "3 of 32 refs".
    public static func count(_ n: Int) -> String { "\(n) of \(most) refs" }

    /// Whether a cached item matches the words in the find field: its title, its number or key,
    /// or its address. Empty words match every item.
    public static func matches(_ item: DaemonAPI.ForgeItem, words: String) -> Bool {
        let w = words.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !w.isEmpty else { return true }
        let bare = w.hasPrefix("#") || w.hasPrefix("!") ? String(w.dropFirst()) : w
        if let ref = WireRef(lineageKind: item.node.kind, ref: item.node.ref), ref.id.caseInsensitiveCompare(bare) == .orderedSame {
            return true
        }
        if let url = item.url, url.caseInsensitiveCompare(w) == .orderedSame { return true }
        return item.title.localizedCaseInsensitiveContains(w)
    }

    /// The words a session shows when it waits for a place (`Agent.capacityWait`, the
    /// daemon's reason), as a sentence: "Waiting for a working place."
    public static func waitWords(_ reason: String) -> String {
        let r = reason.trimmingCharacters(in: .whitespacesAndNewlines)
        guard let first = r.first else { return "" }
        let sentence = first.uppercased() + r.dropFirst()
        return sentence.hasSuffix(".") ? sentence : sentence + "."
    }

    // MARK: The edit

    /// One row of the editor: a confirmed ref, or one added or removed in this edit.
    public struct Row: Identifiable, Hashable, Sendable {
        public enum Change: Hashable, Sendable { case none, added, removed }
        public var ref: SessionRefInput
        public var owner: SessionLabel.Owner
        public var change: Change
        public var id: SessionRefKey { ref.key }
    }

    /// The refs a person edits: those the session had when the sheet opened, with what this
    /// edit adds, removes and keeps as labels. Nothing goes to the host until `request`.
    public struct Edit: Sendable, Equatable {
        public private(set) var confirmed: [SessionWorkRef]
        public private(set) var added: [SessionRefInput] = []
        public private(set) var removed: Set<SessionRefKey> = []
        /// Unresolved labels the person keeps as ordinary labels.
        public private(set) var kept: Set<String> = []
        public let revision: Int?

        public init(confirmed: [SessionWorkRef], revision: Int?) {
            self.confirmed = confirmed
            self.revision = revision
        }

        public init(_ agent: Agent) {
            self.init(confirmed: agent.worksOn ?? [], revision: agent.refsRevision)
        }

        /// The rows, the confirmed ones in their order and then the added ones.
        public var rows: [Row] {
            confirmed.map { Row(ref: $0.ref, owner: $0.owner, change: removed.contains($0.ref.key) ? .removed : .none) }
                + added.map { Row(ref: $0, owner: .person, change: .added) }
        }

        /// How many refs the session has after the edit.
        public var count: Int { confirmed.count - removed.count + added.count }
        public var isFull: Bool { count >= SessionWorkRefs.most }
        public var isEmpty: Bool { added.isEmpty && removed.isEmpty && kept.isEmpty }

        public func has(_ key: SessionRefKey) -> Bool {
            added.contains { $0.key == key } || confirmed.contains { $0.ref.key == key && !removed.contains(key) }
        }

        /// Adds a ref; one the session has, or one past the most, adds nothing.
        public mutating func add(_ ref: SessionRefInput) {
            if removed.contains(ref.key) {
                removed.remove(ref.key)
                return
            }
            guard !has(ref.key), !isFull else { return }
            added.append(ref)
        }

        /// Takes a ref away: an added one goes, a confirmed one is marked removed.
        public mutating func remove(_ key: SessionRefKey) {
            if let at = added.firstIndex(where: { $0.key == key }) {
                added.remove(at: at)
            } else if confirmed.contains(where: { $0.ref.key == key }) {
                removed.insert(key)
            }
        }

        /// Undoes a removal of a confirmed ref.
        public mutating func restore(_ key: SessionRefKey) { removed.remove(key) }

        public mutating func keepAsLabel(_ label: String) { kept.insert(label) }

        /// The one change the host makes, with the revision the sheet opened on.
        public func request(agentID: UUID) -> DaemonAPI.SetRefsRequest {
            DaemonAPI.SetRefsRequest(agentID: agentID, add: added, remove: confirmed.map(\.ref.key).filter(removed.contains),
                                     keepLabels: kept.sorted(), expectedRevision: revision)
        }
    }

    /// The words of a refused save: the last saved refs show again.
    public static let changedElsewhere = "Work refs changed elsewhere. The last saved refs are shown. Review them and try again."
    public static func couldNotSave(_ why: String) -> String {
        let reason = why.trimmingCharacters(in: .whitespacesAndNewlines)
        return reason.isEmpty ? "Could not save the work refs. The last saved refs are shown."
            : "Could not save the work refs: \(reason) The last saved refs are shown."
    }
    public static let olderHost = "Update the host to edit work refs."
}

/// A project's session limits in words (#7938): the Capacity group of Project Settings ▸ Work
/// at Once, the same on each client.
public enum ProjectCapacityWords {
    public static let title = "Session capacity"
    public static let working = "Working limit"
    public static let total = "Total limit"
    public static let workingNote = "Executing turns and places reserved to start or resume. "
        + "A turn confirmed blocked, such as a parent waiting on its child, releases its place."
    public static let totalNote = "All admitted, unarchived sessions, of every role, on every machine of the project, "
        + "including stopped sessions and sessions on offline machines."
    public static let pendingStarts = "Pending starts"
    public static let pendingStartsNote = "These requests have no admitted session yet."
    public static let pendingTurns = "Pending turns"
    public static let pendingTurnsNote = "These sessions already use a total place."
    public static let noQueue = "No pending starts or turns."
    public static let startNowNote = "Start now moves an eligible request ahead within both limits."
    public static let unavailable = "The project cannot confirm capacity. Start and resume wait."
    public static let preparing = "Before project limits take effect, each machine of the project reports its sessions."
    public static let notActive = "The project has no shared session limits yet. Applying them counts all sessions "
        + "across the project's machines, of every role, from the tightest policy of its folders."
    public static let saveLimits = "Save Limits"
    public static let turnOn = "Apply Project Limits"
    /// The pending starts a project keeps when it has no rule (the daemon's default).
    public static let defaultPending = 5
    public static let cancelStart = "Cancel Start"

    /// "3 of 3 in use".
    public static func use(_ used: Int, of limit: Int) -> String { "\(used) of \(limit) in use" }

    /// "Working 2 of 3 · Total 5 of 5": the last confirmed counts.
    public static func lastConfirmed(_ s: DaemonAPI.ProjectAdmissionSummary) -> String {
        "Last confirmed · Working \(s.working) of \(s.limits.working) · Total \(s.total) of \(s.limits.total)"
    }

    /// The line when use is over a limit that was lowered: what still runs and what waits.
    public static func over(_ s: DaemonAPI.ProjectAdmissionSummary) -> String? {
        guard s.total > s.limits.total else { return nil }
        return "Total \(s.total) of \(s.limits.total) · A new session can start when total use falls below "
            + "\(s.limits.total). Running sessions can finish."
    }

    /// Why a pending start waits, with its machine: "Mac Studio · Waiting for a total place".
    public static func row(machine: String, wait: String) -> String {
        let w = SessionWorkRefs.waitWords(wait)
        return [machine, w.hasSuffix(".") ? String(w.dropLast()) : w].filter { !$0.isEmpty }.joined(separator: " · ")
    }

    /// "Pending starts · 3 of 5".
    public static func startsHeading(_ n: Int, of most: Int) -> String { "\(pendingStarts) · \(n) of \(most)" }
    public static func turnsHeading(_ n: Int) -> String { "\(pendingTurns) · \(n)" }

    /// The limits a person may save, as the daemon checks them: each from 1 to 1,000.
    public static func refusal(working: Int, total: Int) -> String? {
        if working < 1 || total < 1 { return "Each limit is at least 1." }
        if working > 1000 || total > 1000 { return "Each limit is at most 1,000." }
        return nil
    }
}

public extension Agent {
    var canAssignCharge: Bool {
        state != .archived && purpose == nil && startedByWorkflow == nil && chargeAssignment == nil
            && !(worksOn ?? []).contains { $0.ref.key.itemKind == "issue" }
            && !labels.contains { $0.value == "lead" || $0.value.hasPrefix("feature:") || $0.value.range(of: #"^#\d+$"#, options: .regularExpression) != nil }
    }

    var showsUnassignedCharge: Bool {
        canAssignCharge && costToDate.values.contains { $0 > 0 }
    }
}

public extension SessionWorkRefs {
    static func chargePreview(refs: [SessionRefInput]?, labels: [String], prompt: String) -> String {
        if let ref = refs?.first(where: { $0.key.itemKind == "issue" }) {
            return ref.itemKey ?? (Int(ref.key.itemID) == nil ? ref.key.itemID : "#" + ref.key.itemID)
        }
        if let label = labels.first(where: { $0.hasPrefix("feature:") || $0.range(of: #"^#\d+$"#, options: .regularExpression) != nil }) {
            return label
        }
        if let range = prompt.range(of: #"https?://[^\s/]+/[^\s]+/(?:issues|workitems/edit)/\d+"#, options: .regularExpression),
           let number = prompt[range].split(separator: "/").last {
            return "#" + number
        }
        return "Unassigned"
    }
}
