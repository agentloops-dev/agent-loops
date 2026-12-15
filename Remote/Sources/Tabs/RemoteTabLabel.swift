import AgentsKitCore
import SwiftUI

/// A system tab's label and its Paper badge. VoiceOver reads the reason with the tab name.
struct RemoteTabLabel: View {
    @Environment(\.colorScheme) private var colorScheme
    @Environment(\.displayScale) private var displayScale
    let title: String
    let iconName: String
    let isSelected: Bool
    let badge: SectionRail.Badge?
    var spokenTitle: String?

    var body: some View {
        Label {
            Text(title)
                .accessibilityLabel(spokenTitle ?? badge.map { "\(title), \($0.words)" } ?? title)
        } icon: {
            tabIcon
        }
    }

    /// The system tab bar takes an image for its icon. Draw Paper's ring with the icon at the
    /// tab bar's size, so the count fits beside it at all text sizes.
    private var tabIcon: Image {
        let icon = Image(icon: iconName)
        guard let badge else { return icon }
        let renderer = ImageRenderer(content: icon.glyph(size: 20)
            .foregroundStyle(isSelected ? Paper.accent : Paper.ink)
            .overlay(alignment: .topTrailing) {
                SectionRailBadge(badge: badge, ground: Paper.raised)
                    .alignmentGuide(.top) { $0[VerticalAlignment.center] }
                    .alignmentGuide(.trailing) { $0[HorizontalAlignment.center] }
            }
            .padding(.horizontal, Paper.Space.m)
            .padding(.top, Paper.Space.s)
            .environment(\.colorScheme, colorScheme))
        renderer.scale = displayScale
        return renderer.uiImage.map { Image(uiImage: $0.withRenderingMode(.alwaysOriginal)) } ?? icon
    }
}
