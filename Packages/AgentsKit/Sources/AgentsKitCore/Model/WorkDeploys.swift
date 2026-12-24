import Foundation

// MARK: - The wire (#5262, #5270)

// The deploy model's types (`Packages/Wire/schema/core.schema.json`), as far as Work ▸ Deploys
// reads them: Swift decodes the fields it draws and leaves the rest (checks, rawState).

public extension DaemonAPI {
    /// An environment's tier, GitLab's five (#5262); one this build does not know reads as `other`.
    enum EnvironmentTier: String, Codable, Sendable, Hashable, CaseIterable {
        case production, staging, testing, development, other

        public init(from decoder: any Decoder) throws {
            self = try Self(rawValue: decoder.singleValueContainer().decode(String.self)) ?? .other
        }
    }

    /// A deploy's state (#5262): every system's states map to these five.
    enum DeployState: String, Codable, Sendable, Hashable {
        case waiting, running, succeeded, failed, cancelled
    }

    struct DeployArtifact: Codable, Sendable, Hashable {
        public var kind: String
        public var system: String
        public var id: String
        public var ref: String?

        public init(kind: String, system: String, id: String, ref: String? = nil) {
            self.kind = kind
            self.system = system
            self.id = id
            self.ref = ref
        }
    }

    struct DeployVersion: Codable, Sendable, Hashable {
        public var artifacts: [DeployArtifact]
        public var name: String?
        public var ref: String?

        public init(artifacts: [DeployArtifact], name: String? = nil, ref: String? = nil) {
            self.artifacts = artifacts
            self.name = name
            self.ref = ref
        }
    }

    struct DeployComponent: Codable, Sendable, Hashable {
        public var kind: String?
        public var system: String
        public var id: String
        public var name: String?
        public var repo: String?

        public init(kind: String? = nil, system: String, id: String, name: String? = nil, repo: String? = nil) {
            self.kind = kind
            self.system = system
            self.id = id
            self.name = name
            self.repo = repo
        }
    }

    struct DeployEnvironment: Codable, Sendable, Hashable {
        public var system: String
        public var name: String
        public var tier: EnvironmentTier
        public var ephemeral: Bool?
        public var url: String?

        public init(system: String, name: String, tier: EnvironmentTier, ephemeral: Bool? = nil, url: String? = nil) {
            self.system = system
            self.name = name
            self.tier = tier
            self.ephemeral = ephemeral
            self.url = url
        }
    }

    struct DeployTarget: Codable, Sendable, Hashable {
        public var component: DeployComponent
        public var environment: DeployEnvironment
        public var labels: [String: String]?

        public init(component: DeployComponent, environment: DeployEnvironment, labels: [String: String]? = nil) {
            self.component = component
            self.environment = environment
            self.labels = labels
        }
    }

    /// One try to put a version into a target (#5262).
    struct Deploy: Codable, Sendable, Hashable {
        public var system: String
        public var id: String
        public var ref: String?
        public var target: DeployTarget
        public var version: DeployVersion
        public var state: DeployState
        public var started: Date?
        public var finished: Date?
        public var rollback: Bool?
        public var share: Double?
        public var url: String?

        public init(system: String, id: String, ref: String? = nil, target: DeployTarget, version: DeployVersion,
                    state: DeployState, started: Date? = nil, finished: Date? = nil, rollback: Bool? = nil,
                    share: Double? = nil, url: String? = nil) {
            self.system = system
            self.id = id
            self.ref = ref
            self.target = target
            self.version = version
            self.state = state
            self.started = started
            self.finished = finished
            self.rollback = rollback
            self.share = share
            self.url = url
        }
    }

    /// A deploy on its target (#5270): a live one has `since` and `share`; `release` is its
    /// release's lineage ref, for the release's page.
    struct DeployOnTarget: Codable, Sendable, Hashable {
        public var deploy: Deploy
        public var release: String?
        public var since: Date?
        public var share: Double?

        public init(deploy: Deploy, release: String? = nil, since: Date? = nil, share: Double? = nil) {
            self.deploy = deploy
            self.release = release
            self.since = since
            self.share = share
        }
    }

    /// One target: its live versions, the most traffic first, and its next deploys, oldest first; `failed` is
    /// its newest deploy when that failed after the live one began (#8766).
    struct DeployTargetNow: Codable, Sendable, Hashable {
        public var target: DeployTarget
        public var live: [DeployOnTarget]
        public var next: [DeployOnTarget]
        public var failed: DeployOnTarget?

        public init(target: DeployTarget, live: [DeployOnTarget] = [], next: [DeployOnTarget] = [],
                    failed: DeployOnTarget? = nil) {
            self.target = target
            self.live = live
            self.next = next
            self.failed = failed
        }
    }

