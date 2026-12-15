import Foundation

// MARK: - The wire (#4172)

public extension DaemonAPI {
    /// `work/timeline` (#4172): the epics of a project (its id) that overlap `from` to `to`.
    struct WorkTimelineRequest: Codable, Sendable, Hashable {
        public var project: String
        public var from: Date
        public var to: Date
        /// The answer can be partial (#7027): ask again without it for all of it.
        public var first: Bool?
        /// The open epics on hold come too (#7335), with their children and no forecast, after the others.
        public var onHold: Bool?
        /// How many epics the schedule works at once (#7525), 1 to 20: 3 when nil.
        public var places: Int?

        public init(project: String, from: Date, to: Date, first: Bool? = nil, onHold: Bool? = nil, places: Int? = nil) {
            self.project = project
            self.from = from
            self.to = to
            self.first = first
            self.onHold = onHold
            self.places = places
        }
    }

    /// The epics of the window, each with its children, its lines and its forecast (M10), and the
    /// releases published in it. `timeZone` is the working clock's; `backtest` how past forecasts did.
    struct WorkTimeline: Codable, Sendable, Hashable {
        public var epics: [WorkTimelineEpic]
        public var releases: [WorkTimelineRelease]
        public var timeZone: String?
        public var backtest: WorkTimelineBacktest?
        public var errors: [String]?
        /// An answer to a first ask, from before the forecast's history was read (#7027): no forecast yet.
        public var partial: Bool?
        /// When each open epic starts and finishes (#7525); nil in a partial answer and from an older host.
        public var schedule: WorkTimelineSchedule?
        /// The repos it read, as `forge:name` (#7029); nil when one could not be read, and from an older host.
        public var scopes: [String]?

        public init(epics: [WorkTimelineEpic] = [], releases: [WorkTimelineRelease] = [], timeZone: String? = nil,
                    backtest: WorkTimelineBacktest? = nil, errors: [String]? = nil, partial: Bool? = nil,
                    schedule: WorkTimelineSchedule? = nil, scopes: [String]? = nil) {
            self.epics = epics
            self.releases = releases
            self.timeZone = timeZone
            self.backtest = backtest
            self.errors = errors
            self.partial = partial
            self.schedule = schedule
            self.scopes = scopes
        }
    }

    /// The schedule (#7525): with `places` epics at once, a started epic holds a place until its predicted
    /// finish; the others take free places in the order of forge/next, after their open epic blockers.
    /// `incomplete`: a list was cut short, so no row is dated.
    struct WorkTimelineSchedule: Codable, Sendable, Hashable {
        public var places: Int
        public var readAt: Date
        public var incomplete: Bool?
        public var rows: [WorkTimelineScheduleRow]

        public init(places: Int, readAt: Date, incomplete: Bool? = nil, rows: [WorkTimelineScheduleRow] = []) {
            self.places = places
            self.readAt = readAt
            self.incomplete = incomplete
            self.rows = rows
        }
    }

    /// Why an open epic has no date in the schedule (#7525).
    enum WorkTimelineScheduleReason: String, Codable, Sendable, Hashable {
        case onHold, noIssues, blockerOnHold, blockerNotEpic, blockerNotRead, cycle, blockerUndated, noForecast, noPlace,
             incomplete
    }

    /// An open epic in the schedule (#7525): its observed start and where it came from (`session`,
    /// `pullRequest` or `closed`), or its planned start; its predicted finish; its open blockers; and
    /// `reason` when it has no finish: a `WorkTimelineScheduleReason`, kept as a string so a newer host's
    /// reason does not fail the whole answer (`reasonKind` is nil for one this build does not know).
    struct WorkTimelineScheduleRow: Codable, Sendable, Hashable {
        public var epic: LineageNode
        public var startedAt: Date?
        public var startSource: String?
        public var plannedStart: Date?
        public var finish: WorkTimelineForecast?
        public var blockers: [LineageNode]?
        public var reason: String?

        public var reasonKind: WorkTimelineScheduleReason? { reason.flatMap(WorkTimelineScheduleReason.init(rawValue:)) }

        public init(epic: LineageNode, startedAt: Date? = nil, startSource: String? = nil, plannedStart: Date? = nil,
                    finish: WorkTimelineForecast? = nil, blockers: [LineageNode]? = nil, reason: String? = nil) {
            self.epic = epic
            self.startedAt = startedAt
            self.startSource = startSource
            self.plannedStart = plannedStart
            self.finish = finish
            self.blockers = blockers
            self.reason = reason
        }
    }

    /// How the forecast did on the epics of the last 30 days: `error` is the median factor it was
    /// off by (2.2 says ×2.2); `width` already widens each band.
    struct WorkTimelineBacktest: Codable, Sendable, Hashable {
        public var error: Double
        public var width: Double
        public var cuts: Int
        public var holds: Int
        public var epics: Int
        public var at: Date

        public init(error: Double, width: Double, cuts: Int, holds: Int, epics: Int, at: Date) {
            self.error = error
            self.width = width
            self.cuts = cuts
            self.holds = holds
            self.epics = epics
            self.at = at
        }
    }

    /// A child of an epic: when it started (absent while nothing started it) and closed;
    /// `waitsForPerson` when it is labelled for the person, so not forecast. Its `item` has no title (#7026).
    struct WorkTimelineChild: Codable, Sendable, Hashable {
        public var item: ForgeItem
        public var stateReason: String?
        public var createdAt: Date
        public var startedAt: Date?
        public var closedAt: Date?
        public var waitsForPerson: Bool?

        public init(item: ForgeItem, stateReason: String? = nil, createdAt: Date, startedAt: Date? = nil,
                    closedAt: Date? = nil, waitsForPerson: Bool? = nil) {
            self.item = item
            self.stateReason = stateReason
            self.createdAt = createdAt
            self.startedAt = startedAt
            self.closedAt = closedAt
            self.waitsForPerson = waitsForPerson
        }
    }

