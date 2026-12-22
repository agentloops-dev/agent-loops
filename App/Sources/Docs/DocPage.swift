import AgentsKitCore
import AppKit
import SwiftUI

/// Project names and source machines for individual document windows.
@MainActor @Observable
final class DocReadingState {
    var projectNames: [String: String] = [:]
    var listedOn: [String: MachineRef] = [:]

    /// The projects' names, from the control plane; a failed read keeps the last.
    func readProjectNames(model: AppModel) async {
        guard let control = model.controlRequests,
              let got = try? await control.call(DaemonAPI.Method.projectsList, DaemonAPI.Empty(),
                                                returning: DaemonAPI.ProjectList.self) else { return }
        projectNames = Dictionary(got.projects.map { ($0.id, $0.name) }, uniquingKeysWith: { a, _ in a })
    }

    /// The project of a machine's folder, by the folder's path, as its summary names it; a project
    /// not on the list is said by the folder's own name.
    func projectOf(model: AppModel) -> DocsList.ProjectOf { projectOf(folders: model.folders) }

    private func projectOf(folders: [DaemonAPI.FolderSummary]) -> DocsList.ProjectOf {
        let names = projectNames
        return { host, folder in
            guard let folder else { return nil }
            let wanted = Folder.standardize(URL(fileURLWithPath: folder))
            guard let summary = folders.first(where: { $0.host == host && Folder.standardize($0.folder.folder) == wanted }),
                  let id = summary.project else { return nil }
            return DocsList.Project(id: id, name: names[id] ?? summary.name)
        }
    }

}

struct DocPage: View {
    @Environment(AppModel.self) private var model
    @Environment(\.showMainWindow) private var showMainWindow
    @Environment(\.openURL) private var openURL
    @Environment(\.controlActiveState) private var controlActiveState
    let ref: String
    let line: Int?
    /// Set in a window of its own (#5481): a link to another doc opens there.
    let window: DocWindowModel

    @State private var reading: (host: MachineRef, reading: DaemonAPI.DocsReading)?
    @State private var problem: String?
    @State private var readAt: Date?
    @State private var asked = 0
    /// A read the person sees run: the first one and each Refresh, not the ones that follow the file.
    @State private var fetching = false
    @State private var copied: String?
    @State private var startProblem: String?