    /// With the window's project (#8766), only the targets of the components of its repos.
    struct DeployTargetsRequest: Codable, Sendable, Hashable {
        public var project: String?
        /// A folder in no project (#9434): only its repo's targets.
        public var folder: String?

        public init(project: String? = nil, folder: String? = nil) {
            self.project = project
            self.folder = folder
        }
    }

    /// Try Again on a failed deploy (#8766): its ref, as `failed.deploy.ref` gave it.
    struct DeployRerunRequest: Codable, Sendable, Hashable {
        public var ref: String

        public init(ref: String) {
            self.ref = ref
        }
    }

    /// `deploys/targets` (#5270): every target a host keeps deploys of; `at` is when it was read.
    struct DeployTargets: Codable, Sendable, Hashable {
        public var targets: [DeployTargetNow]
        public var at: Date

        public init(targets: [DeployTargetNow], at: Date) {
            self.targets = targets
            self.at = at
        }
    }
}

public extension DaemonAPI.Method {
    /// `DeployTargetsRequest` → `DeployTargets` (#5270).
    static let deploysTargets = "deploys/targets"
    /// `DeployRerunRequest` → `ForgeDone` (#8766): Try Again on a failed deploy.
    static let deploysRerun = "deploys/rerun"
}

// MARK: - The page (#5270, spec 5239-deploy-model board 4)

/// Work ▸ Deploys (#5270): every component in every environment. The columns are the
/// environments in tier order (testing, then production), the rows the components, each cell
/// the targets of that component there. The web page's `model/workDeploys.ts` is the same.
public enum WorkDeploys {
    /// A column: an environment, with its tier.
    public struct Column: Hashable, Sendable, Identifiable {
        public var name: String
        public var tier: DaemonAPI.EnvironmentTier
        public var id: String { name }
    }

    /// A row: a component, with each column's targets (none where it does not run).
    public struct Row: Hashable, Sendable, Identifiable {
        public var id: String
        public var name: String
        public var cells: [[DaemonAPI.DeployTargetNow]]
    }

    public struct Grid: Hashable, Sendable {
        public var columns: [Column]
        public var rows: [Row]
        public var isEmpty: Bool { rows.isEmpty }
    }

    /// The order of the columns: the tiers before production, then production; other with the
    /// tiers before production, after staging.
    public static func rank(_ tier: DaemonAPI.EnvironmentTier) -> Int {
        switch tier {
        case .development: 0
        case .testing: 1
        case .staging: 2
        case .other: 3
        case .production: 4
        }
    }

    public static func componentName(_ c: DaemonAPI.DeployComponent) -> String {
        if let name = c.name, !name.isEmpty { return name }
        return c.id
    }

    /// What tells a target apart: its component, its environment and its labels.
    public static func key(_ t: DaemonAPI.DeployTarget) -> String {
        let labels = (t.labels ?? [:]).sorted { $0.key < $1.key }.map { "\($0.key)=\($0.value)" }.joined(separator: ",")
        return "\(t.component.system):\(t.component.id)@\(t.environment.name)/\(labels)"
    }

    /// The newest time a target says: its newest live deploy's since, or a next deploy's start.
    static func newest(_ t: DaemonAPI.DeployTargetNow) -> Date {
        let times = t.live.compactMap { $0.since ?? $0.deploy.finished } + t.next.compactMap { $0.deploy.started }
            + [t.failed?.deploy.finished ?? t.failed?.deploy.started].compactMap { $0 }
        return times.max() ?? .distantPast
    }

    /// Several machines' answers as one: a target that two machines keep is the one whose news
    /// is newer; the first machine's on a tie.
    public static func merge(_ answers: [[DaemonAPI.DeployTargetNow]]) -> [DaemonAPI.DeployTargetNow] {
        mergeKeepingSource(answers).map(\.target)
    }

    /// `merge`, with the index of the answer each target was kept from: Try Again asks that machine (#8766).
    public static func mergeKeepingSource(_ answers: [[DaemonAPI.DeployTargetNow]])
        -> [(target: DaemonAPI.DeployTargetNow, answer: Int)] {
        var order: [String] = []
        var byKey: [String: (target: DaemonAPI.DeployTargetNow, answer: Int)] = [:]
        for (i, answer) in answers.enumerated() {
            for t in answer {
                let k = key(t.target)
                if let had = byKey[k] {
                    if newest(t) > newest(had.target) { byKey[k] = (t, i) }
                } else {
                    order.append(k)
                    byKey[k] = (t, i)
                }
            }
        }
        return order.compactMap { byKey[$0] }
    }

