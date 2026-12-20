import AgentsKitCore
import SwiftUI

/// What happened on the Mac, and what came of it, read on the phone or iPad (042 FR-029;
/// wireframes §4).
///
/// The same rows as the Mac's page, from the same view. The phone reads: no Copy as
/// trigger and no subject filters here, only one menu for where.
struct EventsListView: View {
    @Environment(RemoteModel.self) private var model
    @State private var folder: FolderKey?
    @State private var picked: Event?
    @State private var feed: EventsFeed?
    @State private var otherWaiting: [DaemonAPI.WaitingAgent] = []
    @State private var reading = false
    @State private var failed = false
    @State private var retryOlder = false
    @State private var readAt: Date?
    @State private var requestID = UUID()

    private var host: MachineRef { folder?.host ?? model.shownProjectFolder?.host ?? .mac }
    private var filter: EventFilter {
        EventFilter(scope: folder.map { .folder(folder: $0.folder) },
                    folders: Set(model.shownFolders.filter { $0.host == host }.map(\.key.folder)))
    }

    private struct Ask: Equatable {
        var host: MachineRef
        var filter: EventFilter
        var connected: Bool
    }

    private var waiting: [DaemonAPI.WaitingAgent] {
        let rows = host == .mac ? model.work.waitingAgents : otherWaiting
        return rows.filter { wait in
            let url = Folder.standardize(wait.folder)
            return filter.folders?.contains(url) == true && (folder == nil || folder?.folder == url)
        }
    }

    /// Audit is Mac + web (#2798).
    var body: some View {
        let activeFeed = feed?.filter == filter && feedHost == host ? feed : nil
        let shown = activeFeed?.shown(filter)
        return List {
            if model.isConnected, activeFeed?.loaded != true, !failed {
                PageFirstLoad(.rows, reading: "Reading events…").paperListRow()
            } else if reading {
                PageUpdating().paperListRow()
            } else if failed, model.isConnected {
                PaneBanner(tone: .failure, "Could not read events.") {
                    Button("Try Again") { Task { await reload(older: retryOlder) } }.buttonStyle(.paper)
                }
                .paperListRow()
            }
            if let readAt, !model.isStale, activeFeed?.loaded == true {
                LastUpdateText(read: readAt).paperListRow()
            }
            if activeFeed != nil, !waiting.isEmpty {
                Section("Waiting now") {
                    ForEach(waiting) { agent in
                        HStack(spacing: 12) {
                            Button {
                                model.open(agent.agentID)
                            } label: {
                                VStack(alignment: .leading, spacing: 2) {
                                    Text(agent.title).appText(.reading)
                                    Text(agent.status.line).appText(.fine).foregroundStyle(Paper.secondary)
                                }
                                .frame(maxWidth: .infinity, alignment: .leading)
                                .contentShape(Rectangle())
                            }
                            .paperRowButton()
                            if agent.status.cancellable {
                                Button {
                                    Task {
                                        await model.cancelWait(of: agent.agentID)
                                        await reload()
                                    }
                                } label: {
                                    Image(icon: "xmark")
                                        // Decorative: the glyph that ends the wait, not text (FR-015).
                                        .glyph(.caption)
                                }
                                .paperIconButton()
                                .foregroundStyle(Paper.secondary)
                                .accessibilityLabel("End wait for \(agent.title)")
                                .help("End this wait. Nothing will start the agent again for it.")
                            }
                        }
                        .paperListRow()
                    }
                }
            }
            if activeFeed?.loaded == true, shown?.events.isEmpty == true, activeFeed?.moreEvents != true {
                PageEmpty("No events yet", icon: "list.bullet.rectangle",
                          line: "This project's events show here.")
                    .paperListRow()
            }
            ForEach(shown?.days ?? [], id: \.day) { day in
                Section(EventDay.heading(for: day.day)) {
                    ForEach(day.events, id: \.position) { event in
                        EventRow(event: event, scopeName: scopeName(event.scope),
                                 openAgent: { model.open($0) },
                                 openWorkflow: { folder, workflow in
                                     model.openWorkflow = Folder.standardize(folder).path + "/" + workflow
                                 })
                            .contentShape(Rectangle())
                            .onTapGesture { picked = event }
                            .paperListRow()
                    }
                }
            }
            if activeFeed?.moreEvents == true {
                Button("Show Older Events") { Task { await reload(older: true) } }
                    .disabled(reading)
                    .appText(.supporting)
                    .paperListRow()
            }
        }
        .listStyle(.insetGrouped)
        .scrollContentBackground(.hidden)
        .paperGround()
        .navigationTitle("Events")
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .primaryAction) {
                Menu {
                    Button("Project folders on \(model.machineName(model.shownProjectFolder?.host ?? .mac))") {
                        folder = nil
                    }
                    ForEach(model.shownFolders, id: \.key) { summary in
                        Button("\(summary.name) · \(model.machineName(summary.host))") { folder = summary.key }
                    }
                } label: {
                    Text(folder.map { scopeName(.folder(folder: $0.folder)) } ?? "Folders").appText(.supporting)
                }
            }
        }
        .refreshable { await reload() }
        .task(id: Ask(host: host, filter: filter, connected: model.isConnected)) {
            await reload(replaceFeed: feed?.filter != filter || feedHost != host)
        }
        .sheet(item: $picked) { event in
            EventSheet(event: event, scopeName: scopeName(event.scope))
        }
    }

    @State private var feedHost: MachineRef?

    private func reload(older: Bool = false, replaceFeed: Bool = false) async {
        let filter = self.filter
        let host = self.host
        if replaceFeed || feed == nil {
            // The model's live events come from the home host. Other hosts have their own positions.
            feed = host == .mac ? model.work.makeEventsFeed(filter: filter) : EventsFeed(filter: filter)
            feedHost = host
            otherWaiting = []
            readAt = nil
            failed = false
        }
        let id = UUID()
        requestID = id
        guard model.isConnected, let feed else {
            reading = false
            return
        }
        let before = older ? feed.recentEvents.last?.position : nil
        reading = true
        defer { if requestID == id { reading = false } }
        do {
            let page = try await model.statusRead(DaemonAPI.Method.eventsList,
                                                  DaemonAPI.EventsListRequest(before: before, filter),
                                                  project: model.shownProject, on: host,
                                                  returning: DaemonAPI.EventsPage.self)
            guard requestID == id, !Task.isCancelled else { return }
            if host == .mac {
                model.work.takeEvents(page, for: filter, appending: older, into: feed)
            } else {
                otherWaiting = page.waiting
                model.work.takeEvents(
                    DaemonAPI.EventsPage(events: page.events, waiting: model.work.waitingAgents, hasMore: page.hasMore),
                    for: filter, appending: older, into: feed)
            }
            failed = false
            if !older { readAt = Date() }
        } catch {
            guard requestID == id, !Task.isCancelled else { return }
            retryOlder = older
            failed = true
        }
    }

    private func scopeName(_ scope: EventScope) -> String {
        switch scope {
        case .mac: return "This Mac"
        case .folder(let folder):
            return model.shownFolders.first { $0.host == host && $0.key.folder == folder }?.name
                ?? folder.lastPathComponent
        }
    }
}

