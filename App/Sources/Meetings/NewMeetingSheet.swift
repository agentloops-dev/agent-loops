import AgentsKitCore
import AppKit
import EventKit
import SwiftUI

/// New Meeting (#7585, the gate-2 wireframes of #7329), behind the flag `meeting-mode`: the
/// title (with a calendar hint), the folder, what to listen to (the
/// microphone, and the sound of each call app that runs), and the runtime. Start Listening
/// makes the meeting's session and listens; the rising tone plays then (#7584).
struct NewMeetingSheet: View {
    @Environment(AppModel.self) private var model
    @Environment(\.dismiss) private var dismiss
    /// The project window's folder (#8759): the Folder picker lists only its project's folders.
    @Environment(\.windowFolder) private var windowFolder
    /// The folder it opens on: the one New Session would start in.
    let folder: FolderKey?

    @State private var titleWords = ""
    @State private var editedTitle = false
    @State private var calendarHint: String?
    @State private var chosenFolder: FolderKey?
    @State private var listensToMic = true
    @State private var callApps: [(bundleID: String, name: String)] = []
    @State private var listensTo: Set<String> = []
    @State private var runtimeID: String = MeetingDesk.autoRuntime
    /// The last Start Listening failed: the sheet note says why; the choices stay (#8759).
    @State private var failure: String?

    /// One project's window (#8759).
    private var sharpened: Bool { model.flags.isOn(.settingsSharpened) }

    /// The window's project, with the flag on.
    private var project: ProjectWindowKey? {
        guard sharpened, let windowFolder else { return nil }
        return model.projectWindowKey(of: windowFolder)
    }

    /// This Mac's folders: the listening is this Mac's. In a project's window with the flag on,
    /// only that project's (#8759).
    private var folders: [DaemonAPI.FolderSummary] {
        let mac = model.liveFolders.filter { $0.key.host == .mac }
        guard let project else { return mac }
        return mac.filter(project.holds)
    }

    /// "New meeting in shop", or "Start a meeting" with the flag off.
    private var title: String {
        guard let project else { return "Start a meeting" }
        let main = model.liveFolders.first(where: project.holds)
        return MeetingLines.sheetTitle(in: model.projectNames.name(of: main?.project) ?? main?.name ?? "this project")
    }

    private var sources: [String] {
        (listensToMic ? [DaemonAPI.MeetingSource.mic] : [])
            + callApps.map(\.bundleID).filter(listensTo.contains).map(DaemonAPI.MeetingSource.call)
    }

    private var folderURL: URL? {
        folders.first { $0.key == chosenFolder }?.key.folder
    }

    var body: some View {
        if sharpened { sharpenedBody } else { todayBody }
    }

    /// The flag on (#8759, the #8589 wireframes, section 10): the project's folders, the hints as
    /// field notes, no call app as a warning on its field, a failed start as the sheet note with
    /// Try Again, and Starting… on the primary while it starts.
    private var sharpenedBody: some View {
        PaperSheet(title: title, note: .failure(ifAny: failure.map(MeetingLines.startFailed)),
                   busy: model.meetings.isStarting) {
            field("Title") {
                TextField("Meeting", text: Binding(get: { titleWords }, set: editTitle), prompt: Text("Meeting"))
                    .textFieldStyle(.roundedBorder)
                    .accessibilityHint(calendarHint ?? "")
                FieldNote(tone: .neutral, text: calendarHint)
            }
            field("Folder") {
                Picker("Folder", selection: $chosenFolder) {
                    ForEach(folders, id: \.key) { summary in
                        Text(MeetingLines.folderRow(summary.name, machine: model.hosts.label(summary.key.host)))
                            .tag(Optional(summary.key))
                    }
                }
                .labelsHidden()
                .accessibilityHint(MeetingLines.folderHint)
                FieldNote(tone: .neutral, text: MeetingLines.folderHint)
            }
            field("Listen to") {
                listenToggles
                if callApps.isEmpty {
                    // A warning on its field: the others on the call will not be heard.
                    FieldNote(tone: .warning, text: MeetingLines.noCallApp)
                }
            }
            runtimeField
            FieldNote(tone: .neutral, text: MeetingLines.sheetNote)
                .padding(.horizontal, Paper.Space.s)
                .padding(.vertical, Paper.Space.xs)
                .background(Paper.well, in: RoundedRectangle(cornerRadius: Paper.Radius.control))
                .overlay(RoundedRectangle(cornerRadius: Paper.Radius.control).strokeBorder(Paper.rule, lineWidth: 1))
        } actions: {
            Button("Cancel") { dismiss() }
                .keyboardShortcut(.cancelAction)
            Button(failure == nil ? MeetingLines.startButton : MeetingLines.tryAgainButton) { start() }
                .buttonStyle(.paperProminent)
                .keyboardShortcut(.defaultAction)
                .paperBusy(model.meetings.isStarting, verb: MeetingLines.starting)
                .disabled(folderURL == nil || sources.isEmpty)
        }
        .frame(width: Paper.SheetWidth.regular)
        .task { await opened() }
        .task { await readCalendar() }
    }

