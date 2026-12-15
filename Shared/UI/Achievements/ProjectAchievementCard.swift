import AgentsKitCore
import SwiftUI

/// One achievement on the page: earned, the accent icon and "Earned Nov 2"; not yet, a dashed
/// edge and how to earn it.
struct ProjectAchievementCard: View {
    let achievement: Achievement
    let at: Date?

    var body: some View {
        HStack(spacing: Paper.Space.m) {
            Image(icon: achievement.symbol)
                .glyph(size: 16)
                .foregroundStyle(at == nil ? Paper.tertiary : Paper.accent)
                .frame(width: 36, height: 36)
                .background(Paper.well, in: RoundedRectangle(cornerRadius: Paper.Radius.control))
                .overlay {
                    RoundedRectangle(cornerRadius: Paper.Radius.control)
                        .strokeBorder(Paper.rule, style: StrokeStyle(lineWidth: 1, dash: at == nil ? [3, 3] : []))
                }
            VStack(alignment: .leading, spacing: 2) {
                Text(achievement.title).appText(.supporting).fontWeight(.semibold).foregroundStyle(Paper.ink)
                Text(at.map { "Earned " + $0.formatted(.dateTime.month(.abbreviated).day()) } ?? achievement.how)
                    .appText(.fine).foregroundStyle(Paper.secondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
            Spacer(minLength: 0)
        }
        .padding(Paper.Space.l)
        .background(Paper.raised, in: RoundedRectangle(cornerRadius: Paper.Radius.card))
        .overlay(RoundedRectangle(cornerRadius: Paper.Radius.card).strokeBorder(Paper.rule))
        .accessibilityElement(children: .combine)
    }
}
