import Foundation

/// Meeting mode's host methods (#7581, epic #7327), behind the flag `meeting-mode`. The Mac
/// listens and sends each final segment (#7584); the daemon keeps them and decides each gap.
/// The types are `Packages/Wire/schema/meetings.schema.json`, written by hand here.
extension DaemonAPI.Method {
    public static let meetingsStart = "meetings/start"
    public static let meetingsSetState = "meetings/setState"
    public static let meetingsAppend = "meetings/append"
    public static let meetingsSegments = "meetings/segments"
    public static let meetingsList = "meetings/list"
    public static let meetingsSetSpeaker = "meetings/setSpeaker"
    public static let meetingsRead = "meetings/read"
    public static let meetingsSetNotes = "meetings/setNotes"
    public static let meetingsSetActionItem = "meetings/setActionItem"
}

extension DaemonAPI.Notification {
    public static let meetingsChanged = "meetings/changed"
}

extension DaemonAPI {
    public enum MeetingState: String, Codable, Hashable, Sendable, CaseIterable {
        case listening, paused, ended
    }

    /// What a meeting listens to: `mic`, or `call:<bundle id>` for a call app.
    public enum MeetingSource {
        public static let mic = "mic"
        public static let callPrefix = "call:"

        public static func call(_ bundleID: String) -> String { callPrefix + bundleID }

        /// The call app's bundle id of a `call:` source; nil for the microphone.
        public static func bundleID(of source: String) -> String? {
            guard source.hasPrefix(callPrefix) else { return nil }
            let id = String(source.dropFirst(callPrefix.count))
            return id.isEmpty ? nil : id
        }
    }

    /// A voice of the meeting: its stream and its slot there (#7580: one diarizer per stream).
    public struct MeetingSpeaker: Codable, Hashable, Sendable {
        public var source: String
        public var index: Int
        public var name: String?

        public init(source: String, index: Int, name: String? = nil) {
            self.source = source
            self.index = index
            self.name = name
        }
    }

    public struct Meeting: Codable, Hashable, Sendable, Identifiable {
        public var id: UUID
        public var agentID: UUID
        public var folder: URL
        public var title: String
        public var state: MeetingState
        public var startedAt: Date
        public var endedAt: Date?
        public var sources: [String]
        public var speakers: [MeetingSpeaker]
        public var lastSeq: Int64
        public var sentThroughSeq: Int64
        public var segmentsRemoved: Bool?
        /// The meeting's Markdown file, relative to its folder (#8016); nil before the first write.
        public var notesFile: String?
        /// Why the last write of `notesFile` failed; nil after a write that worked.
        public var notesFileError: String?
        public var updatedAt: Date

        public init(id: UUID, agentID: UUID, folder: URL, title: String, state: MeetingState, startedAt: Date,
                    endedAt: Date? = nil, sources: [String], speakers: [MeetingSpeaker] = [], lastSeq: Int64 = 0,
                    sentThroughSeq: Int64 = 0, segmentsRemoved: Bool? = nil, notesFile: String? = nil,
                    notesFileError: String? = nil, updatedAt: Date) {
            self.id = id
            self.agentID = agentID
            self.folder = folder
            self.title = title
            self.state = state
            self.startedAt = startedAt
            self.endedAt = endedAt
            self.sources = sources
            self.speakers = speakers
            self.lastSeq = lastSeq
            self.sentThroughSeq = sentThroughSeq
            self.segmentsRemoved = segmentsRemoved
            self.notesFile = notesFile
            self.notesFileError = notesFileError
            self.updatedAt = updatedAt
        }
    }

    /// A final piece of a meeting's words, from one stream. Audio is never kept.
    public struct MeetingSegment: Codable, Hashable, Sendable {
        /// 1 for the first segment of the meeting; each next one adds 1.
        public var seq: Int64
        public var source: String
        /// Seconds from the meeting's start.
        public var audioStart: Double
        public var audioEnd: Double
        public var text: String
        /// The diarizer's slot in this segment's own stream.
        public var speakerIndex: Int?
        /// The diarizer will not change the speaker any more.
        public var speakerSettled: Bool

        /// The most text a segment holds.
        public static let textLimit = 1_500

        public init(seq: Int64, source: String, audioStart: Double, audioEnd: Double, text: String,
                    speakerIndex: Int? = nil, speakerSettled: Bool) {
            self.seq = seq
            self.source = source
            self.audioStart = audioStart
            self.audioEnd = audioEnd
            self.text = text
            self.speakerIndex = speakerIndex
            self.speakerSettled = speakerSettled
        }
    }

    public struct MeetingStartRequest: Codable, Hashable, Sendable {
        public var folder: URL
        public var title: String?
        public var sources: [String]
        public var runtimeID: String?

