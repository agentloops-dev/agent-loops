import AgentsKitCore
import AppKit
import Foundation
import Observation

/// The window's meetings (#7585, epic #7327), behind the flag `meeting-mode`: each meeting by
/// its session, the transcript of the one open, the gaps this window saw go to the agent, and
/// the one meeting this Mac listens to. Meetings are this Mac's host's only in the MVP: the
/// listening is this Mac's (#7584).
@MainActor
@Observable
final class MeetingDesk {
    /// The meetings this window knows, by their session.
    private(set) var byAgent: [UUID: DaemonAPI.Meeting] = [:]
    /// The open transcript's lines, by meeting: the last `MeetingWindow.kept`, or the pages the
    /// person read earlier, at most `MeetingWindow.held` (#8536).
    private(set) var windows: [UUID: MeetingWindow] = [:]
    /// The meetings reading a page of earlier or later lines, one page at a time.
    private(set) var paging: Set<UUID> = []
    /// The gaps this window saw, by meeting (`meetings/changed` moving `sentThroughSeq`); the
    /// first one is everything sent before the window read it, with no time.
    private(set) var gaps: [UUID: [MeetingLines.Gap]] = [:]
    /// The sessions switched to Chat; any other meeting shows its transcript.
    private(set) var showsChat: Set<UUID> = []
    /// The one meeting this Mac listens to.
    private(set) var listener: MeetingListener?
    /// The capsule's level, 0 to 1, read ten times a second while this Mac listens.
    private(set) var level: Float = 0
    /// Starting a meeting from the sheet.
    private(set) var isStarting = false
    /// Why the last start failed, for New Meeting's sheet note (#8759); nil once one starts.
    private(set) var startError: String?
    private(set) var notes: [UUID: DaemonAPI.MeetingNotes] = [:]
    private(set) var actionItems: [UUID: [DaemonAPI.MeetingActionItem]] = [:]
    private(set) var readsAt: [UUID: Date] = [:]
    private(set) var failedNotes: [UUID: MeetingFailedNotes] = [:]
    private(set) var failedItems: [UUID: MeetingFailedItem] = [:]
    /// Why the last read of a meeting failed (#8759): the pane's banner, over what it read before.
    private(set) var readFailures: [UUID: String] = [:]

    /// The app model, for this Mac's host and the window's failure toast.
    @ObservationIgnored weak var model: AppModel?
    @ObservationIgnored private var readingAfter: [UUID: Int64] = [:]
    @ObservationIgnored private var pendingAfter: [UUID: Int64] = [:]
    @ObservationIgnored private var readingNotes: Set<UUID> = []
    @ObservationIgnored private var levels: Task<Void, Never>?

    private var client: DaemonClient {
        get throws {
            guard let model else { throw CancellationError() }
            return model.macClient
        }
    }

    private func problem(_ words: String) { model?.problem = words }

    static var isOn: Bool { FeatureFlag.meetingMode.isOn(in: WindowDefaults.store) }

    func meeting(for agentID: UUID?) -> DaemonAPI.Meeting? {
        guard Self.isOn, let agentID else { return nil }
        return byAgent[agentID]
    }

    func meeting(id: UUID) -> DaemonAPI.Meeting? { byAgent.values.first { $0.id == id } }

    // MARK: Reads

    /// Load the retained meetings after connecting so session rows can use the cache.
    func refresh() async {
        guard Self.isOn else { return }
        var cursor: String?
        do {
            repeat {
                let page = try await client.call(
                    DaemonAPI.Method.meetingsList,
                    DaemonAPI.MeetingListRequest(cursor: cursor, limit: DaemonAPI.MeetingListRequest.pageLimit),
                    returning: DaemonAPI.MeetingPage.self)
                guard !Task.isCancelled else { return }
                for meeting in page.meetings { keep(meeting) }
                cursor = page.cursor
            } while cursor != nil
        } catch {
            note("meetings: list refused: \(error)")
        }
    }

