import AgentsKitCore
import CodeText
import SwiftUI

// The chat's tool calls, results, diffs and plans on the approved design (#8743, epic #8741;
// the chat spec #8582), drawn where `chatSharpened` is set (the Mac's chat, and the Remote's everywhere, #9232). The words and sizes are
// `ChatLines`'s. Nothing here moves but a spinner, and a fold opens with no animation (#5189).

/// A result well (#8582): a label in `fine` `tertiary` ("Input", "Output · exit 0"), then the
/// text in `code` on a `well` of one height, 260, that scrolls inside. "Show all N lines" lifts
/// the height; Open in Terminal goes to the inspector's Terminal, where there is one. It is given
/// 200 lines folded and 400 open, and past that says how many are not shown, with Copy all (#9201).
struct ResultWell: View {
    let label: String
    let text: String
    /// Coloured as YAML: a value with a shape (#3569).
    var structured = false
    /// The inspector's Terminal, for a command's output.
    var openTerminal: (@MainActor () -> Void)?

    @State private var showsAll = false

    init(label: String, text: String, structured: Bool = false,
         openTerminal: (@MainActor () -> Void)? = nil) {
        self.label = label
        self.text = text
        self.structured = structured
        self.openTerminal = openTerminal
        // Counted once, with the lines it shows (#9201): the well is given what it can show,
        // not a 5,000-line output to lay out in a 260 pt box.
        let folded = ChatLines.head(text, lines: ChatLines.wellFoldedLines)
        self.lines = folded.lines
        self.folded = String(folded.head)
    }

    private let lines: Int
    private let folded: String

    /// The text the well is given: 200 lines folded, at most 400 open.
    private var shown: String {
        guard showsAll else { return folded }
        return lines > ChatLines.wellFoldedLines
            ? String(ChatLines.head(text, lines: ChatLines.wellMostLines).head) : text
    }

