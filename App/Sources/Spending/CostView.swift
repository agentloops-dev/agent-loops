import AgentsKitCore
import SwiftUI

/// The Cost report (#6884): what the work used, in three tabs, Spend, Tokens and Time.
///
/// A page in the detail column, picked from Reports in the sidebar. Each tab is a place of its
/// own in the window's history (`SidebarItem.spending`, `.tokens` and `.time`), so Back goes to
/// the tab before.
struct CostView: View {
    @Environment(AppModel.self) private var model
    /// The tab, when the page keeps it, as the main window's Reports does (#10016); nil is the
    /// app's page state, so each tab is a place in the window's history.
    var picked: Binding<CostTab>?
    /// The oldest read of what the tab shows, sent up by its parts (`LastUpdateRead`, #8616).
    @State private var read: Date?

    var body: some View {
        VStack(spacing: 0) {
            // The page's header: the tabs, and how old what the tab shows is at its trailing end (#5139, #8616),
            // one line for the charts and the totals under them.
            HStack(spacing: 12) {
                Picker("Show", selection: tab) {
                    ForEach(CostTab.allCases) { Text($0.title).tag($0) }
                }
                .pickerStyle(.segmented)
                .labelsHidden()
                .fixedSize()
                Spacer(minLength: 0)
                if let read { LastUpdateText(read: read) }
            }
            .padding([.horizontal, .top], 24)
            Group {
                switch tab.wrappedValue {
                case .spend: SpendingView()
                case .tokens: TokensView()
                case .time: TimeView()
                }
            }
            .onPreferenceChange(LastUpdateRead.self) { read = $0 }
        }
        .navigationTitle("Cost")
    }

    private var tab: Binding<CostTab> {
        picked ?? Binding(get: { model.costTab ?? .spend }, set: { model.sidebarItem = $0.item })
    }
}

/// The Cost report's tabs (#6884).
enum CostTab: CaseIterable, Identifiable {
    case spend, tokens, time

    var id: Self { self }

    var title: String {
        switch self {
        case .spend: "Spend"
        case .tokens: "Tokens"
        case .time: "Time"
        }
    }

    var item: SidebarItem {
        switch self {
        case .spend: .spending
        case .tokens: .tokens
        case .time: .time
        }
    }
}

extension AppModel {
    /// The Cost report's tab on show, and nil with another page open (#6884).
    var costTab: CostTab? {
        if showsSpending { return .spend }
        if showsTokens { return .tokens }
        return showsTime ? .time : nil
    }
}