    /// An epic: its children, its lines (the first first) and, while one is open, its forecast.
    struct WorkTimelineEpic: Codable, Sendable, Hashable {
        public var item: ForgeItem
        public var stateReason: String?
        public var createdAt: Date
        public var closedAt: Date?
        public var children: [WorkTimelineChild]
        public var segments: [WorkTimelineSegment]
        public var forecast: WorkTimelineForecast?

        public init(item: ForgeItem, stateReason: String? = nil, createdAt: Date, closedAt: Date? = nil,
                    children: [WorkTimelineChild] = [], segments: [WorkTimelineSegment] = [],
                    forecast: WorkTimelineForecast? = nil) {
            self.item = item
            self.stateReason = stateReason
            self.createdAt = createdAt
            self.closedAt = closedAt
            self.children = children
            self.segments = segments
            self.forecast = forecast
        }
    }

    /// An open epic's close: `mid` the P50, `low` to `high` the band that holds it 8 times in 10;
    /// `waits` when children wait for the person, so the line does not join.
    struct WorkTimelineForecast: Codable, Sendable, Hashable {
        public var low: Date
        public var mid: Date
        public var high: Date
        public var waits: Bool?

        public init(low: Date, mid: Date, high: Date, waits: Bool? = nil) {
            self.low = low
            self.mid = mid
            self.high = high
            self.waits = waits
        }
    }

    struct WorkTimelineRelease: Codable, Sendable, Hashable {
        public var tag: String
        public var at: Date
        public var repo: String
        public var url: String?

        public init(tag: String, at: Date, repo: String, url: String? = nil) {
            self.tag = tag
            self.at = at
            self.repo = repo
            self.url = url
        }
    }

    /// A line of an epic: from its first child's start to its last child's close.
    struct WorkTimelineSegment: Codable, Sendable, Hashable {
        public var startedAt: Date?
        public var closedAt: Date?

        public init(startedAt: Date? = nil, closedAt: Date? = nil) {
            self.startedAt = startedAt
            self.closedAt = closedAt
        }
    }
}

public extension DaemonAPI.Method {
    /// `WorkTimelineRequest` → `WorkTimeline` (#4172).
    static let workTimeline = "work/timeline"
}

// MARK: - The layout (#4173, #5506)

/// Work ▸ Timeline (#4173): each epic one block in its own row on a linear time axis (#5506, #7058). The
/// block is solid from when its first child started to when the work stopped (#6043). An open epic then
/// has a ghost (the lighter tint with a dashed edge) to its predicted finish; one that has not started has
/// only that ghost, from Now. No individual issue and no epic on hold is drawn (Alex, 2026-11-24). This is the part
/// both clients share (the web page has a TypeScript copy, `Web/src/model/workTimeline.ts`): the
/// range, the blocks, their rows, the marks and the words. The Mac draws it with a `Canvas`.
public enum WorkTimeline {
    /// The toolbar's range. 1 Day and 2 Days keep Now in the centre; Week puts it at three quarters,
    /// as the forecast reaches only about 1.5 days ahead (Alex, 2026-11-09, #4173).
    public enum Range: String, CaseIterable, Identifiable, Sendable, Hashable {
        case day, twoDays, week

        public var id: Self { self }

        public var title: String {
            switch self {
            case .day: "1 Day"
            case .twoDays: "2 Days"
            case .week: "Week"
            }
        }

        public var span: TimeInterval {
            switch self {
            case .day: 86_400
            case .twoDays: 2 * 86_400
            case .week: 7 * 86_400
            }
        }

        /// The range in words, after "in": "6 epics in these 2 days".
        public var these: String {
            switch self {
            case .day: "these 24 hours"
            case .twoDays: "these 2 days"
            case .week: "these 7 days"
            }
        }

        /// Where Now is, from the left edge, as a share of the width.
        public var nowAt: Double { self == .week ? 0.75 : 0.5 }

        /// The window seen when the page opens or Now is clicked.
        public func window(now: Date) -> DateInterval {
            let from = now.addingTimeInterval(-span * nowAt)
            return DateInterval(start: from, duration: span)
        }

        /// A pinch steps the range: apart is a shorter one, together a longer one.
        public func zoomed(in zoomIn: Bool) -> Range {
            let all = Self.allCases
            let i = all.firstIndex(of: self)! + (zoomIn ? -1 : 1)
            return all[min(max(i, 0), all.count - 1)]
        }
    }

    /// A time axis: `interval` across `width` points.
    public struct Axis: Sendable, Hashable {
        public var interval: DateInterval
        public var width: Double

        public init(interval: DateInterval, width: Double) {
            self.interval = interval
            self.width = width
        }

        public func x(_ date: Date) -> Double {
            interval.duration <= 0 ? 0 : date.timeIntervalSince(interval.start) / interval.duration * width
        }

        public func date(_ x: Double) -> Date {
            interval.start.addingTimeInterval(width <= 0 ? 0 : x / width * interval.duration)
        }

        /// The hour ticks for a range seen across the width: every 3 hours at 1 Day, 6 at 2 Days,
        /// 24 at Week, on the hour.
        public func ticks(seen span: TimeInterval, calendar: Calendar = .current) -> [Date] {
            let hours = span <= 86_400 * 1.5 ? 3 : span <= 86_400 * 3 ? 6 : 24
            // Each hour on the clock, so a tick stays on the hour across a change of summer time.
            var hour = calendar.dateInterval(of: .hour, for: interval.start)?.start ?? interval.start
            var out: [Date] = []
            while hour <= interval.end {
                if hour >= interval.start, calendar.component(.hour, from: hour) % hours == 0 { out.append(hour) }
                hour = calendar.date(byAdding: .hour, value: 1, to: hour) ?? interval.end.addingTimeInterval(1)
            }
            return out
        }
    }

