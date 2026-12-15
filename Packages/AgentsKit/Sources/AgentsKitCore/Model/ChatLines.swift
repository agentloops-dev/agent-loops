import Foundation

/// The words and sizes of the chat's Lines on the approved design (#8743, epic #8741; the chat
/// spec #8582): a run of tool calls, a call that failed, a result well, a diff and a plan.
/// Here, not in the views, so a test holds them and the web's port can say the same.
public enum ChatLines {
    /// A result well is one height (#8582): it was 240, 260 and 280. About 14 lines show.
    public static let wellHeight: Double = 260
    /// The lines that fit in a well of `wellHeight`: past this, "Show all N lines".
    public static let wellLines = 14
    /// The lines a folded well is given to scroll through (#9201): it shows about 14, and a
    /// 5,000-line output laid out in full cost the window O(output) on each pass.
    public static let wellFoldedLines = 200
    /// The most lines a well shows after "Show all N lines" (#9201), as a diff stops at
    /// `diffMostLines`: each line is laid out in one transcript row. Copy all takes the rest.
    public static let wellMostLines = 400
    /// A diff in the chat folds after this many lines: a longer one reads better in Changes.
    public static let diffLines = 40
    /// The most lines a diff shows in the chat, also after "Show N more lines" (#9164). Each
    /// line is a view in one transcript row: a 3,000-line edit drawn in full made a row about
    /// 68,000 pt tall and the window did not answer for minutes. The rest is in Changes.
    public static let diffMostLines = 400
    /// An edit of more lines than this (old and new together) is diffed off the main thread
    /// (#9201): a 3,000-line edit took the main thread for seconds.
    public static let diffAsideLines = 2000
    /// A plan of more steps than this shows the three done before "now" and the rest after.
    public static let planSteps = 12

    // MARK: A run of calls

    /// A run's counts by kind, in the order each kind first came: "Read 4 files, searched 2
    /// times, ran 1 command". A kind the runtime did not name counts as a tool used.
    public static func counts(_ calls: [ToolCall]) -> String {
        var order: [Kind] = []
        var counts: [Kind: Int] = [:]
        for call in calls {
            let kind = Kind(call.kind)
            if counts[kind] == nil { order.append(kind) }
            counts[kind, default: 0] += 1
        }
        let parts = order.map { $0.words(counts[$0] ?? 0) }
        guard let first = parts.first else { return "" }
        return ([first.prefix(1).uppercased() + first.dropFirst()] + parts.dropFirst()).joined(separator: ", ")
    }

    /// What the runtime said a call is, as the counts group it.
    enum Kind: Hashable {
        case read, edit, delete, move, search, execute, fetch, think, other

        init(_ kind: String?) {
            switch kind?.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() {
            case "read": self = .read
            case "edit": self = .edit
            case "delete": self = .delete
            case "move": self = .move
            case "search": self = .search
            case "execute": self = .execute
            case "fetch": self = .fetch
            case "think": self = .think
            default: self = .other
            }
        }

        /// The verb in the past, with the count: "read 4 files", "ran 1 command".
        func words(_ n: Int) -> String {
            switch self {
            case .read: "read \(n) \(n == 1 ? "file" : "files")"
            case .edit: "edited \(n) \(n == 1 ? "file" : "files")"
            case .delete: "deleted \(n) \(n == 1 ? "file" : "files")"
            case .move: "moved \(n) \(n == 1 ? "file" : "files")"
            case .search: "searched \(n) \(n == 1 ? "time" : "times")"
            case .execute: "ran \(n) \(n == 1 ? "command" : "commands")"
            case .fetch: "fetched \(n) \(n == 1 ? "page" : "pages")"
            case .think: "thought \(n) \(n == 1 ? "time" : "times")"
            case .other: "used \(n) \(n == 1 ? "tool" : "tools")"
            }
        }
    }

    // MARK: A call

    /// A call's exit code, where its output says one: `exit_code`, `exitCode`, `returnCode`
    /// or `exit_status`, at the top of the output or under `metadata`. Nil when it says none.
    public static func exitCode(_ call: ToolCall) -> Int? {
        let keys = ["exit_code", "exitCode", "returnCode", "return_code", "exit_status", "exitStatus"]
        for place in [call.rawOutput, call.rawOutput?["metadata"]] {
            for key in keys {
                if let code = place?[key]?.intValue { return code }
            }
        }
        return nil
    }

