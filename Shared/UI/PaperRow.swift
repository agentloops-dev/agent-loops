import AgentsKitCore
import SwiftUI

// The row and the group header of every list (#8722, epic #8718), from the approved row spec
// (#8583 in #8556; `docs/reference/design-system.md`, "Approved (#8556)"). `PaperRow` takes the
// place of `.paperRow()` and `PaperSelectionRow`; each surface changes to it in its own epic.

/// How tall a `PaperRow` is.
enum PaperRowSize: Sendable {
    /// A list row: one line (`row.height` 28), or two (`row.height-two-line` 46) when it has a
    /// second line. The sidebar's session, folder and request rows.
    case list
    /// The reading size: 46 or more, the title in `reading`, the second line in `supporting` on
    /// up to two lines, and a third line for chips. The folder page's and Work's item rows.
    case reading
}

/// What the row's machine and folder let it show. Words and an icon, never opacity or red (#8620).
enum PaperRowAvailability: Equatable, Sendable {
    case available
    /// The machine is offline: the lead is `cloud-off`, the title secondary, the time "build-01 offline".
    case offline(machine: String)
    /// The folder is not on its machine: the lead is `folder-x`, the time "Folder is missing".
    case folderMissing

    /// The words in the trailing place, or nil when the row is available.
    var words: String? {
        switch self {
        case .available: nil
        case .offline(let machine): OfflineRowWords.time(machine: machine)
        case .folderMissing: "Folder is missing"
        }
    }

    /// The icon in the lead's place, or nil when the row is available.
    var icon: String? {
        switch self {
        case .available: nil
        case .offline: OfflineRowWords.icon
        case .folderMissing: "folder.badge.minus"
        }
    }
}

/// A mark after a row's title (icon 12, tertiary): pin, muted, started by a workflow or an
/// agent, a file to see, a priority. `name` is what the help tag and VoiceOver say.
struct PaperRowMark: Hashable, Sendable {
    let icon: String
    let name: String
}

/// The row's lead: one icon of 16 for its state, in a tint or tertiary.
struct PaperRowIcon: View {
    let icon: String
    var tint: Color?
    /// A grey-icon row (#9836) has no colour.
    @Environment(\.paperRowIconGrey) private var grey

    var body: some View {
        Image(icon: icon)
            .foregroundStyle(grey ? Paper.tertiary : tint ?? Paper.tertiary)
    }
}

/// The row's time: `fine`, tertiary, monospaced digits, never cut.
struct PaperRowTime: View {
    let text: String?

    var body: some View {
        if let text {
            Text(text)
                .appText(.fine)
                .monospacedDigit()
                .foregroundStyle(Paper.tertiary)
        }
    }
}

/// One row in a list (#8722): 28 or 46 high on the Mac, 44 or 60 with `radius.row-touch` on
/// iPhone and iPad (#9233, `Paper.Metrics`). A lead mark of 16, the title, the place, at most 3
/// marks and a trailing time or count that is never cut. Hover draws `wash`; selection draws
/// `selection`; a drop target draws a 2 pt accent
/// line inside the edge. One VoiceOver element: the title, then the state, place and time.
///
///     PaperRow("Add Apple Pay to checkout", place: "shop-web", icon: "checkmark", time: "4 min")
///         .paperRowSelected(isSelected)
struct PaperRow<Lead: View, Trailing: View, Footer: View>: View {
    let title: String
    var place: String?
    var placeOnDetail: Bool
    var detail: String?
    /// The second line ends with a clock counting up from this moment ("0:37", "1:02:10"),
    /// which the system redraws on its own: no timer, and no body each second (#9204).
    var detailSince: Date?
    var marks: [PaperRowMark]
    var isUnread: Bool
    var level: Int
    var size: PaperRowSize
    var availability: PaperRowAvailability
    /// What VoiceOver says after the title (the state); the row adds the place and the time.
    var state: String?
    /// Says the second line first, as a card does: a row that waits on you (#8581).
    var startsWithState: Bool
    let lead: Lead
    let trailing: Trailing
    let footer: Footer
    /// For VoiceOver: the trailing words, when the trailing view is not `PaperRowTime`.
    var trailingWords: String?
    var titleLines = 1
    /// The row's dot (#9832): under `.paperRowDots()` a row with one is the dot and the title,
    /// and the rest moves to the help tag. Nil keeps the full row.
    var dot: RowDot?
    /// The time a quiet row's help tag says, when its trailing view is not `PaperRowTime`.
    var helpTime: String?
    /// The icon and help for a quiet session row's pull requests.
    var pullRequest: SessionPulls.Mark?
    /// An editor drawn in place of the title (#10461): a rename keeps the row and its dot.
    var titleEditor: AnyView?
    /// A view just right of the title (#10479): a page row's fold chevron.
    var titleAccessory: AnyView?