    /// How an open epic's block ends (#5506); a closed epic is not drawn (#7334).
    public enum End: Sendable, Hashable {
        /// Forecast: a lighter tint with a dashed edge after Now.
        case forecast
        /// Children wait for the person: a pill after it, 👤 and the number.
        case waits(Int)
        /// Open, with nothing to forecast: it ends where its work stopped.
        case open
        /// On hold (#7335): dimmed, with "On hold" after it, and no forecast.
        case held
    }

    /// One line: an epic's block (#7058).
    public struct Line: Sendable, Hashable, Identifiable {
        public var epic: DaemonAPI.LineageNode
        public var title: String
        public var number: String
        public var feature: String?
        /// The epic's children closed, and all of them.
        public var done: Int
        public var total: Int
        /// The solid span (#6043): from when its first child started to when the work stopped (its last
        /// child's close, or Now while a session is in a turn on it); nil while no child has started.
        public var work: DateInterval?
        /// An open epic's dashed ghost (#7058): from when its work stopped (Now, while no child has
        /// started) to its predicted finish; nil with no forecast.
        public var ghost: DateInterval?
        /// Where the block starts and ends: its solid span and its ghost.
        public var from: Date
        public var end: Date
        public var how: End
        public var band: DateInterval?
        /// The epic and its open children that a session is in a turn on now (#4265): the line
        /// pulses and a ring turns at Now while it is above 0.
        public var working: Int
        /// The epic's priority (`ForgeItem.priority`: high, medium or low; nil for none): it gives its band.
        public var priority: String?
        /// The row, 0 at the top (#5506).
        public var row: Int = 0

        /// Its band (#6089): High 0, Medium 1, none 2, Low 3; an epic on hold's is `heldBand` (#7335).
        public var priorityBand: Int { how == .held ? WorkTimeline.heldBand : WorkTimeline.priorityBand(priority) }

        /// The width in points that it is drawn past its end: an epic on hold with no work yet's mark (#7335), else 0.
        public var markWidth: Double { how == .held && work == nil ? WorkTimeline.heldMarkWidth : 0 }

        /// Its chip's words, after its title (#6089): *High*, *Medium* or *Low*; nil for none.
        public var chip: String? { WorkPlan.priorityWords(priority) }

        public var planningBand: PlanningBand?
        public var id: String { planningBand.map { "\($0.id)|\(epic.ref)" } ?? epic.ref }

        /// When the work stopped, on an open block where that was before Now (a minute's slack): the hover card says so.
        public func stopped(now: Date) -> Date? {
            guard let stopped = work?.end, stopped < now.addingTimeInterval(-60) else { return nil }
            return stopped
        }

        /// The hover card's figures, `#n · 6 of 8`. A block shows its title only (Alex, 2026-11-14).
        public var figures: String { "\(number) · \(done) of \(total)" }
    }

    /// The lines of a timeline, past and forecast: one per open epic (#7058). Not drawn: a closed epic, also one
    /// closed as not planned (#7334: the read keeps them for the forecast only), an epic with no children, one on
    /// hold unless `held` (the On hold toggle, #7335), and one that has not started and has no forecast. `forecast` off draws the past only. `working` is the refs a session is in a turn on now
    /// (`workingNow`): only an open epic works. An open epic on hold has its solid span and no forecast; with no
    /// work yet, it is a mark at Now.
    public static func lines(_ timeline: DaemonAPI.WorkTimeline, now: Date, forecast: Bool = true,
                             working: Set<String> = [], held: Bool = false) -> [Line] {
        timeline.epics.compactMap { epic -> Line? in
            let children = epic.children
            if epic.closedAt != nil { return nil }
            let onHold = epic.item.onHold == true
            if onHold ? !held : children.isEmpty { return nil }
            let working = children.filter { $0.closedAt == nil && working.contains($0.item.node.ref) }.count
                    + (working.contains(epic.item.node.ref) ? 1 : 0)
            // The work stopped at its last child's close (or the last start after it); while a session is
            // in a turn on it, it did not stop (#6043).
            let starts = children.compactMap(\.startedAt)
            let work = starts.min().map { first -> DateInterval in
                let start = min(first, now)
                let last = working > 0 ? now : (starts + children.compactMap(\.closedAt)).max() ?? start
                return DateInterval(start: start, end: max(min(last, now), start))
            }
            let predicted = forecast && !onHold ? epic.forecast : nil
            let ghost = predicted.map { DateInterval(start: work?.end ?? now, end: max($0.mid, now)) }
            let mark: Date? = onHold ? now : nil
            guard let from = work?.start ?? ghost?.start ?? mark, let end = ghost?.end ?? work?.end ?? mark else { return nil }
            var how = End.open
            var band: DateInterval?
            let waiting = children.filter { $0.closedAt == nil && $0.waitsForPerson == true }.count
            if onHold {
                how = .held
            } else if waiting > 0 {
                how = .waits(waiting)
            } else if let predicted {
                how = .forecast
                band = DateInterval(start: min(predicted.low, predicted.high), end: max(predicted.low, predicted.high))
            }
            return Line(epic: epic.item.node, title: epic.item.title, number: WorkList.shortRef(epic.item.node.ref),
                        feature: epic.item.feature, done: children.filter { $0.closedAt != nil }.count,
                        total: children.count, work: work, ghost: ghost, from: from, end: end,
                        how: how, band: band, working: working, priority: epic.item.priority)
        }
    }

    /// Where a block's drawing ends: its end or its band's, whichever is later.
    public static func reach(_ line: Line) -> Date { max(line.end, line.band?.end ?? line.end) }

    /// Only the lines that overlap the window (Alex, 2026-11-08). A line that waits for the person
    /// has no end, so it is drawn while it is open.
    public static func overlapping(_ lines: [Line], _ window: DateInterval) -> [Line] {
        lines.filter { line in
            let end: Date
            if case .waits = line.how { end = .distantFuture } else { end = reach(line) }
            return line.from <= window.end && end >= window.start
        }
    }

    /// The widest range: the rows are packed over its span, so they are the same in every range (#5506).
    static let widest = Range.week

    /// The gap after a block in its row, in time: 2 % of the widest range (#5506).
    public static let packGap: TimeInterval = widest.span / 50

