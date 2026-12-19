import AgentsKitCore
import SwiftUI

/// The 8 pt dot at the right of a quiet row (#9832, #9943, flag `dot-rows`): one colour per `RowDot`, from
/// the design tokens. Working pulses slowly, and is still with Reduce Motion; gone is a grey
/// ring. A row draws it only under `.paperRowDots()`, which only the Mac sets until the port
/// epic, so the Remote keeps its row.
struct PaperRowDot: View {
    let dot: RowDot

    /// The dot's size.
    static var size: CGFloat { 8 }

    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var pulsing = false

    var body: some View {
        Group {
            if dot == .gone {
                Circle().strokeBorder(Paper.tertiary, lineWidth: 1.5)
            } else {
                Circle().fill(colour)
            }
        }
        .frame(width: Self.size, height: Self.size)
        .background {
            if dot == .working {
                // A halo that breathes once each 2 s (`motion` is slow on purpose: a list of
                // working rows must not flicker). Still with Reduce Motion.
                Circle()
                    .fill(Paper.lineAccent)
                    .frame(width: Self.size + 6, height: Self.size + 6)
                    .opacity(reduceMotion ? 1 : (pulsing ? 1 : 0.2))
            }
        }
        .onAppear {
            guard dot == .working, !reduceMotion else { return }
            withAnimation(.easeInOut(duration: 1).repeatForever(autoreverses: true)) { pulsing = true }
        }
        .accessibilityHidden(true)
    }

    private var colour: Color {
        switch dot {
        case .attention: StateTint.attention.color ?? Paper.accent
        case .working: Paper.accent
        case .idle, .gone: Paper.tertiary
        case .done: StateTint.vouched.color ?? Paper.tertiary
        case .failed: StateTint.failure.color ?? Paper.tertiary
        }
    }
}

extension EnvironmentValues {
    /// Set by a list whose rows are a dot and the title (#9832, flag `dot-rows`).
    @Entry var paperRowDots = false
    /// Set by a list whose rows without status are a grey icon and the title (#9836).
    @Entry var paperRowIcons = false
    /// Set by a grey-icon row on its lead: a `PaperRowIcon` drops its tint (#9836).
    @Entry var paperRowIconGrey = false
}

extension View {
    /// Draws each `PaperRow` in it that has a `dot` as the dot and the title (#9832): the
    /// line, the place, the time and the marks move to the help tag.
    func paperRowDots(_ isOn: Bool = true) -> some View {
        environment(\.paperRowDots, isOn)
    }

    /// Draws every `PaperRow` in it as one mark and the title (#9836): a row with a `dot` as
    /// the title and the dot at the right; a row without as a grey icon and the title, with no
    /// count and no colour. Trouble on a page shows on the rail's badge and on the page.
    func paperRowQuiet(_ isOn: Bool = true) -> some View {
        environment(\.paperRowDots, isOn).environment(\.paperRowIcons, isOn)
    }
}

/// A quiet list's loading row (#9832): a grey bar where the title will be and a grey dot, no
/// spinner. Not a VoiceOver element: the list says it loads once.
struct PaperRowSkeleton: View {
    /// How much of the row the bar takes, so the rows do not look like one block.
    var share: CGFloat = 0.7

    var body: some View {
        HStack(spacing: Paper.Space.s) {
            GeometryReader { box in
                Capsule()
                    .fill(Paper.wash)
                    .frame(width: box.size.width * share, height: 10)
                    .frame(maxHeight: .infinity)
            }
            // The dot is at the row's right, as on a drawn row (#9943).
            PaperRowDot(dot: .idle)
                .frame(width: Paper.SidebarRow.mark, height: 16)
        }
        .padding(.horizontal, Paper.Space.s)
        .frame(height: Paper.Metrics.current.rowHeight)
        .accessibilityHidden(true)
    }
}
