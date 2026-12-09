import AgentsKitCore
import SwiftUI

/// What a project's window gives its new session's prompt bar for **Start in** (#8746): the
/// window, whose pick is the draft's folder, its project's folders, and whether it is narrow.
/// Nil in a folder's own window, the main window and New Session in Background's window.
struct StartInPlace: Equatable {
    let window: FolderWindowState
    let folders: [FolderKey]
    /// Under 860 pt (#8586): the pill drops the machine.
    let isNarrow: Bool

    static func == (lhs: StartInPlace, rhs: StartInPlace) -> Bool {
        lhs.window === rhs.window && lhs.folders == rhs.folders && lhs.isNarrow == rhs.isNarrow
    }
}

extension EnvironmentValues {
    /// Start in's place, in a project's window (#8746).
    @Entry var startIn: StartInPlace? = nil
}

/// The folder pill of a new session in a project's window (#8746, behind `chat-sharpened`):
/// "web · This Mac". With more than one folder or machine it opens **Start in** (⌃⌘P,
/// `StartInList`); one choice sets the folder and the machine. With one folder on one machine
/// it is the pill alone, with no menu.
struct StartInPill: View {
    @Environment(AppModel.self) private var model
    @Environment(\.sessionPace) private var pace
    let place: StartInPlace
    /// The draft's folder: the window's pick.
    let current: FolderKey

    @State private var isOpen = false

    /// Each folder observed alone, so a line written in one does not draw the pill again (#8883).
    private var folders: [StartIn.Folder] {
        let summaries = place.folders.compactMap { model.observedFolder($0, pace: pace) }
        return StartIn.folders(summaries, machine: { model.hosts.label($0) }, isOffline: { model.hostUnreachable($0) })
    }

    private var projectName: String {
        let summary = model.observedFolder(current, pace: pace)
        return model.projectNames.name(of: summary?.project) ?? summary?.name ?? ""
    }

    var body: some View {
        let folders = folders
        let hasMenu = StartIn.hasMenu(folders)
        if let chosen = StartIn.row(current, in: folders) {
            let title = StartIn.title(folder: chosen.folder.name, machine: chosen.row.machine, isNarrow: place.isNarrow)
            Group {
                if hasMenu {
                    Button { isOpen = true } label: { StartInPillLabel(title: title, hasMenu: true) }
                        .paperRowButton()
                        .paperPopover(isPresented: $isOpen) {
                            StartInList(folders: folders, current: current, project: projectName,
                                        choose: choose, addFolder: addFolder)
                        }
                } else {
                    StartInPillLabel(title: title, hasMenu: false)
                }
            }
            .help(StartIn.help(folder: chosen.folder.name, row: chosen.row, hasMenu: hasMenu))
            .accessibilityLabel(StartIn.heading)
            .accessibilityValue("\(chosen.folder.name), \(chosen.row.machine)")
            // File ▸ Start In… (⌃⌘P).
            .onChange(of: place.window.requests.wantsStartIn, initial: true) { _, wants in
                guard wants else { return }
                place.window.requests.wantsStartIn = false
                if hasMenu { isOpen = true }
            }
        }
    }

    /// One choice sets the folder and the machine: the window's pick moves to it, and the
    /// words stay in the bar (#5376).
    private func choose(_ key: FolderKey) {
        isOpen = false
        guard key != current else { return }
        place.window.pick = .folder(key)
        place.window.requests.focusPrompt()
    }

    /// Add Folder… (⇧⌘A): into this project, as File ▸ Add Folder… is in its window (#8736).
    private func addFolder() {
        isOpen = false
        // After the popover has closed: a sheet does not open over one closing.
        Task { @MainActor in place.window.requests.folderSheet = .chooseFolder() }
    }
}