    /// Read the host's meetings for the local day, including meetings outside the first page.
    func nextTitle() async -> String? {
        let now = Date()
        let calendar = Calendar(identifier: .gregorian)
        let first = calendar.startOfDay(for: now)
        var number = 1
        var cursor: String?
        do {
            repeat {
                let page = try await client.call(
                    DaemonAPI.Method.meetingsList,
                    DaemonAPI.MeetingListRequest(cursor: cursor, limit: DaemonAPI.MeetingListRequest.pageLimit),
                    returning: DaemonAPI.MeetingPage.self)
                for meeting in page.meetings where calendar.isDate(meeting.startedAt, inSameDayAs: now) {
                    number += 1
                }
                if let last = page.meetings.last, last.startedAt < first { break }
                cursor = page.cursor
            } while cursor != nil
            let format = Date.ISO8601FormatStyle(timeZone: calendar.timeZone)
                .year().month().day().dateSeparator(.dash)
            return "meeting-\(now.formatted(format))-\(number)"
        } catch {
            note("meetings: could not read meetings for the next title: \(error)")
            return nil
        }
    }

    /// A `meetings/changed`: the meeting as it is now, and its new words for an open transcript.
    func changed(_ change: DaemonAPI.MeetingChangedNotification) {
        guard Self.isOn else { return }
        if let meeting = change.meeting { keep(meeting) }
        var touched = change.meeting != nil
        if let notes = change.notes {
            self.notes[change.meetingID] = notes
            touched = true
        }
        if !change.actionItems.isEmpty {
            mergeActionItems(change.actionItems, into: change.meetingID)
            touched = true
        }
        if touched { readsAt[change.meetingID] = Date() }
        let id = change.meetingID
        guard windows[id] != nil || readingAfter[id] != nil else { return }
        // A window loose from the end reads new words when the person comes back to them.
        guard windows[id]?.isAtEnd != false else { return }
        let have = windows[id]?.last ?? readingAfter[id] ?? 0
        if change.lastSeq > have { requestRead(id, after: have) }
    }

    private func keep(_ meeting: DaemonAPI.Meeting) {
        let old = byAgent[meeting.agentID]
        if let old, old.updatedAt > meeting.updatedAt { return }
        byAgent[meeting.agentID] = meeting
        guard windows[meeting.id] != nil || readingAfter[meeting.id] != nil else { return }
        let before = old?.sentThroughSeq ?? 0
        if let gap = MeetingLines.gap(movedFrom: before, to: meeting.sentThroughSeq,
                                      at: old == nil ? nil : MeetingLines.elapsed(meeting, now: Date())) {
            gaps[meeting.id, default: []].append(gap)
            // The words of a gap have settled speakers by now: read them again, unless the
            // window holds none of them.
            if let window = windows[meeting.id], !window.isAtEnd, let last = window.last, gap.from > last { return }
            requestRead(meeting.id, after: max(0, gap.from - 1))
        }
    }

    /// The transcript of a meeting that opens: its last `MeetingWindow.kept` segments.
    func open(_ meeting: DaemonAPI.Meeting) async {
        guard windows[meeting.id] == nil, readingAfter[meeting.id] == nil else { return }
        if meeting.sentThroughSeq > 0 {
            gaps[meeting.id] = [MeetingLines.Gap(from: 1, through: meeting.sentThroughSeq, at: nil)]
        }
        let read = requestRead(meeting.id, after: max(0, meeting.lastSeq - Int64(MeetingWindow.kept)))
        await read?.value
    }

    /// One read at a time per meeting. The earliest pending cursor covers new lines and
    /// any lines with a speaker correction.
    @discardableResult
    private func requestRead(_ id: UUID, after seq: Int64) -> Task<Void, Never>? {
        if readingAfter[id] != nil {
            pendingAfter[id] = min(pendingAfter[id] ?? seq, seq)
            return nil
        }
        readingAfter[id] = seq
        return Task { await readAfter(id, seq) }
    }