    @Environment(\.paperRowSelected) private var isSelected
    @Environment(\.paperRowDropTarget) private var isDropTarget
    @Environment(\.paperRowMatch) private var matchWords
    @Environment(\.paperRowTree) private var tree
    @Environment(\.paperInteraction) private var interaction
    @Environment(\.paperRowDots) private var dotsOn
    @Environment(\.paperRowIcons) private var iconsOn
    @Environment(\.accessibilityDifferentiateWithoutColor) private var withoutColour
    @State private var hovering = false

    /// The most marks a row shows; the others are in its help tag.
    static var maxMarks: Int { 3 }
    /// The most levels a row goes in (#835).
    static var maxLevel: Int { 3 }
    /// One level's indent.
    static var indent: CGFloat { 16 }

    init(_ title: String, place: String? = nil, detail: String? = nil, marks: [PaperRowMark] = [],
         isUnread: Bool = false, level: Int = 0, size: PaperRowSize = .list,
         availability: PaperRowAvailability = .available, state: String? = nil, startsWithState: Bool = false,
         trailingWords: String? = nil, detailSince: Date? = nil, placeOnDetail: Bool = false, titleLines: Int = 1,
         dot: RowDot? = nil, helpTime: String? = nil, pullRequest: SessionPulls.Mark? = nil, titleEditor: AnyView? = nil, titleAccessory: AnyView? = nil,
         @ViewBuilder lead: () -> Lead, @ViewBuilder trailing: () -> Trailing, @ViewBuilder footer: () -> Footer) {
        self.titleEditor = titleEditor
        self.titleAccessory = titleAccessory
        self.dot = dot
        self.helpTime = helpTime
        self.pullRequest = pullRequest
        self.detailSince = detailSince
        self.titleLines = titleLines
        self.title = title
        self.place = place
        self.placeOnDetail = placeOnDetail
        self.detail = detail
        self.marks = marks
        self.isUnread = isUnread
        self.level = level
        self.size = size
        self.availability = availability
        self.state = state
        self.startsWithState = startsWithState
        self.trailingWords = trailingWords
        self.lead = lead()
        self.trailing = trailing()
        self.footer = footer()
    }

    private func detailText(_ detail: String) -> Text {
        guard let detailSince else { return Text(detail) }
        let clock = Text(timerInterval: detailSince...Date.distantFuture, countsDown: false)
        return detail.isEmpty ? clock : Text("\(detail) · \(clock)")
    }

    private var isHovered: Bool { hovering || interaction == .hover }
    private var isReading: Bool { size == .reading }
    private var shownMarks: [PaperRowMark] { Array(marks.prefix(Self.maxMarks)) }
    private var clampedLevel: Int { min(max(level, 0), Self.maxLevel) }
    /// The dot and the title only (#9832): the list asks for it and the row has a dot.
    private var isQuiet: Bool { dotsOn && dot != nil && !isReading }
    /// A grey icon and the title only (#9836): the list asks for it and the row has no status.
    private var isIconRow: Bool { iconsOn && dot == nil && !isReading }
    /// The second line, which a quiet row keeps for its help tag.
    private var shownDetail: String? { isQuiet || isIconRow ? nil : detail }
    private var isGone: Bool { availability != .available || (isQuiet && dot == .gone) }

