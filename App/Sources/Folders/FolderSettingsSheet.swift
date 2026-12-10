import AgentsKitCore
import SwiftUI

/// The panes of Folder Settings (#3280, specs/3273-project-unit): only what belongs to one
/// directory on one machine. What every folder of the project shares is Project Settings'
/// (`ProjectSettingsSheet`).
enum FolderSettingsPane: String, Hashable, CaseIterable, Identifiable {
    case general, diskSpace, notCommitted

    var id: String { rawValue }

    var title: String {
        switch self {
        case .general: "General"
        case .diskSpace: "Disk Space"
        case .notCommitted: "Not Committed"
        }
    }

    var symbol: String {
        switch self {
        case .general: "folder"
        case .diskSpace: "internaldrive"
        case .notCommitted: "eye.slash"
        }
    }
}

/// Which folder's Folder Settings are up, and at which pane.
struct FolderSettingsAsk: Hashable {
    var folder: FolderKey
    var pane: FolderSettingsPane = .general
}

/// One folder's settings, as a sheet over the window (#3280): the path, the machine and the
/// project it is in, its disk space lines and what in its `.agents` is not committed. On the
/// approved design (#8754): its own rail, head and foot. The wide sheet (640); from Project
/// Settings it takes that sheet's place and size.
struct FolderSettingsSheet: View {
    @Environment(AppModel.self) private var model
    @Binding var ask: FolderSettingsAsk?

    static let size = CGSize(width: Paper.SheetWidth.wide, height: 460)

    private var summary: DaemonAPI.FolderSummary? { ask.flatMap { model.work.folder($0.folder) } }

    var body: some View {
        FolderSettingsSharpened(ask: $ask, summary: summary)
            .frame(minWidth: Self.size.width, idealWidth: Self.size.width, maxWidth: .infinity,
                   minHeight: Self.size.height, idealHeight: Self.size.height, maxHeight: .infinity)
            .presentationSizing(.fitted)
    }
}

/// When the disk under this folder is low (#195): a line for low and one for critical.
struct FolderDiskSpacePane: View {
    @Environment(AppModel.self) private var model
    @Environment(\.settingsWriteNote) private var writes
    let summary: DaemonAPI.FolderSummary
    /// The approved rows (#8754).
    var body: some View {
        PaperSettingsSection(FolderSettingsPane.diskSpace.railTitle, note: DiskSpaceWords.note) {
            PaperSettingsRow("Low disk space") {
                diskLine("Low disk space", \.lowPercent, default: DiskThresholds.defaultLowPercent, choices: DiskThresholds.lowChoices)
            }
            PaperSettingsRow("Critical disk space") {
                diskLine("Critical disk space", \.criticalPercent,
                         default: DiskThresholds.defaultCriticalPercent, choices: DiskThresholds.criticalChoices)
            }
        }
    }

    /// One disk space line (#195) as a menu of percents, its default marked and choosing it
    /// putting the folder back to the default. A percent set by hand is offered too.
    private func diskLine(_ title: String, _ key: WritableKeyPath<DiskThresholds, Int?>, default standard: Int,
                          choices: [Int]) -> some View {
        let kept = summary.folder.diskSpace ?? DiskThresholds()
        let current = kept[keyPath: key] ?? standard
        let offered = Set(choices + [current]).sorted()
        // Titled for VoiceOver; the settings row shows the same words beside it.
        return Picker(title, selection: Binding(get: { current }, set: { chosen in
            var lines = kept
            lines[keyPath: key] = chosen == standard ? nil : chosen
            Task { model.settingsWrite(await model.setDiskSpace(lines, for: summary.key), into: writes) }
        })) {
            ForEach(offered, id: \.self) { percent in
                Text(percent == standard ? "\(percent)% (default)" : "\(percent)%").tag(percent)
            }
        }
        .labelsHidden()
        .fixedSize()
        .disabled(model.hosts.isOffline(summary.host))
    }
}

