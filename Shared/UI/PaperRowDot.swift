import AgentsKitCore
import SwiftUI

/// The 8 pt dot at the right of a quiet row (#9832, #9943, flag `dot-rows`): one colour per `RowDot`, from
/// the design tokens. Working and Needs You pulse slowly, and are still with Reduce Motion; gone is a grey
/// ring. A row draws it only under `.paperRowDots()`, which the Mac and the Remote (#9838) set
/// while the flag is on.
struct PaperRowDot: View {
    let dot: RowDot

    /// The dot's size.
    static var size: CGFloat { 8 }

    var body: some View {
        Group {
            if dot == .gone || dot == .disabled {
                Circle().strokeBorder(Paper.tertiary, lineWidth: 1.5)
            } else {
                Circle().fill(colour)
            }
        }
        .frame(width: Self.size, height: Self.size)
        .background {
            if let halo {
                // A new halo for each state, so a row that changes state never keeps a stale pulse (#10047).
                PaperRowDotHalo(colour: halo, diameter: Self.size + 6).id(dot)
            }
        }
        .accessibilityHidden(true)
    }

    /// The halo's colour: Working and Needs You pulse the same way (#10047); the other states have none.
    private var halo: Color? {
        switch dot {
        case .working: Paper.lineAccent
        case .attention: Paper.lineAttention
        default: nil
        }
    }

    private var colour: Color {
        switch dot {
        case .attention: Paper.rowDotAttention
        case .working: Paper.accent
        case .idle: Paper.rowDotIdle
        case .gone, .disabled: Paper.tertiary
        case .done: StateTint.vouched.color ?? Paper.tertiary
        case .failed: StateTint.failure.color ?? Paper.tertiary
        }
    }
}

/// The halo behind a pulsing dot (#9832, #10047): it breathes once each 2 s (slow on purpose: a list of
/// pulsing rows must not flicker). With Reduce Motion it is steady.
private struct PaperRowDotHalo: View {
    let colour: Color
    let diameter: CGFloat

    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var pulsing = false

    var body: some View {
        Circle()
            .fill(colour)
            .frame(width: diameter, height: diameter)
            .opacity(reduceMotion ? 1 : (pulsing ? 1 : 0.2))
            .onAppear(perform: start)
            .onChange(of: reduceMotion) { start() }
    }

    private func start() {
        guard !reduceMotion else { pulsing = false; return }
        withAnimation(.easeInOut(duration: 1).repeatForever(autoreverses: true)) { pulsing = true }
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

/// A Needs-you row under quiet rows (#9835, flag `dot-rows`): a dot and the title, the rest in
/// the help tag. Without the flag, the row's own label. The Mac and the Remote (#9838) draw it.
struct QuietNeedRow<Full: View>: View {
    @Environment(\.paperRowDots) private var dotsOn
    let title: String
    var detail: String?
    var place: String?
    var since: Date?
    let dot: RowDot
    /// The glyph drawn in place of the dot with "Differentiate without colour".
    let icon: String
    var isUnread = false
    let state: String
    @ViewBuilder let full: () -> Full

    var body: some View {
        if dotsOn {
            PaperRow(title, place: place, detail: detail, isUnread: isUnread, state: state, startsWithState: true,
                     icon: icon, tint: dot == .failed ? StateTint.failure.color : dot == .idle ? nil : StateTint.attention.color,
                     time: since.map { ActivityWords.short(since: $0) }, dot: dot)
        } else {
            full()
        }
    }
}

extension QuietNeedRow {
    /// An approval's row, or a failed workflow's: red when it failed, else yellow.
    init(approval: Approval, place: String?, @ViewBuilder full: @escaping () -> Full) {
        let failed = approval.kind == .workflowFailed
        self.init(title: approval.title, detail: "\(approval.kindWord) · \(approval.line)", place: place,
                  since: approval.since, dot: failed ? .failed : .attention,
                  icon: failed ? "exclamationmark.triangle" : "checkmark.shield",
                  state: failed ? "stopped working" : "waiting for your approval", full: full)
    }
}