    /// What a read covers and the rows are packed over: the widest range's window around `anchor`,
    /// and its width on each side to scroll through. It holds every narrower range's window around
    /// the same anchor, so a change of range packs the same epics the same way (#5506).
    public static func packSpan(_ anchor: Date) -> DateInterval {
        let window = widest.window(now: anchor)
        return DateInterval(start: window.start.addingTimeInterval(-widest.span), end: window.end.addingTimeInterval(widest.span))
    }

    /// A priority's band (#6089), the top first: High 0, Medium 1, none 2, Low 3.
    public static func priorityBand(_ priority: String?) -> Int {
        switch priority?.lowercased() {
        case "high": return 0
        case "medium": return 1
        case "low": return 3
        default: return 2
        }
    }

    /// The band of the epics on hold (#7335): below the four priorities.
    public static let heldBand = 4

    /// The On hold toggle's help (#7335), as the web page's.
    public static let heldToggleHelp = "Show the epics on hold too"

    /// How wide the mark of an epic on hold with no work yet is, in points (#7335): a short dimmed mark at Now.
    public static let heldMarkWidth: Double = 10

    /// The rows of one group (#8027): each block goes in the first row that is free at its start, sorted by it,
    /// then by id (#5506). It packs in time, not in points: a row is busy until the block's reach and `gap` after
    /// it, so the rows do not change with the range. A block that waits for the person has no end: it holds its row
    /// while it is open. An epic on hold packs as any other; it is drawn in grey. A label outside a block takes no room.
    public static func layout(_ lines: [Line], gap: TimeInterval = packGap) -> [Line] {
        var busy: [Date] = []
        return lines.sorted { ($0.from, $0.id) < ($1.from, $1.id) }.map { line in
            var placed = line
            var row = 0
            while row < busy.count, busy[row] > line.from { row += 1 }
            let until: Date
            if case .waits = line.how { until = .distantFuture } else { until = reach(line).addingTimeInterval(gap) }
            if row == busy.count { busy.append(until) } else { busy[row] = until }
            placed.row = row
            return placed
        }
    }

    public struct PlanningBand: Sendable, Hashable, Identifiable {
        public let id: String
        public let title: String
    }

    /// Work ▸ Timeline's Goal / Lane switch (#8020): the bands of one set at a time.
    public enum Grouping: String, CaseIterable, Identifiable, Sendable {
        case goal, lane
        public var id: String { rawValue }
        public var title: String { self == .goal ? "Goal" : "Lane" }
    }

    /// The group of the epics that serve no goal, or are in no lane (#8027): the last one.
    public static func ungrouped(_ grouping: Grouping) -> PlanningBand {
        PlanningBand(id: "", title: grouping == .goal ? "No goal" : "No lane")
    }

    /// Index current goal and lane membership by epic. A direct link or a link to a child qualifies.
    /// `grouping` keeps only that set's bands (#8020); nil keeps both.
    public static func planningBands(
        _ timeline: DaemonAPI.WorkTimeline, goals: [DaemonAPI.WorkGoalSummary], lanes: [DaemonAPI.WorkLaneColumn],
        grouping: Grouping? = nil
    ) -> [String: [PlanningBand]] {
        let goals = grouping == .lane ? [] : goals
        let lanes = grouping == .goal ? [] : lanes
        var byIssue: [String: [Int]] = [:]
        var bands: [PlanningBand] = []
        func add(_ id: String, _ title: String, _ refs: [String]) {
            let index = bands.count
            bands.append(PlanningBand(id: id, title: title))
            for ref in refs { byIssue[ref, default: []].append(index) }
        }
        for goal in goals { add(goal.ref, "Goal: \(goal.title)", goal.issueRefs ?? []) }
        for lane in lanes { add(lane.ref, "Lane: \(lane.title)", lane.issues.map(\.ref)) }

        var result: [String: [PlanningBand]] = [:]
        for epic in timeline.epics {
            let ref = epic.item.node.ref
            let refs = [ref] + epic.children.map(\.item.node.ref)
            let indices = Set(refs.flatMap { byIssue[$0] ?? [] })
            if !indices.isEmpty { result[ref] = indices.sorted().map { bands[$0] } }
        }
        return result
    }

    public struct PlanningGroup<Item>: Identifiable {
        public let band: PlanningBand
        public let items: [Item]

        public var id: String { band.id }
    }

    /// The Timeline's only grouping (#8020, #8027): a group per goal or lane, by title, then the epics in none. A
    /// block appears in every document it serves. A group with no epic is left out.
    public static func planningGroups<Item>(
        _ items: [Item], line: KeyPath<Item, Line>, membership: [String: [PlanningBand]], grouping: Grouping
    ) -> [PlanningGroup<Item>] {
        var groups: [PlanningBand: [Item]] = [:]
        var other: [Item] = []
        for item in items {
            guard let bands = membership[item[keyPath: line].epic.ref] else {
                other.append(item)
                continue
            }
            for band in bands { groups[band, default: []].append(item) }
        }
        return groups.sorted { ($0.key.title, $0.key.id) < ($1.key.title, $1.key.id) }
            .map { PlanningGroup(band: $0.key, items: $0.value) }
            + (other.isEmpty ? [] : [PlanningGroup(band: ungrouped(grouping), items: other)])
    }

    public static func planningLayout(
        _ lines: [Line], membership: [String: [PlanningBand]], grouping: Grouping
    ) -> (lines: [Line], bands: [Band]) {
        var packed: [Line] = []
        var labels: [Band] = []
        var first = 0
        for group in planningGroups(lines, line: \.self, membership: membership, grouping: grouping) {
            let rows = layout(group.items)
            let count = rowCount(rows)
            labels.append(Band(words: group.band.title, row: first, rows: count, document: group.band))
            packed += rows.map { line in
                var line = line
                line.planningBand = group.band
                line.row += first
                return line
            }
            first += count
        }
        return (packed, labels)
    }