/// What in this folder's `.agents` Git ignores (#3448): it stays on this machine, so the
/// project's other folders do not get it.
struct FolderNotCommittedPane: View {
    @Environment(AppModel.self) private var model
    let summary: DaemonAPI.FolderSummary
    // The approved look (#8754): the pane's title is the sheet's, so only the note is drawn here.
    @State private var reading: DaemonAPI.NotCommittedResponse?
    @State private var problem: String?

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            Text(DiskSpaceWords.notCommittedNote)
                .appText(.supporting)
                .foregroundStyle(Paper.secondary)
                .fixedSize(horizontal: false, vertical: true)
                .padding(.bottom, Paper.Space.m)
            if let problem {
                Text(problem).foregroundStyle(.secondary)
            } else if let reading {
                if !reading.isRepository {
                    Text("This folder is not in a Git repository, so nothing in its .agents is committed.")
                        .foregroundStyle(.secondary)
                } else if reading.paths.isEmpty {
                    Text("Git ignores nothing in this folder's .agents.").foregroundStyle(.secondary)
                } else {
                    VStack(alignment: .leading, spacing: 6) {
                        ForEach(reading.paths, id: \.self) { path in
                            Text(path)
                                .appText(.code)
                                .textSelection(.enabled)
                                .lineLimit(1)
                                .truncationMode(.middle)
                                .help(path)
                        }
                        if reading.more > 0 {
                            Text("and \(reading.more) more").foregroundStyle(.secondary)
                        }
                    }
                    .appText(.supporting)
                    if summary.host == .mac {
                        Button("Show .agents in Finder") {
                            model.reveal(summary.folder.folder.appending(path: ".agents"), on: summary.host)
                        }
                        .buttonStyle(.paper)
                        .appText(.fine)
                        .padding(.top, 14)
                    }
                }
            } else {
                ProgressView().controlSize(.small)
            }
        }
        .task(id: summary.key) {
            do {
                reading = try await model.notCommitted(in: summary.key)
                problem = nil
            } catch {
                problem = model.describe(error)
            }
        }
    }
}

/// Words Folder Settings says.
enum DiskSpaceWords {
    static let note = "When free space on the disk holding this folder or its worktrees falls below "
        + "these, as a percent of the disk, the machine's row and page say so and "
        + "machine.disk_low is raised for agents and workflows. Saved in .agents/folder.json."
    static let notCommittedNote = "What in this folder's .agents Git ignores. It stays on this machine: "
        + "the project's other folders do not get it."
}

/// A folder as a person writes it: `~/Agents` on this Mac, the full path on
/// a server, where `~` would be somebody else's home.
enum FolderPlace {
    static func path(_ folder: URL, on host: MachineRef) -> String {
        let path = folder.path
        guard host == .mac else { return path }
        let home = RealHome.path
        if path == home { return "~" }
        if path.hasPrefix(home + "/") { return "~" + path.dropFirst(home.count) }
        return path
    }
}

extension View {
    /// Project Settings or Folder Settings, as one sheet over the window (#3280): Folder
    /// Settings… in Project Settings' Folders swaps one for the other without a second sheet.
    /// `folder` is a project window's own folder (#9142), which the sheet acts on; nil in the
    /// main window, where the selected folder is.
    func settingsSheets(_ requests: WindowRequests, folder: FolderKey? = nil) -> some View {
        sheet(isPresented: Binding(get: { requests.projectSettings != nil || requests.folderSettings != nil },
                                   set: { if !$0 { requests.projectSettings = nil; requests.folderSettings = nil } })) {
            Group {
                if requests.folderSettings != nil {
                    FolderSettingsSheet(ask: Binding(get: { requests.folderSettings },
                                                     set: { requests.folderSettings = $0 }))
                } else {
                    ProjectSettingsSheet(pane: Binding(get: { requests.projectSettings },
                                                       set: { requests.projectSettings = $0 }))
                }
            }
            .environment(requests)
            // A sheet does not get what the window sets inside it: say the window's folder here,
            // for the sheet and the catalog's Add (#9142).
            .environment(\.windowFolder, folder)
            .paperSheet()
        }
    }
}
