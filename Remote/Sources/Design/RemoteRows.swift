import AgentsKitCore
import SwiftUI

// The Remote's shared rows (#10367, redesign #10358 option A): the two-line session row with a labelled
// state, and the place row with a count. Later pages (#10368–#10373) draw them in place of their own.
// Design tokens only: `Paper` colours, `Paper.Space` steps, `Paper.Metrics` touch sizes.

/// A session's state in words: the dot's colour and a word, so the state is never colour alone (#10358, problem 5).
/// "Waiting" is `RowDot.idle`: waiting on a pull request, checks or agents.
struct RemoteStateLabel: View {
    let dot: RowDot

    /// The word. The one place that says "Waiting" for `idle`.
    static func words(_ dot: RowDot) -> String {
        switch dot {
        case .idle: "Waiting"
        case .gone: "Offline"
        default: dot.words
        }
    }

    /// The word's colour: the tint for a state that has one, `tertiary` for the rest.
    static func colour(_ dot: RowDot) -> Color {
        switch dot {
        case .attention: Paper.rowDotAttention
        case .working: Paper.accent
        case .done: StateTint.vouched.color ?? Paper.tertiary
        case .failed: StateTint.failure.color ?? Paper.tertiary
        case .idle, .gone, .disabled: Paper.tertiary
        }
    }

    var body: some View {
        HStack(spacing: Paper.Space.xs) {
            PaperRowDot(dot: dot)
            Text(Self.words(dot))
                .appText(.fine)
                .foregroundStyle(Self.colour(dot))
                .lineLimit(1)
                .fixedSize()
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(Self.words(dot))
    }
}

/// One session in a list, on two lines (#10358, problems 5 and 23): the title, then
/// "project · machine · age", with the state's dot at the right (no word, #10494). 60 pt high with `radius.row-touch`.
/// One VoiceOver element: the title, the state, then the second line.
///
///     RemoteSessionRow("Split the package in two", project: "pricing/api", machine: "mac", age: "2m", dot: .working)
struct RemoteSessionRow: View {
    let title: String
    var project: String?
    var machine: String?
    var age: String?
    let dot: RowDot
    var isSelected = false

    init(_ title: String, project: String? = nil, machine: String? = nil, age: String? = nil, dot: RowDot,
         isSelected: Bool = false) {
        self.title = title
        self.project = project
        self.machine = machine
        self.age = age
        self.dot = dot
        self.isSelected = isSelected
    }

    /// "pricing/api · mac · 2m": what is there, in that order.
    var detail: String { [project, machine, age].compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: " · ") }

