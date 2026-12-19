import AgentsKitCore
import SwiftUI

// Project Settings (⌥⌘,) on the approved design (#8753, epic #8750; the #8585 spec, section 7):
// a settings sheet of 820 on the project's own window. A
// rail of 200 with the project's panes, then "Agent configuration" and its pages, as
// `PaperGroupHeader` + `PaperRow` with the grey selection, as App Settings has it (#8751). The
// pane's head says "shop · General" with the chip "shop only"; the foot has Done.

extension ProjectSettingsSheet {
    /// The rail's width (#8585: "Rail (200)").
    static let sharpenedRail: CGFloat = 200
}

extension ProjectSettingsPane {
    /// The Agent configuration pages the rail lists, in the spec's order.
    /// Overview and Other files stay reachable from the pages themselves.
    static let agentPages: [ProjectSettingsPane] = [.instructions, .skills, .personas, .workflows, .mcp, .plugins]

    /// An Agent configuration page's icon in the rail.
    var pageSymbol: String {
        switch self {
        case .instructions: "doc.text"
        case .skills: "sparkles"
        case .personas: "person.2"
        case .workflows: "flowchart"
        case .mcp: "bolt.horizontal.circle"
        case .plugins: "puzzlepiece.extension"
        default: symbol
        }
    }
}

enum ProjectSettingsSharpenedWords {
    static let agentConfiguration = "Agent configuration"
    static let openInFinder = "Open Project Folder in Finder"
    /// What a pane that waits for an OK says to VoiceOver and in its help tag (#8585).
    static func waiting(_ title: String) -> String { "\(title), waiting for your OK" }
    /// The title: the project's name first, so a person with several project windows knows
    /// which one changes.
    static func title(project: String, pane: String) -> String { "\(project) · \(pane)" }
    /// The scope chip, in the accent: what the sheet changes is this project's only.
    static func only(_ project: String) -> String { "\(project) only" }
}

/// The scope chip, in the accent: what it shows or changes is this project's only ("shop
/// only"): Project Settings' title, and a machine page's folders (#8771).
struct ProjectOnlyChip: View {
    let project: String

    var body: some View {
        Label(ProjectSettingsSharpenedWords.only(project), icon: "folder")
            .labelStyle(.titleAndIcon)
            .appText(.fine)
            .lineLimit(1)
            .foregroundStyle(Paper.accent)
            .padding(.horizontal, Paper.Space.s)
            .padding(.vertical, 2)
            .overlay(Capsule().strokeBorder(Paper.accent, lineWidth: 1))
    }
}

/// Project Settings' rail: the project's panes, then the Agent configuration
/// group and its pages. A List, so ↑ and ↓ move through the rows.
struct ProjectSettingsSharpenedRail: View {
    let panes: [ProjectSettingsPane]
    let pages: [ProjectSettingsPane]
    let chosen: ProjectSettingsPane
    let waiting: (ProjectSettingsPane) -> Bool
    let choose: (ProjectSettingsPane) -> Void

    @State private var pagesOpen = true
    /// Quiet rows (#9836, flag `dot-rows`): a dot or a grey icon, and the title.
    @AppStorage(FeatureFlag.dotRows.key, store: WindowDefaults.store) private var dotRowsOn = false

    var body: some View {
        List(selection: Binding(get: { chosen }, set: { if let next = $0 { choose(next) } })) {
            Section {
                ForEach(panes) { row($0, symbol: $0.symbol) }
            }
            if !pages.isEmpty {
                Section {
                    if pagesOpen {
                        ForEach(pages) { row($0, symbol: $0.pageSymbol) }
                    }
                } header: {
                    PaperGroupHeader(ProjectSettingsSharpenedWords.agentConfiguration, kind: .smart,
                                     isExpanded: $pagesOpen) { EmptyView() }
                }
            }
        }
        .listStyle(.sidebar)
        .background(SidebarHighlightOff())
        .environment(\.sidebarRowSize, .small)
        .paperRowQuiet(dotRowsOn)
        .scrollContentBackground(.hidden)
        .padding(.top, Paper.Space.s)
        .frame(width: ProjectSettingsSheet.sharpenedRail)
        .frame(maxHeight: .infinity)
        .background(Paper.sidebar)
    }

    /// One pane: its icon and name, and the yellow hand when it waits for the person's OK.
    private func row(_ each: ProjectSettingsPane, symbol: String) -> some View {
        let waits = waiting(each)
        let words = waits ? ProjectSettingsSharpenedWords.waiting(each.title) : nil
        return PaperRow(each.title, state: words) {
            PaperRowIcon(icon: symbol)
        } trailing: {
            if waits, !dotRowsOn {
                Image(icon: "hand.raised")
                    .appText(.fine)
                    .foregroundStyle(StateTint.attention.color ?? Paper.ink)
                    .accessibilityHidden(true)
            }
        }
        .paperRowSelected(chosen == each)
        .help(words ?? each.title)
        .listRowInsets(EdgeInsets())
        .tag(each)
    }
}

/// The top of Project Settings' pane: "shop · General" and the chip "shop only"
/// in the accent.
struct ProjectSettingsSharpenedHead: View {
    let project: String
    let pane: String

    var body: some View {
        HStack(spacing: Paper.Space.s) {
            Text(ProjectSettingsSharpenedWords.title(project: project, pane: pane))
                .appText(.reading)
                .fontWeight(.semibold)
                .lineLimit(1)
                .accessibilityAddTraits(.isHeader)
            ProjectOnlyChip(project: project)
            Spacer(minLength: 0)
        }
        .padding(.horizontal, Paper.Space.xl)
        .padding(.vertical, Paper.Space.m)
        .accessibilityElement(children: .combine)
    }
}

extension EnvironmentValues {
    /// A head above the pane names it already (#8753): `SettingsPaneTitle` shows only its note.
    @Entry var settingsPaneNamedAbove = false
}