    var body: some View {
        Group {
            if isQuiet || isIconRow { quietRow } else { fullRow }
        }
        .padding(.leading, isReading ? 10 : Paper.Space.s)
        .padding(.leading, tree.map { CGFloat(max($0.depth, 0)) * Self.indent } ?? CGFloat(clampedLevel) * Self.indent)
        .padding(.trailing, isReading ? 10 : Paper.Space.s)
        .padding(.top, isReading ? Paper.Space.s : (shownDetail == nil ? 0 : 6))
        .padding(.bottom, isReading ? Paper.Space.s : (shownDetail == nil ? 0 : 6))
        .frame(minHeight: minHeight, alignment: shownDetail == nil && !isReading ? .center : .top)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background { surface }
        .overlay {
            if isDropTarget {
                RoundedRectangle(cornerRadius: Paper.Metrics.current.rowRadius)
                    .strokeBorder(Paper.accent, lineWidth: 2)
            }
        }
        .contentShape(RoundedRectangle(cornerRadius: Paper.Metrics.current.rowRadius))
        .onHover { inside in
            // `motion.quick` in, no animation out.
            if inside {
                withAnimation(Paper.Motion.quick) { hovering = true }
            } else {
                hovering = false
            }
        }
        .help(helpTag)
        // While a title is edited its field must stay reachable, to VoiceOver too (#10461).
        .accessibilityElement(children: titleEditor == nil ? .ignore : .contain)
        .accessibilityLabel(accessibilityWords)
        .accessibilityAddTraits(isSelected ? .isSelected : [])
    }

    /// The title on the left and the dot (or, with "Differentiate without colour", the state
    /// glyph) on the right (#9943, #9836). An open pull request puts one icon between them. The
    /// trailing view (a lead's fold count) shows only on hover. A row with no status is a grey
    /// icon and the title, and nothing at its end (#9836).
    private var quietRow: some View {
        HStack(alignment: .center, spacing: Paper.Space.s) {
            if let tree { treeChevron(tree) }
            if isIconRow {
                leadMark.environment(\.paperRowIconGrey, true)
            }
            if let titleEditor {
                titleEditor.appText(.supporting).layoutPriority(0)
            } else {
                PaperRowMatch.title(title, words: matchWords)
                    .appText(.supporting)
                    .fontWeight(isUnread ? .semibold : .regular)
                    .foregroundStyle(isGone ? Paper.secondary : Paper.ink)
                    .lineLimit(1)
                    .truncationMode(.tail)
                    .layoutPriority(0)
            }
            titleAccessory
            Spacer(minLength: 0)
            if isQuiet {
                if isHovered {
                    trailing
                        .fixedSize()
                        .layoutPriority(1)
                }
                if let pullRequest {
                    // The row's label says it (`accessibilityWords`); the row ignores its children.
                    Image(icon: pullRequest.state == .merged ? "arrow.triangle.merge" : "arrow.triangle.pull")
                        .foregroundStyle(pullTint(pullRequest.state))
                        .glyph(size: 12)
                        .frame(width: 12, height: 16)
                        .layoutPriority(1)
                }
                Group {
                    if withoutColour {
                        leadMark
                    } else if let dot {
                        PaperRowDot(dot: dot)
                            .frame(width: Paper.SidebarRow.mark, height: 16)
                    }
                }
                .layoutPriority(1)
            }
        }
    }

    private var fullRow: some View {
        HStack(alignment: isReading || detail != nil ? .top : .center, spacing: 6) {
            if let tree { treeChevron(tree) }
            leadMark
            VStack(alignment: .leading, spacing: isReading ? Paper.Space.xs : 2) {
                HStack(spacing: Paper.Space.s) {
                    PaperRowTitleLine(placeShare: 0.4, wrapsTitle: titleLines > 1) {
                        if let titleEditor {
                            titleEditor.appText(isReading ? .reading : .supporting)
                        } else {
                        PaperRowMatch.title(title, words: matchWords)
                            .appText(isReading ? .reading : .supporting)
                            .fontWeight(isUnread ? .semibold : .regular)
                            .foregroundStyle(availability == .available ? Paper.ink : Paper.secondary)
                            .lineLimit(titleLines)
                            .truncationMode(.tail)
                        }
                        if let place, !placeOnDetail {
                            Text(place)
                                .appText(.fine)
                                .foregroundStyle(Paper.tertiary)
                                .lineLimit(1)
                                .truncationMode(.tail)
                        }
                    }
                    .layoutPriority(0)
                    titleAccessory
                    if !shownMarks.isEmpty {
                        HStack(spacing: Paper.Space.xs) {
                            ForEach(shownMarks, id: \.self) { mark in
                                Image(icon: mark.icon)
                                    .glyph(size: 12)
                                    .foregroundStyle(Paper.tertiary)
                            }
                        }
                        .fixedSize()
                    }
                    Spacer(minLength: 0)
                    trailingPart
                        .fixedSize()
                        .layoutPriority(1)
                }
                if let detail {
                    if placeOnDetail, let place {
                        PaperRowTitleLine(placeShare: 0.4) {
                            detailLine(detail)
                            Text(place)
                                .appText(.fine)
                                .foregroundStyle(Paper.secondary)
                                .lineLimit(1)
                                .padding(.horizontal, Paper.Space.xs)
                                .background(Paper.wash, in: Capsule())
                        }
                    } else {
                        detailLine(detail)
                    }
                }
                footer
            }
        }
    }

