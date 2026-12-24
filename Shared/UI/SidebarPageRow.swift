#if os(macOS)
import SwiftUI

/// A sub-entry of a sidebar page row (#10397): a filter of the page. Each page's issue gives its own.
struct SidebarSubEntry: Identifiable, Hashable {
    let id: String
    let title: String
}

/// A page row in the sidebar that folds (#10397): a chevron at its left while the page has sub-entries,
/// none without. The sub-entries are rows under it, shown while `isOpen`.
struct SidebarPageRow: View {
    let title: String
    let icon: String
    let hasSubEntries: Bool
    @Binding var isOpen: Bool
    /// A blue dot at the row's right: something on the page is unread (#10398). Unread is not needs-you, which is orange.
    var unread = false

    var body: some View {
        PaperRow(title) {
            HStack(spacing: Paper.Space.xs) {
                Group {
                    if hasSubEntries {
                        Button { isOpen.toggle() } label: {
                            Image(icon: "chevron.right").foregroundStyle(Paper.tertiary)
                                .rotationEffect(.degrees(isOpen ? 90 : 0))
                        }
                        .buttonStyle(.plain) // design-token-ignore button-style: a bare chevron with no chrome, as a disclosure draws it
                        .accessibilityLabel(isOpen ? "Fold \(title)" : "Unfold \(title)")
                    } else {
                        Color.clear
                    }
                }
                .frame(width: 14, height: 16)
                PaperRowIcon(icon: icon)
            }
        } trailing: {
            if unread { Circle().fill(Paper.accent).frame(width: 8, height: 8).accessibilityLabel("Unread") }
        }
    }
}
#endif
