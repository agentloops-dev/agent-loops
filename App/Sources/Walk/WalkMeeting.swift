#if DEBUG
import AgentsKitCore
import Foundation
import SwiftUI

/// The walk socket's `meeting` command (#7584): a meeting heard from sound files in place of
/// the microphone and the call app, so a scratch app needs no permission and plays nothing.
/// Made-up speech only (the repo is public).
///
///     {"cmd": "meeting", "start": {"folder": "/tmp/…", "sources": ["mic", "call:us.zoom.xos"]},
///      "files": {"mic": "/tmp/…/mic.wav", "call:us.zoom.xos": "/tmp/…/call.wav"}}
///     {"cmd": "meeting"}                     what it is doing
///     {"cmd": "meeting", "pause": true}      also "resume", "stop"
///
/// The screens' states (#7585), with no listener and no sound: a meeting scripted line by line.
///
///     {"cmd": "meeting", "script": {"folder": "/tmp/…", "title": "…", "sources": ["mic", "call:us.zoom.xos"]}}
///     {"cmd": "meeting", "meetingID": "…", "append": [{"source": "mic", "speaker": 0, "at": 2, "text": "…"}]}
///     {"cmd": "meeting", "meetingID": "…", "capsule": "listening", "live": "…", "level": 0.6}
///     {"cmd": "meeting", "meetingID": "…", "state": "paused"}           also "ended"
///     {"cmd": "meeting", "meetingID": "…", "speaker": {"source": "…", "index": 1, "name": "…"}}
///     {"cmd": "meeting", "newMeeting": true, "calendar": {"title": "…", "attendees": ["…"]},
///      "callApps": [["us.zoom.xos", "Zoom"]]}                         New Meeting's sheet
///     {"cmd": "meeting", "meetingID": "…", "walkRead": {"notes": {"markdown": "…", "revision": 14},
///      "items": [...], "age": 300}}                                   Meeting pane's read
///     {"cmd": "meeting", "meetingID": "…", "walkRead": {"failNotes": {"attempted": "…"},
///      "failItem": {"field": "owner", "attempted": "Sam"}}}           Meeting pane's failures
///     {"cmd": "meeting", "meetingID": "…", "walkRead": {"items": [...], "failRead": "…"}}
///                                                                     a read that failed (#8759)
@MainActor
enum WalkMeeting {
    /// This Mac's host, from the app model.
    static var client: (() -> DaemonClient?)?
    /// The window's meetings, from the app model (#7585).
    static weak var desk: MeetingDesk?
    /// The main window's requests, for New Meeting's sheet.
    static weak var requests: WindowRequests?
    /// The next seq of each scripted meeting.
    private static var nextSeq: [UUID: Int64] = [:]
    private static var listener: MeetingListener?
    private static var started: Task<Void, Never>?

    static func perform(_ request: [String: Any]) -> [String: Any] {
        if let start = request["start"] as? [String: Any] {
            guard let client = client?() ?? nil, let folder = start["folder"] as? String,
                  let sources = start["sources"] as? [String] else {
                return ["ok": false, "error": "want start: {folder, sources}"]
            }
            let files = (request["files"] as? [String: String] ?? [:]).mapValues { URL(filePath: $0) }
            MeetingTones.walked = []
            let listener = MeetingListener(client: client)
            listener.walkFiles = files
            self.listener = listener
            started = Task {
                do {
                    let made = try await client.call(
                        DaemonAPI.Method.meetingsStart,
                        DaemonAPI.MeetingStartRequest(folder: URL(filePath: folder, directoryHint: .isDirectory),
                                                      title: start["title"] as? String, sources: sources),
                        returning: DaemonAPI.MeetingStarted.self)
                    await listener.listen(to: made.meeting)
                } catch {
                    note("walk: meetings/start refused: \(error)")
                }
            }
        }
        if let scripted = scripted(request) { return scripted }
        if let listener {
            if request["pause"] as? Bool == true { Task { await listener.pause() } }
            if request["resume"] as? Bool == true { Task { await listener.resume() } }
            if request["stop"] as? Bool == true { Task { await listener.stop() } }
        }
        return [
            "ok": true,
            "phase": listener?.phase.rawValue ?? "none",
            "meetingID": listener?.meeting?.id.uuidString ?? "",
            "lastSeq": listener?.lastSeq ?? 0,
            "sent": listener?.sentCount ?? 0,
            "volatile": listener?.volatile ?? [:],
            "problem": listener?.problem ?? "",
            "tones": MeetingTones.walked ?? [],
        ]
    }

