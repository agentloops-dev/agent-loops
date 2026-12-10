import Foundation

/// What a machine's page says about its worktrees together (#790, #3627): how many,
/// how many idle, and how much they hold. The window says it with these words, and the
/// web page with its port of them (`Web/src/model/worktrees.ts`).
public struct WorktreeTally: Hashable, Sendable {
    public var count = 0
    public var idle = 0
    public var bytes: Int64 = 0
    public var idleBytes: Int64 = 0
    /// Some walk ran out, so the sums are "over".
    public var partial = false
    /// Some are not measured yet.
    public var unmeasured = 0

    public init(_ worktrees: some Sequence<DaemonAPI.WorktreeSummary>) {
        for worktree in worktrees {
            count += 1
            if worktree.isIdle { idle += 1 }
            guard let size = worktree.size else {
                unmeasured += 1
                continue
            }
            bytes += size.bytes
            if worktree.isIdle { idleBytes += size.bytes }
            partial = partial || size.partial
        }
    }

    public init(_ groups: [DaemonAPI.FolderWorktrees]) {
        self.init(groups.flatMap(\.worktrees))
    }

    /// The line at the top of the page: "Worktrees hold 38.2 GB, 30.1 GB of it idle."
    public var pageLine: String {
        guard count > 0 else { return Self.empty }
        guard unmeasured < count else { return "Measuring \(count == 1 ? "1 worktree" : "\(count) worktrees")…" }
        let over = partial ? "over " : ""
        return "Worktrees hold \(over)\(DiskSpace.words(bytes)), \(DiskSpace.words(idleBytes)) of it idle."
    }

    /// A folder's closed row on a machine's page (#3743): "Agents · 4 worktrees".
    public static func folderLine(_ folder: String, count: Int) -> String {
        "\(folder) · \(count == 1 ? "1 worktree" : "\(count) worktrees")"
    }

    public static let empty = "No worktrees. A session started in a new worktree makes one."
    /// The section's intro, under its title.
    public static let intro = "Each folder's worktrees on this machine and how much each holds on disk. Idle ones, with no session in them, come first, largest first."
    /// A row's size before its walk is done.
    public static let measuring = "Measuring…"

    /// After Remove build output: "Freed 3.2 GB: build, Web/node_modules." or that there was none.
    public static func freedWords(_ removed: DaemonAPI.BuildOutputRemoved) -> String {
        guard !removed.removed.isEmpty else { return "No build output to remove." }
        return "Freed \(removed.freed.words): \(removed.removed.joined(separator: ", "))."
    }

    /// What Remove… asks before it loses work, as Folder Settings asked it (030).
    public static func removalMessage(_ check: DaemonAPI.RemovalCheck, branch: String?) -> String {
        var lost: [String] = []
        if check.uncommitted == 1 { lost.append("1 uncommitted change") }
        if check.uncommitted > 1 { lost.append("\(check.uncommitted) uncommitted changes") }
        if check.unmerged { lost.append("commits that are not merged") }
        return "This loses \(lost.joined(separator: " and ")), and removes its branch \(branch ?? "")."
    }

    /// The prompt Clean up worktrees offers a new session in the folder.
    public static let cleanUpPrompt = "Remove worktrees and delete branches for any work that has been merged to the default branch."
}

/// Worktrees on the machine page of a project's window (#8756):
/// only this project's folders are listed; other projects' worktrees are a count, because
/// they show in their own windows (#8589, section 8).
public struct ProjectWorktrees: Hashable, Sendable {
    /// This project's folders with worktrees, in the order of the machine's list.
    public var groups: [DaemonAPI.FolderWorktrees]
    /// How many worktrees other projects have on the machine.
    public var othersCount: Int

    /// Splits a machine's list into this project's folders and a count of the rest.
    public init(_ all: [DaemonAPI.FolderWorktrees], holds: (URL) -> Bool) {
        groups = all.filter { holds($0.folder) && !$0.worktrees.isEmpty }
        othersCount = all.filter { !holds($0.folder) }.reduce(0) { $0 + $1.worktrees.count }
    }

    /// The line beside the title: "shop's folders on build-01 · 3.1 GB, 1.2 GB of it idle".
    public static func headLine(project: String, machine: String, _ groups: [DaemonAPI.FolderWorktrees]) -> String {
        let scope = "\(project)’s folders on \(machine)"
        let tally = WorktreeTally(groups)
        guard tally.count > 0, tally.unmeasured < tally.count else { return scope }
        let over = tally.partial ? "over " : ""
        return "\(scope) · \(over)\(DiskSpace.words(tally.bytes)), \(DiskSpace.words(tally.idleBytes)) of it idle"
    }

    /// A folder's line under its name: "4 worktrees · 2.4 GB".
    public static func folderSummary(_ worktrees: [DaemonAPI.WorktreeSummary]) -> String {
        let tally = WorktreeTally(worktrees)
        let count = tally.count == 1 ? "1 worktree" : "\(tally.count) worktrees"
        guard tally.count > 0, tally.unmeasured < tally.count else { return count }
        return "\(count) · \(tally.partial ? "over " : "")\(DiskSpace.words(tally.bytes))"
    }

