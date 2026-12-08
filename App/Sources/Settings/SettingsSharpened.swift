import AgentsKitCore
import SwiftUI

// App Settings (⌘,) on the approved design (#8751, epic #8750; the #8585 spec, section 6),
// behind the `settings-sharpened` flag: one window for the app, "Same in every window". The
// rail (220) has a search field, then the groups You · This app · Agents · Machines · Control
// plane as `PaperGroupHeader` + `PaperRow` with the grey selection and the 3 pt bar. Each pane
// has a head with the chip, then a form column of at most 640.

extension SettingsWindow {
    /// The least size with the flag on (#8585: "at least 860 × 600").
    static let sharpenedSize = CGSize(width: 860, height: 600)
    /// The rail's width.
    static let sharpenedRail: CGFloat = 220
    /// A form pane's widest column.
    static let sharpenedColumn: CGFloat = 640
}

extension SettingsScope {
    /// The panes of each group with the flag on: You holds the person's own (Account, Sign-ins,
    /// Connectors, Secrets), which were in Control plane and Status ▸ App-wide (#8585, #8584).
    func panes(sharpened: Bool) -> [SettingsPane] {
        guard sharpened else { return panes }
        return switch self {
        case .you: [.account, .signIns, .connectors, .secrets]
        case .controlPlane: panes.filter { $0 != .account && $0 != .signIns }
        default: panes
        }
    }
}

extension SettingsPane {
    /// More words a search finds a pane by, beside its name and its group's.
    var searchWords: [String] {
        switch self {
        case .appearance: ["theme", "dark", "light"]
        case .voice: ["speech", "sound", "dictate"]
        case .earlyFeatures: ["flags", "beta"]
        case .machines: ["wake", "update", "backup", "recovery key", "archive"]
        case .runtimes: ["Claude", "Codex", "models"]
        case .spending: ["money", "limit", "budget"]
        case .account: ["name", "sign out"]
        case .secrets: ["keys", "tokens", "passwords"]
        case .connectors: ["MCP", "servers"]
        default: []
        }
    }
}

/// App Settings' rail with the flag on: the search field, then each group's header and rows.
/// A List, so ↑ and ↓ move through the rows (#8585, "Keys").
struct SettingsSharpenedRail: View {
    let pane: Binding<SettingsPane>
    @Binding var query: String
    let groups: [SettingsRailGroup]
    let warning: (SettingsPane) -> String?
    let needsYou: (SettingsPane) -> Int
    var focus: FocusState<Bool>.Binding

    @State private var folded: Set<SettingsScope> = []

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            SectionSearchField(query: $query, placeholder: SettingsSearch.prompt, focus: focus)
                .padding(.top, Paper.Space.m)
            List(selection: Binding(get: { pane.wrappedValue }, set: { if let next = $0 { pane.wrappedValue = next } })) {
                ForEach(groups) { group in
                    Section {
                        if isExpanded(group.scope) {
                            ForEach(group.panes, id: \.self) { row($0) }
                        }
                    } header: {
                        PaperGroupHeader(group.scope.title, kind: .smart, isExpanded: expanded(group.scope)) {
                            EmptyView()
                        }
                    }
                }
            }
            .listStyle(.sidebar)
            .background(SidebarHighlightOff())
            .environment(\.sidebarRowSize, .small)
            .scrollContentBackground(.hidden)
        }
        .frame(width: SettingsWindow.sharpenedRail)
        .frame(maxHeight: .infinity)
        .background(Paper.sidebar)
    }

    /// A search shows every group open: a folded group would hide what matched.
    private func isExpanded(_ scope: SettingsScope) -> Bool {
        !SectionSearch.words(query).isEmpty || !folded.contains(scope)
    }

    private func expanded(_ scope: SettingsScope) -> Binding<Bool> {
        Binding(get: { isExpanded(scope) },
                set: { open in if open { folded.remove(scope) } else { folded.insert(scope) } })
    }

    /// One pane: its icon, its name, and on the right a count that is yellow because it needs
    /// you (a sign-in to approve, a secret offered); a pane that warns has its icon in the
    /// failure tint and says why in its help tag.
    private func row(_ each: SettingsPane) -> some View {
        let warns = warning(each)
        let count = needsYou(each)
        let countWords = count > 0 ? SettingsRailWords.needsYou(count) : nil
        return PaperRow(each.title, state: warns, trailingWords: countWords) {
            PaperRowIcon(icon: warns == nil ? each.symbol : "exclamationmark.triangle.fill",
                         tint: warns == nil ? nil : StateTint.failure.color)
        } trailing: {
            if count > 0 {
                Text("\(count)")
                    .appText(.fine)
                    .monospacedDigit()
                    .foregroundStyle(StateTint.attention.color ?? Paper.ink)
            }
        }
        .paperRowSelected(pane.wrappedValue == each)
        .help(warns ?? countWords ?? each.title)
        .listRowInsets(EdgeInsets())
        .tag(each)
    }
}

/// One group of the rail, with the panes that show in it now.
struct SettingsRailGroup: Identifiable {
    let scope: SettingsScope
    let panes: [SettingsPane]
    var id: SettingsScope { scope }
}

enum SettingsRailWords {
    /// What a yellow count says to VoiceOver and in its help tag.
    static func needsYou(_ count: Int) -> String {
        count == 1 ? "1 needs you" : "\(count) need you"
    }
}

/// The top of a pane with the flag on: its name, the chip "Same in every window", and its
/// fixed scope when it has one (#2410).
struct SettingsPaneHead: View {
    let title: String
    let onEveryMachine: Bool?

    var body: some View {
        VStack(alignment: .leading, spacing: Paper.Space.xs) {
            HStack(spacing: Paper.Space.s) {
                Text(title)
                    .appText(.reading)
                    .fontWeight(.semibold)
                    .accessibilityAddTraits(.isHeader)
                Text(ProjectWindowCards.scope)
                    .appText(.fine)
                    .foregroundStyle(Paper.secondary)
                    .padding(.horizontal, Paper.Space.s)
                    .padding(.vertical, 2)
                    .paperPill()
                Spacer(minLength: 0)
            }
            if let onEveryMachine {
                Text(onEveryMachine ? UserScopeWords.yoursOnEveryMachine : UserScopeWords.thisMacOnly)
                    .appText(.fine)
                    .foregroundStyle(Paper.secondary)
            }
        }
        .frame(maxWidth: SettingsWindow.sharpenedColumn, alignment: .leading)
        .padding(.horizontal, Paper.Space.xl)
        .padding(.vertical, Paper.Space.m)
        .accessibilityElement(children: .combine)
    }
}

/// A search with no match in the rail: what was looked for, and the other places that have
/// settings (#8585, section 6; as the section rail's search, #8739).
struct SettingsNoMatch: View {
    let words: String
    let clear: () -> Void

    var body: some View {
        ContentUnavailableView(SettingsSearch.noMatchTitle(words), icon: "magnifyingglass",
                               description: Text(SettingsSearch.noMatchDetail)) {
            VStack(spacing: Paper.Space.xs) {
                ForEach(SettingsSearch.elsewhere, id: \.self) { place in
                    Text(place)
                        .appText(.supporting)
                        .foregroundStyle(Paper.secondary)
                        .multilineTextAlignment(.center)
                }
                Button("Clear Search", action: clear)
                    .buttonStyle(.paper)
                    .padding(.top, Paper.Space.s)
            }
            .frame(maxWidth: 420)
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }
}