    /// The scripted verbs (#7585); nil when the request has none of them.
    private static func scripted(_ request: [String: Any]) -> [String: Any]? {
        if request["newMeeting"] as? Bool == true {
            if let event = request["calendar"] as? [String: Any] {
                let start = Date().addingTimeInterval(-5 * 60)
                MeetingCalendar.walked = .init(title: event["title"] as? String ?? "", start: start,
                                               end: start.addingTimeInterval(3600),
                                               attendees: event["attendees"] as? [String] ?? [])
            }
            if let apps = request["callApps"] as? [[String]] {
                MeetingDesk.walkCallApps = apps.compactMap { $0.count == 2 ? ($0[0], $0[1]) : nil }
            }
            requests?.newMeeting = true
            return ["ok": true]
        }
        if request["last"] as? Bool == true { return last }
        guard let client = client?() ?? nil, let desk else { return nil }
        if let script = request["script"] as? [String: Any] {
            guard let folder = script["folder"] as? String, let sources = script["sources"] as? [String] else {
                return ["ok": false, "error": "want script: {folder, sources}"]
            }
            let start = DaemonAPI.MeetingStartRequest(folder: URL(filePath: folder, directoryHint: .isDirectory),
                                                      title: script["title"] as? String, sources: sources,
                                                      runtimeID: script["runtimeID"] as? String)
            return later {
                let started = try await client.call(DaemonAPI.Method.meetingsStart, start,
                                                    returning: DaemonAPI.MeetingStarted.self)
                desk.walkKeep(started.meeting)
                nextSeq[started.meeting.id] = 1
                return ["meetingID": started.meeting.id.uuidString, "agentID": started.agentID.uuidString]
            }
        }
        guard let idText = request["meetingID"] as? String, let id = UUID(uuidString: idText) else { return nil }
        if let lines = request["append"] as? [[String: Any]] {
            var seq = nextSeq[id] ?? 1
            let segments = lines.map { line -> DaemonAPI.MeetingSegment in
                let at = (line["at"] as? Double) ?? Double(line["at"] as? Int ?? 0)
                defer { seq += 1 }
                return DaemonAPI.MeetingSegment(seq: seq, source: line["source"] as? String ?? DaemonAPI.MeetingSource.mic,
                                                audioStart: at, audioEnd: at + max(1, (line["for"] as? Double) ?? 2),
                                                text: line["text"] as? String ?? "", speakerIndex: line["speaker"] as? Int,
                                                speakerSettled: true)
            }
            nextSeq[id] = seq
            return later {
                let kept = try await client.call(DaemonAPI.Method.meetingsAppend,
                                                 DaemonAPI.MeetingAppendRequest(meetingID: id, segments: segments),
                                                 returning: DaemonAPI.MeetingAppended.self)
                return ["lastSeq": kept.lastSeq, "sentThroughSeq": kept.sentThroughSeq]
            }
        }
        if let state = (request["state"] as? String).flatMap(DaemonAPI.MeetingState.init(rawValue:)) {
            return later {
                desk.walkKeep(try await client.call(DaemonAPI.Method.meetingsSetState,
                                                    DaemonAPI.MeetingSetStateRequest(meetingID: id, state: state),
                                                    returning: DaemonAPI.Meeting.self))
                return [:]
            }
        }
        if let speaker = request["speaker"] as? [String: Any], let source = speaker["source"] as? String,
           let index = speaker["index"] as? Int, let meeting = desk.meeting(id: id) {
            return later {
                await desk.setSpeaker(meeting, source: source, index: index, name: speaker["name"] as? String ?? "")
                return [:]
            }
        }
        if let read = request["walkRead"] as? [String: Any] {
            guard desk.meeting(id: id) != nil else { return ["ok": false, "error": "script a meeting first"] }
            let notes = walkedNotes(read["notes"] as? [String: Any], id: id)
            let items = (read["items"] as? [[String: Any]] ?? []).compactMap { walkedItem($0, id: id) }
            let failedNotes = walkedFailedNotes(read["failNotes"] as? [String: Any])
            let failedItem = walkedFailedItem(read["failItem"] as? [String: Any], items: items)
            let age = walkedDouble(read["age"], fallback: 300)
            desk.walkRead(id: id, notes: notes, items: items,
                          readAt: Date().addingTimeInterval(-age),
                          failedNotes: failedNotes, failedItem: failedItem,
                          readFailure: read["failRead"] as? String)
            return ["ok": true]
        }
        if let capsule = request["capsule"] as? String {
            let states: [String: MeetingLines.CapsuleState] = [
                "not-listening": .notListening, "starting": .starting, "listening": .listening,
                "paused": .paused, "ended": .ended,
            ]
            desk.walkCapsule[id] = states[capsule]
            if let live = request["live"] as? String {
                desk.walkLive[id] = live.isEmpty ? nil : (request["liveSource"] as? String ?? DaemonAPI.MeetingSource.mic, live)
            }
            desk.walkMeter((request["level"] as? Double).map(Float.init))
            return ["ok": true]
        }
        return nil
    }

    private static func walkedNotes(_ value: [String: Any]?, id: UUID) -> DaemonAPI.MeetingNotes? {
        guard let value else { return nil }
        return DaemonAPI.MeetingNotes(meetingID: id,
                                      markdown: value["markdown"] as? String ?? "",
                                      revision: walkedInt64(value["revision"], fallback: 14),
                                      updatedAt: walkedDate(value["updatedAt"], fallback: Date().addingTimeInterval(-60)),
                                      updatedBy: walkedAuthor(value["updatedBy"]))
    }

