import AgentsKitCore
import SwiftUI

// Folder Settings (⌃⌥⌘,) on the approved design (#8754, epic #8750; the #8585 spec, section 7),
// a wide sheet (640) with the rail's grey selection, the
// title "shop-api · General" with the machine chip, the app Settings sections and rows, and a
// foot of Show in Finder and Done. Move… opens a narrow sheet with the project picker, the only
// one in the app. A machine that is offline and a folder that is missing each have a banner.

extension FolderSettingsPane {
    /// Its name in the rail and the title: sentence case, as the approved
    /// pictures have it.
    var railTitle: String {
        switch self {
        case .general: "General"
        case .diskSpace: "Disk space"
        case .notCommitted: "Not committed"
        }
    }
}

extension FolderSettingsSheet {
    /// The rail's width, as Project Settings' (#8585).
    static let sharpenedRail: CGFloat = 200
}

/// The sheet: the rail on the left from top to bottom, then the head, the
/// banners, the pane and the foot.
struct FolderSettingsSharpened: View {
    @Environment(AppModel.self) private var model
    @Binding var ask: FolderSettingsAsk?
    let summary: DaemonAPI.FolderSummary?

    @State private var moving = false
    /// The Archive question is up (the missing banner's Archive…, General's Archive Folder…).
    @State private var archiving = false
    /// The folder is being archived: the row's button says Archiving… (#9180).
    @State private var archivingNow = false
    /// Why the last write in a pane failed (#9170), shown above the foot.
    @State private var writes = SettingsWriteNote()
    /// Not Committed's reading, kept while the sheet is open (finding 22 of #8750).
    @State private var notCommitted: FolderNotCommittedRead?

    private var chosen: FolderSettingsPane { ask?.pane ?? .general }

    var body: some View {
        HStack(spacing: 0) {
            FolderSettingsRail(chosen: Binding(get: { chosen }, set: { ask?.pane = $0 }))
            Divider()
            VStack(alignment: .leading, spacing: 0) {
                head
                ScrollView {
                    VStack(alignment: .leading, spacing: Paper.Space.l) {
                        if let summary {
                            banners(summary)
                            switch chosen {
                            case .general: FolderGeneralSharpenedPane(summary: summary, moving: $moving,
                                                                        archiving: $archiving, archivingNow: archivingNow)
                            case .diskSpace: FolderDiskSpacePane(summary: summary)
                            case .notCommitted: FolderNotCommittedPane(summary: summary, kept: $notCommitted)
                            }
                        } else {
                            Text("This folder is not here any more.").foregroundStyle(Paper.secondary)
                        }
                    }
                    .frame(maxWidth: .infinity, alignment: .topLeading)
                    .padding(.horizontal, Paper.Space.xl)
                    .padding(.bottom, Paper.Space.l)
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
                .environment(\.settingsWriteNote, writes)
                if let note = writes.note {
                    SheetNote(tone: note.tone, text: note.text, reservesSpace: false)
                        .padding(.horizontal, Paper.Space.xl)
                        .padding(.vertical, Paper.Space.s)
                }
                Divider()
                foot
            }
        }
        .onChange(of: chosen) { writes.clear() }
        .sheet(isPresented: $moving) {
            if let summary {
                FolderMoveSheet(summary: summary) { moved in
                    moving = false
                    // The folder left this window's project: its settings go with it.
                    if moved { ask = nil }
                }
                .environment(model)
                .paperSheet()
            }
        }
        .heldAlert(summary.map { FolderSettingsWords.archiveQuestion($0.name) } ?? "",
                   isPresented: $archiving, presenting: summary) { folder in
            Button(FolderSettingsWords.archiveButton, role: .destructive) {
                Task {
                    archivingNow = true
                    await model.archiveFolder(folder.key)
                    archivingNow = false
                    ask = nil
                }
            }
            Button("Cancel", role: .cancel) {}
        } message: { _ in
            Text(FolderSettingsWords.archiveMessage)
        }
    }

    /// "shop-api · General" and the chip of the folder's machine.
    private var head: some View {
        HStack(spacing: Paper.Space.s) {
            Text(FolderSettingsWords.title(folder: summary?.name ?? ProjectSettingsWords.folderTitle,
                                           pane: chosen.railTitle))
                .appText(.reading)
                .fontWeight(.semibold)
                .lineLimit(1)
                .truncationMode(.middle)
                .accessibilityAddTraits(.isHeader)
            if let summary {
                Label {
                    Text(model.hosts.label(summary.host))
                } icon: {
                    Image(icon: summary.host == .mac ? "laptopcomputer" : "server.rack")
                }
                .appText(.fine)
                .foregroundStyle(Paper.secondary)
                .padding(.horizontal, Paper.Space.s)
                .padding(.vertical, 2)
                .paperPill()
                .fixedSize()
            }
            Spacer(minLength: 0)
        }
        .padding(.horizontal, Paper.Space.xl)
        .padding(.top, Paper.Space.l)
        .padding(.bottom, Paper.Space.m)
    }

    /// The machine is offline (the last read shows, changes wait), or the folder is missing.
    @ViewBuilder private func banners(_ summary: DaemonAPI.FolderSummary) -> some View {
        let machine = model.hosts.label(summary.host)
        if model.hosts.isOffline(summary.host) {
            PaneBanner(tone: .warning, symbol: "wifi.slash", FolderSettingsWords.offlineLine(machine: machine),
                       detail: FolderSettingsWords.offlineDetail(folder: summary.name, since: offlineSince(summary.host)))
        } else if !summary.exists {
            PaneBanner(tone: .failure, symbol: "folder.badge.minus", FolderSettingsWords.missingLine,
                       detail: FolderSettingsWords.missingDetail(
                        path: FolderPlace.path(summary.folder.folder, on: summary.host), machine: machine)) {
                Button(FolderSettingsWords.archive, role: .destructive) { archiving = true }
                    .help(FolderSettingsWords.archiveBannerHelp)
            }
        }
    }

    private func offlineSince(_ host: MachineRef) -> Date? {
        if case .offline(let since) = model.hosts.state(host) { return since }
        return nil
    }

    /// Show in Finder on the left, as a link, for a folder on this Mac that is there; Done last.
    private var foot: some View {
        HStack(spacing: Paper.Space.s) {
            if let summary, summary.host == .mac, summary.exists {
                Button("Show in Finder") { model.reveal(summary.folder.folder, on: summary.host) }
                    .paperLink()
            }
            Spacer(minLength: 0)
            Button("Done") { ask = nil }
                .buttonStyle(.paperProminent)
                .keyboardShortcut(.defaultAction)
        }
        .padding(.horizontal, Paper.Space.xl)
        .padding(.vertical, Paper.Space.m)
    }
}

/// The rail: General, Disk space and Not committed, with the grey selection and the 3 pt bar.
/// A List, so ↑ and ↓ move through the rows, as in App Settings.
private struct FolderSettingsRail: View {
    @Binding var chosen: FolderSettingsPane
    /// Quiet rows (#9836, flag `dot-rows`): a dot or a grey icon, and the title.
    @AppStorage(FeatureFlag.dotRows.key, store: WindowDefaults.store) private var dotRowsOn = false