/// Everything one event carries, read-only.
private struct EventSheet: View {
    let event: Event
    let scopeName: String

    private var rows: [(String, String)] {
        var rows: [(String, String)] = [
            ("When", event.at.formatted(date: .abbreviated, time: .standard)),
            ("Where", scopeName),
        ]
        if event.count > 1, let last = event.lastAt {
            rows.append(("Repeats", "\(event.count) times, last at \(LeaseWords.clock(last))"))
        }
        if let actor = event.actor { rows.append(("By", AuditWords.who(actor))) }
        if let publisher = event.publisher { rows.append(("Published by", publisher.title)) }
        if let message = event.message { rows.append(("Message", message)) }
        for (key, value) in event.details.sorted(by: { $0.key < $1.key }) { rows.append((key, value)) }
        rows.append(("Position", "\(event.position)"))
        return rows
    }

    var body: some View {
        NavigationStack {
            List {
                Section {
                    Text(event.sentence).appText(.reading)
                    Text(event.name).appText(.fine).monospaced().foregroundStyle(Paper.secondary)
                }
                Section {
                    ForEach(Array(rows.enumerated()), id: \.offset) { _, row in
                        LabeledContent(row.0, value: row.1)
                            .appText(.supporting)
                    }
                }
            }
            .navigationTitle("Event")
            .navigationBarTitleDisplayMode(.inline)
        }
        .presentationDetents([.medium, .large])
        .paperSheet()
    }
}

/// The Events row under Activity, the Mac's shape: the title (#587), and in grey under it
/// how many sessions wait for an event; when the last event came is said to VoiceOver.
struct EventsRow: View {
    @Environment(RemoteModel.self) private var model
    /// Quiet rows (#9838, flag `dot-rows`): the title only; VoiceOver keeps the words.
    @Environment(\.paperRowIcons) private var titleOnly

    var body: some View {
        let waiting = EventsWords.waitingLine(model.work.waitingAgents.count)
        VStack(alignment: .leading, spacing: 2) {
            HStack(alignment: .firstTextBaseline) {
                Text("Events")
                Spacer()
            }
            if !titleOnly, let waiting {
                Text(waiting).appText(.fine).foregroundStyle(Paper.secondary).lineLimit(1)
            }
        }
        .accessibilityElement(children: .combine)
        .accessibilityValue([waiting, model.work.lastEventAt.map { "last at \(LeaseWords.clock($0))" }]
            .compactMap { $0 }.joined(separator: ", "))
        .accessibilityHint("Opens Events")
    }
}
