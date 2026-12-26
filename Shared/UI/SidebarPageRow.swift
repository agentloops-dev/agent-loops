#if os(macOS)
import SwiftUI

/// A sub-entry of a sidebar page row (#10397): a filter of the page. Each page's issue gives its own.
struct SidebarSubEntry: Identifiable, Hashable {
    let id: String
    let title: String
}

/// A page row in the sidebar that folds (#10397): a chevron at its right while the page has sub-entries,
/// none without. The sub-entries are rows under it, shown while `isOpen`. A row with sub-entries is a
/// button that folds and unfolds them (#10521); one without is a tagged row that opens its page.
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
        if hasSubEntries {
            // A click on the row folds or unfolds it (#10521): the row opens no page of its own, its sub-entries do.
            Button { withAnimation(Paper.Motion.standard) { isOpen.toggle() } } label: { row }
                .paperRowButton()
                .help(isOpen ? "Fold \(title)" : "Unfold \(title)")
        } else {
            row
        }
    }

    private var row: some View {
        // The chevron is just right of the title (#10479); the dot is in a 16 pt column at the end, as a session row's is.
        PaperRow(title, titleAccessory: hasSubEntries ? AnyView(chevron) : nil) {
            PaperRowIcon(icon: icon)
        } trailing: {
            Group {
                if needsYou {
                    Circle().fill(StateTint.warning.color ?? Paper.tertiary).frame(width: 8, height: 8)
                        .accessibilityLabel("Needs you")
                } else if isRunning || unread {
                    Circle().fill(Paper.accent).frame(width: 8, height: 8).accessibilityLabel(unread ? "Unread" : "Running")
                }
            }
            .frame(width: Paper.SidebarRow.mark, height: 16)
        }
        // The row ignores its children, so VoiceOver and a walk fold it with this action (#10399).
        .accessibilityAction { if hasSubEntries { isOpen.toggle() } }
    }

    /// Only a mark now (#10521): the whole row is the button.
    private var chevron: some View {
        Image(icon: "chevron.right").glyph(size: 10).foregroundStyle(Paper.tertiary)
            .rotationEffect(.degrees(isOpen ? 90 : 0))
            .frame(width: 14, height: 16)
            .accessibilityHidden(true)
    }
}
#endif
