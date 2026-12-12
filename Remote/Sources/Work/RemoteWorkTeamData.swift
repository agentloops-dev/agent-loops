import AgentsKitCore
import Foundation

struct WorkTeamEntry: Identifiable, Sendable {
    let id: [String]
    let machine: MachineRef
    let machineName: String
    let group: String
    let title: String
    var detail: String
    let icon: String
    let url: URL?
    let doc: String?
    let unread: Int
    let updated: Date?
    var readAt: Date?
}

struct WorkTeamPage: Sendable {
    private let entries: [WorkTeamEntry]
    private let offline: [DaemonAPI.UnreachedMachine]
    private let errors: [String]
    private let more: Bool

    init(docs answer: DaemonAPI.DocsListAll) {
        entries = answer.docs.map { row in
            let doc = row.doc
            let folder = doc.folder.map { URL(fileURLWithPath: $0).lastPathComponent }
            let directory = doc.path.map { ($0 as NSString).deletingLastPathComponent }
            let path = [folder, directory].compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: "/")
            let detail = [path.isEmpty ? doc.source : path, row.machineName].joined(separator: " · ")
            return WorkTeamEntry(id: [row.machine.rawValue, doc.ref], machine: row.machine, machineName: row.machineName,
                                 group: "Docs", title: doc.title, detail: detail, icon: "book-open",
                                 url: doc.url.flatMap(URL.init(string:)), doc: doc.ref, unread: 0, updated: doc.updated)
        }
        offline = answer.unreached
        errors = answer.sources.filter { $0.source.state == .failed }.map {
            "\($0.source.name) on \($0.machineName): \($0.source.message ?? "Could not read this source")"
        }
        more = answer.cursor != nil
    }

    init(messages answer: DaemonAPI.MessagesConversationsAll) {
        entries = answer.conversations.map { row in
            let entry = row.conversation
            let conversation = entry.conversation
            let unread = conversation.unread ?? 0
            let title = conversation.sender.map { "\($0.name ?? $0.identity): \(conversation.title)" } ?? conversation.title
            let folder = URL(fileURLWithPath: entry.folder).lastPathComponent
            let activity = conversation.lastActivityDate.map { $0.formatted(.relative(presentation: .named)) }
            let detail = [unread > 0 ? "\(unread) unread" : nil, activity, folder, row.machineName]
                .compactMap { $0 }.joined(separator: " · ")
            let group = "\(conversation.source.capitalized) · \(entry.server)"
            return WorkTeamEntry(id: [row.machine.rawValue, entry.server, conversation.source, conversation.id],
                                 machine: row.machine, machineName: row.machineName, group: group,
                                 title: title, detail: detail, icon: conversation.source == "email" ? "mail" : "message-circle",
                                 url: conversation.link.flatMap(URL.init(string:)), doc: nil, unread: unread,
                                 updated: conversation.lastActivityDate)
        }
        offline = answer.unreached
        errors = answer.errors.map { "\($0.error.server) on \($0.machineName): \($0.error.message)" }
        more = answer.cursor != nil
    }

    func keepingOfflineRows(from previous: WorkTeamAnswer?, started: Date) -> WorkTeamAnswer {
        let unreachable = Dictionary(offline.map { ($0.machine, $0.machineName) }, uniquingKeysWith: { first, _ in first })
        let held = previous?.entries.filter { unreachable[$0.machine] != nil } ?? []
        let fresh = entries.map { entry in
            var entry = entry
            entry.readAt = started
            return entry
        }
        var seen: Set<[String]> = []
        let rows = (fresh + held).filter { seen.insert($0.id).inserted }.sorted {
            ($0.updated ?? .distantPast) > ($1.updated ?? .distantPast)
        }
        let problems = errors + offline.map { "\($0.machineName) is offline." }
        return WorkTeamAnswer(entries: rows, offline: Set(unreachable.keys), problems: problems,
                              more: more || (!held.isEmpty && previous?.more == true), started: started)
    }
}

struct WorkTeamAnswer: Sendable {
    struct Section: Identifiable, Sendable {
        let id: String
        let entries: [WorkTeamEntry]
    }

    let entries: [WorkTeamEntry]
    let offline: Set<MachineRef>
    let problems: [String]
    let more: Bool
    let started: Date

    var unread: Int { visibleEntries.reduce(0) { $0 + $1.unread } }
    var count: String { "\(visibleEntries.count)\(more ? "+" : "")" }

    // Keep each machine's copy for offline reads, but show each item once. Prefer a live copy.
    private var visibleEntries: [WorkTeamEntry] {
        let liveIDs = Set(entries.filter { !offline.contains($0.machine) }.map { $0.id.dropFirst() })
        var seen: Set<ArraySlice<String>> = []
        return entries.filter { entry in
            let key = entry.id.dropFirst()
            return (!offline.contains(entry.machine) || !liveIDs.contains(key)) && seen.insert(key).inserted
        }
    }

    var sections: [Section] {
        let rows = visibleEntries
        let grouped = Dictionary(grouping: rows, by: \.group)
        var seen: Set<String> = []
        return rows.compactMap { entry in
            let group = entry.group
            guard seen.insert(group).inserted, let members = grouped[group] else { return nil }
            let shown = members.map { row in
                var row = row
                if offline.contains(row.machine), let readAt = row.readAt {
                    row.detail = "\(row.machineName) is offline · List from \(readAt.formatted(date: .abbreviated, time: .shortened))"
                }
                return row
            }
            return Section(id: group == "Docs" ? "Docs · \(count)" : group, entries: shown)
        }
    }
}