    private func detailLine(_ detail: String) -> some View {
        detailText(detail)
            .appText(isReading ? .supporting : .fine)
            .foregroundStyle(Paper.secondary)
            .lineLimit(isReading ? 2 : 1)
            .truncationMode(.tail)
            .fixedSize(horizontal: false, vertical: true)
    }

    private var minHeight: CGFloat {
        let metrics = Paper.Metrics.current
        return isReading || shownDetail != nil ? metrics.rowHeightTwoLine : metrics.rowHeight
    }

    /// A tree row's chevron (#8748): 10 wide, turned down when open, and room kept for it on a
    /// row that does not fold, so the names of one level line up.
    private func treeChevron(_ tree: PaperRowTree) -> some View {
        Image(icon: "chevron.right")
            .glyph(size: 10)
            .foregroundStyle(Paper.tertiary)
            .rotationEffect(.degrees(tree.isOpen == true ? 90 : 0))
            .opacity(tree.isOpen == nil ? 0 : 1)
            .frame(width: 10)
            .accessibilityHidden(true)
    }

    @ViewBuilder private var leadMark: some View {
        Group {
            if let icon = availability.icon {
                PaperRowIcon(icon: icon)
            } else {
                lead
            }
        }
        .glyph(size: 16)
        .frame(width: Paper.SidebarRow.mark, height: isReading ? 20 : 16)
    }

    @ViewBuilder private var trailingPart: some View {
        if let words = availability.words {
            PaperRowTime(text: words)
        } else {
            trailing
        }
    }

    @ViewBuilder private var surface: some View {
        if isSelected {
            RoundedRectangle(cornerRadius: Paper.Metrics.current.rowRadius).fill(Paper.selection)
#if os(macOS)
                .background { SidebarHighlightOff(inRow: true).allowsHitTesting(false).accessibilityHidden(true) }
#endif
        } else if isHovered {
            RoundedRectangle(cornerRadius: Paper.Metrics.current.rowRadius).fill(Paper.wash)
        }
    }

    private var helpTag: String {
        guard isQuiet || isIconRow else {
            let hidden = marks.dropFirst(Self.maxMarks).map(\.name)
            return ([title] + hidden).joined(separator: "\n")
        }
        return Self.quietHelpTag(title: title, detail: detail, place: place, availability: availability,
                                 trailingWords: isIconRow ? nil : helpTime ?? trailingWords,
                                 marks: marks.map(\.name) + [pullRequest?.words].compactMap { $0 })
    }

    /// A quiet row's help tag (#9832): what the row lost. The title; the line; then the folder,
    /// the time and the marks on one line.
    static func quietHelpTag(title: String, detail: String?, place: String?, availability: PaperRowAvailability,
                             trailingWords: String?, marks: [String]) -> String {
        var lines = [title]
        // The en dash that holds a session row's second line says nothing (#8914).
        if let detail, !detail.isEmpty, detail != "\u{2013}" { lines.append(detail) }
        let foot = [place, availability.words ?? trailingWords].compactMap { $0 }.filter { !$0.isEmpty } + marks
        if !foot.isEmpty { lines.append(foot.joined(separator: " · ")) }
        return lines.joined(separator: "\n")
    }

