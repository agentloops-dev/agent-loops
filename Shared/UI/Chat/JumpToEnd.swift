import SwiftUI

/// The way back to the live end of a conversation.
///
/// Shown only when it would do something: there is more transcript than pane, and the
/// reader is not following the end. No colour — the house rule is that colour means
/// something has gone wrong, and being three screens up a conversation is not something
/// going wrong. One arrow and nothing else (#1515): it does not say what arrived or
/// where a question waits, so it has no state to get wrong.
struct JumpToEnd: View {
    /// The approved design's Go to the End (#8582, #8747): a round level-1 button, 28 across.
    var round = false
    let go: () -> Void

    #if os(iOS)
    private static let touch: CGFloat = 1.4
    #else
    private static let touch: CGFloat = 1
    #endif

    var body: some View {
        if round { roundButton } else { capsule }
    }

    private var roundButton: some View {
        Button(action: go) {
            Image(icon: "arrow.down")
                .glyph(size: 12, weight: .semibold)
                .frame(width: 28 * Self.touch, height: 28 * Self.touch)
                .contentShape(Circle())
        }
        .paperIconButton()
        .fixedSize()
        .paperRaised(in: Circle())
        .help("Go to the End (⌘↓)")
        .accessibilityLabel("Go to the End")
    }

    private var capsule: some View {
        Button(action: go) {
            Image(icon: "arrow.down")
                // Decorative: a glyph in a capsule, not text (FR-015).
                .glyph(size: 10, weight: .semibold)
                // A thumb, not a pointer, on a touch screen: the same capsule, larger.
                .padding(.horizontal, 9 * Self.touch)
                .padding(.vertical, 7 * Self.touch)
                .contentShape(Capsule())
        }
        .paperIconButton()
        .appText(.fine)
        .fixedSize()
        .paperRaised(in: .capsule) // design-token-ignore pill-shadow: It floats over the transcript.
        .help("Go to the end")
        .accessibilityLabel("Go to the end of the transcript")
    }
}
