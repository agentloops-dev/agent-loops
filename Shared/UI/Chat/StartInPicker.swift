import AgentsKitCore
import SwiftUI

// Start in (#8746, behind `chat-sharpened`): the folder pill of a new session in a project's
// window and its list, from the approved chat window wireframes (#8586 in #8556). The App's
// `StartInPill` gives them the window's project; the gallery draws them with made-up data.

/// The folder pill's look: `folder`, "web · This Mac" and a chevron when it opens a list. The
/// pill alone, with no chevron, for a project with one folder on one machine.
struct StartInPillLabel: View {
    let title: String
    let hasMenu: Bool

    var body: some View {
        HStack(spacing: Paper.Space.xs) {
            Image(icon: "folder")
                .glyph(size: 12)
                .foregroundStyle(Paper.secondary)
            Text(title)
                .lineLimit(1)
            if hasMenu {
                Image(icon: "chevron.down")
                    // Decorative: a glyph in a capsule, not text (FR-015).
                    .glyph(size: 8, weight: .semibold)
                    .foregroundStyle(Paper.secondary)
            }
        }
        // The capsule is the button, not the words in it.
        .padding(.horizontal, 10)
        .padding(.vertical, TouchTarget.capsuleVertical)
        .contentShape(Capsule())
        .appText(.fine)
        .fixedSize()
        .paperPill()
    }
}

/// Start in's list (#8746): the project's folders as headers, the machines that have each one
/// as `PaperRow`s with the path at the right in `fine` mono, the chosen one selected; an
/// offline machine off, with `cloud-off` and words. Add Folder… (⇧⌘A) and the foot. ↑ ↓ move,
/// Return chooses, Esc closes the popover.
struct StartInList: View {
    let folders: [StartIn.Folder]
    let current: FolderKey
    /// The project's name, in the foot: "Only folders of shop".
    let project: String
    let choose: (FolderKey) -> Void
    let addFolder: () -> Void

    @State private var highlighted: FolderKey?
    @FocusState private var hasKeyboard: Bool

    /// The width of the list (#8586).
    static let width: CGFloat = 380

    /// The rows that can be chosen, in order: not an offline machine's.
    private var choosable: [FolderKey] {
        folders.flatMap(\.rows).filter { !$0.isOffline }.map(\.key)
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            Text(StartIn.heading)
                .appText(.fine).fontWeight(.semibold)
                .foregroundStyle(Paper.secondary)
                .padding(.horizontal, Paper.Space.s)
                .padding(.vertical, Paper.Space.xs)
                .accessibilityAddTraits(.isHeader)
            ForEach(folders) { folder in
                Label(folder.name, icon: "folder")
                    .appText(.fine).fontWeight(.semibold)
                    .foregroundStyle(Paper.secondary)
                    .padding(.horizontal, Paper.Space.s)
                    .padding(.top, Paper.Space.s)
                    .padding(.bottom, 2)
                    .accessibilityAddTraits(.isHeader)
                ForEach(folder.rows) { row in
                    rowView(row, in: folder)
                }
            }
            Divider().padding(.vertical, Paper.Space.xs)
            Button(action: addFolder) {
                PaperRow("Add Folder…", trailingWords: "Shift Command A") {
                    PaperRowIcon(icon: "folder.badge.plus")
                } trailing: {
                    PaperRowTime(text: "⇧⌘A")
                }
            }
            .paperRowButton()
            Divider().padding(.vertical, Paper.Space.xs)
            HStack(spacing: Paper.Space.m) {
                Text("↑↓ move")
                Text("↩ choose")
                Text("Esc close")
                Spacer(minLength: Paper.Space.m)
                Text(StartIn.foot(project: project))
                    .lineLimit(1)
            }
            .appText(.fine)
            .foregroundStyle(Paper.tertiary)
            .padding(.horizontal, Paper.Space.s)
            .padding(.bottom, Paper.Space.xs)
            .accessibilityElement(children: .combine)
        }
        .padding(Paper.Space.xs)
        .frame(width: Self.width)
        .focusable()
        .focusEffectDisabled()
        .focused($hasKeyboard)
        .onAppear {
            highlighted = current
            hasKeyboard = true
        }
        .onKeyPress(.downArrow) { move(by: 1) }
        .onKeyPress(.upArrow) { move(by: -1) }
        .onKeyPress(.return) {
            guard let highlighted, choosable.contains(highlighted) else { return .ignored }
            choose(highlighted)
            return .handled
        }
    }

    private func rowView(_ row: StartIn.Row, in folder: StartIn.Folder) -> some View {
        let isChosen = row.key == current
        return Button { choose(row.key) } label: {
            PaperRow(row.machine, level: 1,
                     availability: row.isOffline ? .offline(machine: row.machine) : .available,
                     trailingWords: row.path) {
                PaperRowIcon(icon: row.icon)
            } trailing: {
                Text(row.path)
                    .appText(.fine)
                    .monospaced()
                    .foregroundStyle(Paper.tertiary)
                    .lineLimit(1)
                    .truncationMode(.head)
            }
            .paperRowSelected(isChosen)
            // The keyboard's row, when it is not the chosen one: hover's wash.
            .background {
                if highlighted == row.key, !isChosen {
                    RoundedRectangle(cornerRadius: Paper.Radius.row).fill(Paper.wash)
                }
            }
        }
        .paperRowButton()
        .disabled(row.isOffline)
        .accessibilityLabel(StartIn.spoken(folder: folder.name, row: row, isChosen: isChosen))
    }

    private func move(by step: Int) -> KeyPress.Result {
        let keys = choosable
        guard !keys.isEmpty else { return .ignored }
        let index = highlighted.flatMap { keys.firstIndex(of: $0) } ?? (step > 0 ? -1 : keys.count)
        highlighted = keys[(index + step + keys.count) % keys.count]
        return .handled
    }
}