        public init(folder: URL, title: String? = nil, sources: [String], runtimeID: String? = nil) {
            self.folder = folder
            self.title = title
            self.sources = sources
            self.runtimeID = runtimeID
        }
    }

    public struct MeetingStarted: Codable, Hashable, Sendable {
        public var meeting: Meeting
        public var agentID: UUID
    }

    public struct MeetingSetStateRequest: Codable, Hashable, Sendable {
        public var meetingID: UUID
        public var state: MeetingState

        public init(meetingID: UUID, state: MeetingState) {
            self.meetingID = meetingID
            self.state = state
        }
    }

    /// New segments, each following the last with no gap, or a changed speaker of an earlier
    /// seq (its text is not changed). At most 200.
    public struct MeetingAppendRequest: Codable, Hashable, Sendable {
        public var meetingID: UUID
        public var segments: [MeetingSegment]

        public static let segmentLimit = 200

        public init(meetingID: UUID, segments: [MeetingSegment]) {
            self.meetingID = meetingID
            self.segments = segments
        }
    }

    public struct MeetingAppended: Codable, Hashable, Sendable {
        public var lastSeq: Int64
        public var sentThroughSeq: Int64
    }

    public struct MeetingSegmentsRequest: Codable, Hashable, Sendable {
        public var meetingID: UUID
        public var afterSeq: Int64
        public var limit: Int?

        public init(meetingID: UUID, afterSeq: Int64, limit: Int? = nil) {
            self.meetingID = meetingID
            self.afterSeq = afterSeq
            self.limit = limit
        }
    }

    public struct MeetingSegmentsPage: Codable, Hashable, Sendable {
        public var segments: [MeetingSegment]
        public var more: Bool
    }

    /// meetings/list: a page of the person's meetings, newest first.
    public struct MeetingListRequest: Codable, Hashable, Sendable {
        public var cursor: String?
        /// At most 50.
        public var limit: Int?

        public static let pageLimit = 50

        public init(cursor: String? = nil, limit: Int? = nil) {
            self.cursor = cursor
            self.limit = limit
        }
    }

    public struct MeetingPage: Codable, Hashable, Sendable {
        public var meetings: [Meeting]
        /// Absent on the last page.
        public var cursor: String?

        public init(meetings: [Meeting], cursor: String? = nil) {
            self.meetings = meetings
            self.cursor = cursor
        }
    }

    /// meetings/setSpeaker (#7585): names a voice for the whole meeting; an empty name takes it off.
    public struct MeetingSetSpeakerRequest: Codable, Hashable, Sendable {
        public var meetingID: UUID
        public var source: String
        public var index: Int
        /// At most 100 characters.
        public var name: String

        public static let nameLimit = 100

        public init(meetingID: UUID, source: String, index: Int, name: String) {
            self.meetingID = meetingID
            self.source = source
            self.index = index
            self.name = name
        }
    }

    public enum MeetingActionItemField: String, Codable, Hashable, Sendable, CaseIterable {
        case text, owner, due, dueOn, state, issue
    }

    public enum MeetingActionItemState: String, Codable, Hashable, Sendable, CaseIterable {
        case proposed, approved, dismissed, filed, filing, canceling, closed
    }

    public enum MeetingAuthor: String, Codable, Hashable, Sendable, CaseIterable {
        case agent, person
    }

    public struct MeetingActionItemIssue: Codable, Hashable, Sendable {
        public var forge: String
        public var repo: String
        public var number: Int64
        public var url: URL

        public init(forge: String, repo: String, number: Int64, url: URL) {
            self.forge = forge
            self.repo = repo
            self.number = number
            self.url = url
        }
    }

    public struct MeetingActionItem: Codable, Hashable, Sendable, Identifiable {
        public var id: UUID
        public var meetingID: UUID
        public var text: String
        public var owner: String?
        public var due: String?
        public var dueOn: String?
        public var quote: String
        public var segmentSeqs: [Int64]
        public var state: MeetingActionItemState
        public var issue: MeetingActionItemIssue?
        public var fileAfter: Date?
        public var filingRepo: String?
        public var filingError: String?
        public var editedByPerson: [MeetingActionItemField]
        public var updatedAt: Date

        public init(id: UUID, meetingID: UUID, text: String, quote: String, segmentSeqs: [Int64],
                    state: MeetingActionItemState, updatedAt: Date, owner: String? = nil, due: String? = nil,
                    dueOn: String? = nil, issue: MeetingActionItemIssue? = nil,
                    editedByPerson: [MeetingActionItemField] = [], fileAfter: Date? = nil,
                    filingRepo: String? = nil, filingError: String? = nil) {
            self.id = id
            self.meetingID = meetingID
            self.text = text
            self.owner = owner
            self.due = due
            self.dueOn = dueOn
            self.quote = quote
            self.segmentSeqs = segmentSeqs
            self.state = state
            self.issue = issue
            self.fileAfter = fileAfter
            self.filingRepo = filingRepo
            self.filingError = filingError
            self.editedByPerson = editedByPerson
            self.updatedAt = updatedAt
        }