    var body: some View {
        List(selection: Binding(get: { chosen }, set: { if let next = $0 { chosen = next } })) {
            ForEach(FolderSettingsPane.allCases) { each in
                PaperRow(each.railTitle) {
                    PaperRowIcon(icon: each.symbol)
                } trailing: {
                    EmptyView()
                }
                .paperRowSelected(chosen == each)
                .listRowInsets(EdgeInsets())
                .tag(each)
            }
        }
        .listStyle(.sidebar)
        .background(SidebarHighlightOff())
        .environment(\.sidebarRowSize, .small)
        .paperRowQuiet(dotRowsOn)
        .scrollContentBackground(.hidden)
        .padding(.top, Paper.Space.m)
        .frame(width: FolderSettingsSheet.sharpenedRail)
        .frame(maxHeight: .infinity)
        .background(Paper.sidebar)
    }
}

/// General: Name, Place, Project with Move…, Helpers and Cost on one card,
/// then Archive.
private struct FolderGeneralSharpenedPane: View {
    @Environment(AppModel.self) private var model
    let summary: DaemonAPI.FolderSummary
    @Binding var moving: Bool
    /// Asks the Archive question; the sheet archives on its answer.
    @Binding var archiving: Bool
    let archivingNow: Bool

    private var offline: Bool { model.hosts.isOffline(summary.host) }