    /// How often a folder doc is read again while its page is shown.
    private static let followEvery: Duration = .seconds(5)

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            header.padding(.horizontal, 16).padding(.vertical, 10)
            Divider()
            if let problem {
                PaneBanner(tone: .failure, "Could not read this document.", detail: problem) {
                    Button("Retry") { asked += 1 }
                }
                .paneBannerInset()
            }
            if let reading {
                if reading.reading.from > 1 || reading.reading.next != nil {
                    Text("Showing lines \(reading.reading.from)–\(reading.reading.to) of \(reading.reading.lines).")
                        .appText(.fine).foregroundStyle(.secondary).padding(.horizontal, 16).padding(.vertical, 6)
                }
                let match = line.flatMap { line in
                    line >= reading.reading.from && line <= reading.reading.to ? line - reading.reading.from + 1 : nil
                }
                LivePage(text: reading.reading.text, url: pageURL(reading.reading.doc), line: match)
                    .environment(\.pageActions, pageActions(reading.reading.doc, on: reading.host))
            } else if problem == nil {
                ProgressView("Loading…").frame(maxWidth: .infinity, maxHeight: .infinity)
            } else {
                Spacer()
            }
            // A folder doc whose last read worked is seconds old, and says nothing.
            if !follows || problem != nil {
                WorkPageBar(state: WorkLook.pageFooterState(drawn: reading != nil, reading: fetching && reading != nil, fromDevice: false,
                                                            lines: []),
                            count: nil, read: readAt) { asked += 1 }
            }
        }
        .navigationTitle(doc.map { $0.title.isEmpty ? DocsList.shortForm($0) : $0.title } ?? ref)
        .toolbar {
            ToolbarItem(placement: .primaryAction) { WorkRefreshButton(running: fetching) { asked += 1 } }
                .paperToolbarBackground()
        }
        // A window opened again at launch is there before the machines are.
        .task(id: Ask(machinesKnown: machinesKnown, asked: asked)) {
            guard machinesKnown else { return }
            // The names, for the project the page says, while the doc is read.
            if model.docReading.projectNames.isEmpty { Task { await model.docReading.readProjectNames(model: model) } }
            await read()
            await follow()
        }
    }

    private struct Ask: Equatable {
        let machinesKnown: Bool
        let asked: Int
    }

    private var follows: Bool { doc.map(DocsList.isFolderDoc) ?? false }

    private var machinesKnown: Bool { !model.docsMachines.isEmpty || model.controlPlaneListed || model.controlPlaneHosts == nil }

    private var doc: DaemonAPI.Doc? { reading?.reading.doc }

    private var project: DocsList.Project? {
        guard let reading else { return nil }
        return model.docReading.projectOf(model: model)(reading.host, reading.reading.doc.folder)
    }

    private var header: some View {
        VStack(alignment: .leading, spacing: 6) {
            Text(doc.map(DocsList.shortForm) ?? ref).appText(.title).lineLimit(2)
            // The project it is in (#3408), as an issue's or a PR's page says it.
            Text([project?.name ?? "", ref, doc.map { "updated " + DocsList.updatedWords($0) } ?? ""]
                .filter { !$0.isEmpty && $0 != "updated " }
                .joined(separator: " · "))
                .appText(.fine).foregroundStyle(.secondary).textSelection(.enabled).lineLimit(1).truncationMode(.middle)
            HStack(spacing: 8) {
                if let doc, let host = reading?.host { startMenu(doc, on: host) }
                if let doc, !DocsList.isFolderDoc(doc), let url = doc.url.flatMap(URL.init(string:)) {
                    Button("Open in \(DocsList.vendorName(ref))") { openURL(url) }
                } else if let doc, let place = filesPlace(doc) {
                    Button("Open in Files") { _ = openFile(place.path, folder: place.folder, on: place.host) }
                        .help("Open this file as the folder’s page")
                }
                Button(copied == "link" ? "Copied" : "Copy link") { copy("link", DocsList.windowAddress(ref)) }
                    .help(DocsList.windowAddress(ref))
                Button(copied == "ref" ? "Copied" : "Copy ref") { copy("ref", ref) }
                    .help(ref)
                Spacer(minLength: 0)
            }
            if let startProblem {
                SheetNote(text: startProblem, reservesSpace: false)
            }
        }
    }

    /// Start Agent ▾ (#3322): a new session from this doc, in its folder; a connector doc's asks
    /// for the folder, as each start's own menu of this machine's folders.
    @ViewBuilder
    private func startMenu(_ doc: DaemonAPI.Doc, on host: MachineRef) -> some View {
        Menu("Start Agent") {
            ForEach(DocsList.Start.allCases, id: \.self) { start in
                if DocsList.isFolderDoc(doc) {
                    Button(start.title) { self.start(start, doc, in: doc.folder ?? "", on: host) }
                        .help(start.help)
                } else {
                    Menu(start.title) {
                        let folders = model.folders.filter { $0.host == host }
                        if folders.isEmpty { Text("No folder on this machine") }
                        ForEach(folders) { folder in
                            Button(folder.name) { self.start(start, doc, in: folder.folder.folder.path, on: host) }
                        }
                    }
                    .help(start.help)
                }
            }
        }
        .fixedSize()
        .help(DocsList.isFolderDoc(doc) ? "A new session in this doc’s folder, working from it"
            : "A new session working from this doc, in a folder you choose")
    }

    private func start(_ start: DocsList.Start, _ doc: DaemonAPI.Doc, in folder: String, on host: MachineRef) {
        startProblem = folder.isEmpty ? "This doc has no folder here." : model.offerStart(
            AppViewStart(prompt: start.prompt(doc.ref)),
            in: FolderKey(host: host, folder: URL(fileURLWithPath: folder)))
        if startProblem == nil { showMainWindow?.run() }
    }

    private func openFile(_ path: String, folder: String, on host: MachineRef) -> Bool {
        guard model.showDocFile(path, folder: folder, on: host) else { return false }
        showMainWindow?.run()
        return true
    }

    /// A link in the window's doc: the page of the doc it names, in this window, or else the folder's
    /// page of the file, in the main one.
    private func openLinked(_ ref: String, else file: @escaping @MainActor () -> Bool, on host: MachineRef) {
        Task {
            let asked = DaemonAPI.DocsReadRequest(ref: ref, from: 1, to: 1)
            if let got = try? await model.docs(DaemonAPI.Method.docsRead, asked, returning: DaemonAPI.DocsReading.self, on: host) {
                model.docReading.listedOn[got.doc.ref] = host
                window.go(DocsPlace(ref: got.doc.ref))
            } else {
                _ = file()
            }
        }
    }

    private func copy(_ what: String, _ text: String) {
        NSPasteboard.general.clearContents()
        NSPasteboard.general.setString(text, forType: .string)
        copied = what
        Task {
            try? await Task.sleep(for: .seconds(1.5))
            if copied == what { copied = nil }
        }
    }

    /// Where Open in Files goes: the folder's own page of the file, as a pinned page opens.
    private func filesPlace(_ doc: DaemonAPI.Doc) -> (path: String, folder: String, host: MachineRef)? {
        guard let host = reading?.host, let folder = doc.folder, let path = doc.path else { return nil }
        return (path, folder, host)
    }

    /// Read only; a page in the doc's folder that a link names opens as the folder's page,
    /// as Open in Files does. Anything else is the host's to open.
    private func pageActions(_ doc: DaemonAPI.Doc, on host: MachineRef) -> PageActions {
        var actions = PageActions()
        guard let folder = doc.folder else { return actions }
        actions.openFile = { file in
            guard let relative = PinRules.relative(file.path(percentEncoded: false), in: URL(filePath: folder)),
                  PinRules.kind(relative) != nil else { return false }
            if let next = DocsList.ref(of: doc, at: relative) {
                openLinked(next, else: { openFile(relative, folder: folder, on: host) }, on: host)
                return true
            }
            return openFile(relative, folder: folder, on: host)
        }
        return actions
    }

    /// The document's own place, so a picture beside a folder doc can be found.
    private func pageURL(_ doc: DaemonAPI.Doc) -> URL {
        if let folder = doc.folder, let path = doc.path {
            return URL(fileURLWithPath: folder).appendingPathComponent(path)
        }
        return URL(fileURLWithPath: "/").appendingPathComponent(doc.title.isEmpty ? "doc" : doc.title)
    }

    /// The machine it was read on, else the one that listed it first, then this Mac, then the others.
    private func read() async {
        fetching = true
        // A newer Refresh, which cancelled this one, says it runs.
        defer { if !Task.isCancelled { fetching = false } }
        let machines = model.docsMachines
        let first = reading?.host ?? model.docReading.listedOn[ref]
        let order = machines.filter { $0.id == first } + machines.filter { $0.id != first }
        var failures: [String] = []
        for machine in order {
            do {
                let got = try await readDoc(on: machine.id)
                if Task.isCancelled { return }
                took(got, on: machine.id)
                return
            } catch {
                if Task.isCancelled { return }
                failures.append(model.describe(error))
            }
        }
        if machines.isEmpty {
            problem = DocsList.noDocsHere
        } else {
            // A doc on screen says what its own machine said; the others may never have had it.
            problem = (reading == nil ? failures.last : failures.first) ?? "No machine here has this doc."
        }
    }

    /// The latest read's updated time, so a follow can ask for "unchanged since" (#7077).
    private var updatedSince: Date? { reading?.reading.doc.updated }

    private func readDoc(on host: MachineRef, since: Date? = nil) async throws -> DaemonAPI.DocsReading {
        let first = try await model.docs(DaemonAPI.Method.docsRead,
                                         DaemonAPI.DocsReadRequest(ref: ref, unchangedSince: since),
                                         returning: DaemonAPI.DocsReading.self, on: host)
        // A bounded read can end before a search match that still exists in the doc.
        guard let line, line > first.to, line <= first.lines else { return first }
        return try await model.docs(DaemonAPI.Method.docsRead, DaemonAPI.DocsReadRequest(ref: ref, from: line),
                                    returning: DaemonAPI.DocsReading.self, on: host)
    }

    /// A read that worked. What did not change is not set, so a page that follows its file is not drawn again.
    private func took(_ got: DaemonAPI.DocsReading, on host: MachineRef) {
        if got.unchanged == true {
            // The doc is the same: keep the text and the age, and say nothing new (#7077).
            if problem != nil { problem = nil }
            return
        }
        if reading?.host != host || reading?.reading != got { reading = (host, got) }
        if problem != nil { problem = nil }
        readAt = .now
    }

    /// A folder doc again every few seconds. A read that fails keeps the doc, and the footer says so.
    private func follow() async {
        while !Task.isCancelled, let host = reading?.host, follows {
            try? await Task.sleep(for: Self.followEvery)
            guard !Task.isCancelled else { return }
            // Hidden or minimized: no read until the window is seen again (#7077).
            guard controlActiveState != .inactive else { continue }
            do {
                let got = try await readDoc(on: host, since: updatedSince)
                if Task.isCancelled { return }
                took(got, on: host)
            } catch {
                if Task.isCancelled { return }
                let words = model.describe(error)
                if problem != words { problem = words }
            }
        }
    }
}
