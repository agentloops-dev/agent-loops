import AgentsKitCore
import SwiftUI

/// One link per work ref. Scroll the row when the prompt is narrow.
struct SessionWorkPills: View {
    let refs: [SessionRefInput]
    var compact = false

    var body: some View {
        if !refs.isEmpty {
            PromptPillRow {
                ForEach(refs, id: \.key) { ref in
                    let coordinate = SessionWorkRefs.coordinate(ref)
                    if let url = SessionWorkRefs.url(ref) {
                        Link(destination: url) { pill(ref) }
                            .help(coordinate)
                            .accessibilityLabel(coordinate)
                    } else {
                        pill(ref)
                            .help(coordinate)
                            .accessibilityLabel(coordinate)
                    }
                }
            }
        }
    }

    private func pill(_ ref: SessionRefInput) -> some View {
        HStack(spacing: Paper.Space.xs) {
            if compact {
                Image(icon: ref.key.itemKind == "pullRequest" ? "arrow.triangle.pull" : "number")
                    .glyph(size: 12)
                    .accessibilityHidden(true)
                Text(ref.itemKey ?? ref.key.itemID)
            } else {
                Text(SessionWorkRefs.item(ref))
            }
        }
            .appText(.fine)
            .padding(.horizontal, Paper.Space.s)
            .padding(.vertical, TouchTarget.capsuleVertical)
            .contentShape(Capsule())
            .paperPill()
            .paperHitArea()
    }
}