    /// A call's line on the approved design: "Failed: Run swift test · exit 1" for a failure,
    /// the words alone for anything else.
    public static func callLine(_ words: String, failed: Bool, exitCode: Int?) -> String {
        guard failed else { return words }
        return "Failed: " + words + (exitCode.map { " · exit \($0)" } ?? "")
    }

    /// The well's label over the output: "Output", "Output · exit 0".
    public static func outputLabel(exitCode: Int?) -> String {
        "Output" + (exitCode.map { " · exit \($0)" } ?? "")
    }

    /// How many lines a text has, for "Show all N lines".
    public static func lineCount(_ text: String) -> Int {
        text.isEmpty ? 0 : text.reduce(1) { $1 == "\n" ? $0 + 1 : $0 }
    }

    /// "Show all 120 lines", where a well holds more than it shows; nil where it shows them all.
    public static func showAll(_ text: String) -> String? {
        showAll(lines: lineCount(text))
    }

    /// "Show all 120 lines", for a text of `lines` lines counted once.
    public static func showAll(lines: Int) -> String? {
        lines > wellLines ? "Show all \(lines) lines" : nil
    }

    /// Under an open well past `wellMostLines`: "4600 more lines are not shown"; nil for a
    /// text it shows in full.
    public static func wellRest(lines: Int) -> String? {
        guard lines > wellMostLines else { return nil }
        let rest = lines - wellMostLines
        return rest == 1 ? "1 more line is not shown" : "\(rest) more lines are not shown"
    }

    /// A text's first `count` lines, and how many lines it has, in one pass (#9201).
    public static func head(_ text: String, lines count: Int) -> (head: Substring, lines: Int) {
        guard !text.isEmpty else { return ("", 0) }
        var lines = 1
        var end = text.utf8.endIndex
        for index in text.utf8.indices where text.utf8[index] == 10 {
            if lines == count { end = index }
            lines += 1
        }
        return (text[..<end], lines)
    }

    // MARK: A diff

    /// "+12 −3", the signs written so the meaning is not in colour only.
    public static func diffCounts(added: Int, removed: Int) -> (added: String, removed: String) {
        ("+\(added)", "\u{2212}\(removed)")
    }

    /// The lines a diff of `rows` shows: `diffLines` folded, at most `diffMostLines` open.
    public static func diffShown(_ rows: Int, open: Bool) -> Int {
        min(rows, open ? diffMostLines : diffLines)
    }

    /// "Show 22 more lines" under a diff folded at `diffLines`, up to `diffMostLines`; nil for
    /// a diff that fits.
    public static func diffMore(_ rows: Int) -> String? {
        rows > diffLines ? "Show \(diffShown(rows, open: true) - diffLines) more lines" : nil
    }

    /// Under an open diff past `diffMostLines`: "2600 more lines are in Changes", or, where
    /// there is no Changes, "2600 more lines are not shown"; nil for a diff it shows in full.
    public static func diffRest(_ rows: Int, inChanges: Bool) -> String? {
        guard rows > diffMostLines else { return nil }
        let rest = rows - diffMostLines
        let lines = rest == 1 ? "1 more line is" : "\(rest) more lines are"
        return inChanges ? "\(lines) in Changes" : "\(lines) not shown"
    }

    // MARK: A plan

    /// "2 of 4 done".
    public static func planDone(_ plan: Plan) -> String {
        let done = plan.entries.filter { $0.status == .completed }.count
        return "\(done) of \(plan.entries.count) done"
    }

    /// The steps a folded long plan shows, as indices: the three done before the one worked
    /// now, and on to `planSteps` in all. All of them for a plan of `planSteps` or fewer.
    public static func planWindow(_ plan: Plan) -> Range<Int> {
        let count = plan.entries.count
        guard count > planSteps else { return 0..<count }
        let now = plan.entries.firstIndex { $0.status == .inProgress }
            ?? plan.entries.firstIndex { $0.status == .pending } ?? count
        let start = max(0, min(now - 3, count - planSteps))
        return start..<(start + planSteps)
    }

    /// A step's word, said beside its icon so the state is not in the icon only.
    public static func stepWord(_ status: PlanEntry.Status) -> String {
        switch status {
        case .completed: "Done"
        case .inProgress: "Now"
        case .pending: "To do"
        }
    }
}