    /// Under the list: "Other projects have 6 worktrees on build-01. They show in their own windows."
    public static func othersLine(_ count: Int, machine: String) -> String? {
        guard count > 0 else { return nil }
        let worktrees = count == 1 ? "1 worktree" : "\(count) worktrees"
        return "Other projects have \(worktrees) on \(machine). They show in their own windows."
    }

    public static let emptyTitle = "No worktrees"
    public static let emptyLine = "A session started in a new worktree makes one."

    /// The failed read's banner; the list it had stays under it.
    public static func failedTitle(machine: String) -> String { "Could not read worktrees on \(machine)" }

    /// Why Remove Worktree… is off on a row.
    public static let inUseHelp = "An agent works here"

    /// The Remove alert's title: it cannot be undone.
    public static func removeTitle(_ name: String) -> String { "Remove the worktree \(name)?" }

    /// The Remove alert's words: what goes, and what happens to the branch, as the daemon does it
    /// (it deletes a branch it made, `agents/…`, and leaves any other).
    public static func removeMessage(_ check: DaemonAPI.RemovalCheck, machine: String, branch: String?) -> String {
        var lost = ["Its folder on \(machine)"]
        if check.uncommitted == 1 { lost.append("its 1 uncommitted change") }
        if check.uncommitted > 1 { lost.append("its \(check.uncommitted) uncommitted changes") }
        if check.unmerged { lost.append("its commits that are not merged") }
        let what = lost.count == 1 ? lost[0] + " goes." : lost.dropLast().joined(separator: ", ") + " and \(lost.last!) go."
        guard let branch else { return what }
        return branch.hasPrefix("agents/") ? "\(what) Its branch \(branch) is deleted." : "\(what) The branch \(branch) stays."
    }

    /// What Clean Up… offers: worktrees the app made that are there, that no session uses and
    /// that have no uncommitted changes. A worktree with no status (the host checks at most
    /// 12 in a folder) is not known to be clean, so it is not offered (#9141).
    public static func cleanUpCandidates(_ worktrees: [DaemonAPI.WorktreeSummary]) -> [DaemonAPI.WorktreeSummary] {
        worktrees.filter { $0.madeByApp && $0.exists && $0.isIdle && $0.status?.uncommitted == 0 }
    }

    /// Whether Clean Up… confirms a removal (#9141). It confirms only the loss the person saw
    /// in the sheet: commits that are not merged, when the host's check just now found no
    /// uncommitted changes and no agent. Anything else goes unconfirmed, so the host refuses a
    /// removal that would lose work.
    public static func cleanUpConfirms(_ worktree: DaemonAPI.WorktreeSummary, check: DaemonAPI.RemovalCheck) -> Bool {
        (worktree.status?.unmerged ?? 0) > 0 && check.uncommitted == 0 && check.blockedBy.isEmpty
    }

    /// Whether Clean Up… ticks it at first: only when nothing is lost, so not when its branch
    /// has commits that are not merged.
    public static func cleanUpChecks(_ worktree: DaemonAPI.WorktreeSummary) -> Bool {
        (worktree.status?.unmerged ?? 0) == 0
    }

    /// A row's line in Clean Up…: its branch and what goes with it.
    public static func cleanUpDetail(_ worktree: DaemonAPI.WorktreeSummary) -> String {
        let branch = worktree.branch ?? "detached"
        let unmerged = worktree.status?.unmerged ?? 0
        let size = worktree.size.map { " · \($0.words)" } ?? ""
        switch unmerged {
        case 0: return "\(branch)\(size)"
        case 1: return "\(branch) · 1 commit not merged goes with it\(size)"
        default: return "\(branch) · \(unmerged) commits not merged go with it\(size)"
        }
    }

    /// The folder row's button: it names what the sheet it opens cleans up (#9177).
    public static let cleanUpOpen = "Clean Up Worktrees…"
    public static func cleanUpTitle(_ folder: String) -> String { "Clean up worktrees in \(folder)" }
    public static let cleanUpListTitle = "What goes"
    public static let cleanUpNote = "These worktrees are idle and have no uncommitted changes. Each goes with its branch."
    public static let cleanUpNone = "Nothing to clean up: each worktree here is in use, has uncommitted changes or is not checked yet."

    /// The sheet's primary: "Remove 3 Worktrees".
    public static func cleanUpButton(_ count: Int) -> String {
        count == 1 ? "Remove 1 Worktree" : "Remove \(count) Worktrees"
    }

    /// Clean Up…'s busy verb while it removes the ticked worktrees one at a time (#9171):
    /// "Removing 2 of 3…", counting from 1; "Removing…" for one.
    public static func cleanUpRemoving(_ number: Int, of count: Int) -> String {
        count <= 1 ? "Removing…" : "Removing \(min(max(number, 1), count)) of \(count)…"
    }
}
