import AgentsKitCore
import AppKit
import SwiftUI

/// The menu bar, the Window menu and the Dock with one main window per project (#8734,
/// behind `project-windows`): New Project…, the Dock's menu and badge.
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

    /// The Dock's New Session (#8734): in the last-used project's window, which comes to the
    /// front, or opens, at its new session.
    func newSessionInProject(_ key: ProjectWindowKey) {
        guard let openProjectWindow else { return }
        if let window = projectWindows[key] {
            window.pick = .folder(newSessionFolder(in: window))
            draftWorktree = nil
            window.requests.focusPrompt()
        } else if let main = key.group(in: SidebarProjects.groups(SidebarOrder.folders(liveFolders, servers: hosts.servers)))?.main.key {
            projectWindowPicks[key] = .folder(main)
        }
        openProjectWindow(key)
    }

    /// Keeps the Dock's badge and face up to date while the app runs, whichever windows are
    /// open (#8734): with `project-windows` on, the main window may be closed. The badge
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

/// The Dock's menu with project windows on (#8734): the project windows, then New Session in
/// the last-used project, Open Project… and Open Recent.
@MainActor
enum ProjectDockMenu {
    static func menu(model: AppModel, target: AgentsAppDelegate) -> NSMenu {
        let menu = NSMenu()
        for item in ProjectMenus.dock(model.openProjectLists, lastUsed: model.lastProjectWindow) {
            switch item {
            case .window(let key, let name):
                menu.addItem(entry(name, #selector(AgentsAppDelegate.openProject(_:)), target, key))
            case .separator:
                menu.addItem(.separator())
            case .newSession(let key):
                let entry = entry(ProjectMenus.newSession, #selector(AgentsAppDelegate.newSession(_:)), target, key)
                if key == nil {
                    entry.action = nil
                    entry.toolTip = ProjectMenus.newSessionNeedsProject
                }
                menu.addItem(entry)
            case .openProject:
                menu.addItem(entry(OpenProjectList.Words.menuItem, #selector(AgentsAppDelegate.showOpenProject(_:)), target, nil))
            case .openRecent(let rows):
                let recent = NSMenuItem(title: OpenProjectList.Words.openRecent, action: nil, keyEquivalent: "")
                let sub = NSMenu(title: OpenProjectList.Words.openRecent)
                for row in rows {
                    let entry = entry(row.name, row.canOpen ? #selector(AgentsAppDelegate.openProject(_:)) : nil, target, row.key)
                    entry.toolTip = row.canOpen ? row.detail : OpenProjectList.Words.goneHelp
                    sub.addItem(entry)
                }
                if !rows.isEmpty { sub.addItem(.separator()) }
                sub.addItem(entry(OpenProjectList.Words.clearMenu,
                                  rows.isEmpty ? nil : #selector(AgentsAppDelegate.clearRecent(_:)), target, nil))
                recent.submenu = sub
                menu.addItem(recent)
            }
        }
        return menu
    }

    private static func entry(_ title: String, _ action: Selector?, _ target: AnyObject,
                              _ key: ProjectWindowKey?) -> NSMenuItem {
        let item = NSMenuItem(title: title, action: action, keyEquivalent: "")
        item.target = target
        item.representedObject = key?.stored
        return item
    }
}

extension View {
    /// The window's item in the Window menu says "project — section · page" (#8734), as its
    /// title bar does, rather than the title alone.
    func projectWindowsMenuItem() -> some View {
        background(WindowsMenuItemName().frame(width: 0, height: 0))
    }
}

/// Names its window's Window menu item from the window's title and subtitle, again each time
/// either changes: AppKit names the item from the title alone whenever the title is set.
private struct WindowsMenuItemName: NSViewRepresentable {
    func makeNSView(context: Context) -> Watcher { Watcher() }
    func updateNSView(_ view: Watcher, context: Context) { view.name() }

    final class Watcher: NSView {
        private var watches: [NSKeyValueObservation] = []

        override func viewDidMoveToWindow() {
            super.viewDidMoveToWindow()
            watches = []
            guard let window else { return }
            let rename: (NSWindow, NSKeyValueObservedChange<String>) -> Void = { [weak self] _, _ in
                DispatchQueue.main.async { self?.name() }
            }
            watches = [window.observe(\.title, changeHandler: rename), window.observe(\.subtitle, changeHandler: rename)]
            name()
        }

        func name() {
            guard let window, !window.isExcludedFromWindowsMenu else { return }
            let item = ProjectMenus.windowItem(title: window.title, subtitle: window.subtitle)
            NSApp.changeWindowsItem(window, title: item, filename: false)
        }
    }
}