        public init(from decoder: Decoder) throws {
            let fields = try decoder.container(keyedBy: CodingKeys.self)
            id = try fields.decode(UUID.self, forKey: .id)
            meetingID = try fields.decode(UUID.self, forKey: .meetingID)
            text = try fields.decode(String.self, forKey: .text)
            owner = try fields.decodeIfPresent(String.self, forKey: .owner)
            due = try fields.decodeIfPresent(String.self, forKey: .due)
            dueOn = try fields.decodeIfPresent(String.self, forKey: .dueOn)
            quote = try fields.decode(String.self, forKey: .quote)
            segmentSeqs = try fields.decode([Int64].self, forKey: .segmentSeqs)
            state = try fields.decode(MeetingActionItemState.self, forKey: .state)
            issue = try fields.decodeIfPresent(MeetingActionItemIssue.self, forKey: .issue)
            fileAfter = try fields.decodeIfPresent(Date.self, forKey: .fileAfter)
            filingRepo = try fields.decodeIfPresent(String.self, forKey: .filingRepo)
            filingError = try fields.decodeIfPresent(String.self, forKey: .filingError)
            editedByPerson = try fields.decodeIfPresent([MeetingActionItemField].self, forKey: .editedByPerson) ?? []
            updatedAt = try fields.decode(Date.self, forKey: .updatedAt)
        }
    }

    public struct MeetingNotes: Codable, Hashable, Sendable {
        public var meetingID: UUID
        public var markdown: String
        public var revision: Int64
        public var updatedAt: Date
        public var updatedBy: MeetingAuthor

        public init(meetingID: UUID, markdown: String, revision: Int64, updatedAt: Date,
                    updatedBy: MeetingAuthor) {
            self.meetingID = meetingID
            self.markdown = markdown
            self.revision = revision
            self.updatedAt = updatedAt
            self.updatedBy = updatedBy
        }
    }

    public struct MeetingRead: Codable, Hashable, Sendable {
        public var meeting: Meeting
        public var notes: MeetingNotes?
        public var actionItems: [MeetingActionItem]

        public init(meeting: Meeting, notes: MeetingNotes? = nil, actionItems: [MeetingActionItem]) {
            self.meeting = meeting
            self.notes = notes
            self.actionItems = actionItems
        }
    }

    public struct MeetingRequest: Codable, Hashable, Sendable {
        public var meetingID: UUID

        public init(meetingID: UUID) {
            self.meetingID = meetingID
        }
    }

    public struct MeetingSetActionItemRequest: Codable, Hashable, Sendable {
        public var meetingID: UUID
        public var item: MeetingActionItem
        public var baseUpdatedAt: Date?
        public var withdraw: Bool?

        public init(meetingID: UUID, item: MeetingActionItem, baseUpdatedAt: Date? = nil, withdraw: Bool? = nil) {
            self.meetingID = meetingID
            self.item = item
            self.baseUpdatedAt = baseUpdatedAt
            self.withdraw = withdraw
        }
    }

    public struct MeetingSetNotesRequest: Codable, Hashable, Sendable {
        public var meetingID: UUID
        public var markdown: String
        public var baseRevision: Int64

        public init(meetingID: UUID, markdown: String, baseRevision: Int64) {
            self.meetingID = meetingID
            self.markdown = markdown
            self.baseRevision = baseRevision
        }
    }

    public struct MeetingChangedNotification: Codable, Hashable, Sendable {
        public var meetingID: UUID
        public var meeting: Meeting?
        public var notes: MeetingNotes?
        public var actionItems: [MeetingActionItem]
        public var lastSeq: Int64

        public init(meetingID: UUID, meeting: Meeting? = nil, notes: MeetingNotes? = nil,
                    actionItems: [MeetingActionItem] = [], lastSeq: Int64) {
            self.meetingID = meetingID
            self.meeting = meeting
            self.notes = notes
            self.actionItems = actionItems
            self.lastSeq = lastSeq
        }

        public init(from decoder: Decoder) throws {
            let fields = try decoder.container(keyedBy: CodingKeys.self)
            meetingID = try fields.decode(UUID.self, forKey: .meetingID)
            meeting = try fields.decodeIfPresent(Meeting.self, forKey: .meeting)
            notes = try fields.decodeIfPresent(MeetingNotes.self, forKey: .notes)
            // Transcript and state updates omit this field when no action items changed.
            actionItems = try fields.decodeIfPresent([MeetingActionItem].self, forKey: .actionItems) ?? []
            lastSeq = try fields.decode(Int64.self, forKey: .lastSeq)
        }
    }
}