    /// A group in use (#8027): its name, its first row and how many rows it has.
    public struct Band: Sendable, Hashable {
        public var words: String
        public var row: Int
        public var rows: Int
        public var document: PlanningBand
        public var id: String { document.id }
    }

    /// Where the rule above a band's first row goes: in the gap between the rows.
    public static func bandRuleY(_ row: Int) -> Double { rowTop(row) - rowGap / 2 }

    /// The rows in use.
    public static func rowCount(_ lines: [Line]) -> Int { (lines.map(\.row).max() ?? -1) + 1 }

    /// A block's geometry, in points (#5506): 28 high, 8 between rows, the first row 12 from the top.
    public static let blockHeight: Double = 28
    public static let rowGap: Double = 8
    public static let plotTop: Double = 12
    /// A row's top.
    public static func rowTop(_ row: Int) -> Double { plotTop + Double(row) * (blockHeight + rowGap) }
    /// Where the title goes: in the middle of the block.
    public static func titleY(_ row: Int) -> Double { rowTop(row) + blockHeight / 2 }
    /// The title's inset from the block's leading edge.
    public static let titleInset: Double = 6

    /// The next block's start in the same row, after `line`'s: a label outside `line` stops before it.
    public static func nextInRow(_ lines: [Line], after line: Line) -> Date? {
        lines.filter { $0.row == line.row && $0.from > line.from }.map(\.from).min()
    }

    /// `text` whole when it fits `room`, else cut short with "…", else nil.
    public static func cut(_ text: String, room: Double, measure: (String) -> Double) -> String? {
        if measure(text) <= room { return text }
        let chars = Array(text)
        var best: String?
        var low = 1, high = chars.count - 1
        while low <= high {
            let mid = (low + high) / 2
            let c = String(chars[..<mid]).trimmingCharacters(in: .whitespaces)
            if !c.isEmpty, measure("\(c)…") <= room {
                best = c + "…"
                low = mid + 1
            } else {
                high = mid - 1
            }
        }
        return best
    }

    /// A block's words (#5506). `inside`: its title in it, from `insideX` (held at the visible left
    /// edge, with ←, when the block starts before it). `outside`: what goes after the block, from
    /// `outsideX`: the title when the block is too narrow for it, and "On hold"; cut
    /// with "…" before the next block in the row.
    public struct BlockWords: Sendable, Hashable {
        public var inside: String?
        public var insideX: Double
        public var arrow: Bool
        public var outside: String?
        public var outsideX: Double
        /// The priority chip (#6089): after the title in the block when both fit, else after the
        /// words outside it, where there is room before the next block; nil when there is none.
        public var chip: String?
        public var chipX: Double = 0
        public var chipInside = false
    }

    /// A chip's padding on each side of its words, and the gap before it (#6089).
    public static let chipPadding: Double = 5
    public static let chipGap: Double = 6
    /// A chip's width, in points.
    public static func chipWidth(_ words: String, measure: (String) -> Double) -> Double { measure(words) + 2 * chipPadding }

    /// `trailing` is the width of what is drawn after the block first (the wait pill).
    public static func blockWords(_ line: Line, axis: Axis, measure: (String) -> Double, next: Date? = nil,
                                  left: Double = -.infinity, trailing: Double = 0) -> BlockWords {
        let sx = axis.x(line.from), ex = max(axis.x(line.end), sx) + line.markWidth
        let fits = measure(line.title) + 2 * titleInset <= ex - sx
        let arrow = fits && sx < left
        let insideX = (arrow ? left : sx) + titleInset
        let inside = fits ? cut(arrow ? "← \(line.title)" : line.title, room: ex - insideX - titleInset, measure: measure) : nil
        let outsideX = axis.x(reach(line)) + line.markWidth + 6 + (trailing > 0 ? trailing + 6 : 0)
        let after = line.how == .held ? WorkPlan.onHoldWords : ""
        let words = [fits ? "" : line.title, after].filter { !$0.isEmpty }.joined(separator: "  ")
        let room = (next.map { axis.x($0) - 6 } ?? .infinity) - outsideX
        var out = BlockWords(inside: inside, insideX: insideX, arrow: arrow,
                             outside: words.isEmpty ? nil : cut(words, room: room, measure: measure), outsideX: outsideX)
        guard let chip = line.chip else { return out }
        let width = chipWidth(chip, measure: measure)
        // In the block, after the whole title.
        if let inside, !inside.hasSuffix("…") {
            let x = insideX + measure(inside) + chipGap
            if x + width <= ex - titleInset {
                out.chip = chip
                out.chipX = x
                out.chipInside = true
                return out
            }
        }
        // After the block's words, with the words cut to leave it room.
        let wordsRoom = room - width - (words.isEmpty ? 0 : chipGap)
        guard wordsRoom >= 0 else { return out }
        if !words.isEmpty {
            guard let shown = cut(words, room: wordsRoom, measure: measure) else { return out }
            out.outside = shown
            out.chipX = outsideX + measure(shown) + chipGap
        } else {
            out.chipX = outsideX
        }
        out.chip = chip
        return out
    }

    // MARK: - Colours

    /// A feature's colour, as an index into the client's palette of system colours, the same
    /// every time for the same name. No feature takes the last one (grey).
    public static func colour(_ feature: String?, of count: Int) -> Int {
        guard let feature, !feature.isEmpty, count > 1 else { return max(count - 1, 0) }
        var hash: UInt32 = 2_166_136_261
        for byte in feature.lowercased().utf8 { hash = (hash ^ UInt32(byte)) &* 16_777_619 }
        return Int(hash % UInt32(count - 1))
    }

    /// The WCAG contrast of two sRGB colours, each 0–1.
    public static func contrast(_ a: [Double], _ b: [Double]) -> Double {
        func lum(_ c: [Double]) -> Double {
            let l = c.map { $0 <= 0.04045 ? $0 / 12.92 : pow(($0 + 0.055) / 1.055, 2.4) }
            return 0.2126 * l[0] + 0.7152 * l[1] + 0.0722 * l[2]
        }
        let x = lum(a), y = lum(b)
        return (max(x, y) + 0.05) / (min(x, y) + 0.05)
    }

