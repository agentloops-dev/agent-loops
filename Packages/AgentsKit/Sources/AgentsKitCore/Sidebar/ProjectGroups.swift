import Foundation
import Observation

/// One project's group, observed alone (#8883): a project window reads this, so it draws
/// again only for a change in its own project's folders.
@MainActor
@Observable
public final class ObservedProjectGroup {
    public fileprivate(set) var group: SidebarProjects.Group?

    fileprivate init(_ group: SidebarProjects.Group?) { self.group = group }
}

/// Every project's group, in the sidebar's order, observed as one (#8892): Welcome, Open
/// Project, File ▸ Open Recent and the Dock menu read this, so none of them groups every
/// folder again for each change.
@MainActor
@Observable
public final class ObservedProjectList {
    public fileprivate(set) var groups: [SidebarProjects.Group]

    fileprivate init(_ groups: [SidebarProjects.Group]) { self.groups = groups }
}

/// One folder's summary, observed alone (#8883): a page of one folder reads this, so it
/// draws again only for a change in that folder.
@MainActor
@Observable
public final class ObservedFolder {
    public fileprivate(set) var summary: DaemonAPI.FolderSummary?

    fileprivate init(_ summary: DaemonAPI.FolderSummary?) { self.summary = summary }
}

/// The sidebar's groups, made once for each change of the folders (#8883), and given to each
/// window as its own observed group or folder.
///
/// Before, each project window sorted and grouped every folder in its body, so each change in
/// any project made every window do O(F·M) again and draw again: with 12 windows the main
/// thread was busy in 96% of samples (#8882, finding 1). Now a change costs O(F) once, plus
/// O(1) for each window, and only the windows of the changed project draw again.
///
/// A cell is set only when its value changes. Cells stay for the life of the app: there is
/// one for each folder or project that a window has asked for, which is at most the folders
/// that this device has known.
@MainActor
public final class ProjectGroups {
    private var groups: [ProjectWindowKey: SidebarProjects.Group] = [:]
    private var summaries: [FolderKey: DaemonAPI.FolderSummary] = [:]
    private var groupCells: [ProjectWindowKey: ObservedProjectGroup] = [:]
    private var shapeCells: [ProjectWindowKey: ObservedProjectGroup] = [:]
    private var folderCells: [FolderKey: ObservedFolder] = [:]
    /// Every live project's group, in the sidebar's order (#8892).
    public let all = ObservedProjectList([])

    public init() {}

    /// Groups `folders` (every folder, archived too) once, and sets each cell whose value
    /// changed. The groups are of the live folders, in the sidebar's order.
    public func update(folders: [DaemonAPI.FolderSummary], servers: [MachineRef], here: MachineRef = .mac) {
        let live = folders.filter { !$0.folder.isArchived }
        let ordered = SidebarProjects.groups(SidebarOrder.folders(live, servers: servers), here: here)
        var groups: [ProjectWindowKey: SidebarProjects.Group] = [:]
        for group in ordered {
            let key = ProjectWindowKey(group.main)
            // The first, as `ProjectWindowKey.group(in:)` takes it.
            if groups[key] == nil { groups[key] = group }
        }
        var summaries: [FolderKey: DaemonAPI.FolderSummary] = [:]
        for summary in folders where summaries[summary.key] == nil { summaries[summary.key] = summary }
        self.groups = groups
        self.summaries = summaries
        if all.groups != ordered { all.groups = ordered }
        for (key, cell) in groupCells where cell.group != groups[key] { cell.group = groups[key] }
        for (key, cell) in shapeCells where !SidebarProjects.Group.sameShape(cell.group, groups[key]) {
            cell.group = groups[key]
        }
        for (key, cell) in folderCells where cell.summary != summaries[key] { cell.summary = summaries[key] }
    }

    /// The observed group of `key`'s project.
    public func cell(_ key: ProjectWindowKey) -> ObservedProjectGroup {
        if let cell = groupCells[key] { return cell }
        let cell = ObservedProjectGroup(groups[key])
        groupCells[key] = cell
        return cell
    }

    /// The observed group of `key`'s project, set again only when its shape changes (#9062):
    /// its folders, their names, machines and projects, not what each line a session writes
    /// changes (`FolderSummary.sameShape`). A project window frames itself with this, so
    /// a line or a start in its project does not draw the whole window and its list again.
    /// The values it leaves as they were are read where they are drawn, from `cell(_:)`.
    public func shapeCell(_ key: ProjectWindowKey) -> ObservedProjectGroup {
        if let cell = shapeCells[key] { return cell }
        let cell = ObservedProjectGroup(groups[key])
        shapeCells[key] = cell
        return cell
    }

    /// The observed summary of the folder `key`, archived or not.
    public func cell(_ key: FolderKey) -> ObservedFolder {
        if let cell = folderCells[key] { return cell }
        let cell = ObservedFolder(summaries[key])
        folderCells[key] = cell
        return cell
    }
}