    private func pullTint(_ state: SessionPulls.State) -> Color {
        switch state {
        // Green only for one that can merge now; two greys for the rest (#10249).
        case .ready: Paper.forgeFillOpen
        case .open: Paper.secondary
        case .draft: Paper.forgeFillDraft
        case .merged: Paper.forgeFillDone
        }
    }

    private var accessibilityWords: String {
        var parts = [title]
        if let state { parts.append(state) }
        // The en dash that holds a session row's second line says nothing (#8914).
        if let detail, detail != "\u{2013}" { parts.append(detail) }
        parts += marks.map(\.name)
        if let pullRequest { parts.append(pullRequest.words) }
        if let place { parts.append(place) }
        switch availability {
        case .available: break
        case .offline(let machine): parts.append(OfflineRowWords.spoken(machine: machine))
        case .folderMissing: parts.append("folder is missing")
        }
        if let trailingWords { parts.append(trailingWords) }
        if startsWithState, let state {
            parts.removeAll { $0 == state }
            parts.insert(state, at: 0)
        }
        return parts.joined(separator: ", ")
    }
}

extension PaperRow where Footer == EmptyView {
    /// A row with a lead and a trailing view of its own (a lead's fold count, a ring).
    init(_ title: String, place: String? = nil, detail: String? = nil, marks: [PaperRowMark] = [],
         isUnread: Bool = false, level: Int = 0, size: PaperRowSize = .list,
         availability: PaperRowAvailability = .available, state: String? = nil, startsWithState: Bool = false,
         trailingWords: String? = nil, detailSince: Date? = nil, placeOnDetail: Bool = false, dot: RowDot? = nil,
         helpTime: String? = nil, pullRequest: SessionPulls.Mark? = nil, titleEditor: AnyView? = nil, titleAccessory: AnyView? = nil,
         @ViewBuilder lead: () -> Lead, @ViewBuilder trailing: () -> Trailing) {
        self.init(title, place: place, detail: detail, marks: marks, isUnread: isUnread, level: level, size: size,
                  availability: availability, state: state, startsWithState: startsWithState,
                  trailingWords: trailingWords, detailSince: detailSince, placeOnDetail: placeOnDetail, dot: dot,
                  helpTime: helpTime, pullRequest: pullRequest, titleEditor: titleEditor, titleAccessory: titleAccessory,
                  lead: lead, trailing: trailing, footer: { EmptyView() })
    }
}

extension PaperRow where Trailing == PaperRowTime, Footer == EmptyView {
    /// A row whose trailing place is its last activity: "now", "4 min", "Tue".
    init(_ title: String, place: String? = nil, detail: String? = nil, marks: [PaperRowMark] = [],
         isUnread: Bool = false, level: Int = 0, size: PaperRowSize = .list,
         availability: PaperRowAvailability = .available, state: String? = nil, startsWithState: Bool = false,
         time: String?, dot: RowDot? = nil, @ViewBuilder lead: () -> Lead) {
        self.init(title, place: place, detail: detail, marks: marks, isUnread: isUnread, level: level, size: size,
                  availability: availability, state: state, startsWithState: startsWithState, trailingWords: time,
                  dot: dot, lead: lead, trailing: { PaperRowTime(text: time) }, footer: { EmptyView() })
    }
}

extension PaperRow where Lead == PaperRowIcon, Trailing == PaperRowTime, Footer == EmptyView {
    /// The usual row: an icon for its state (`tint` nil is tertiary) and the time.
    init(_ title: String, place: String? = nil, detail: String? = nil, marks: [PaperRowMark] = [],
         isUnread: Bool = false, level: Int = 0, size: PaperRowSize = .list,
         availability: PaperRowAvailability = .available, state: String? = nil, startsWithState: Bool = false,
         icon: String, tint: Color? = nil, time: String?, dot: RowDot? = nil) {
        self.init(title, place: place, detail: detail, marks: marks, isUnread: isUnread, level: level, size: size,
                  availability: availability, state: state, startsWithState: startsWithState, time: time, dot: dot,
                  lead: { PaperRowIcon(icon: icon, tint: tint) })
    }
}