    /// Find on the page (#10013): a target is kept when its component, environment, a label or a
    /// version (live, next or failed) has every word of the text, without regard to case. No text
    /// keeps every target.
    public static func matches(_ t: DaemonAPI.DeployTargetNow, find: String) -> Bool {
        let words = find.split(whereSeparator: \.isWhitespace)
        guard !words.isEmpty else { return true }
        let versions = (t.live + t.next + [t.failed].compactMap { $0 }).map { versionWords($0.deploy.version) }
        let hay = ([componentName(t.target.component), t.target.component.id, t.target.environment.name,
                    labelsLine(t.target)] + versions).joined(separator: " ")
        return words.allSatisfy { hay.localizedCaseInsensitiveContains($0) }
    }

    /// The targets Find keeps (#10013).
    public static func found(_ targets: [DaemonAPI.DeployTargetNow], find: String) -> [DaemonAPI.DeployTargetNow] {
        targets.filter { matches($0, find: find) }
    }

    public static func grid(_ targets: [DaemonAPI.DeployTargetNow]) -> Grid {
        var tiers: [String: DaemonAPI.EnvironmentTier] = [:]
        for t in targets where tiers[t.target.environment.name] == nil {
            tiers[t.target.environment.name] = t.target.environment.tier
        }
        let columns = tiers.map { Column(name: $0.key, tier: $0.value) }.sorted {
            rank($0.tier) != rank($1.tier) ? rank($0.tier) < rank($1.tier) : $0.name < $1.name
        }
        var components: [String: (name: String, targets: [DaemonAPI.DeployTargetNow])] = [:]
        for t in targets {
            let id = "\(t.target.component.system):\(t.target.component.id)"
            components[id, default: (componentName(t.target.component), [])].targets.append(t)
        }
        let rows = components.map { id, c in
            Row(id: id, name: c.name, cells: columns.map { col in
                c.targets.filter { $0.target.environment.name == col.name }.sorted { labelsLine($0.target) < labelsLine($1.target) }
            })
        }.sorted { $0.name.localizedStandardCompare($1.name) == .orderedAscending }
        return Grid(columns: columns, rows: rows)
    }

    // MARK: Rows (#10393)

    /// The page's rows on Work's one row: one a target, by component, then environment in tier order.
    public static func rows(_ targets: [DaemonAPI.DeployTargetNow]) -> [DaemonAPI.DeployTargetNow] {
        targets.sorted { a, b in
            let (ca, cb) = (componentName(a.target.component), componentName(b.target.component))
            if ca != cb { return ca.localizedStandardCompare(cb) == .orderedAscending }
            let (ra, rb) = (rank(a.target.environment.tier), rank(b.target.environment.tier))
            if ra != rb { return ra < rb }
            if a.target.environment.name != b.target.environment.name { return a.target.environment.name < b.target.environment.name }
            return labelsLine(a.target) < labelsLine(b.target)
        }
    }

    /// A row's title: "web in production".
    public static func rowTitle(_ t: DaemonAPI.DeployTargetNow) -> String {
        "\(componentName(t.target.component)) in \(t.target.environment.name)"
    }

    /// The grey number after a row's title: the version that is live, else nil.
    public static func rowNumber(_ t: DaemonAPI.DeployTargetNow) -> String? {
        t.live.first.map { versionWords($0.deploy.version) }
    }

    /// What a row's state is, for its icon.
    public enum RowState: Sendable, Equatable { case failed, deploying, live, none }

    public static func rowState(_ t: DaemonAPI.DeployTargetNow) -> RowState {
        if t.failed != nil { return .failed }
        if t.next.contains(where: { $0.deploy.state != .waiting }) { return .deploying }
        return t.live.isEmpty ? .none : .live
    }

    /// A row's info line, with no time: "Deploy failed: v0.19.0", "Deploying v0.20.0",
    /// "Live · 90 % · next v0.20.0 waiting", "Rollback", "Nothing live"; then its labels.
    public static func rowInfo(_ t: DaemonAPI.DeployTargetNow) -> String {
        var parts: [String] = []
        if let failed = t.failed { parts.append("Deploy failed: " + versionWords(failed.deploy.version)) }
        if let now = t.live.first {
            parts.append(now.deploy.rollback == true ? rollback : live)
            if let share = shareWords(now.share) { parts.append(share) }
        } else if t.failed == nil {
            parts.append(noLive)
        }
        for next in t.next {
            let v = versionWords(next.deploy.version)
            parts.append(next.deploy.state == .waiting ? "next \(v) waiting" : "Deploying \(v)")
        }
        let labels = labelsLine(t.target)
        if !labels.isEmpty { parts.append(labels) }
        return parts.joined(separator: " · ")
    }

