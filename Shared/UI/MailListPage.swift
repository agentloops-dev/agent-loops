#if os(macOS)
import AgentsKitCore
import SwiftUI

/// A row of the Mail layout's list column (#10397, mocks on #10396): a dot, the name with the time
/// or state word on the right, a second line and a two-line preview.
struct MailListRow<ID: Hashable>: Identifiable {
    /// Accent: unread. The tints: needs you, failed. Warning (orange): needs the person. Nil: read or fine.
    enum Dot { case unread, attention, failure, warning }

    let id: ID
    var dot: Dot?
    let name: String
    let trailing: String
    var line2: String
    var preview: String
}

/// The Mail layout for the Mac main window's list pages (#10397): a list column and a detail
/// column side by side. The title, find and + are the page's toolbar, as on every page. The states
/// are the ones the app has: placeholder rows, a banner, an empty state.
struct MailListPage<ID: Hashable, Detail: View>: View {
    let rows: [MailListRow<ID>]
    /// A read that failed: a banner over the rows.
    var problem: String?
    var isReading = false
    /// What the page is for, when it has no rows.
    let emptyTitle: String
    let emptyLine: String
    @Binding var selection: ID?
    @ViewBuilder let detail: (ID) -> Detail

    var body: some View {
        HSplitView {
            VStack(spacing: 0) {
                if let problem { PaneBanner(tone: .failure, problem).paneBannerInset() }
                list
            }
            .frame(minWidth: 260, idealWidth: 320, maxWidth: 420, maxHeight: .infinity, alignment: .top)
            Group {
                if let selection { detail(selection) } else { Color.clear }
            }
            .frame(minWidth: 300, maxWidth: .infinity, maxHeight: .infinity)
        }
        // The page fills its column when the list is a banner or an empty state.
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }

    @ViewBuilder
    private var list: some View {
        if isReading {
            List { WorkPlaceholderRows() }.listStyle(.inset).disabled(true)
        } else if rows.isEmpty {
            PageEmpty(emptyTitle, icon: "tray", line: emptyLine)
        } else {
            List(rows, selection: $selection) { row in
                MailRowView(row: row)
            }
            .listStyle(.inset)
        }
    }
}

private struct MailRowView<ID: Hashable>: View {
    let row: MailListRow<ID>

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: Paper.Space.s) {
            Circle().fill(dot).frame(width: 8, height: 8).opacity(row.dot == nil ? 0 : 1)
            VStack(alignment: .leading, spacing: 2) {
                HStack {
                    Text(row.name).fontWeight(row.dot == nil ? .regular : .semibold).lineLimit(1)
                    Spacer(minLength: Paper.Space.xs)
                    Text(row.trailing).appText(.fine).foregroundStyle(Paper.tertiary).lineLimit(1)
                }
                Text(row.line2).lineLimit(1)
                Text(row.preview).appText(.fine).foregroundStyle(Paper.secondary).lineLimit(2)
            }
        }
        .padding(.vertical, 2)
    }

    private var dot: Color {
        switch row.dot {
        case .attention: Paper.rowDotAttention
        case .failure: StateTint.failure.color ?? Paper.tertiary
        case .warning: StateTint.warning.color ?? Paper.tertiary
        default: Paper.accent
        }
    }
}
#endif