    var body: some View {
        VStack(alignment: .leading, spacing: Paper.Space.l) {
            PaperSettingsSection(FolderSettingsWords.folderSection) {
                PaperSettingsRow(FolderSettingsWords.name) {
                    Text(summary.name).textSelection(.enabled)
                }
                PaperSettingsRow(FolderSettingsWords.place,
                                 help: FolderSettingsWords.placeHelp(machine: model.hosts.label(summary.host),
                                                                     offline: offline)) {
                    Text(FolderPlace.path(summary.folder.folder, on: summary.host))
                        .appText(.code)
                        .foregroundStyle(Paper.secondary)
                        .lineLimit(1)
                        .truncationMode(.middle)
                        .textSelection(.enabled)
                        .help(summary.folder.folder.path)
                }
                PaperSettingsRow(FolderSettingsWords.project, help: FolderSettingsWords.projectHelp) {
                    HStack(spacing: Paper.Space.s) {
                        Text(FolderSettingsWords.projectValue(
                            project: summary.project, name: model.projectNames.name(of: summary.project),
                            reachable: model.controlRequests != nil && !model.projectNames.failed,
                            listed: model.projectNames.ids))
                        Button(FolderSettingsWords.move) { moving = true }
                            .paperLink()
                            .disabled(offline || model.controlRequests == nil)
                            .help(model.controlRequests == nil ? ProjectWords.noControlPlane : FolderSettingsWords.moveHelp)
                    }
                }
                PaperSettingsRow(HelperLimitWords.helpers, help: HelperLimitWords.source(summary)) {
                    Text(HelperLimitWords.helpersNow(summary)).monospacedDigit()
                }
                PaperSettingsRow(FolderSettingsWords.cost, help: unmeasured) {
                    Text(Cost.total(of: summary.costToDate) ?? "Nothing priced yet")
                        .monospacedDigit()
                        .foregroundStyle(Cost.total(of: summary.costToDate) == nil ? Paper.secondary : Paper.ink)
                }
            }
            PaperSettingsSection(FolderSettingsWords.archiveSection) {
                PaperSettingsRow(FolderSettingsWords.archiveRow, help: FolderSettingsWords.archiveHelp) {
                    // It asks first (#9180), as the missing banner's Archive… does.
                    Button(FolderSettingsWords.archiveRowButton) { archiving = true }
                        .buttonStyle(.paper)
                        .disabled(offline || archivingNow)
                        .paperBusy(archivingNow, verb: FolderSettingsWords.archiving)
                }
                // Its sessions as a .tar.gz, and an export brought back (#1001); off while one
                // is on its way (#2437). Here since the rail's list has no folder menu (#9131).
                PaperSettingsRow(FolderSettingsWords.sessionsRow, help: FolderSettingsWords.sessionsHelp) {
                    HStack(spacing: Paper.Space.s) {
                        Button(FolderSettingsWords.exportSessions) { Task { await model.exportFolder(summary) } }
                        Button(FolderSettingsWords.importSessions) { Task { await model.importAgents(into: summary) } }
                    }
                    .buttonStyle(.paper)
                    .disabled(offline || model.exportImport != nil)
                }
            }
        }
        .appText(.supporting)
        .task(id: summary.project) {
            if let project = summary.project, model.projectNames.name(of: project) == nil {
                await model.projectNames.load([project], from: model.controlRequests)
            }
        }
    }

    /// Why the cost is a minimum, when a session ran on a runtime that reports no price.
    private var unmeasured: String? {
        guard summary.unmeasuredAgents > 0 else { return nil }
        let sessions = summary.unmeasuredAgents == 1 ? "1 session" : "\(summary.unmeasuredAgents) sessions"
        return "\(sessions) ran on a runtime that reports no price, so this is a minimum."
    }
}

/// Move…: a narrow sheet with the project picker, the only one in the app (#8585). A pick moves
/// the folder at once; the folder and its sessions then show under the other project. While a
/// pick or New Project… runs, Cancel is off and says Moving… (#9169): the calls cannot be
/// stopped, so a Cancel that closed the sheet let the folder move behind it.
struct FolderMoveSheet: View {
    @Environment(AppModel.self) private var model
    let summary: DaemonAPI.FolderSummary
    /// Closes the sheet: true when the folder moved.
    let close: (Bool) -> Void

    @State private var moving = false
    /// Why the last pick was refused: the sheet's note (#9180), not words of the picker's own.
    @State private var failure: String?

    var body: some View {
        PaperSheet(title: FolderSettingsWords.moveTitle(summary.name), note: .failure(ifAny: failure), busy: moving) {
            VStack(alignment: .leading, spacing: Paper.Space.s) {
                Text(FolderSettingsWords.moveNote)
                    .appText(.supporting)
                    .foregroundStyle(Paper.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                ProjectPicker(control: model.controlRequests, summary: summary, busy: $moving,
                              failure: $failure, names: model.projectNames) { id in
                    let why = await model.setProject(id, for: summary.key)
                    if why == nil { close(true) }
                    return why
                }
            }
        } actions: {
            Button("Cancel") { close(false) }
                .keyboardShortcut(.cancelAction)
                .paperBusy(moving, verb: FolderSettingsWords.moving)
        }
        .frame(width: Paper.SheetWidth.narrow)
        // Esc closes a sheet with its Cancel off too: not while the move runs.
        .interactiveDismissDisabled(moving)
    }
}