    private func readAfter(_ id: UUID, _ seq: Int64) async {
        defer { readingAfter[id] = nil }
        var hasTranscript = windows[id] != nil
        var after = min(seq, pendingAfter.removeValue(forKey: id) ?? seq)
        while true {
            readingAfter[id] = after
            let complete = await readPages(id, after: after)
            hasTranscript = hasTranscript || complete
            if !hasTranscript {
                windows[id] = nil
            } else if windows[id] == nil {
                windows[id] = MeetingWindow()
            }
            guard let pending = pendingAfter.removeValue(forKey: id) else { return }
            after = complete ? pending : min(after, pending)
        }
    }

    private func readPages(_ id: UUID, after seq: Int64) async -> Bool {
        var after = seq
        while true {
            let page: DaemonAPI.MeetingSegmentsPage
            do {
                page = try await client.call(DaemonAPI.Method.meetingsSegments,
                                               DaemonAPI.MeetingSegmentsRequest(meetingID: id, afterSeq: after,
                                                                                limit: DaemonAPI.MeetingAppendRequest.segmentLimit),
                                               returning: DaemonAPI.MeetingSegmentsPage.self)
            } catch {
                note("meetings: segments of \(id) refused: \(error)")
                return false
            }
            var window = windows[id] ?? MeetingWindow()
            window.mergeRead(page.segments)
            windows[id] = window
            guard page.more, let last = page.segments.last?.seq else { return true }
            // A window loose from the end takes no lines after its last one: stop reading.
            if !window.isAtEnd, let held = window.last, last >= held { return true }
            after = last
        }
    }

    /// Show Earlier Lines: the page before the first line held. Returns the line that was
    /// first, so the transcript keeps it where it was.
    @discardableResult
    func readEarlier(_ meeting: DaemonAPI.Meeting) async -> Int64? {
        let id = meeting.id
        guard let window = windows[id], let read = window.earlierRead, !paging.contains(id) else { return nil }
        paging.insert(id)
        defer { paging.remove(id) }
        do {
            let page = try await client.call(DaemonAPI.Method.meetingsSegments,
                                             DaemonAPI.MeetingSegmentsRequest(meetingID: id, afterSeq: read.after,
                                                                              limit: read.limit),
                                             returning: DaemonAPI.MeetingSegmentsPage.self)
            var now = windows[id] ?? window
            now.mergeEarlier(page.segments.filter { $0.seq <= read.after + Int64(read.limit) })
            windows[id] = now
            return window.first
        } catch {
            note("meetings: earlier segments of \(id) refused: \(error)")
            problem("Could not read the earlier lines: \(error.localizedDescription)")
            return nil
        }
    }

    /// Show Later Lines, on a window loose from the end: the page after the last line held.
    /// Returns the line that was last, so the transcript keeps it where it was.
    @discardableResult
    func readLater(_ meeting: DaemonAPI.Meeting) async -> Int64? {
        let id = meeting.id
        guard let window = windows[id], !window.isAtEnd, let last = window.last, !paging.contains(id) else { return nil }
        paging.insert(id)
        defer { paging.remove(id) }
        do {
            let page = try await client.call(DaemonAPI.Method.meetingsSegments,
                                             DaemonAPI.MeetingSegmentsRequest(meetingID: id, afterSeq: last,
                                                                              limit: MeetingWindow.page),
                                             returning: DaemonAPI.MeetingSegmentsPage.self)
            var now = windows[id] ?? window
            now.mergeLater(page.segments, more: page.more)
            windows[id] = now
            // Back at the end: read any words that came while the window was loose.
            if now.isAtEnd, let held = now.last, (byAgent[meeting.agentID]?.lastSeq ?? meeting.lastSeq) > held {
                requestRead(id, after: held)
            }
            return last
        } catch {
            note("meetings: later segments of \(id) refused: \(error)")
            problem("Could not read the later lines: \(error.localizedDescription)")
            return nil
        }
    }