    /// A feature's colour darkened, a step towards black at a time, until white text on it has 4.5:1
    /// (#5506): orange becomes a burnt orange, teal a deep teal; a colour that has it already stays.
    public static func forWhiteText(_ rgb: [Double]) -> [Double] {
        var c = rgb
        var k = 0
        while k < 40, contrast(c, [1, 1, 1]) < 4.5 {
            c = c.map { $0 * 0.97 }
            k += 1
        }
        return c
    }

    // MARK: - Hit testing

    /// The block the pointer is on (with its band, a few points round it).
    public static func hit(_ point: (x: Double, y: Double), lines: [Line], axis: Axis) -> Line? {
        lines.first { line in
            let top = rowTop(line.row)
            return point.y >= top && point.y <= top + blockHeight
                && point.x >= axis.x(line.from) - 2 && point.x <= axis.x(reach(line)) + line.markWidth + 2
        }
    }

    // MARK: - Words

    static func time(_ date: Date, now: Date, calendar: Calendar) -> String {
        let style = Date.FormatStyle(timeZone: calendar.timeZone).hour().minute()
        if calendar.isDate(date, inSameDayAs: now) { return date.formatted(style) }
        return date.formatted(Date.FormatStyle(timeZone: calendar.timeZone).weekday(.abbreviated).hour().minute())
    }

    /// "3 wait for you": the hover card and VoiceOver, where a block waits for the person; its pill
    /// says 👤 and the number only (Alex, 2026-11-14).
    public static func waitWords(_ count: Int) -> String { "\(count) wait\(count == 1 ? "s" : "") for you" }

    /// "Past forecasts were off by ×2.2".
    public static func errorWords(_ backtest: DaemonAPI.WorkTimelineBacktest) -> String {
        "Past forecasts were off by ×\(backtest.error.formatted(.number.precision(.fractionLength(1))))"
    }

    /// The hover card is a mini row (Work look, milestones.md note 33): a glyph, the title, and this second
    /// line: "#4250 · 11 of 16 · closes about 5:00 PM · 3:00 PM–9:00 PM, 8 in 10".
    public static func lineLine(_ line: Line, now: Date, calendar: Calendar = .current) -> String {
        var out = [line.figures]
        if let stopped = line.stopped(now: now) { out.append(stoppedWords(stopped, now: now)) }
        switch line.how {
        case .forecast:
            out.append("closes about \(time(line.end, now: now, calendar: calendar))")
            if let band = line.band {
                out.append("\(time(band.start, now: now, calendar: calendar))–\(time(band.end, now: now, calendar: calendar)), 8 in 10")
            }
        case .waits(let n): out.append(waitWords(n))
        case .open: out.append("open")
        case .held: out.append(WorkPlan.onHoldWords)
        }
        return out.joined(separator: " · ")
    }

    /// "stopped 3 h ago": an open block whose work stopped before Now (#6043).
    public static func stoppedWords(_ stopped: Date, now: Date) -> String { "stopped \(agoWords(stopped, now: now))" }

    /// "2 h ago", or "just now".
    static func agoWords(_ date: Date, now: Date) -> String {
        let age = WorkLook.ageWords(now.timeIntervalSince(date))
        return age == "now" ? "just now" : "\(age) ago"
    }

    /// The title line above the plot (note 32): "Agents · 6 epics in these 2 days".
    public static func titleWords(project: String, epics: Int, range: Range) -> String {
        let count = "\(epics) epic\(epics == 1 ? "" : "s") in \(range.these)"
        return project.isEmpty ? count : "\(project) · \(count)"
    }

    /// The epics in `window`.
    public static func epicCount(_ lines: [Line], in window: DateInterval) -> Int {
        overlapping(lines, window).count
    }

    /// What the plot shows (#5925): grey blocks that shimmer (S10) while no read has drawn yet, or while
    /// any read of the window runs and no epic is in it; the empty card (S11) only when every read
    /// ended and the window has none; else the epics. A device's copy with no epic is not "no epic"
    /// while the machines are read.
    public enum Shows: Sendable, Equatable { case loading, empty, epics }

    public static func shows(drawn: Bool, reading: Bool, epics: Int) -> Shows {
        // Not drawn yet (no read, or its goals or lanes still to come, #8162): the grey rows, never a layout that
        // then jumps.
        guard drawn else { return .loading }
        if epics > 0 { return .epics }
        return reading ? .loading : .empty
    }

    /// The empty card (S11): "No open epic in these 2 days" (#7334: a closed epic is not drawn, so it names none).
    public static func noEpicsWords(_ range: Range) -> String { "No open epic in \(range.these)" }

    /// What VoiceOver reads, a row per line in time order (section 5): "Azure DevOps, 3 of 7 done,
    /// closes about 6:00 PM".
    public static func spoken(_ lines: [Line], now: Date, calendar: Calendar = .current) -> [(line: Line, words: String)] {
        // In priority order, then in time (#6089): High first.
        lines.sorted { ($0.priorityBand, $0.from, $0.id) < ($1.priorityBand, $1.from, $1.id) }.map { line in
            let end = switch line.how {
            case .forecast: "closes about \(time(line.end, now: now, calendar: calendar))"
            case .waits(let n): waitWords(n)
            case .open: "open"
            case .held: WorkPlan.onHoldWords
            }
            let chip = line.chip.map { ", priority \($0.lowercased())" } ?? ""
            let stopped = line.stopped(now: now).map { ", \(stoppedWords($0, now: now))" } ?? ""
            return (line, "\(line.title)\(chip), \(line.done) of \(line.total) done, \(end)\(stopped)")
        }
    }

