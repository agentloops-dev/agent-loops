import AgentsKitCore
import AppKit
import SwiftUI

extension View {
    /// File ▸ Add Folder… in a project's window (#8736): see `AddsFolderToProject`.
    func addsFolderToProject(_ window: FolderWindowState) -> some View {
        modifier(AddsFolderToProject(project: window.project, requests: window.requests,
                                     fallbackName: window.key.folder.lastPathComponent) { [window] in
            window.pick = .folder($0)
        })
    }
}

/// Add Folder… in New Session in Background's window (#8757): into the window's project, as
/// in the project's own window; the new folder is where the session starts.
struct AddsFolderToBackgroundProject: ViewModifier {
    let project: ProjectWindowKey?
    let requests: WindowRequests
    let name: String
    let picked: @MainActor (FolderKey) -> Void

    func body(content: Content) -> some View {
        content.modifier(AddsFolderToProject(project: project, requests: requests,
                                             fallbackName: name.isEmpty ? "this project" : name, picked: picked))
    }
}

/// Add Folder… (⇧⌘A) in a project's window (#8736, `docs/reference/design-system.md`,
/// Windows): the system's folder panel with no project picker, and the folder joins the
/// window's project. A folder already in another project gets a warning and "Move to
/// <project>" first. Its new session's row is then at the top of the list. A folder's own
/// window, and the main one, keep the panel with its Project picker (#2671).
private struct AddsFolderToProject: ViewModifier {
    @Environment(AppModel.self) private var model
    /// The window's project; nil adds nothing.
    let project: ProjectWindowKey?
    let requests: WindowRequests
    /// What the warning calls the project when no name is known: its main folder's.
    let fallbackName: String
    /// The folder added: the window's new session starts in it.
    let picked: @MainActor (FolderKey) -> Void
    /// A folder from another project, waiting on the warning's answer.
    @State private var moving: Moving?

    struct Moving: Identifiable {
        let id = UUID()
        let folder: URL
        /// Its key when it is one of the person's folders already.
        let known: FolderKey?
        let from: String
        let project: String
    }

    func body(content: Content) -> some View {
        content
            .onChange(of: requests.folderSheet) { _, sheet in
                guard let project, case .chooseFolder(let host)? = sheet, model.isOnThisMac(host) else { return }
                requests.folderSheet = nil
                Task { await choose(into: project) }
            }
            .heldAlert({ ProjectWindowAddFolder.warningTitle(folder: $0.folder.lastPathComponent) },
                       item: { moving }, dismiss: { _ in moving = nil }) { moving in
                Button(ProjectWindowAddFolder.moveButton(to: here)) {
                    Task { await add(moving.folder, known: moving.known, project: moving.project) }
                }
                Button("Cancel", role: .cancel) {}
            } message: { moving in
                Text(ProjectWindowAddFolder.warningMessage(from: name(of: moving.from), to: here))
            }
    }

    /// The panel, then the folder into the project, or the warning first.
    private func choose(into project: ProjectWindowKey) async {
        let panel = NSOpenPanel()
        panel.canChooseDirectories = true
        panel.canChooseFiles = false
        panel.allowsMultipleSelection = false
        panel.prompt = "Add"
        panel.message = "The folder joins \(here)."
        let answer = await withCheckedContinuation { done in panel.begin { done.resume(returning: $0) } }
        guard answer == .OK, let chosen = panel.url else { return }
        let folder = Folder.standardize(chosen)
        let known = model.liveFolders.first { model.isOnThisMac($0.key.host) && Folder.standardize($0.key.folder) == folder }
        let named = known.map { $0.project } ?? ProjectWindowAddFolder.projectOnDisk(folder)
        switch ProjectWindowAddFolder.outcome(window: project, folderProject: named) {
        case .add(let id):
            await add(folder, known: known?.key, project: id)
        case .move(let from):
            guard case .project(let id) = project else {
                // A window of a folder in no project: nothing to move it into; added as it is.
                await add(folder, known: known?.key, project: nil)
                return
            }
            if model.projectNames.name(of: from) == nil {
                await model.projectNames.load([from], from: model.controlRequests)
            }
            moving = Moving(folder: folder, known: known?.key, from: from, project: id)
        }
    }

    /// Adds it to `project`, or moves a folder already added; then drafts a new session in it.
    private func add(_ folder: URL, known: FolderKey?, project: String?) async {
        if let known, let project, model.liveFolders.first(where: { $0.key == known })?.project != project {
            if let problem = await model.setProject(project, for: known) {
                model.problem = problem
                return
            }
        } else if known == nil {
            await model.addFolder(folder, project: project)
        }
        let key = known ?? model.liveFolders.first {
            model.isOnThisMac($0.key.host) && Folder.standardize($0.key.folder) == folder
        }?.key
        if let key { picked(key) }
    }

    /// This window's project, as its title names it: with no name known, its main folder's.
    private var here: String {
        if case .project(let id)? = project, let name = model.projectNames.name(of: id) { return name }
        return fallbackName
    }

    /// A project's name, or "another project" when it is not known.
    private func name(of id: String) -> String {
        model.projectNames.name(of: id) ?? "another project"
    }
}
