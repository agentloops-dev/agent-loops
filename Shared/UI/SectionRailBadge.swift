import AgentsKitCore
import SwiftUI

/// A rail item's badge (#8565): a number in a ring of `tint.attention`, "99+" over 99, or a
/// dot in the failure or warning tint. Both sit on the rail's colour, cut out of the icon.
struct SectionRailBadge: View {
    let badge: SectionRail.Badge
    var ground: Color = Paper.rail

    var body: some View {
        switch badge {
        case .count(let count):
            Text(SectionRail.Badge.ring(count))
                .appText(.fine)
                .monospacedDigit()
                .foregroundStyle(StateTint.attention.style(or: Paper.ink))
                .padding(.horizontal, 3)
                .frame(minWidth: 16, minHeight: 16)
                .background(Capsule().fill(ground))
                .overlay(Capsule().strokeBorder(StateTint.attention.style(or: Paper.ink), lineWidth: 1.5))
                .fixedSize()
        case .dot(let dot):
            Circle()
                .fill((dot.tone == .failure ? StateTint.failure : StateTint.warning).style(or: Paper.ink))
                .frame(width: 8, height: 8)
                .padding(2)
                .background(Circle().fill(ground))
        }
    }
}