    func read(_ meeting: DaemonAPI.Meeting) async {
        guard Self.isOn else { return }
        let id = meeting.id
        guard !readingNotes.contains(id) else { return }
        readingNotes.insert(id)
        defer { readingNotes.remove(id) }
        do {
            let read = try await client.call(DaemonAPI.Method.meetingsRead,
                                             DaemonAPI.MeetingRequest(meetingID: id),
                                             returning: DaemonAPI.MeetingRead.self)
            keep(read.meeting)
            if let notes = read.notes {
                self.notes[id] = notes
            } else {
                self.notes[id] = nil
            }
            mergeActionItems(read.actionItems, into: id)
            readsAt[id] = Date()
            readFailures[id] = nil
        } catch {
            note("meetings: read of \(id) refused: \(error)")
            readFailures[id] = error.localizedDescription
        }
    }

    func setNotes(_ meeting: DaemonAPI.Meeting, markdown: String) async {
        let id = meeting.id
        let stored = notes[id]
        let base = stored?.revision ?? 0
        let optimistic = DaemonAPI.MeetingNotes(meetingID: id, markdown: markdown, revision: base + 1,
                                                 updatedAt: Date(), updatedBy: .person)
        notes[id] = optimistic
        failedNotes[id] = nil
        do {
            let saved = try await client.call(DaemonAPI.Method.meetingsSetNotes,
                                              DaemonAPI.MeetingSetNotesRequest(meetingID: id, markdown: markdown,
                                                                               baseRevision: base),
                                              returning: DaemonAPI.MeetingNotes.self)
            notes[id] = saved
            readsAt[id] = Date()
        } catch {
            notes[id] = stored
            let reason = MeetingLines.editFailureReason(error)
            let changed = reason == "the agent saved a newer version first"
            failedNotes[id] = MeetingFailedNotes(attempted: markdown, baseRevision: base,
                                                  storedRevision: stored?.revision ?? 0,
                                                  storedBy: stored?.updatedBy ?? .agent,
                                                  line: MeetingLines.notesFailureLine(revision: stored?.revision ?? 0,
                                                                                      author: stored?.updatedBy ?? .agent))
            problem(MeetingLines.notesEditFailure(changedElsewhere: changed, reason: reason))
        }
    }

    func withdrawActionItem(_ item: DaemonAPI.MeetingActionItem) async {
        do {
            let saved = try await client.call(
                DaemonAPI.Method.meetingsSetActionItem,
                DaemonAPI.MeetingSetActionItemRequest(meetingID: item.meetingID, item: item, withdraw: true),
                returning: DaemonAPI.MeetingActionItem.self)
            mergeActionItems([saved], into: item.meetingID)
        } catch {
            problem(MeetingLines.withdrawFailure(MeetingLines.editFailureReason(error)))
        }
    }

    func setActionItem(_ meeting: DaemonAPI.Meeting, item: DaemonAPI.MeetingActionItem,
                       field: DaemonAPI.MeetingActionItemField, value: String) async {
        let id = meeting.id
        let trimmed = String(value.trimmingCharacters(in: .whitespacesAndNewlines).prefix(100))
        let attempted = Self.edited(item, field: field, value: trimmed)
        let stored = actionItems[id]?.first { $0.id == item.id }
        var held = actionItems[id] ?? []
        if item.fileAfter == nil {
            Self.replace(attempted, in: &held)
            actionItems[id] = held
        }
        failedItems[id] = nil
        do {
            let saved = try await client.call(
                DaemonAPI.Method.meetingsSetActionItem,
                DaemonAPI.MeetingSetActionItemRequest(meetingID: id, item: attempted,
                                                      baseUpdatedAt: stored?.updatedAt),
                returning: DaemonAPI.MeetingActionItem.self)
            if item.fileAfter != nil {
                mergeActionItems([saved], into: id)
            } else {
                held = actionItems[id] ?? []
                Self.replace(saved, in: &held)
                actionItems[id] = held
            }
            readsAt[id] = Date()
        } catch {
            if item.fileAfter == nil {
                held = actionItems[id] ?? []
                if let stored {
                    Self.replace(stored, in: &held)
                } else {
                    held.removeAll { $0.id == item.id }
                }
                actionItems[id] = held
            }
            let reason = MeetingLines.editFailureReason(error)
            let message = MeetingLines.itemEditFailure(field: field, value: trimmed, reason: reason)
            failedItems[id] = MeetingFailedItem(itemID: item.id, field: field, attempted: trimmed,
                                                 reason: reason, message: message)
            problem(message)
        }
    }

