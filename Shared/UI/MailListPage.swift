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

/// What a swipe on a row does (#10478): Approve from the leading edge, Deny from the trailing one.
/// A row with neither has no swipe.
struct MailSwipes {
    var approve: (@MainActor () async -> Void)?
    var deny: (@MainActor () async -> Void)?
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
    /// What the detail column shows with nothing picked (#10430); blank without it.
    var placeholder: AnyView?
    /// The empty state's icon.
    var emptyIcon = "tray"
    /// A row's swipe actions, or nil for a row that has none (#10478).
    var swipes: ((ID) -> MailSwipes?)?
    /// A row's right-click menu, or nil for a row that has none (#10714).
    var menu: ((ID) -> AnyView?)?
    @ViewBuilder let detail: (ID) -> Detail

    var body: some View {
        HStack(spacing: 0) {
            VStack(spacing: 0) {
                if let problem { PaneBanner(tone: .failure, problem).paneBannerInset() }
                list
            }
            .frame(width: 320, alignment: .top)
            .frame(maxHeight: .infinity, alignment: .top)
            Divider()
            Group {
                if let selection { detail(selection) } else if let placeholder { placeholder } else { Color.clear }
            }
            .frame(minWidth: 0, maxWidth: .infinity, maxHeight: .infinity)
        }
        // The page fills its column when the list is a banner or an empty state.
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }

    @ViewBuilder
    private var list: some View {
        if isReading {
            List { WorkPlaceholderRows() }.listStyle(.inset).disabled(true)
        } else if rows.isEmpty {
            PageEmpty(emptyTitle, icon: emptyIcon, line: emptyLine)
        } else {
            List(rows, selection: $selection) { row in
                MailRowView(row: row)
                    .swipeActions(edge: .leading) {
                        if let approve = swipes?(row.id)?.approve {
                            SwipeAction("Approve", systemImage: "checkmark", action: approve).tint(StateTint.vouched.color ?? Paper.accent)
                        }
                    }
                    .swipeActions(edge: .trailing) {
                        if let deny = swipes?(row.id)?.deny {
                            SwipeAction("Deny", systemImage: "xmark", action: deny).tint(StateTint.failure.color ?? Paper.edge)
                        }
                    }
                    .contextMenu { menu?(row.id) }
            }
            .listStyle(.inset)
        }
    }
}

extension EnvironmentValues {
    /// Counts the window toolbar's Refresh (⌘R, #10457) presses on a Mail page; a page that reads
    /// its rows itself reads again when it changes.
    @Entry var mailRefreshes = 0
}

extension View {
    /// The find field in a Mail page's toolbar (#10447): a field with its own capsule, as the toolbar
    /// draws a bare text field with no border.
    func mailFindField() -> some View {
        textFieldStyle(.plain)
            .padding(.horizontal, Paper.Space.s)
            .padding(.vertical, Paper.Space.xs)
            .background(Paper.wash, in: Capsule())
            .frame(width: 160)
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
