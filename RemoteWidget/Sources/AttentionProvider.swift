import AgentsKitCore
import Foundation
import SwiftUI
import WidgetKit

/// One reading of the snapshot, for every layout.
///
/// The provider does no work of its own: the file is the whole of what the widget knows,
/// and the app is the only thing that writes it (FR-014). It asks to be shown again in a
/// quarter of an hour so that a number the app has not refreshed does not sit on a Home
/// screen for a day saying nothing about how old it is — and because the app redraws it
/// the moment the count actually moves, this is the floor and not the heartbeat.
struct AttentionProvider: TimelineProvider {

    /// What the widget shows before the app has ever run on this device.
    ///
    /// A placeholder is drawn greyed and never counted, and no file is not a zero: the
    /// view for "no snapshot" says it does not know yet (FR-009).
    func placeholder(in context: Context) -> AttentionEntry {
        AttentionEntry(date: Date(), snapshot: AttentionSnapshot(writtenAt: Date(), total: 3, sessions: [
            AttentionSnapshotSession(id: UUID(), folder: "api", title: "Fix the widget",
                                     wanted: "which branch should this go on",
                                     kind: .elicitation, since: Date()),
        ]))
    }

    func getSnapshot(in context: Context, completion: @escaping (AttentionEntry) -> Void) {
        completion(AttentionEntry(date: Date(), snapshot: AttentionSnapshotStore.projectContainer.flatMap { AttentionSnapshotStore.read(from: $0) }))
    }

    /// An entry each time the "Last update" words change (#5141), so "Last update 5 min ago"
    /// goes on counting between readings: each minute for the first hour, then each hour.
    func getTimeline(in context: Context, completion: @escaping (Timeline<AttentionEntry>) -> Void) {
        let now = Date()
        let snapshot = AttentionSnapshotStore.projectContainer.flatMap { AttentionSnapshotStore.read(from: $0) }
        let dates = snapshot.map { Self.changes(since: $0.readAt(now: now), from: now) } ?? [now]
        completion(Timeline(entries: dates.map { AttentionEntry(date: $0, snapshot: snapshot) },
                            policy: .after(now.addingTimeInterval(15 * 60))))
    }

    /// Now, then each minute of the age up to an hour, then each hour up to a day.
    static func changes(since read: Date, from now: Date) -> [Date] {
        var dates = [now]
        for minute in 1...60 {
            let at = read.addingTimeInterval(TimeInterval(minute * 60))
            if at > now { dates.append(at) }
        }
        for hour in 2...24 {
            let at = read.addingTimeInterval(TimeInterval(hour * 3600))
            if at > now { dates.append(at) }
        }
        return dates
    }
}

/// One moment of the widget: when it is being drawn, and what the app had written.
struct AttentionEntry: TimelineEntry {
    let date: Date
    /// Nil when there is no file, which the widget says rather than showing a zero.
    let snapshot: AttentionSnapshot?

    /// Nothing waiting, or nothing known: the two are different and must not look alike.
    var isEmpty: Bool { !isUnknown && snapshot?.total == 0 }
    var isUnknown: Bool { snapshot?.hasReading != true }

    var unknownTitle: String {
        switch snapshot?.refreshState {
        case .refreshing: "Updating"
        case .failed: "Update failed"
        case nil: "Open Dragon Rider"
        }
    }

    var unknownHint: String {
        switch snapshot?.refreshState {
        case .refreshing: "Reading what needs you."
        case .failed: "Open Dragon Rider to try again."
        case nil: "Open the app to see what needs you."
        }
    }
    var count: Int { snapshot?.total ?? 0 }

    /// The rows a size draws, newest first.
    func rows(for size: AttentionSnapshot.Size) -> [AttentionSnapshotSession] { snapshot?.rows(for: size) ?? [] }
}