    private static func edited(_ item: DaemonAPI.MeetingActionItem,
                               field: DaemonAPI.MeetingActionItemField,
                               value: String) -> DaemonAPI.MeetingActionItem {
        var edited = item
        edited.updatedAt = Date()
        if !edited.editedByPerson.contains(field) { edited.editedByPerson.append(field) }
        switch field {
        case .owner: edited.owner = value.isEmpty ? nil : value
        case .due: edited.due = value.isEmpty ? nil : value
        case .dueOn: edited.dueOn = value.isEmpty ? nil : value
        case .text: edited.text = value
        case .state: edited.state = DaemonAPI.MeetingActionItemState(rawValue: value) ?? item.state
        case .issue: break
        }
        return edited
    }

    private static func replace(_ item: DaemonAPI.MeetingActionItem,
                                in items: inout [DaemonAPI.MeetingActionItem]) {
        if let at = items.firstIndex(where: { $0.id == item.id }) { items[at] = item } else { items.append(item) }
    }

    private func mergeActionItems(_ changed: [DaemonAPI.MeetingActionItem], into id: UUID) {
        var held = actionItems[id] ?? []
        for item in changed {
            let previous = held.first { $0.id == item.id }
            if item.fileAfter == nil || previous.map({ $0.updatedAt <= item.updatedAt }) != false {
                Self.replace(item, in: &held)
            }
        }
        actionItems[id] = held
    }

    /// The open transcript's lines, oldest first.
    func segments(_ meeting: DaemonAPI.Meeting) -> [DaemonAPI.MeetingSegment] {
        windows[meeting.id]?.segments ?? []
    }

    /// The segments before the first one held.
    func earlier(_ meeting: DaemonAPI.Meeting) -> Int64 {
        windows[meeting.id]?.earlier(lastSeq: meeting.lastSeq) ?? 0
    }

    /// The transcript keeps the newest line in view: the person has not read an earlier page.
    func isFollowing(_ meeting: DaemonAPI.Meeting) -> Bool {
        windows[meeting.id]?.isBrowsing != true
    }

    /// The segments after the last one held, while the person reads earlier pages.
    func later(_ meeting: DaemonAPI.Meeting) -> Int64 {
        windows[meeting.id]?.later(lastSeq: meeting.lastSeq) ?? 0
    }

    // MARK: Transcript | Chat

    func setShowsChat(_ on: Bool, for agentID: UUID) {
        if on { showsChat.insert(agentID) } else { showsChat.remove(agentID) }
    }

    // MARK: Listening

    /// What the capsule says of `meeting`, from this Mac's listener when it is the one.
    func capsuleState(_ meeting: DaemonAPI.Meeting) -> MeetingLines.CapsuleState {
        if meeting.state == .ended { return .ended }
        #if DEBUG
        if let walked = walkCapsule[meeting.id] { return walked }
        #endif
        guard let listener, listener.meeting?.id == meeting.id else { return .notListening }
        switch listener.phase {
        case .idle, .starting: return .starting
        case .listening: return .listening
        case .paused: return .paused
        case .ended: return .ended
        }
    }