    /// A row of the list of epics (note 36 of `specs/4328-work-look/milestones.md`): the Timeline on a phone in
    /// portrait (#6044), as on the web page under 700 px. `line2`: "closes about 5:00 PM · 3:00 PM–9:00 PM".
    public struct EpicRow: Sendable, Hashable, Identifiable {
        public var line: Line
        public var line2: String
        public var id: String { line.id }
    }

    /// The list of epics in the window, as the web page's `epicRows`: in priority order (High first), then in the order they close: the forecast first (the soonest first), then those that wait for
    /// the person, then those still open.
    public static func epicRows(_ lines: [Line], window: DateInterval, now: Date, calendar: Calendar = .current) -> [EpicRow] {
        func rank(_ line: Line) -> Int {
            switch line.how {
            case .forecast: 0
            case .waits: 1
            case .open, .held: 2
            }
        }
        func line2(_ line: Line) -> String {
            switch line.how {
            case .forecast:
                let about = "closes about \(time(line.end, now: now, calendar: calendar))"
                guard let band = line.band else { return about }
                return "\(about) · \(time(band.start, now: now, calendar: calendar))–\(time(band.end, now: now, calendar: calendar))"
            case .waits(let n): return waitWords(n)
            case .open: return "open"
            case .held: return WorkPlan.onHoldWords
            }
        }
        return overlapping(lines, window).sorted { a, b in
            if a.priorityBand != b.priorityBand { return a.priorityBand < b.priorityBand }
            if rank(a) != rank(b) { return rank(a) < rank(b) }
            if a.end != b.end { return a.end < b.end }
            return a.title < b.title
        }
        .map { line in
            EpicRow(line: line, line2: line.stopped(now: now).map { "\(line2(line)) · \(stoppedWords($0, now: now))" } ?? line2(line))
        }
    }

    /// "Now · 2:40 PM": the list of epics' first line.
    public static func nowWords(_ now: Date, calendar: Calendar = .current) -> String {
        "Now · \(time(now, now: now, calendar: calendar))"
    }

    /// How long a machine may take to its first answer before the machines it covers are asked too: a read of one repo
    /// is about 4 s.
    public static let lateAfter = Duration.seconds(8)

    /// Which machines a read of the Timeline asks (#7029): each repo of one machine (`WorkList.oneEach`), then the next
    /// with that repo when the first fails, did not read it all, or is late, so a slow machine does not hold the plot
    /// (#5449). One whose scopes are not known is always asked. `Readers` on the web page.
    public struct Readers: Sendable {
        private let machines: [MachineRef]
        /// What each machine reads, as it said last.
        public private(set) var scopes: [MachineRef: [String]]
        private var asked: Set<MachineRef> = []
        private var heard: Set<MachineRef> = []

        public init(_ machines: [MachineRef], scopes: [MachineRef: [String]]) {
            self.machines = machines
            self.scopes = scopes.filter { machines.contains($0.key) && !$0.value.isEmpty }
        }

        /// The machines to ask now, each once a read.
        public mutating func next() -> [MachineRef] {
            let ask = WorkList.oneEach(machines, scopes: scopes).ask.filter { !asked.contains($0) }
            asked.formUnion(ask)
            return ask
        }

        /// A machine gave its first answer: it is not late.
        public mutating func first(_ machine: MachineRef) { heard.insert(machine) }

        /// A machine gave its last answer, with what it read; nil when it failed.
        public mutating func done(_ machine: MachineRef, scopes read: [String]?) {
            heard.insert(machine)
            scopes[machine] = read?.isEmpty == true ? nil : read
        }

        /// `lateAfter` is over: a machine not heard from covers no other.
        public mutating func late() {
            for machine in asked.subtracting(heard) { scopes[machine] = nil }
        }
    }

    /// Several machines' timelines of one project as one: each epic and release once.
    public static func merge(_ timelines: [DaemonAPI.WorkTimeline]) -> DaemonAPI.WorkTimeline {
        var out = DaemonAPI.WorkTimeline()
        var epics = Set<String>(), releases = Set<String>()
        for t in timelines {
            out.epics += t.epics.filter { epics.insert($0.item.node.ref).inserted }
            out.releases += t.releases.filter { releases.insert("\($0.repo)@\($0.tag)").inserted }
            out.timeZone = out.timeZone ?? t.timeZone
            out.backtest = out.backtest ?? t.backtest
            if let e = t.errors, !e.isEmpty { out.errors = (out.errors ?? []) + e.filter { !(out.errors ?? []).contains($0) } }
        }
        out.releases.sort { $0.at < $1.at }
        // Each machine's schedule of its repos, as one (#7526).
        out.schedule = DaemonAPI.WorkTimelineSchedule.merged(timelines.compactMap(\.schedule))
        return out
    }

    /// A first answer has no forecast (#7027): each open epic keeps the one on screen until its own comes.
    public static func keepForecasts(_ timeline: DaemonAPI.WorkTimeline, shown: DaemonAPI.WorkTimeline?) -> DaemonAPI.WorkTimeline {
        var kept: [String: DaemonAPI.WorkTimelineForecast] = [:]
        for e in shown?.epics ?? [] { kept[e.item.node.ref] = e.forecast }
        var out = timeline
        for e in out.epics.indices where out.epics[e].closedAt == nil && out.epics[e].forecast == nil {
            out.epics[e].forecast = kept[out.epics[e].item.node.ref]
        }
        // A first answer has no schedule either (#7526): the one on screen stays until it comes.
        if out.schedule == nil { out.schedule = shown?.schedule }
        return out
    }

    /// The children's starts with every machine's sessions on them (#4276, `lineage/sessionsOn`),
    /// so a child a sleeping machine's session started still starts then: a child starts at the
    /// earliest of its own start, its close and its first session's link.
    public static func started(_ timeline: DaemonAPI.WorkTimeline, by sessions: [DaemonAPI.LineageSessionOn]) -> DaemonAPI.WorkTimeline {
        var first: [String: Date] = [:]
        for session in sessions {
            for node in session.on { first[node.ref] = min(first[node.ref] ?? session.at, session.at) }
        }
        guard !first.isEmpty else { return timeline }
        var out = timeline
        for e in out.epics.indices {
            for c in out.epics[e].children.indices {
                let child = out.epics[e].children[c]
                guard let at = first[child.item.node.ref] else { continue }
                out.epics[e].children[c].startedAt = min(child.startedAt ?? at, child.closedAt ?? at, at)
            }
        }
        return out
    }

