import AgentsKitCore
import SwiftUI

/// What a project's window gives its new session's prompt bar for **Start in** (#8746): the
/// window's requests, its project's folders, whether it is narrow, and what a choice does
/// (the window's pick moves to it). Also New Session in Background's window (#8757). Nil in a folder's own window and the main window.
struct StartInPlace: Equatable {
    let requests: WindowRequests
    let folders: [FolderKey]
    /// Under 860 pt (#8586): the pill drops the machine.
    let isNarrow: Bool
    /// One choice: the draft's folder and machine move to `key`.
    let choose: @MainActor (_ key: FolderKey) -> Void

    static func == (lhs: StartInPlace, rhs: StartInPlace) -> Bool {
        lhs.requests === rhs.requests && lhs.folders == rhs.folders && lhs.isNarrow == rhs.isNarrow
    }

    /// The same place, with a pill that names the folder alone: the Machine pill beside it
    /// names the machine (#10394).
    var folderOnly: StartInPlace {
        StartInPlace(requests: requests, folders: folders, isNarrow: true, choose: choose)
    }
}

extension EnvironmentValues {
    /// Start in's place, in a project's window (#8746).
    @Entry var startIn: StartInPlace? = nil
}

/// The folder pill of a new session in a project's window (#8746):
/// "web · This Mac". With more than one folder or machine it opens **Start in** (⌃⌘P,
/// `StartInList`); one choice sets the folder and the machine. With one folder on one machine
/// it is the pill alone, with no menu.
struct StartInPill: View {
    @Environment(AppModel.self) private var model
    @Environment(\.sessionPace) private var pace
    let place: StartInPlace
    /// The draft's folder: the window's pick.
    let current: FolderKey
    var showsProject = false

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
            let title = showsProject ? projectName : StartIn.title(folder: chosen.folder.name, machine: chosen.row.machine, isNarrow: place.isNarrow)
            Group {
                if hasMenu {
                    Button { isOpen = true } label: {
                        if showsProject {
                            SelectCapsuleLabel(title: title) { Image(icon: "folder").glyph(size: 12) }
                        } else {
                            StartInPillLabel(title: title, hasMenu: true)
                        }
                    }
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
            .accessibilityLabel(showsProject ? "Project" : StartIn.heading)
            .accessibilityValue("\(chosen.folder.name), \(chosen.row.machine)")
            // File ▸ Start In… (⌃⌘P).
            .onChange(of: place.requests.wantsStartIn, initial: true) { _, wants in
                guard wants else { return }
                place.requests.wantsStartIn = false
                if hasMenu { isOpen = true }
            }
        }
    }

    /// One choice sets the folder and the machine: the window's pick moves to it, and the
    /// words stay in the bar (#5376).
    private func choose(_ key: FolderKey) {
        isOpen = false
        guard key != current else { return }
        place.choose(key)
        place.requests.focusPrompt()
    }

    /// Add Folder… (⇧⌘A): into this project, as File ▸ Add Folder… is in its window (#8736).
    private func addFolder() {
        isOpen = false
        // After the popover has closed: a sheet does not open over one closing.
        Task { @MainActor in place.requests.folderSheet = .chooseFolder() }
    }
}