    /// A meeting from New Meeting: its session, then this Mac listening to it.
    func start(folder: URL, title: String, sources: [String], runtimeID: String?) async -> UUID? {
        isStarting = true
        startError = nil
        defer { isStarting = false }
        do {
            let made = try await client.call(
                DaemonAPI.Method.meetingsStart,
                DaemonAPI.MeetingStartRequest(folder: folder, title: title.isEmpty ? nil : title, sources: sources,
                                              runtimeID: runtimeID),
                returning: DaemonAPI.MeetingStarted.self)
            keep(made.meeting)
            Task { await listen(to: made.meeting) }
            return made.agentID
        } catch {
            startError = error.localizedDescription
            // With settings-sharpened on, the sheet says it in its note and keeps its choices (#8759).
            if model?.flags.isOn(.settingsSharpened) != true {
                problem("The meeting did not start: \(error.localizedDescription)")
            }
            return nil
        }
    }

    /// This Mac listens to `meeting`: Start Listening on a meeting nobody listens to.
    func listen(to meeting: DaemonAPI.Meeting) async {
        if let listener, listener.phase != .ended, listener.phase != .idle {
            guard listener.meeting?.id != meeting.id else { return }
            await listener.stop()
        }
        guard let model else { return }
        let listener = MeetingListener(client: model.macClient)
        #if DEBUG
        listener.walkFiles = walkFiles
        #endif
        listener.onAudioOverload = { [weak self] message in self?.problem(message) }
        self.listener = listener
        watchLevel()
        await listener.listen(to: meeting)
        if let problem = listener.problem { self.problem(problem) }
        if let now = listener.meeting { keep(now) }
    }

    func pause(_ meeting: DaemonAPI.Meeting) async {
        if let listener, listener.meeting?.id == meeting.id {
            await listener.pause()
            if let now = listener.meeting { keep(now) }
        } else {
            await setState(meeting, .paused)
        }
    }

    func resume(_ meeting: DaemonAPI.Meeting) async {
        if let listener, listener.meeting?.id == meeting.id, listener.phase == .paused {
            await listener.resume()
            if let now = listener.meeting { keep(now) }
        } else {
            await listen(to: meeting)
        }
    }

    func stop(_ meeting: DaemonAPI.Meeting) async {
        if let listener, listener.meeting?.id == meeting.id {
            await listener.stop()
            if let now = listener.meeting { keep(now) }
            levels?.cancel()
            level = 0
        } else {
            await setState(meeting, .ended)
        }
    }

    private func setState(_ meeting: DaemonAPI.Meeting, _ state: DaemonAPI.MeetingState) async {
        do {
            keep(try await client.call(DaemonAPI.Method.meetingsSetState,
                                         DaemonAPI.MeetingSetStateRequest(meetingID: meeting.id, state: state),
                                         returning: DaemonAPI.Meeting.self))
        } catch {
            problem("The meeting did not change: \(error.localizedDescription)")
        }
    }

    private func watchLevel() {
        levels?.cancel()
        levels = Task { [weak self] in
            while !Task.isCancelled {
                try? await Task.sleep(for: .milliseconds(100))
                guard let self else { return }
                #if DEBUG
                if let walked = self.walkLevel {
                    self.level = walked
                    continue
                }
                #endif
                guard let listener = self.listener else { return }
                // Falls back slowly, as a meter does, so the bars do not flicker.
                let now = listener.phase == .listening ? listener.takeLevel() : 0
                self.level = max(now, self.level * 0.6)
            }
        }
    }

    /// The live line, while this Mac listens to `meeting`: the newest stream's words not final yet.
    func liveLine(_ meeting: DaemonAPI.Meeting) -> (source: String, text: String)? {
        #if DEBUG
        if let walked = walkLive[meeting.id] { return walked }
        #endif
        guard let listener, listener.meeting?.id == meeting.id, listener.phase == .listening else { return nil }
        return listener.volatile.first { !$0.value.isEmpty }.map { ($0.key, $0.value) }
    }