/// The title and the place on one line: the place keeps at most `placeShare` of the width, and
/// the title takes the rest and is cut at its end (#936).
private struct PaperRowTitleLine: Layout {
    let placeShare: CGFloat
    var wrapsTitle = false
    var spacing: CGFloat = Paper.Space.s

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        let frames = place(in: proposal.width, subviews: subviews)
        let height = zip(subviews, frames).enumerated().map { index, pair in
            let (subview, width) = pair
            let size: ProposedViewSize = wrapsTitle && index == 0 ? .init(width: width, height: nil) : .unspecified
            return subview.sizeThatFits(size).height
        }.max() ?? 0
        return CGSize(width: frames.reduce(0) { $0 + $1 } + (subviews.count > 1 ? spacing : 0), height: height)
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        let widths = place(in: bounds.width, subviews: subviews)
        var x = bounds.minX
        for (subview, width) in zip(subviews, widths) {
            subview.place(at: CGPoint(x: x, y: bounds.midY), anchor: .leading,
                          proposal: ProposedViewSize(width: width, height: bounds.height))
            x += width + spacing
        }
    }

    /// The widths of the title and the place.
    private func place(in width: CGFloat?, subviews: Subviews) -> [CGFloat] {
        let ideal = subviews.map { $0.sizeThatFits(.unspecified).width }
        guard let width, width.isFinite else { return ideal }
        guard ideal.count > 1 else { return [min(ideal.first ?? 0, width)] }
        let room = max(width - spacing, 0)
        let place = min(ideal[1], room * placeShare)
        let title = min(ideal[0], room - place)
        return [title, place]
    }
}

extension EnvironmentValues {
    /// Set by the list on its chosen row to draw the `selection` fill.
    @Entry var paperRowSelected = false
    /// Set by the list on the row a drag is over: the 2 pt accent line.
    @Entry var paperRowDropTarget = false
    /// Set by a list under a search (#8739): the words its rows' titles show as a match.
    @Entry var paperRowMatch = ""
    @Entry var paperRowTree: PaperRowTree?
}

/// Where a row sits in a tree (#8583: "a tree indents 16 a level"). `isOpen` is nil for a row
/// that does not fold, such as a file.
struct PaperRowTree: Equatable, Sendable {
    var depth: Int
    var isOpen: Bool?
}

/// A search match in a row's title (#8583, #8739): the words semibold on `well`, with the
/// accent line under them. The rest of the title is as it was.
enum PaperRowMatch {
    static func title(_ title: String, words: String) -> Text {
        let words = words.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !words.isEmpty,
              let found = title.range(of: words, options: [.caseInsensitive, .diacriticInsensitive]) else {
            return Text(title)
        }
        var match = AttributedString(title[found])
        match.backgroundColor = Paper.well
        let marked = Text(match).fontWeight(.semibold).underline(true, color: Paper.accent)
        return Text("\(String(title[..<found.lowerBound]))\(marked)\(String(title[found.upperBound...]))")
    }
}

extension View {
    /// Draws a `PaperRow` (or a `PaperGroupHeader`) as the chosen row.
    func paperRowSelected(_ isSelected: Bool = true) -> some View {
        environment(\.paperRowSelected, isSelected)
    }

    /// Draws the words of a search as a match in the titles of the `PaperRow`s in it (#8739).
    func paperRowMatch(_ words: String) -> some View {
        environment(\.paperRowMatch, words)
    }

    /// Draws a `PaperRow` as a row of a tree (#8748, the inspector's Files and Changes): indented
    /// 16 a level with no limit on the levels, and a chevron before its lead.
    func paperRowTree(depth: Int, isOpen: Bool?) -> some View {
        environment(\.paperRowTree, PaperRowTree(depth: depth, isOpen: isOpen))
    }

    /// Draws a `PaperRow` or a `PaperGroupHeader` as the place a drag would drop on.
    func paperRowDropTarget(_ isTarget: Bool = true) -> some View {
        environment(\.paperRowDropTarget, isTarget)
    }
}

// MARK: - Group header

/// A group header in a list (#8722): 28 pt (44 on iPhone and iPad, #9233), the `label` step, a chevron of 12 in the 16 pt lead
/// column, the count on the right, sentence case. Projects in `ink`, folders and smart groups in
/// `secondary`, Needs you in `tint.attention` (the only yellow header; it never folds). On hover,
/// New Session (+) and the menu (…) take the count's place. Folded, its contents show on one line.
/// Put `PaperGroupHeader.gap` between groups.
struct PaperGroupHeader<MenuItems: View>: View {
    enum Kind: Sendable {
        case project, folder, smart, needsYou
    }

