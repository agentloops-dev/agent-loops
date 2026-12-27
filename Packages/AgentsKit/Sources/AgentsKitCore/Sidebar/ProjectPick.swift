import Foundation

/// One project at a time on the Remote (#8961, epic #8952): it shows the project its picker
/// names, as a Mac window shows its own (#8728), and sends that project's ID on every
/// project-scoped call and in `presence/report`'s `projects`. The web page's
/// `Web/src/model/projectPick.ts` is the same.
public enum ProjectPick {
    /// The picker's name, for assistive tech and its help.
    public static let label = "Project"
    public static let help = "Show one project: its folders, sessions and work"

    /// Project-scoped methods the picked project never fills: the project a new folder joins
    /// and the one a folder moves to mean another project, and the folder list stays whole,
    /// as the picker lists every project from it.
    public static let ownProject: Set<String> = ["folders/add", "folders/setProject", "folders/list"]

    /// The project shown: the one picked while it still has a folder, else the first group's.
    public static func shown(_ groups: [SidebarProjects.Group], picked: ProjectWindowKey?) -> ProjectWindowKey? {
        if let picked, picked.group(in: groups) != nil { return picked }
        return groups.first.map { ProjectWindowKey($0.main) }
    }

    /// The folders the picker lists (#10700): `listed`, with the Mac's from `mac` when it was read
    /// with no project; then any Mac folder `listed` has that `mac` does not (added since the read).
    /// A project-scoped catch-up lists only the shown project's folders, so the picker cannot use
    /// that alone. The other hosts' are as listed.
    public static func pickerFolders(_ listed: [DaemonAPI.FolderSummary],
                                     mac: [DaemonAPI.FolderSummary]?) -> [DaemonAPI.FolderSummary] {
        guard let mac else { return listed }
        let whole = mac.filter { $0.host == .mac && !$0.folder.isArchived }
        let keys = Set(whole.map(\.key))
        return listed.filter { $0.host != .mac } + whole + listed.filter { $0.host == .mac && !keys.contains($0.key) }
    }

    /// A project's ID as the wire takes it: nil for a folder in no project.
    public static func wireProject(_ key: ProjectWindowKey?) -> String? {
        if case .project(let id) = key { return id }
        return nil
    }

    /// `params` with `project` when `method` is project-scoped and neither the caller nor the
    /// folder or session it names (`ProjectScope`, #8960) gave one. An older server ignores
    /// the field (#8954), so it goes to every server.
    public static func withProject(_ method: String, _ params: JSONValue?, project: String?) -> JSONValue? {
        guard let project, Capability.projectScoped.contains(method), !ownProject.contains(method) else { return params }
        switch params {
        case nil, .null:
            return .object(["project": .string(project)])
        case .object(var fields):
            if let named = fields["project"], named != .null { return params }
            fields["project"] = .string(project)
            return .object(fields)
        default:
            return params
        }
    }
}
