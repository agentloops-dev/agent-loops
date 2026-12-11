import AgentsKitCore
import SwiftUI

/// What an agent told the person with `notify` (#2805), where it called it, as a Line (#5036):
/// a bell, the title in bold, then the body, the time and what became of the notification.
/// Not a bubble, since the agent did not say it in its reply; not a card, since it has
/// nothing to answer. The web page's "notified" row draws the same.
struct NotifiedLine: View {
    let id: UUID
    let notice: SentNotice
    let at: Date
    /// Lit a moment when a tap on its notification opened the chat here (#2860).
    @Environment(\.highlightedEntry) private var highlighted
    /// Where to say it is once lit: the pane goes to turns, not to the lines in them.
    @Environment(\.revealLine) private var reveal
    @State private var top: CGFloat?
    @State private var revealed = false

    var body: some View {
        // A Line (#5036): the title, then the body, the time and what became of it.
        RecordLine(head: notice.title,
                   detail: ([notice.body].compactMap { $0 }
                            + [at.formatted(date: .omitted, time: .shortened), notice.outcomeText()])
                       .joined(separator: " \u{00B7} "))
        .background {
            RoundedRectangle(cornerRadius: Paper.Radius.control)
                .fill(Color.accentColor.opacity(highlighted == id ? 0.18 : 0))
                .padding(-6)
        }
        .accessibilityElement(children: .combine)
        .onGeometryChange(for: CGFloat.self) { $0.frame(in: .named(TranscriptStack.space)).minY } action: {
            top = $0
            revealIfLit()
        }
        .onChange(of: highlighted == id, initial: true) { _, lit in
            if !lit { revealed = false }
            revealIfLit()
        }
    }

    private func revealIfLit() {
        guard highlighted == id, !revealed, let top else { return }
        revealed = true
        reveal.go(top)
    }
}

extension View {
    /// Lights this row while Find in Chat shows it (#8747). Only a row that can light reads
    /// the highlight (#9207): with the modifier on every row, each highlight change ran
    /// every drawn row, also with the approved design off.
    @ViewBuilder
    func findLit(id: UUID, lights: Bool) -> some View {
        if lights {
            modifier(FindLit(id: id))
        } else {
            self
        }
    }
}

/// A message gone to by Find in Chat, on the approved design (#8747, #8582): on `well`
/// with the 2 pt accent line at its leading edge, while it is the match on show.
/// Put it on with `findLit(id:lights:)`, only on a row that can light (#9207).
struct FindLit: ViewModifier {
    let id: UUID
    @Environment(\.highlightedEntry) private var highlighted

    func body(content: Content) -> some View {
        let lit = highlighted == id
        content
            .background {
                if lit {
                    RoundedRectangle(cornerRadius: Paper.Radius.row)
                        .fill(Paper.well)
                        .overlay(alignment: .leading) {
                            Rectangle().fill(Paper.accent).frame(width: 2)
                        }
                        .padding(-6)
                }
            }
    }
}

/// Takes the pane to a line at a place in the transcript's rows (#2860). In a struct, as
/// `ChatActions` is: a closure alone in the environment is never equal to the last one.
struct LineRevealer {
    var go: @MainActor (CGFloat) -> Void = { _ in }
}

extension EnvironmentValues {
    /// The transcript line just gone to from elsewhere, lit for a moment (#2860).
    @Entry var highlightedEntry: UUID? = nil
    /// Takes the pane to a line at this place in the transcript's rows (#2860).
    @Entry var revealLine = LineRevealer()
}