    // MARK: Speakers

    /// Names a voice for the whole meeting (`meetings/setSpeaker`); an empty name takes it off.
    func setSpeaker(_ meeting: DaemonAPI.Meeting, source: String, index: Int, name: String) async {
        let trimmed = String(name.trimmingCharacters(in: .whitespacesAndNewlines)
            .prefix(DaemonAPI.MeetingSetSpeakerRequest.nameLimit))
        do {
            keep(try await client.call(DaemonAPI.Method.meetingsSetSpeaker,
                                         DaemonAPI.MeetingSetSpeakerRequest(meetingID: meeting.id, source: source,
                                                                            index: index, name: trimmed),
                                         returning: DaemonAPI.Meeting.self))
        } catch {
            problem("Could not name the speaker: \(error.localizedDescription)")
        }
    }

    // MARK: The call apps

    /// The call apps New Meeting offers: those that run now, by bundle id, with their names.
    static let callApps: [(bundleID: String, name: String)] = [
        ("us.zoom.xos", "Zoom"),
        ("com.microsoft.teams2", "Microsoft Teams"),
        ("com.apple.FaceTime", "FaceTime"),
        ("com.tinyspeck.slackmacgap", "Slack"),
        ("com.cisco.webexmeetingsapp", "Webex"),
        ("com.hnc.Discord", "Discord"),
        ("com.google.Chrome", "Google Chrome"),
        ("com.apple.Safari", "Safari"),
    ]

    /// A call app's name, for the capsule: the list's, else the running app's, else the id.
    static func appName(_ bundleID: String) -> String {
        if let known = callApps.first(where: { $0.bundleID == bundleID }) { return known.name }
        return NSRunningApplication.runningApplications(withBundleIdentifier: bundleID).first?.localizedName ?? bundleID
    }

    #if DEBUG
    /// A walk's sound files in place of the devices, by source (`WalkMeeting`).
    @ObservationIgnored var walkFiles: [String: URL] = [:]
    /// A walk's fixed level for the meter, as no sound plays.
    @ObservationIgnored var walkLevel: Float?
    /// A walk's capsule and live line for a meeting it scripts, with no listener (screenshots).
    var walkCapsule: [UUID: MeetingLines.CapsuleState] = [:]
    var walkLive: [UUID: (source: String, text: String)] = [:]
    /// A walk keeps a meeting it scripts, as `meetings/changed` would.
    func walkKeep(_ meeting: DaemonAPI.Meeting) { keep(meeting) }
    /// A walk's read of notes, items and failure states, for the pane's screens.
    func walkRead(id: UUID, notes: DaemonAPI.MeetingNotes?, items: [DaemonAPI.MeetingActionItem],
                  readAt: Date, failedNotes: MeetingFailedNotes?, failedItem: MeetingFailedItem?,
                  readFailure: String? = nil) {
        self.readFailures[id] = readFailure
        self.notes[id] = notes
        self.actionItems[id] = items
        self.readsAt[id] = readAt
        self.failedNotes[id] = failedNotes
        self.failedItems[id] = failedItem
    }
    /// The meter's walked level, ticking as a listener's does.
    func walkMeter(_ on: Float?) {
        walkLevel = on
        if on != nil { watchLevel() }
    }
    #endif
}

struct MeetingFailedNotes: Hashable, Sendable {
    let attempted: String
    let baseRevision: Int64
    let storedRevision: Int64
    let storedBy: DaemonAPI.MeetingAuthor
    let line: String
}

struct MeetingFailedItem: Hashable, Sendable {
    let itemID: UUID
    let field: DaemonAPI.MeetingActionItemField
    let attempted: String
    let reason: String
    let message: String
}