    // MARK: Words

    public static let title = "Deploys"
    public static let emptyTitle = "No deploys yet"
    /// The middle of the page when no machine's read worked and nothing was read before (#5969).
    public static let couldNotRead = "Could not read deploys"
    public static let emptyLine = "A deploy shows here once a forge's job deploys, as GitHub's and GitLab's environments record it."
    public static let noMachine = "No machine keeps deploys yet. Update Agents on a machine to see them."
    public static let none = "–"
    /// Find kept no target (#10013).
    public static let noneFound = "No deploys found"
    public static func noneFoundLine(_ find: String) -> String {
        "No component, environment, label or version has “\(find.trimmingCharacters(in: .whitespaces))”."
    }
    public static let live = "Live"
    public static let rollback = "Rollback"
    public static let noLive = "Nothing live"

    /// A version as a cell says it: its name, else its commit's first 7, else its first artifact.
    public static func versionWords(_ v: DaemonAPI.DeployVersion) -> String {
        if let name = v.name, !name.isEmpty { return name }
        if let commit = v.artifacts.first(where: { $0.kind == "commit" }) { return String(commit.id.prefix(7)) }
        return v.artifacts.first?.id ?? "?"
    }

    /// A share of the traffic, shown only when the target splits it: "90 %".
    public static func shareWords(_ share: Double?) -> String? {
        guard let share, share < 100 else { return nil }
        return share.rounded() == share ? "\(Int(share)) %" : String(format: "%.1f %%", share)
    }

    /// The target's labels (region, cluster), as one line: "region eu · cluster b"; nil with none.
    public static func labelsLine(_ t: DaemonAPI.DeployTarget) -> String {
        (t.labels ?? [:]).sorted { $0.key < $1.key }.map { "\($0.key) \($0.value)" }.joined(separator: " · ")
    }

    /// "since 8 Nov, 10:51".
    public static func sinceWords(_ date: Date, timeZone: TimeZone = .current) -> String {
        "since " + stamp(date, timeZone: timeZone)
    }

    static let months = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"]

    /// "8 Nov, 10:51", the same on the web page (`model/workDeploys.ts`).
    static func stamp(_ date: Date, timeZone: TimeZone) -> String {
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = timeZone
        let c = calendar.dateComponents([.day, .month, .hour, .minute], from: date)
        return String(format: "%d %@, %02d:%02d", c.day ?? 1, months[(c.month ?? 1) - 1], c.hour ?? 0, c.minute ?? 0)
    }

    /// The failed card's line (#8766): "Failed: v0.19.0, 8 Nov, 10:51", when it ended (else began).
    public static func failedWords(_ failed: DaemonAPI.DeployOnTarget, timeZone: TimeZone = .current) -> String {
        let words = "Failed: " + versionWords(failed.deploy.version)
        guard let when = failed.deploy.finished ?? failed.deploy.started else { return words }
        return words + ", " + stamp(when, timeZone: timeZone)
    }

    public static let openJob = "Open Job"
    public static let tryAgain = WorkLook.tryAgain
    /// What the card says once Try Again started the job again.
    public static let startedAgain = "Started again."

    /// "next: v0.20.0, waiting", for each next deploy.
    public static func nextWords(_ next: DaemonAPI.DeployOnTarget) -> String {
        "next: \(versionWords(next.deploy.version)), \(next.deploy.state == .waiting ? "waiting" : "running")"
    }

    /// The tier's chip in a column's header: only production has one, as board 4 draws it.
    public static func tierChip(_ tier: DaemonAPI.EnvironmentTier) -> String? {
        tier == .production ? "production" : nil
    }

    /// What a screen reader says for a cell.
    public static func cellLabel(component: String, environment: String, _ targets: [DaemonAPI.DeployTargetNow],
                                 timeZone: TimeZone = .current) -> String {
        guard !targets.isEmpty else { return "\(component) in \(environment): none" }
        let parts = targets.map { t -> String in
            var words: [String] = []
            let labels = labelsLine(t.target)
            if !labels.isEmpty { words.append(labels) }
            if let failed = t.failed { words.append(failedWords(failed, timeZone: timeZone)) }
            if t.live.isEmpty { words.append(noLive) }
            for l in t.live {
                var w = "\(versionWords(l.deploy.version)) live"
                if let s = shareWords(l.share) { w += " at \(s)" }
                if let since = l.since { w += " " + sinceWords(since, timeZone: timeZone) }
                if l.deploy.rollback == true { w += ", a rollback" }
                words.append(w)
            }
            words += t.next.map(nextWords)
            return words.joined(separator: ", ")
        }
        return "\(component) in \(environment): " + parts.joined(separator: "; ")
    }
}
