import AgentsKitCore
import SwiftUI

// The Catalog sheets for one project (#8759, epic #8750; the #8589 wireframes, section 11),
// behind `settings-sharpened`: **Add to** says "shop (this project)" or "You (every project)",
// with the path in the field note, in place of "Add to folder" and "Add to ~/.agents". The
// search has its states: before a search, no match, first load and a registry that cannot be
// reached.

/// The folder of the window's project that "this project" writes to: on this Mac, as the
/// catalogue's daemon is this Mac's.
struct CatalogProject: Equatable {
    /// The project's name: "shop".
    let name: String
    /// The folder's path.
    let folder: String
    /// The folder's name: "shop-web".
    let folderName: String

    var destination: DaemonAPI.SkillDestination { .folder(folder: folder) }
}

extension AppModel {
    /// Where "this project" writes (#8759): the folder the sheet was opened on, else the folder
    /// of the window's last session (`newSessionFolder(in:)`), else that of the last project
    /// window used (App Settings is "Same in every window"). Never another project. Nil when
    /// there is no project window: then only You is offered.
    func catalogProject(for destination: DaemonAPI.SkillDestination, window: FolderKey?) -> CatalogProject? {
        if case .folder(let path) = destination {
            if let summary = liveFolders.first(where: { $0.key.host == .mac && $0.key.folder.path == path }) {
                return catalogProject(summary)
            }
            let name = URL(filePath: path).lastPathComponent
            return CatalogProject(name: name, folder: path, folderName: name)
        }
        let state = window.flatMap(ownWindow(of:)) ?? lastProjectWindow.flatMap { projectWindows[$0] }
        guard let state else { return nil }
        let last = newSessionFolder(in: state)
        let summary = liveFolders.first { $0.key == last && $0.key.host == .mac }
            ?? state.project.flatMap { project in liveFolders.first { $0.key.host == .mac && project.holds($0) } }
        return summary.map(catalogProject)
    }

    private func catalogProject(_ summary: DaemonAPI.FolderSummary) -> CatalogProject {
        CatalogProject(name: projectNames.name(of: summary.project) ?? summary.name,
                       folder: summary.key.folder.path, folderName: summary.name)
    }
}

/// **Add to** (#8759): the project or You, as a segmented control, and the field note with
/// the path. With no project window, only You.
struct CatalogAddTo: View {
    let kind: CatalogAddToWords.Kind
    let project: CatalogProject?
    @Binding var destination: DaemonAPI.SkillDestination

    var body: some View {
        VStack(alignment: .leading, spacing: Paper.Space.xs) {
            Text(CatalogAddToWords.label)
                .appText(.supporting)
                .fontWeight(.semibold)
                .foregroundStyle(Paper.secondary)
            Picker(CatalogAddToWords.label, selection: $destination) {
                if let project {
                    Text(CatalogAddToWords.project(project.name)).tag(project.destination)
                }
                Text(CatalogAddToWords.you).tag(DaemonAPI.SkillDestination.personal)
            }
            .pickerStyle(.segmented)
            .labelsHidden()
            .fixedSize()
            .accessibilityHint(note)
            FieldNote(tone: .neutral, text: note)
        }
    }

    private var note: String {
        guard case .folder = destination, let project else {
            return CatalogAddToWords.note(kind, project: nil, folder: nil)
        }
        return CatalogAddToWords.note(kind, project: project.name, folder: project.folderName)
    }
}

/// A catalogue search's state in the place of its results (#8759): before a search, no match,
/// first load (the rows' shape) and a registry that cannot be reached, with Try Again.
struct CatalogSearchState: View {
    enum State: Equatable {
        case before
        case noMatch(String)
        case loading
        case unreachable(String)
    }

    /// The state for a search, or nil when there is a list (or a sentence) to show: every
    /// marketplace off, a failure other than an unreachable host, or results.
    /// `lists` is a marketplace that lists itself whole before anything is typed.
    static func of(off: Bool, unreachable host: String?, hasOther: Bool, searching: Bool, searched: Bool,
                   query: String, lists: Bool) -> State? {
        if off { return nil }
        if let host { return .unreachable(host) }
        if hasOther { return nil }
        if searching { return .loading }
        if searched { return .noMatch(query) }
        return lists ? .loading : .before
    }

    let kind: CatalogAddToWords.Kind
    let state: State
    var addByHand: (() -> Void)?
    var tryAgain: (() -> Void)?

    var body: some View {
        switch state {
        case .loading:
            VStack(alignment: .leading, spacing: Paper.Space.xs) { WorkPlaceholderRows(count: 4) }
                .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
                .accessibilityElement()
                .accessibilityLabel("Loading")
        case .before:
            empty("magnifyingglass", CatalogAddToWords.beforeSearchTitle, CatalogAddToWords.beforeSearchLine)
        case .noMatch(let query):
            ContentUnavailableView {
                Label(CatalogAddToWords.noMatch(kind, query: query), icon: "xmark.circle")
            } description: {
                if kind == .connector, addByHand != nil {
                    Text(Self.byHandLine)
                } else {
                    Text(CatalogAddToWords.noMatchLine(kind))
                }
            }
            .environment(\.openURL, OpenURLAction { _ in addByHand?(); return .handled })
            .frame(maxWidth: .infinity, maxHeight: .infinity)
        case .unreachable(let host):
            ContentUnavailableView {
                Label(CatalogAddToWords.unreachable(host), icon: "icloud.slash")
            } description: {
                Text(CatalogAddToWords.unreachableLine(kind))
            } actions: {
                if let tryAgain { Button(CatalogAddToWords.tryAgain, action: tryAgain).buttonStyle(.paper) }
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)
        }
    }

    /// "Try another registry, or Add by Hand…", the last words a link.
    private static var byHandLine: AttributedString {
        var line = AttributedString("Try another registry, or ")
        var link = AttributedString(CatalogAddToWords.addByHand)
        link.link = URL(string: "agents-catalog://by-hand")
        line += link
        return line
    }

    private func empty(_ icon: String, _ title: String, _ line: String) -> some View {
        ContentUnavailableView(title, icon: icon, description: Text(line))
            .frame(maxWidth: .infinity, maxHeight: .infinity)
    }
}