    let title: String
    let kind: Kind
    private let expansion: Binding<Bool>?
    var count: Int?
    /// What a folded group holds, on one line: "1 working · 1 unread".
    var summary: String?
    /// How many of its sessions wait on you: the hand and the number, first, when folded.
    var needsYouCount: Int
    var isPinned: Bool
    var availability: PaperRowAvailability
    var onNewSession: (() -> Void)?
    /// The chevron just right of the title, not in the lead column (#10479).
    var chevronAfterTitle = false
    /// The menu is always drawn, not on hover only (#10479): a Group by menu must be plain to find.
    var menuAlwaysShown = false
    /// Something in the group needs you (#10501): an orange dot, drawn only while the group is folded.
    var needsYouDot = false
    let menu: MenuItems

    @Environment(\.paperRowDropTarget) private var isDropTarget
    @Environment(\.paperInteraction) private var interaction
    @State private var hovering = false

    /// Between one group and the next.
    static var gap: CGFloat { Paper.Space.s }

    init(_ title: String, kind: Kind, isExpanded: Binding<Bool>?, count: Int? = nil, summary: String? = nil,
         needsYouCount: Int = 0, isPinned: Bool = false, availability: PaperRowAvailability = .available,
         onNewSession: (() -> Void)? = nil, @ViewBuilder menu: () -> MenuItems) {
        self.title = title
        self.kind = kind
        expansion = isExpanded
        self.count = count
        self.summary = summary
        self.needsYouCount = needsYouCount
        self.isPinned = isPinned
        self.availability = availability
        self.onNewSession = onNewSession
        self.menu = menu()
    }

    private var isHovered: Bool { hovering || interaction == .hover }
    private var folds: Bool { expansion != nil && kind != .needsYou }
    private var isExpanded: Bool { expansion?.wrappedValue ?? true }
    private var isFolded: Bool { folds && !isExpanded }
    private var hasMenu: Bool { MenuItems.self != EmptyView.self }

    /// This header with its chevron just right of the title (#10479).
    func chevronAfterTitle(_ on: Bool = true) -> Self {
        var copy = self
        copy.chevronAfterTitle = on
        return copy
    }

    /// This header with its menu always drawn (#10479).
    func menuAlwaysShown(_ on: Bool = true) -> Self {
        var copy = self
        copy.menuAlwaysShown = on
        return copy
    }

    /// This header with an orange dot while folded (#10501), so a needs-you in it is never hidden.
    func needsYouDot(_ on: Bool = true) -> Self {
        var copy = self
        copy.needsYouDot = on
        return copy
    }

    private var chevron: some View {
        Image(icon: "chevron.right")
            .glyph(size: 12)
            .foregroundStyle(Paper.tertiary)
            .rotationEffect(.degrees(isExpanded ? 90 : 0))
    }

    private var titleColour: Color {
        switch kind {
        case .project: Paper.ink
        case .folder, .smart: Paper.secondary
        case .needsYou: StateTint.attention.color ?? Paper.ink
        }
    }

    var body: some View {
        if let expansion {
            heading
                .contentShape(RoundedRectangle(cornerRadius: Paper.Metrics.current.rowRadius))
                .onTapGesture { toggle(expansion) }
                .onHover { inside in
                    if inside {
                        withAnimation(Paper.Motion.quick) { hovering = true }
                    } else {
                        hovering = false
                    }
                }
                .accessibilityAction { toggle(expansion) }
        } else {
            heading
        }
    }