    var body: some View {
        HStack(alignment: .center, spacing: Paper.Space.s) {
            VStack(alignment: .leading, spacing: 2) {
                Text(title)
                    .appText(.reading)
                    .foregroundStyle(dot == .gone ? Paper.secondary : Paper.ink)
                    .lineLimit(1)
                    .truncationMode(.tail)
                if !detail.isEmpty {
                    Text(detail)
                        .appText(.fine)
                        .foregroundStyle(Paper.tertiary)
                        .lineLimit(1)
                        .truncationMode(.middle)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            // The dot alone, at the right as on the Mac (#10494); the word stays in the VoiceOver label.
            PaperRowDot(dot: dot)
                .frame(width: Paper.SidebarRow.mark, height: 16)
        }
        .padding(.horizontal, Paper.Space.m)
        .padding(.vertical, Paper.Space.s)
        .frame(minHeight: Paper.Size.rowHeightTwoLineTouch, alignment: .center)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(isSelected ? Paper.selection : Color.clear,
                    in: RoundedRectangle(cornerRadius: Paper.Radius.rowTouch))
        .contentShape(RoundedRectangle(cornerRadius: Paper.Radius.rowTouch))
        .accessibilityElement(children: .ignore)
        .accessibilityLabel([title, RemoteStateLabel.words(dot), detail].filter { !$0.isEmpty }.joined(separator: ", "))
    }
}

/// One place on the first screen (#10358, problem 4): an icon, the title, a count or a few words
/// ("3", "2 online") where a count means something, and the disclosure chevron. 44 pt high.
/// Nil `count` and `words` draw the chevron alone.
///
///     RemotePlaceRow("Messages", icon: "bubble.left", count: 3)
struct RemotePlaceRow: View {
    let title: String
    let icon: String?
    var count: Int?
    var words: String?
    var isSelected = false
    /// No disclosure chevron: a row that opens a finder, or a sub-entry (#10502).
    var showsChevron = true
    /// A sub-entry under a row that folds (#10502): no icon, its title under the parent's.
    var isIndented = false

    init(_ title: String, icon: String?, count: Int? = nil, words: String? = nil, isSelected: Bool = false,
         showsChevron: Bool = true, isIndented: Bool = false) {
        self.title = title
        self.icon = icon
        self.count = count
        self.words = words
        self.isSelected = isSelected
        self.showsChevron = showsChevron
        self.isIndented = isIndented
    }

    /// What sits before the chevron: the words, else a count above zero, else nothing.
    var trailing: String? {
        if let words, !words.isEmpty { return words }
        if let count, count > 0 { return "\(count)" }
        return nil
    }

    var body: some View {
        HStack(spacing: Paper.Space.s) {
            if let icon {
                Image(icon: icon)
                    .glyph(size: 16)
                    .foregroundStyle(Paper.secondary)
                    .frame(width: Paper.SidebarRow.mark)
            } else if isIndented {
                Color.clear.frame(width: Paper.SidebarRow.mark, height: 1)
            }
            Text(title)
                .appText(.reading)
                .foregroundStyle(Paper.ink)
                .lineLimit(1)
                .frame(maxWidth: .infinity, alignment: .leading)
            if let trailing {
                Text(trailing)
                    .appText(.fine)
                    .monospacedDigit()
                    .foregroundStyle(Paper.tertiary)
                    .lineLimit(1)
                    .fixedSize()
            }
            if showsChevron {
                Image(icon: "chevron.right")
                    .glyph(size: 12)
                    .foregroundStyle(Paper.tertiary)
                    .accessibilityHidden(true)
            }
        }
        .padding(.horizontal, Paper.Space.m)
        .frame(minHeight: Paper.Size.rowHeightTouch)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(isSelected ? Paper.selection : Color.clear,
                    in: RoundedRectangle(cornerRadius: Paper.Radius.rowTouch))
        .contentShape(RoundedRectangle(cornerRadius: Paper.Radius.rowTouch))
        .accessibilityElement(children: .ignore)
        .accessibilityLabel([title, trailing].compactMap { $0 }.joined(separator: ", "))
    }
}

/// What a row's state word is drawn in (#10371): the tint of a state, so the word is never colour alone.
enum RemoteItemTone {
    case ok, working, attention, failure, quiet

    var colour: Color {
        switch self {
        case .ok: StateTint.vouched.color ?? Paper.tertiary
        case .working: Paper.accent
        case .attention: Paper.rowDotAttention
        case .failure: StateTint.failure.color ?? Paper.tertiary
        case .quiet: Paper.tertiary
        }
    }
}

/// One machine, connector, workflow or artifact in a list (#10371, redesign #10358 option A): an icon, the name, a
/// line under it, and the state's word at the right ("Online", "Ready", "On"). 60 pt high like the session row, with
/// `radius.row-touch`. Nil `state` draws no word (an artifact has none); nil `detail` draws one line. One VoiceOver
/// element: the name, the state, then the line.
///
///     RemoteItemRow("linux-1", icon: "server.rack", detail: "1 session", state: ("Online", .ok))
struct RemoteItemRow: View {
    let title: String
    let icon: String
    var detail: String?
    var state: (words: String, tone: RemoteItemTone)?
    /// A trailing note that is not a state, such as an artifact's date.
    var note: String?
    var isSelected = false

    init(_ title: String, icon: String, detail: String? = nil, state: (words: String, tone: RemoteItemTone)? = nil,
         note: String? = nil, isSelected: Bool = false) {
        self.title = title
        self.icon = icon
        self.detail = detail
        self.state = state
        self.note = note
        self.isSelected = isSelected
    }

    var body: some View {
        HStack(alignment: .center, spacing: Paper.Space.s) {
            Image(icon: icon)
                .glyph(size: 16)
                .foregroundStyle(Paper.secondary)
                .frame(width: Paper.SidebarRow.mark)
                .accessibilityHidden(true)
            VStack(alignment: .leading, spacing: 2) {
                Text(title)
                    .appText(.reading)
                    .foregroundStyle(Paper.ink)
                    .lineLimit(1)
                    .truncationMode(.middle)
                if let detail, !detail.isEmpty {
                    Text(detail)
                        .appText(.fine)
                        .foregroundStyle(Paper.tertiary)
                        .lineLimit(2)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            if let state {
                Text(state.words)
                    .appText(.fine)
                    .foregroundStyle(state.tone.colour)
                    .lineLimit(1)
                    .fixedSize()
            } else if let note {
                Text(note)
                    .appText(.fine)
                    .foregroundStyle(Paper.tertiary)
                    .lineLimit(1)
                    .fixedSize()
            }
        }
        .padding(.horizontal, Paper.Space.m)
        .padding(.vertical, Paper.Space.s)
        .frame(minHeight: Paper.Size.rowHeightTwoLineTouch, alignment: .center)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(isSelected ? Paper.selection : Color.clear,
                    in: RoundedRectangle(cornerRadius: Paper.Radius.rowTouch))
        .contentShape(RoundedRectangle(cornerRadius: Paper.Radius.rowTouch))
        .accessibilityElement(children: .ignore)
        .accessibilityLabel([title, state?.words ?? note, detail].compactMap { $0 }.filter { !$0.isEmpty }
            .joined(separator: ", "))
    }
}
