#if os(macOS)
import SwiftUI

/// A sub-entry of a sidebar page row (#10397): a filter of the page. Each page's issue gives its own.
struct SidebarSubEntry: Identifiable, Hashable {
    let id: String
    let title: String
}

/// A page row in the sidebar that folds (#10397): a chevron at its right while the page has sub-entries,
/// none without. The sub-entries are rows under it, shown while `isOpen`.
struct SidebarPageRow: View {
    let title: String
    let icon: String
    let hasSubEntries: Bool
    @Binding var isOpen: Bool
    /// Something on the page needs you: an orange dot, the only mark of it (tint.warning).
    var needsYou = false
    /// Something on the page is running: an accent dot, shown when nothing needs you.
    var isRunning = false
    /// Something on the page is unread (#10398): the accent dot too, shown when nothing needs you. Not needs-you.
    var unread = false

    var body: some View {
        // The chevron is the row's last 14 pt, kept by every row, so no label moves for it (#10447).
        HStack(spacing: 0) {
            PaperRow(title) {
                PaperRowIcon(icon: icon)
            } trailing: {
                if needsYou {
                    Circle().fill(StateTint.warning.color ?? Paper.tertiary).frame(width: 8, height: 8)
                        .accessibilityLabel("Needs you")
                } else if isRunning || unread {
                    Circle().fill(Paper.accent).frame(width: 8, height: 8).accessibilityLabel(unread ? "Unread" : "Running")
                }
            }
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
            .padding(.trailing, Paper.Space.s)
        }
        // The row ignores its children, so the chevron is not reachable by VoiceOver or a walk: the row folds (#10399).
        .accessibilityAction { if hasSubEntries { isOpen.toggle() } }
    }
}
#endif
