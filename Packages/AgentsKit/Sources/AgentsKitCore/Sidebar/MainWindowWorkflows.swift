import Foundation

/// Workflows in the new main window (#10015, epic #10005): every project's workflows on the list
/// page pattern. Kind is the trigger, State is On or Off, and + is New Workflow…. A row opens the
/// workflow's page.
public enum MainWindowWorkflows {
    /// The sidebar row and the page's title.
    public static let title = "Workflows"
    /// The list page's + button.
    public static let newWorkflow = "New Workflow\u{2026}"
    /// The + button's help with All projects: a workflow is a file in one project's folder.
    public static let pickProjectToAdd = "Pick a project in the filter to add a workflow to it"
    /// The + button's help when the project has no folder on this Mac: Project Settings edits this Mac's files.
    public static let addOnItsMac = "This project's workflows are added on the Mac that holds its folder"
    /// The State column.
    public static let on = "On"
    public static let off = "Off"
    /// The State column of a user workflow (#10236): it never runs.
    public static let retired = "Retired"
    /// The Kind column of a workflow with no trigger: only Run Now runs it.
    public static let byHand = "By hand"

    /// One project's workflows, as the folder its project window reads them from.
    public struct Project: Sendable {
        public let key: ProjectWindowKey
        public let name: String
        public let folder: FolderKey
        public let workflows: [WorkflowSummary]

        public init(key: ProjectWindowKey, name: String, folder: FolderKey, workflows: [WorkflowSummary]) {
            self.key = key; self.name = name; self.folder = folder; self.workflows = workflows
        }
    }

    /// One workflow, in one folder.
    public struct Row: Identifiable, Equatable, Sendable {
        public let name: String
        public let kind: String
        public let state: String
        /// Its project's name; nil for the person's own workflows, which are in no project.
        public let project: String?
        /// The folder its page opens in.
        public let folder: FolderKey
        public let workflowID: Workflow.ID
        /// For the Mail layout (#10401): when it last started an agent, whether one is running,
        /// whether it is turned off, and what its last run came to.
        public let lastFiredAt: Date?
        public let isRunning: Bool
        public let isOff: Bool
        public let failed: Bool
        public let result: String

        public var id: String { folder.stored + "|" + workflowID }
    }

    /// The Kind column: what fires it. Each trigger once, in the file's order.
    public static func kind(_ workflow: Workflow) -> String {
        if workflow.runsOnlyByHand { return byHand }
        var words: [String] = []
        for trigger in workflow.triggers {
            let word: String
            switch trigger {
            case .schedule: word = "Schedule"
            case .once: word = "Once"
            case .event(let pattern): word = pattern.name
            case .serverEvent(let event): word = event.event
            case .unrecognised(let name, _): word = name
            }
            if !words.contains(word) { words.append(word) }
        }
        return words.joined(separator: ", ")
    }

    /// The State column: On, Off when its file says `enabled: false`, or Retired for a user workflow.
    public static func state(_ summary: WorkflowSummary) -> String {
        summary.scope == "user" ? retired : summary.isEnabled ? on : off
    }

    /// The rows under the project filter: every project's live workflows with All projects (nil),
    /// and the person's own (`yours`) once, in no project; else only the filtered project's.
    /// Sorted by name, then project.
    public static func rows(_ projects: [Project], yours: WorkflowsSectionList.Group? = nil,
                            filter: ProjectWindowKey?) -> [Row] {
        var rows: [Row] = []
        for project in projects where filter == nil || project.key == filter {
            for summary in project.workflows where summary.isListedLive && summary.scope != "user" {
                rows.append(row(summary, project: project.name, folder: project.folder))
            }
        }
        if filter == nil, let yours {
            rows += yours.rows.map { row($0, project: nil, folder: yours.folder) }
        }
        return rows.sorted {
            let order = $0.name.localizedStandardCompare($1.name)
            if order != .orderedSame { return order == .orderedAscending }
            return ($0.project ?? "").localizedStandardCompare($1.project ?? "") == .orderedAscending
        }
    }

    /// The sidebar's sub-entries under Workflows (#10401), in order. "" is every workflow.
    public static let subEntries: [(id: String, title: String)] =
        [("failed", "Failed"), ("running", "Running"), ("off", "Turned off"), ("yours", "Yours")]
    public static let notRun = "Not run yet"

    /// Whether a row is in a sub-entry's list.
    public static func matches(_ row: Row, _ entry: String) -> Bool {
        switch entry {
        case "failed": row.failed
        case "running": row.isRunning
        case "off": row.isOff
        case "yours": row.project == nil
        default: true
        }
    }

    /// The Mail row's time, or Running or Off.
    public static func trailing(_ row: Row, now: Date = Date()) -> String {
        if row.isRunning { return "Running" }
        if row.isOff { return off }
        return row.lastFiredAt.map { LastUpdate.age(since: $0, now: now) } ?? ""
    }

    private static func row(_ summary: WorkflowSummary, project: String?, folder: FolderKey) -> Row {
        // Failed: the last ask was refused for good, not held, queued or turned off.
        var failed = false
        if case .refused(let refusal, _, _)? = summary.lastOutcome {
            failed = !refusal.isHeld && refusal != .queued && refusal != .disabled
        }
        return Row(name: summary.workflow.name, kind: kind(summary.workflow), state: state(summary),
                   project: project, folder: folder, workflowID: summary.workflow.id,
                   lastFiredAt: summary.lastFiredAt, isRunning: summary.isRunning, isOff: !summary.isEnabled,
                   failed: failed, result: summary.lastOutcome?.summary ?? notRun)
    }
}
