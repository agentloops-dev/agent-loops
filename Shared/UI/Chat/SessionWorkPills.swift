import AgentsKitCore
import SwiftUI

/// One link per work ref. Scroll the row when the prompt is narrow.
struct SessionWorkPills: View {
    let refs: [SessionWorkRef]

    var body: some View {
        if !refs.isEmpty {
            PromptPillRow {
                ForEach(refs, id: \.ref.key) { work in
                    let coordinate = SessionWorkRefs.coordinate(work.ref)
                    if let url = SessionWorkRefs.url(work.ref) {
                        Link(destination: url) { pill(work.ref) }
                            .buttonStyle(.plain)
                            .help(coordinate)
                            .accessibilityLabel(coordinate)
                    } else {
                        pill(work.ref)
                            .help(coordinate)
                            .accessibilityLabel(coordinate)
                    }
                }
            }
        }
    }

    private func pill(_ ref: SessionRefInput) -> some View {
        Text(SessionWorkRefs.item(ref))
            .appText(.fine)
            .padding(.horizontal, Paper.Space.s)
            .padding(.vertical, TouchTarget.capsuleVertical)
            .contentShape(Capsule())
            .paperPill()
            .paperHitArea()
    }
}
