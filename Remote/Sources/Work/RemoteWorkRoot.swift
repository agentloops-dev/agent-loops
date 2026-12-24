import AgentsKitCore
import SwiftUI

/// Work on the iPad (#10287, epic #10005), as the Mac main window's (#10012, #10013): a tab bar of
/// Next, Issues, Pull requests, Releases and Deploys over the open tab's list, for the title menu's
/// project only. It has no All projects item (#10223).
struct RemoteWorkRoot: View {
    @Environment(RemoteModel.self) private var model

    var body: some View {
        Group {
            if model.hasWorkProject {
                VStack(spacing: 0) {
                    RemoteWorkTabs()
                    WorkView(model: model)
                        .environment(\.workProjectName, model.shownProjectName)
                        .id(model.workLists.project?.id)
                }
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

/// The tab bar: a tab opens its list, with no Back (the tabs are the way between lists; Back is for
/// an item's page), as the Mac's. The control takes the page's width and the five titles share it,
/// so none is cut off (#10370); "Pull requests" is "PRs" here, as it has no room for more.
private struct RemoteWorkTabs: View {
    @Environment(RemoteModel.self) private var model

    var body: some View {
        Picker(MainWindowWork.title, selection: Binding(
            get: { MainWindowWork.tab(of: model.workPlace) },
            set: { picked in if let picked { model.showWorkTab(picked) } })) {
            ForEach(MainWindowWork.tabs) { kind in
                Text(Self.title(kind)).tag(Optional(kind))
                    .accessibilityLabel(MainWindowWork.tabTitle(kind))
            }
        }
        .pickerStyle(.segmented)
        .labelsHidden()
        .padding(.horizontal, Paper.Space.m)
        .padding(.vertical, Paper.Space.s)
    }

    static func title(_ kind: WorkList.Kind) -> String {
        kind == .pr ? "PRs" : MainWindowWork.tabTitle(kind)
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