    private static func walkedItem(_ value: [String: Any], id: UUID) -> DaemonAPI.MeetingActionItem? {
        guard let text = value["id"] as? String, let itemID = UUID(uuidString: text) else { return nil }
        let state = (value["state"] as? String).flatMap(DaemonAPI.MeetingActionItemState.init(rawValue:)) ?? .proposed
        let seqs = (value["segmentSeqs"] as? [Any] ?? []).compactMap { walkedInt64($0, fallback: -1) }
            .filter { $0 >= 0 }
        let edited = (value["editedByPerson"] as? [String] ?? []).compactMap(DaemonAPI.MeetingActionItemField.init(rawValue:))
        var issue: DaemonAPI.MeetingActionItemIssue?
        if let held = value["issue"] as? [String: Any], let repo = held["repo"] as? String,
           let urlText = held["url"] as? String, let url = URL(string: urlText) {
            issue = DaemonAPI.MeetingActionItemIssue(forge: held["forge"] as? String ?? "github",
                                                     repo: repo,
                                                     number: walkedInt64(held["number"], fallback: 1),
                                                     url: url)
        }
        return DaemonAPI.MeetingActionItem(id: itemID, meetingID: id,
                                          text: value["text"] as? String ?? "",
                                          quote: value["quote"] as? String ?? "",
                                          segmentSeqs: seqs, state: state,
                                          updatedAt: walkedDate(value["updatedAt"], fallback: Date().addingTimeInterval(-90)),
                                          owner: value["owner"] as? String,
                                          due: value["due"] as? String,
                                          dueOn: value["dueOn"] as? String,
                                          issue: issue, editedByPerson: edited,
                                          fileAfter: (value["filesIn"] as? Double).map { Date().addingTimeInterval($0) },
                                          filingError: value["filingError"] as? String)
    }

    private static func walkedFailedNotes(_ value: [String: Any]?) -> MeetingFailedNotes? {
        guard let value else { return nil }
        let revision = walkedInt64(value["storedRevision"] ?? value["revision"], fallback: 14)
        let author = walkedAuthor(value["storedBy"] ?? value["updatedBy"])
        return MeetingFailedNotes(attempted: value["attempted"] as? String ?? "",
                                  baseRevision: walkedInt64(value["baseRevision"], fallback: max(0, revision - 1)),
                                  storedRevision: revision, storedBy: author,
                                  line: MeetingLines.notesFailureLine(revision: revision, author: author))
    }

    private static func walkedFailedItem(_ value: [String: Any]?,
                                         items: [DaemonAPI.MeetingActionItem]) -> MeetingFailedItem? {
        guard let value else { return nil }
        let id = (value["itemID"] as? String).flatMap(UUID.init(uuidString:)) ?? items.first?.id
        guard let id else { return nil }
        let field = (value["field"] as? String).flatMap(DaemonAPI.MeetingActionItemField.init(rawValue:)) ?? .owner
        let attempted = value["attempted"] as? String ?? ""
        let reason = value["reason"] as? String ?? "the Mac mini did not answer"
        return MeetingFailedItem(itemID: id, field: field, attempted: attempted, reason: reason,
                                 message: MeetingLines.itemEditFailure(field: field, value: attempted, reason: reason))
    }

    private static func walkedAuthor(_ value: Any?) -> DaemonAPI.MeetingAuthor {
        (value as? String).flatMap(DaemonAPI.MeetingAuthor.init(rawValue:)) ?? .agent
    }

    private static func walkedDate(_ value: Any?, fallback: Date) -> Date {
        guard value != nil else { return fallback }
        return Date(timeIntervalSince1970: walkedDouble(value, fallback: fallback.timeIntervalSince1970))
    }

    private static func walkedDouble(_ value: Any?, fallback: Double) -> Double {
        if let number = value as? NSNumber { return number.doubleValue }
        if let number = value as? Double { return number }
        if let number = value as? Int { return Double(number) }
        if let text = value as? String, let number = Double(text) { return number }
        return fallback
    }

    private static func walkedInt64(_ value: Any?, fallback: Int64) -> Int64 {
        if let number = value as? NSNumber { return number.int64Value }
        if let number = value as? Int64 { return number }
        if let number = value as? Int { return Int64(number) }
        if let text = value as? String, let number = Int64(text) { return number }
        return fallback
    }

    /// What the last scripted call gave: `{"cmd": "meeting", "last": true}` reads it, as the
    /// walk socket's handler is not async.
    private static var last: [String: Any] = [:]

    private static func later(_ call: @escaping @MainActor () async throws -> [String: Any]) -> [String: Any] {
        last = ["ok": false, "pending": true]
        Task { @MainActor in
            do {
                last = try await call().merging(["ok": true]) { $1 }
            } catch {
                last = ["ok": false, "error": "\(error)"]
            }
        }
        return ["ok": true, "pending": true]
    }
}

extension View {
    /// The main window's requests, for the walk's New Meeting (#7585).
    func walkSeesRequests(_ requests: WindowRequests) -> some View {
        onAppear { WalkMeeting.requests = requests }
    }
}
#endif
