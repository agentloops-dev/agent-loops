import AgentsKitCore
import SwiftUI

extension FocusedValues {
    @Entry var remotePad: RemotePadActions?
    @Entry var remotePadList: Bool?
    @Entry var remotePadFind: Binding<Bool>?
    @Entry var remotePadQuestion: RemotePadQuestion?
}

/// Commands for the project window in front. SwiftUI adds them to the iPadOS
/// menu bar and the list shown when Command is held.
struct RemotePadCommands: Commands {
    @FocusedValue(\.remotePad) private var pad
    @FocusedValue(\.remotePadList) private var listFocused
    @FocusedBinding(\.remotePadFind) private var finding
    @FocusedValue(\.remotePadQuestion) private var question

    var body: some Commands {
        CommandGroup(after: .newItem) {
            if let pad {
                Button("New Session") { pad.newSession() }
                    .keyboardShortcut("n")
                    .disabled(pad.newSessionFolder == nil)
            }
        }
        CommandGroup(replacing: .appSettings) {
            if let pad {
                Button("Settings…") { pad.settings.wrappedValue = true }
                    .keyboardShortcut(",")
            }
        }
        CommandGroup(after: .sidebar) {
            if let pad {
                ForEach(SectionRail.Section.allCases, id: \.self) { section in
                    Button(section.rawValue) { pad.show(section) }
                        .keyboardShortcut(Self.number(SectionRail.keyNumber(of: section)))
                        .disabled(!PadColumns.remoteHas(section))
                }
                Divider()
                Button("Next Section") { pad.step(forward: true) }
                    .keyboardShortcut(.tab, modifiers: .control)
                    .disabled(listFocused != true)
                Button("Previous Section") { pad.step(forward: false) }
                    .keyboardShortcut(.tab, modifiers: [.control, .shift])
                    .disabled(listFocused != true)
                Divider()
                Button(pad.listVisible ? "Hide List" : "Show List") { pad.toggleList() }
                    .keyboardShortcut("s", modifiers: [.control, .command])
                Button(pad.inspector?.pane == nil ? "Show Inspector" : "Hide Inspector") {
                    pad.toggleInspector()
                }
                .keyboardShortcut("0", modifiers: [.command, .option])
                .disabled(pad.inspector == nil)
                ForEach(Array(Self.panes.enumerated()), id: \.offset) { index, item in
                    Button(item.title) {
                        if let pane = item.pane { pad.show(pane) }
                    }
                    .keyboardShortcut(Self.number(index + 1), modifiers: [.command, .option])
                    .disabled(!pad.canShow(item.pane))
                }
            }
        }
        CommandGroup(after: .textEditing) {
            if let pad {
                Button("Find in Chat") { finding = true }
                    .keyboardShortcut(RemoteCommandMenu.Keys.findInChat)
                    .disabled(finding == nil)
                Button("Search in Sessions") { pad.findSession() }
                    .keyboardShortcut("f", modifiers: [.command, .option])
            }
        }
        CommandMenu("Go") {
            if let pad {
                Button(CommandMenuWords.menuItem) { pad.toggleCommandMenu() }
                    .keyboardShortcut(RemoteCommandMenu.Keys.commandMenu)
            }
        }
        CommandMenu("Question") {
            if let question {
                ForEach(question.titles.indices, id: \.self) { index in
                    Button(question.titles[index]) { question.pick.wrappedValue = index }
                        .keyboardShortcut(Self.number(index + 1), modifiers: .option)
                }
            }
        }
    }

    /// Keep the Mac's numbers as each pane reaches the Remote (#9126).
    private static let panes: [(title: String, pane: Pane?)] = [
        ("Files", .files), ("Changes", .changes), ("Terminal", .terminal), ("Browser", nil),
        ("Exchanged", .exchanged), ("Background", nil), ("Simulator", .simulator), ("Tasks", nil)
    ]

    private static func number(_ value: Int) -> KeyEquivalent {
        KeyEquivalent(Character(String(value)))
    }
}

/// The state the project window shares with its menu commands.
@MainActor
struct RemotePadActions {
    let model: RemoteModel
    let section: Binding<SectionRail.Section>
    let list: Binding<PadColumns.ListState>
    let listFits: Bool
    let searching: Binding<Bool>
    let settings: Binding<Bool>

    var listVisible: Bool { (listFits && !list.wrappedValue.hidden) || list.wrappedValue.over }

    var inspector: PaneState? {
        model.selectedAgent.map { model.panes.state(for: $0.id) }
    }

    var newSessionFolder: FolderKey? {
        guard !model.isStale else { return nil }
        return NewSessionFolder.choose(live: model.shownFolders.map(\.key),
                                       remembered: model.rememberedNewSessionFolder,
                                       selected: model.selectedKey)?.key
    }

    func show(_ target: SectionRail.Section) {
        section.wrappedValue = target
        if !listVisible { toggleList() }
    }

    func step(forward: Bool) {
        show(PadColumns.stepSection(from: section.wrappedValue, forward: forward))
    }

    func toggleList() {
        list.wrappedValue = PadColumns.toggleList(list.wrappedValue, fits: listFits)
    }

    func toggleInspector() {
        guard let inspector else { return }
        if inspector.pane == nil {
            inspector.show(model.macLacksPanes ? .exchanged : inspector.defaultPane)
        } else {
            inspector.pane = nil
        }
    }

    func canShow(_ pane: Pane?) -> Bool {
        guard let pane, inspector != nil else { return false }
        return !model.macLacksPanes || pane == .exchanged
    }

    func show(_ pane: Pane) {
        if canShow(pane) { inspector?.show(pane) }
    }

    func newSession() {
        if let folder = newSessionFolder { model.sidebarItem = .folder(folder) }
    }

    func findSession() {
        show(.sessions)
        searching.wrappedValue = true
    }

    func toggleCommandMenu() {
        model.commandMenu = model.commandMenu == nil ? "" : nil
    }
}

/// A card publishes its choices only while the person can answer it.
struct RemotePadQuestion {
    let titles: [String]
    let pick: Binding<Int?>

    init?(_ titles: [String], pick: Binding<Int?>) {
        guard titles.count >= AskOptionKeys.least else { return nil }
        self.titles = Array(titles.prefix(9))
        self.pick = pick
    }
}

/// Runs the same action as a tap on the active question, with the card's own state.
struct RemotePadOptionKeys: ViewModifier {
    @Environment(\.usesPadMenu) private var usesPadMenu
    @State private var picked: Int?
    let titles: [String]
    let enabled: Bool
    let choose: (Int) -> Void

    func body(content: Content) -> some View {
        content
            .focusedSceneValue(\.remotePadQuestion,
                               usesPadMenu && enabled ? RemotePadQuestion(titles, pick: $picked) : nil)
            .onChange(of: picked) { _, index in
                guard let index else { return }
                picked = nil
                if enabled, titles.indices.contains(index) { choose(index) }
            }
    }
}