    /// The microphone, then each call app that runs.
    @ViewBuilder private var listenToggles: some View {
        Toggle(MeetingLines.microphone, isOn: $listensToMic)
            .toggleStyle(.switch)
            .accessibilityLabel(MeetingLines.microphone)
        ForEach(callApps, id: \.bundleID) { app in
            Toggle(MeetingLines.callAppLine(app.name), isOn: Binding(
                get: { listensTo.contains(app.bundleID) },
                set: { on in if on { listensTo.insert(app.bundleID) } else { listensTo.remove(app.bundleID) } }))
                .toggleStyle(.switch)
                .accessibilityLabel(MeetingLines.callAppLine(app.name))
        }
    }

    private var runtimeField: some View {
        field("Runtime") {
            Picker("Runtime", selection: $runtimeID) {
                Text("Auto").tag(MeetingDesk.autoRuntime)
                ForEach(model.runtimes.filter(\.availability.isAvailable), id: \.runtime.id) { status in
                    Text(status.runtime.name).tag(status.runtime.id)
                }
            }
            .labelsHidden()
        }
    }

    private var todayBody: some View {
        PaperSheet(title: "Start a meeting") {
            field("Title") {
                TextField("Meeting", text: Binding(get: { titleWords }, set: editTitle), prompt: Text("Meeting"))
                    .textFieldStyle(.roundedBorder)
                if let calendarHint { hint(calendarHint) }
            }
            field("Folder") {
                Picker("Folder", selection: $chosenFolder) {
                    ForEach(folders, id: \.key) { summary in
                        Text(summary.name).tag(Optional(summary.key))
                    }
                }
                .labelsHidden()
                hint("The agent keeps the notes, and files the action items in this folder's forge.")
            }
            field("Listen to") {
                listenToggles
                if callApps.isEmpty {
                    hint("No call app is open. Open Zoom, Teams or FaceTime first to hear the others on the call.")
                }
            }
            runtimeField
            Text(MeetingLines.sheetNote)
                .appText(.fine)
                .foregroundStyle(Paper.tertiary)
                .fixedSize(horizontal: false, vertical: true)
        } actions: {
            Button("Cancel") { dismiss() }
                .buttonStyle(.paper)
                .keyboardShortcut(.cancelAction)
            Button(MeetingLines.startButton) { start() }
                .buttonStyle(.paperProminent)
                .keyboardShortcut(.defaultAction)
                .disabled(folderURL == nil || sources.isEmpty || model.meetings.isStarting)
        }
        .frame(width: Paper.SheetWidth.regular)
        .task { await opened() }
        .task { await readCalendar() }
    }

    private func opened() async {
        chosenFolder = folder.flatMap { key in folders.contains { $0.key == key } ? key : nil } ?? folders.first?.key
        callApps = MeetingDesk.runningCallApps()
        listensTo = Set(callApps.prefix(1).map(\.bundleID))
        let nextTitle = await model.meetings.nextTitle()
        if let nextTitle, !editedTitle, !Task.isCancelled { titleWords = nextTitle }
    }