    private var heading: some View {
        HStack(spacing: 6) {
            Group {
                if folds, !chevronAfterTitle { chevron }
            }
            .frame(width: Paper.SidebarRow.mark)
            Text(title)
                .appText(.label)
                .foregroundStyle(titleColour)
                .lineLimit(1)
                .truncationMode(.tail)
            if folds, chevronAfterTitle { chevron }
            if isFolded, let summary {
                Text(summary)
                    .appText(.fine)
                    .foregroundStyle(Paper.tertiary)
                    .lineLimit(1)
                    .truncationMode(.tail)
            }
            Spacer(minLength: Paper.Space.s)
            trailing
                .fixedSize()
        }
        .padding(.horizontal, Paper.Space.s)
        // A minimum, so a large text size makes the header grow and never cuts its words (#9233).
        .frame(minHeight: Paper.Metrics.current.rowHeight)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background {
            if isHovered {
                RoundedRectangle(cornerRadius: Paper.Metrics.current.rowRadius).fill(Paper.wash)
            }
        }
        .overlay {
            if isDropTarget {
                RoundedRectangle(cornerRadius: Paper.Metrics.current.rowRadius)
                    .strokeBorder(Paper.accent, lineWidth: 2)
            }
        }
        .accessibilityElement(children: .combine)
        .accessibilityLabel(accessibilityWords)
        .accessibilityAddTraits(.isHeader)
    }

    private func toggle(_ expansion: Binding<Bool>) {
        guard folds else { return }
        withAnimation(Paper.Motion.standard) { expansion.wrappedValue.toggle() }
    }

    @ViewBuilder private var trailing: some View {
        if isHovered || (menuAlwaysShown && hasMenu), onNewSession != nil || hasMenu {
            HStack(spacing: Paper.Space.xs) {
                if let onNewSession {
                    Button(action: onNewSession) {
                        Label("New Session", icon: "plus").labelStyle(.iconOnly)
                    }
                    .help("New Session")
                }
                if hasMenu {
                    Menu {
                        menu
                    } label: {
                        Label("More", icon: "ellipsis").labelStyle(.iconOnly)
                    }
                    .menuIndicator(.hidden)
                    .fixedSize()
                    .help("More")
                }
            }
            .paperIconButton()
            .glyph(size: 12)
            .foregroundStyle(Paper.secondary)
        } else {
            HStack(spacing: Paper.Space.xs) {
                if let words = availability.words, let icon = availability.icon {
                    Image(icon: icon).glyph(size: 12)
                    Text(words).appText(.fine)
                } else {
                    if isFolded, needsYouDot {
                        Circle().fill(StateTint.warning.color ?? Paper.tertiary).frame(width: 8, height: 8)
                    }
                    if isFolded, needsYouCount > 0 {
                        HStack(spacing: 2) {
                            Image(icon: "hand.raised").glyph(size: 12)
                            Text("\(needsYouCount)").appText(.fine).monospacedDigit()
                        }
                        .foregroundStyle(StateTint.attention.color ?? Paper.tertiary)
                    }
                    if isPinned {
                        Image(icon: "pin").glyph(size: 12)
                    }
                    if let count {
                        Text("\(count)").appText(.fine).monospacedDigit()
                    }
                }
            }
            .foregroundStyle(Paper.tertiary)
        }
    }

    private var accessibilityWords: String {
        var parts = [title]
        if let count { parts.append(count == 1 ? "1 session" : "\(count) sessions") }
        if isFolded, needsYouCount > 0 { parts.append("\(needsYouCount) need you") }
        if isFolded, needsYouDot { parts.append("needs you") }
        if let summary { parts.append(summary.replacingOccurrences(of: " · ", with: ", ")) }
        if isPinned { parts.append("pinned") }
        switch availability {
        case .available: break
        case .offline(let machine): parts.append(OfflineRowWords.spoken(machine: machine))
        case .folderMissing: parts.append("folder is missing")
        }
        if folds { parts.append(isExpanded ? "expanded" : "collapsed") }
        return parts.joined(separator: ", ")
    }
}

extension PaperGroupHeader where MenuItems == EmptyView {
    /// A header with no menu. Omit the expansion binding for a fixed heading.
    init(_ title: String, kind: Kind, isExpanded: Binding<Bool>? = nil, count: Int? = nil, summary: String? = nil,
         needsYouCount: Int = 0, isPinned: Bool = false, availability: PaperRowAvailability = .available,
         onNewSession: (() -> Void)? = nil) {
        self.init(title, kind: kind, isExpanded: isExpanded, count: count, summary: summary,
                  needsYouCount: needsYouCount, isPinned: isPinned, availability: availability,
                  onNewSession: onNewSession, menu: { EmptyView() })
    }
}