    /// The epics and children a session is in a turn on now (#4265), by ref: every machine's
    /// sessions from the control plane's copy whose state is working, and this app's own sessions
    /// that are running with a `#<n>` label of one. A session that waits (on an event, on CI, on
    /// the person) is not in a turn, so it does not count. A session this app knows goes by its own
    /// state, which is newer than the control plane's copy.
    public static func workingNow(_ timeline: DaemonAPI.WorkTimeline, sessions: [DaemonAPI.LineageSessionOn],
                                  agents: [Agent]) -> Set<String> {
        // By the session's id: its ref's topic is its project's, which this app does not know (#4800).
        let known = Set(agents.map { $0.id.uuidString.uppercased() })
        var out = Set(sessions.filter {
            $0.state?.working == true && !known.contains(WireRef.sessionID(fromRef: $0.node.ref)?.uppercased() ?? $0.node.ref)
        }
            .flatMap { $0.on.map(\.ref) })
        let turning = agents.filter { $0.state == .running || $0.state == .starting }
        guard !turning.isEmpty else { return out }
        let labels = Set(turning.flatMap { $0.labels.map(\.value) })
        for epic in timeline.epics {
            for node in [epic.item.node] + epic.children.map(\.item.node) where labels.contains(WorkList.shortRef(node.ref)) {
                out.insert(node.ref)
            }
        }
        return out
    }

    /// The nodes a timeline asks `lineage/sessionsOn` for: its epics and their children, each once,
    /// at most 500.
    public static func sessionNodes(_ timeline: DaemonAPI.WorkTimeline) -> [DaemonAPI.LineageNode] {
        var seen = Set<String>()
        let all = timeline.epics.flatMap { [$0.item.node] + $0.children.map(\.item.node) }
        return Array(all.filter { seen.insert($0.ref).inserted }.prefix(500))
    }

    public static let showTheWeek = "Show the week"
    /// S12: no project to draw.
    public static let noProject = "No project to draw"
    /// The middle of the page when no machine's read worked and nothing was read before (#5969).
    public static let couldNotRead = "Could not read the timeline"
    public static let noProjectLine = "Timeline shows a project’s epics. Add a folder to a project to see them."
    public static let noMachine = "No machine draws the timeline yet. Update Agents on a machine to see it."

    // MARK: - The key and the table (#8764)

    /// The key in the filter bar: one hue needs no legend, so three words name the three marks.
    public static let keyClosed = "closed"
    public static let keyOpen = "open"
    public static let keyForecast = "forecast"
    /// Show as Table (⌥⌘T), and back.
    public static let showAsTable = "Show as Table"
    public static let showAsPlot = "Show as Timeline"

    /// A row of Show as Table (#8764): the plot's figures in words, one row per epic in its group.
    public struct TableRow: Sendable, Hashable, Identifiable {
        public var id: String
        public var line: Line
        /// "#812 Checkout v2".
        public var epic: String
        /// The goal or lane it is drawn in; "No goal" / "No lane" for none.
        public var group: String
        /// "7 of 12".
        public var closed: String
        /// When its first child started, or "Not started".
        public var started: String
        /// When the forecast says it closes, "On hold", or "No forecast".
        public var forecast: String
        /// "1 waits for you", or "".
        public var waits: String
    }

    /// Show as Table's rows (#8764): the epics in the window, in the list of epics' order, each with its group.
    public static func tableRows(_ lines: [Line], window: DateInterval, now: Date, grouping: Grouping,
                                 calendar: Calendar = .current) -> [TableRow] {
        epicRows(lines, window: window, now: now, calendar: calendar).map { row in
            let line = row.line
            let forecast: String = switch line.how {
            case .held: WorkPlan.onHoldWords
            case .forecast: time(line.end, now: now, calendar: calendar)
            default: "No forecast"
            }
            let waits: String = if case .waits(let n) = line.how { waitWords(n) } else { "" }
            return TableRow(id: line.id, line: line, epic: "\(line.number) \(line.title)",
                            group: line.planningBand?.title ?? ungrouped(grouping).title, closed: "\(line.done) of \(line.total)",
                            started: line.work.map { time($0.start, now: now, calendar: calendar) } ?? "Not started",
                            forecast: forecast, waits: waits)
        }
    }
}

extension DaemonAPI.WorkTimelineSchedule {
    /// Several machines' schedules of one project as one (#7526): each epic's row once, the first machine's; the most
    /// places, the oldest read, and incomplete when any was.
    public static func merged(_ schedules: [Self]) -> Self? {
        guard var out = schedules.first else { return nil }
        var seen = Set(out.rows.map(\.epic.ref))
        for s in schedules.dropFirst() {
            out.places = max(out.places, s.places)
            out.readAt = min(out.readAt, s.readAt)
            if s.incomplete == true { out.incomplete = true }
            out.rows += s.rows.filter { seen.insert($0.epic.ref).inserted }
        }
        if schedules.count > 1 {
            // The schedule's order (#7525's compareRows): started by start, planned by planned start, no date, on hold.
            func key(_ r: DaemonAPI.WorkTimelineScheduleRow) -> (Int, Date) {
                if r.reasonKind == .onHold { return (3, .distantPast) }
                if let s = r.startedAt { return (0, s) }
                if let p = r.plannedStart { return (1, p) }
                return (2, .distantPast)
            }
            out.rows = out.rows.enumerated().sorted { a, b in
                let ka = key(a.element), kb = key(b.element)
                return ka.0 != kb.0 ? ka.0 < kb.0 : ka.1 != kb.1 ? ka.1 < kb.1 : a.offset < b.offset
            }.map(\.element)
        }
        return out
    }
}