    private func readCalendar() async {
        if let event = await MeetingCalendar.now() {
            calendarHint = MeetingLines.calendarHint(title: event.title, start: event.start, end: event.end,
                                                     attendees: event.attendees)
        }
    }

    private func editTitle(_ words: String) {
        guard titleWords != words else { return }
        titleWords = words
        editedTitle = true
    }

    private func field(_ label: String, @ViewBuilder _ content: () -> some View) -> some View {
        VStack(alignment: .leading, spacing: 5) {
            Text(label)
                .appText(.supporting)
                .fontWeight(.semibold)
                .foregroundStyle(Paper.secondary)
            content()
        }
    }

    private func hint(_ words: String) -> some View {
        Text(words)
            .appText(.fine)
            .foregroundStyle(Paper.tertiary)
            .fixedSize(horizontal: false, vertical: true)
    }

    private func start() {
        guard let folderURL, let chosenFolder else { return }
        let sources = sources
        let runtime = runtimeID == MeetingDesk.autoRuntime ? nil : runtimeID
        let words = titleWords.trimmingCharacters(in: .whitespacesAndNewlines)
        failure = nil
        Task {
            guard let agentID = await model.meetings.start(folder: folderURL, title: words, sources: sources,
                                                           runtimeID: runtime) else {
                failure = model.meetings.startError ?? ""
                return
            }
            model.rememberNewSessionFolder(chosenFolder)
            dismiss()
            model.openAgent(agentID)
        }
    }
}

extension MeetingDesk {
    /// The runtime picker's Auto: the daemon chooses (`meetings/start` with no runtime).
    static let autoRuntime = ""

    /// The call apps that run now, in the list's order.
    static func runningCallApps() -> [(bundleID: String, name: String)] {
        #if DEBUG
        if let walked = walkCallApps { return walked }
        #endif
        let running = Set(NSWorkspace.shared.runningApplications.compactMap(\.bundleIdentifier))
        return callApps.filter { running.contains($0.bundleID) }
    }

    #if DEBUG
    /// A walk's call apps, as no call app runs on a scratch Mac.
    nonisolated(unsafe) static var walkCallApps: [(bundleID: String, name: String)]?
    #endif
}

/// The calendar event on now, for New Meeting's hint (EventKit, on this Mac: no network).
/// A scratch copy of the app never reads the person's calendar: a walk gives its own event.
enum MeetingCalendar {
    struct Event: Sendable {
        let title: String
        let start: Date
        let end: Date
        let attendees: [String]
    }

    #if DEBUG
    nonisolated(unsafe) static var walked: Event?
    #endif

    @MainActor
    static func now() async -> Event? {
        #if DEBUG
        if let walked { return walked }
        #endif
        guard WindowDefaults.scratchDomain == nil else { return nil }
        let store = EKEventStore()
        switch EKEventStore.authorizationStatus(for: .event) {
        case .fullAccess: break
        case .notDetermined:
            guard (try? await store.requestFullAccessToEvents()) == true else { return nil }
        default: return nil
        }
        let now = Date()
        let predicate = store.predicateForEvents(withStart: now.addingTimeInterval(-15 * 60),
                                                 end: now.addingTimeInterval(15 * 60), calendars: nil)
        // The one on now, else the next to start within a quarter hour; never an all-day one.
        let events = store.events(matching: predicate).filter { !$0.isAllDay }
        let pick = events.first { $0.startDate <= now && $0.endDate > now }
            ?? events.filter { $0.startDate > now }.min { $0.startDate < $1.startDate }
        guard let pick else { return nil }
        let attendees = (pick.attendees ?? []).filter { !$0.isCurrentUser }.compactMap(\.name)
        return Event(title: pick.title ?? "", start: pick.startDate, end: pick.endDate, attendees: attendees)
    }
}
