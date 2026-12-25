import AgentsKitCore
import SwiftUI

/// Work on the iPad (#10287, epic #10005), as the Mac main window's (#10012, #10013): the list the
/// sidebar's Work sub-entry names (Next, Issues, Pull requests, Releases, Deploys), for the title menu's
/// project only. It has no All projects item (#10223).
struct RemoteWorkRoot: View {
    @Environment(RemoteModel.self) private var model

    var body: some View {
        Group {
            if model.hasWorkProject {
                // The lists are Work's sub-entries in the sidebar (#10502), as the Mac's (#10399): no tab bar.
                WorkView(model: model)
                    .environment(\.workProjectName, model.shownProjectName)
                    .id(model.workLists.project?.id)
            } else if model.shownWorkProject != nil {
                // The project's lists are being set up: `syncWorkProject` follows the title menu.
                Color.clear.task(id: model.shownWorkProject) { model.syncWorkProject() }
            } else {
                PageEmpty("Choose a project", icon: "folder", line: "Work shows one project at a time.")
            }
        }
        .staleBanner()
        .paperGround()
    }
}

extension RemoteModel {
    /// A tab's list, with no Back, as the Mac's tab bar goes to it.
    func showWorkTab(_ kind: WorkList.Kind) {
        guard workPlace != WorkPlace(kind: kind) else { return }
        var history = LineageHistory<WorkPlace>()
        history.go(WorkPlace(kind: kind))
        workHistory = history
        if openActivity != nil { openActivity = .work(kind) }
    }
}

extension WorkSectionList.Row {
    var workTitle: String {
        switch self {
        case .list(.next): "Next"
        case .list(let kind): kind.title
        case .messages: "Messages"
        case .docs: "Docs"
        }
    }

    var workIcon: String {
        switch self {
        case .list(let kind): kind.sidebarIcon
        case .messages: "message-circle"
        case .docs: "book-open"
        }
    }
}