    var body: some View {
        VStack(alignment: .leading, spacing: Paper.Space.xs) {
            Text(label)
                .appText(.fine)
                .foregroundStyle(Paper.tertiary)
                .monospacedDigit()
            if text.isEmpty {
                Text("No output.")
                    .appText(.fine)
                    .foregroundStyle(Paper.secondary)
            } else {
                ScrollView(showsAll ? .horizontal : [.horizontal, .vertical], showsIndicators: false) {
                    CodeBlockText(text: shown, language: structured ? .yaml : nil)
                        .appText(.code)
                        .textSelection(.enabled)
                        .padding(.vertical, 10)
                        .padding(.horizontal, Paper.Space.m)
                        .frame(maxWidth: .infinity, alignment: .leading)
                }
                .frame(maxHeight: showsAll ? nil : CGFloat(ChatLines.wellHeight))
                .fixedSize(horizontal: false, vertical: showsAll)
                .paperWell(in: RoundedRectangle(cornerRadius: Paper.Radius.card))
                // The well is one text area for VoiceOver (#8582). Children ignored, not
                // combined: a label over selectable Text overflows the stack (#1724).
                .accessibilityElement(children: .ignore)
                .accessibilityLabel(label)
                // What it shows, not the whole output (#9201).
                .accessibilityValue(shown)
                links
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    @ViewBuilder private var links: some View {
        let all = showsAll ? nil : ChatLines.showAll(lines: lines)
        let rest = showsAll ? ChatLines.wellRest(lines: lines) : nil
        if all != nil || rest != nil || openTerminal != nil {
            HStack(spacing: Paper.Space.m) {
                if let all {
                    Button(all) { showsAll = true }
                        .paperLink()
                        .appText(.fine)
                }
                if let rest {
                    Text(rest)
                        .appText(.fine)
                        .foregroundStyle(Paper.secondary)
                        .monospacedDigit()
                    Button("Copy all") { Clipboard.copy(text) }
                        .paperLink()
                        .appText(.fine)
                        .help("Copy all \(lines) lines")
                }
                if let openTerminal {
                    Button("Open in Terminal", action: openTerminal)
                        .paperLink()
                        .appText(.fine)
                        .help("Show the Terminal in the inspector")
                }
            }
        }
    }
}

/// A diff in the chat (#8582): a `raised` box with a `rule`. Its head has the file's icon, the
/// path in `code`, +N −N with their signs in the vouched and failure tints, and Open in Changes.
/// Its lines keep their + and − sign column (`CodeRows`); past 40 lines it folds, with "Show N
/// more lines". Open, it stops at 400 lines and says the rest is in Changes (#9164): every
/// line is a view in one transcript row, and thousands of them froze the window.
struct ChatDiff: View {
    let diff: ToolCallContent.Diff
    var openInChanges: (@MainActor () -> Void)?

    private let language: CodeLanguage?
    /// The rows, from the cache or worked out here; nil for a large edit not worked out yet.
    private let worked: ChatDiffWork?
    /// A large edit's rows, worked out off the main thread (#9201), with the edit they are for.
    @State private var late: (diff: ToolCallContent.Diff, worked: ChatDiffWork)?
    @State private var showsAll = false

    init(diff: ToolCallContent.Diff, openInChanges: (@MainActor () -> Void)? = nil) {
        self.diff = diff
        self.openInChanges = openInChanges
        self.worked = ChatDiffRows.shared.now(diff)
        self.language = CodeLanguage.detect(path: diff.path, firstLine: nil)
    }

    private var current: ChatDiffWork? { worked ?? (late?.diff == diff ? late?.worked : nil) }
    private var rows: [DiffRow] { current?.rows ?? [] }
    private var added: Int { current?.added ?? 0 }
    private var removed: Int { current?.removed ?? 0 }
    private var isNew: Bool { (diff.oldText ?? "").isEmpty && !diff.newText.isEmpty }
    private var isDeleted: Bool { diff.newText.isEmpty && !(diff.oldText ?? "").isEmpty }

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            head
            Paper.rule.frame(height: 1).accessibilityHidden(true)
            if current == nil {
                Text("Working out the changes\u{2026}")
                    .appText(.fine)
                    .foregroundStyle(Paper.secondary)
                    .padding(.horizontal, Paper.Space.m)
                    .padding(.vertical, Paper.Space.s)
                    .task(id: diff) {
                        let diff = diff
                        late = (diff, await ChatDiffRows.shared.aside(diff))
                    }
            } else if rows.isEmpty {
                Text("Only the mode changed")
                    .appText(.fine)
                    .foregroundStyle(Paper.secondary)
                    .padding(.horizontal, Paper.Space.m)
                    .padding(.vertical, Paper.Space.s)
            } else {
                ScrollView(.horizontal, showsIndicators: false) {
                    CodeRows(rows: Array(rows.prefix(ChatLines.diffShown(rows.count, open: showsAll))),
                             language: language, oldText: diff.oldText, newText: diff.newText)
                        .padding(.vertical, 6)
                }
                .textSelection(.enabled)
                if !showsAll, let more = ChatLines.diffMore(rows.count) {
                    Button(more) { showsAll = true }
                        .paperLink()
                        .appText(.fine)
                        .padding(.horizontal, Paper.Space.m)
                        .padding(.bottom, Paper.Space.s)
                } else if showsAll, let rest = ChatLines.diffRest(rows.count, inChanges: openInChanges != nil) {
                    Text(rest)
                        .appText(.fine)
                        .foregroundStyle(Paper.secondary)
                        .monospacedDigit()
                        .padding(.horizontal, Paper.Space.m)
                        .padding(.bottom, Paper.Space.s)
                }
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(Paper.raised, in: RoundedRectangle(cornerRadius: Paper.Radius.card))
        .clipShape(RoundedRectangle(cornerRadius: Paper.Radius.card))
        .overlay(RoundedRectangle(cornerRadius: Paper.Radius.card).strokeBorder(Paper.rule, lineWidth: 1))
    }

    private var head: some View {
        let counts = ChatLines.diffCounts(added: added, removed: removed)
        return HStack(alignment: .firstTextBaseline, spacing: Paper.Space.s) {
            Image(icon: "doc")
                .appText(.fine)
                .foregroundStyle(Paper.secondary)
                .accessibilityHidden(true)
            Text(diff.path)
                .appText(.code)
                .lineLimit(1)
                .truncationMode(.head)
            if isNew {
                Text("new file").appText(.fine).foregroundStyle(Paper.secondary)
            } else if isDeleted {
                Text("deleted").appText(.fine).foregroundStyle(Paper.secondary)
            }
            // No counts until the rows are worked out: not "+0 −0" for a large edit.
            if current != nil {
                HStack(alignment: .firstTextBaseline, spacing: Paper.Space.s) {
                    Text(counts.added)
                        .foregroundStyle(StateTint.vouched.style(or: Paper.secondary))
                    Text(counts.removed)
                        .foregroundStyle(StateTint.failure.style(or: Paper.secondary))
                }
                .appText(.fine)
                // Read as words, not signs (#1724: children ignored before the label).
                .accessibilityElement(children: .ignore)
                .accessibilityLabel("\(added) added, \(removed) removed")
            }
            Spacer(minLength: Paper.Space.s)
            if let openInChanges {
                Button("Open in Changes", action: openInChanges)
                    .paperLink()
                    .appText(.fine)
                    .help("See this edit among everything the agent changed")
                    .fixedSize()
            }
        }
        .monospacedDigit()
        .padding(.horizontal, Paper.Space.m)
        .padding(.vertical, Paper.Space.s)
    }
}

/// An edit's rows, worked out once for each edit (#9201): a row is built again on each pass
/// of the transcript, and a 3,000-line edit took the main thread for seconds each time. A small
/// edit is worked out on the spot; one past `ChatLines.diffAsideLines` off the main thread.
/// It keeps the last 32 edits.
@MainActor
final class ChatDiffRows {
    static let shared = ChatDiffRows()
    private static let most = 32

    private var kept: [ToolCallContent.Diff: ChatDiffWork] = [:]
    private var order: [ToolCallContent.Diff] = []

    /// The edit's rows when they are kept or the edit is small; nil for a large edit not
    /// worked out yet.
    func now(_ diff: ToolCallContent.Diff) -> ChatDiffWork? {
        if let worked = kept[diff] { return worked }
        guard Self.lines(diff) <= ChatLines.diffAsideLines else { return nil }
        let worked = ChatDiffWork(diff)
        keep(worked, for: diff)
        return worked
    }

    /// A large edit's rows, worked out off the main thread and kept.
    func aside(_ diff: ToolCallContent.Diff) async -> ChatDiffWork {
        if let worked = kept[diff] { return worked }
        let worked = await Task.detached(priority: .userInitiated) { ChatDiffWork(diff) }.value
        keep(worked, for: diff)
        return worked
    }

    private func keep(_ worked: ChatDiffWork, for diff: ToolCallContent.Diff) {
        if kept.updateValue(worked, forKey: diff) == nil { order.append(diff) }
        while order.count > Self.most { kept[order.removeFirst()] = nil }
    }

    private static func lines(_ diff: ToolCallContent.Diff) -> Int {
        func count(_ text: String) -> Int { text.utf8.reduce(1) { $1 == 10 ? $0 + 1 : $0 } }
        return count(diff.oldText ?? "") + count(diff.newText)
    }
}

/// An edit's rows and its counts, worked out on any thread (#9201).
struct ChatDiffWork: Sendable {
    let rows: [DiffRow]
    let added: Int
    let removed: Int

    init(_ diff: ToolCallContent.Diff) {
        rows = LineDiff.rows(old: diff.oldText, new: diff.newText)
        var added = 0, removed = 0
        for row in rows {
            switch row.kind {
            case .added: added += 1
            case .removed: removed += 1
            case .context: break
            }
        }
        self.added = added
        self.removed = removed
    }
}

/// A plan's steps on the approved design (#8582): each step has an icon and a word for its
/// state, the step worked now in semibold. Past 12 steps it shows the three done before now and
/// the rest after, with "Show all N steps".
struct PlanSteps: View {
    let plan: Plan
    /// The Mac's Tasks pane (#9094): every step, flush with the pane's edge, and a done step
    /// dimmed, so the steps left stand out. The transcript's record folds a long plan.
    var whole = false
    @State private var showsAll = false

    var body: some View {
        let window = showsAll || whole ? 0..<plan.entries.count : ChatLines.planWindow(plan)
        VStack(alignment: .leading, spacing: Paper.Space.xs) {
            ForEach(Array(window), id: \.self) { index in
                step(plan.entries[index])
            }
            if window.count < plan.entries.count {
                Button("Show all \(plan.entries.count) steps") { showsAll = true }
                    .paperLink()
                    .appText(.fine)
            }
            if plan.state == .withdrawn {
                Text("The agent dropped this plan")
                    .appText(.supporting)
                    .foregroundStyle(Paper.secondary)
            }
        }
        .padding(.leading, whole ? 0 : Paper.Space.l)
        .textSelection(.enabled)
    }

    private func step(_ entry: PlanEntry) -> some View {
        let word = plan.state == .withdrawn ? "Dropped" : ChatLines.stepWord(entry.status)
        return HStack(alignment: .firstTextBaseline, spacing: Paper.Space.s) {
            Image(icon: icon(entry.status))
                .foregroundStyle(entry.status == .pending ? Paper.secondary : Paper.ink)
                .accessibilityHidden(true)
            Text(word)
                .foregroundStyle(Paper.tertiary)
                .frame(minWidth: 36, alignment: .leading)
            Text(entry.content)
                .foregroundStyle(entry.status == .pending || (whole && entry.status == .completed) ? Paper.secondary : Paper.ink)
                .fontWeight(entry.status == .inProgress && plan.state == .current ? .semibold : nil)
                .strikethrough(plan.state == .withdrawn)
        }
        .appText(.supporting)
        // "Done: Read the search code" (#8582). Children ignored, not combined: a label over
        // selectable Text overflows the stack (#1724).
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("\(word): \(entry.content)")
    }

    private func icon(_ status: PlanEntry.Status) -> String {
        switch status {
        case .completed: "checkmark.circle"
        // `loader-circle` has no SF name; the dotted circle is the nearest drawn icon.
        case .inProgress: "circle.dashed"
        case .pending: "circle"
        }
    }
}
