import AgentsKitCore
import SwiftUI
import UIKit

extension View {
    /// The project title menu on a section's root (#9241, gates #9124 and #9126): the project in
    /// view under the large title, a press showing the projects to pick from, All Projects,
    /// Project Settings… and, on an iPad, Open in New Window. Once the title goes inline as the
    /// list scrolls, the title itself holds the same menu. In the view with no project it says
    /// "All projects" and lists the projects to pick from.
    /// `isOn` false leaves it out, for a list that is a root only beside an iPad's rail.
    func projectTitleMenu(_ isOn: Bool = true) -> some View {
        modifier(ProjectTitleMenuModifier(isOn: isOn))
    }
}

private struct ProjectTitleMenuModifier: ViewModifier {
    @Environment(RemoteModel.self) private var model
    let isOn: Bool

    func body(content: Content) -> some View {
        if !isOn || model.needsPairing || model.projectGroups.isEmpty {
            content
        } else {
            let name = model.showsNoProject ? ProjectTitleMenu.noProjectTitle : (model.shownProjectName ?? "")
            content
                .toolbar {
                    ToolbarItem(placement: .largeSubtitle) {
                        ProjectTitlePicker(name: name, inToolbar: false)
                    }
                }
                .toolbarTitleMenu { ProjectTitleMenuItems() }
        }
    }
}

/// The same project picker in the title or beside New on the iPhone.
struct ProjectTitlePicker: View {
    @Environment(\.dynamicTypeSize) private var typeSize
    let name: String
    let inToolbar: Bool

    var body: some View {
        Menu {
            ProjectTitleMenuItems()
        } label: {
            if inToolbar, typeSize.isAccessibilitySize {
                Image(icon: "folder")
            } else {
                HStack(spacing: Paper.Space.xs) {
                    Text(name).lineLimit(1)
                    Image(icon: "chevron.down").imageScale(.small)
                }
                .appText(.supporting)
                .foregroundStyle(inToolbar ? Paper.ink : Paper.secondary)
            }
        }
        .accessibilityLabel(ProjectTitleMenu.label(project: name))
        .accessibilityHint(ProjectTitleMenu.hint)
    }
}

/// The menu's items: the projects, the one in view ticked; then All Projects, Project
/// Settings… and Open in New Window, which the view with no project leaves out.
private struct ProjectTitleMenuItems: View {
    @Environment(RemoteModel.self) private var model
    @Environment(\.supportsMultipleWindows) private var supportsMultipleWindows
    @Environment(\.openWindow) private var openWindow
    @Environment(\.openedProject) private var openedProject

    var body: some View {
        let noProject = model.showsNoProject
        Section(ProjectTitleMenu.heading) {
            ForEach(model.projectGroups) { group in
                let key = ProjectWindowKey(group.main)
                Button {
                    model.pickProject(key)
                } label: {
                    if !noProject, key == model.shownProject {
                        Label(model.projectName(of: group), icon: "checkmark")
                    } else {
                        Text(model.projectName(of: group))
                    }
                }
            }
        }
        if !noProject {
            Section {
                Button(ProjectTitleMenu.allProjects, icon: ProjectTitleMenu.allProjectsIcon) {
                    model.allProjectsAsked = true
                }
                if let folder = model.shownProjectFolder {
                    Button(ProjectTitleMenu.projectSettings, icon: ProjectTitleMenu.projectSettingsIcon) {
                        model.projectSettingsFolder = folder
                    }
                    // An iPad scene of the whole project (#9521), at its four columns, or that
                    // scene brought forward; an iPhone has one scene. The scene that names this
                    // project has no item: it would bring only itself forward.
                    if supportsMultipleWindows, UIDevice.current.userInterfaceIdiom == .pad,
                       let shown = model.shownProject,
                       ProjectScenes<UUID>.offersNewWindow(opened: openedProject, shown: shown) {
                        Button(ProjectTitleMenu.openInNewWindow, icon: ProjectTitleMenu.openInNewWindowIcon) {
                            openWindow(id: RemoteScenes.sceneID, value: shown)
                        }
                    }
                }
            }
        }
    }
}
