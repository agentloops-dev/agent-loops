import AgentsKitCore
import AppKit
import SwiftUI

/// File ▸ New Project… and the Dock's badge (#8734).
extension AppModel {
    /// New Project…: a folder makes a project. The system's folder panel, with the Add Folder
    /// sheet's Project under it (#2671). The new folder's project, once it is added; nil when
    /// the panel was cancelled or the folder is not listed yet.
    func newProject() async -> ProjectWindowKey? {
        guard let chosen = await AddFolderPanel.choose(control: controlRequests) else { return nil }
        await addFolder(chosen.folder, project: chosen.project)
        let folder = Folder.standardize(chosen.folder)
        return liveFolders.first {
            isOnThisMac($0.key.host) && Folder.standardize($0.key.folder) == folder
        }.map(ProjectWindowKey.init)
    }

    /// Keeps the Dock's badge and face up to date while the app runs, whichever windows are
    /// open (#8734): the main window may be closed. The badge
    /// counts each card once, over every project. Once.
    func keepDockTile() {
        guard !dockTileKept else { return }
        dockTileKept = true
        showDockTile()
    }

    private func showDockTile() {
        let (count, mood) = withObservationTracking {
            (needsPersonCount, iconMood)
        } onChange: { [weak self] in
            Task { @MainActor in self?.showDockTile() }
        }
        let label = ProjectMenus.badge(count)
        if NSApp.dockTile.badgeLabel != label { NSApp.dockTile.badgeLabel = label }
        // Set only when the mood changes, as the main window does.
        if mood != dockMood {
            dockMood = mood
            DockMood.show(mood)
        }
    }
}
