import Foundation
import Observation

/// One Events page's events (#9462): its filter, the events paged in for it, the bus log's,
/// and the days it draws, worked out once per change. Each window keeps its own, so two
/// windows with different filters do not overwrite each other's list or drop each other's
/// live events. `AgentsModel` puts each live event into every feed it made.
@MainActor
@Observable
public final class EventsFeed {
    /// The newest events (042), newest first, as far back as has been paged in. A new or
    /// changed event from `events/changed` is put in by its position. Empty until a page
    /// has been asked for, and on a daemon too old to have events.
    public private(set) var recentEvents: [Event] = [] {
        didSet { revision &+= 1 }
    }
    /// Whether the daemon has older events than `recentEvents` reaches.
    public private(set) var moreEvents = false
    /// The bus log's events (#4732), every machine's, newest first, as far back as has been
    /// paged in, each with a position below zero; the Events page shows the ones this
    /// machine's log does not have.
    public private(set) var busEvents: [Event] = [] {
        didSet { revision &+= 1 }
    }
    /// Where the bus log's next page back starts; nil when there is none.
    public private(set) var busNext: String?
    /// When the bus log's newest page was last read (#5146): it is read every 30 s, so the
    /// Events page says how old other machines' events are.
    public private(set) var busReadAt: Date?
    /// What `recentEvents` is narrowed to. Set by whoever asks for a page, before it asks,
    /// so a page that comes back for a filter since left is dropped.
    public var filter: EventFilter
    /// Whether a page of events has arrived at all, so an empty list can say "nothing yet"
    /// rather than "loading".
    public private(set) var loaded = false

    /// The last `shown` worked out, and for what (#137).
    @ObservationIgnored private var revision = 0
    @ObservationIgnored private var memo: (revision: Int, filter: EventFilter, calendar: Calendar, shown: ShownEvents)?

    public init(filter: EventFilter = EventFilter()) {
        self.filter = filter
    }

    /// Whether there are older events to page in, from this machine's log or the bus's.
    public var moreAnywhere: Bool { moreEvents || busNext != nil }

    public func clear() {
        recentEvents = []
        moreEvents = false
        busEvents = []
        busNext = nil
        busReadAt = nil
        loaded = false
    }

    /// The event at a position, this machine's or the bus's.
    public func event(at position: EventPosition) -> Event? {
        recentEvents.first { $0.position == position } ?? busEvents.first { $0.position == position }
    }

    /// A page of events from `events/list`, asked for with `filter`. The first page replaces
    /// what was there; a page from further back (`appending`) goes on the end. A page for a
    /// filter other than the current one is too late, and dropped: false.
    @discardableResult
    func take(_ page: DaemonAPI.EventsPage, for asked: EventFilter, appending: Bool) -> Bool {
        guard asked == filter else { return false }
        if appending {
            let known = Set(recentEvents.map(\.position))
            recentEvents += page.events.filter { !known.contains($0.position) }
        } else {
            recentEvents = page.events
        }
        moreEvents = page.hasMore
        // Paging back stops at eventsPagedMost (#3650): what is further back is still the
        // daemon's, but this list does not take it.
        if recentEvents.count >= AgentsModel.eventsPagedMost {
            recentEvents.removeLast(recentEvents.count - AgentsModel.eventsPagedMost)
            moreEvents = false
        }
        loaded = true
        return true
    }

    /// A page of the bus log (#4732), asked for with `filter`. The first page replaces what
    /// was there; one from further back (`appending`) goes on the end. A page for a filter
    /// other than the current one is too late, and dropped.
    func takeBusLog(_ page: DaemonAPI.BusLogPage, for asked: EventFilter, appending: Bool) {
        guard asked == filter else { return }
        let kept = appending ? busEvents : []
        let known = Set(kept.compactMap(\.ref))
        var next = (kept.map(\.position).min() ?? 0) - 1
        var events = kept
        for bus in page.events where !known.contains(bus.id) {
            events.append(Event(bus: bus, position: next))
            next -= 1
        }
        if events.count > AgentsModel.eventsPagedMost { events.removeLast(events.count - AgentsModel.eventsPagedMost) }
        busEvents = events
        busNext = page.hasMore && events.count < AgentsModel.eventsPagedMost ? page.next : nil
        if !appending { busReadAt = Date() }
    }

    /// One event, new or changed, put in by its position so the list stays newest first.
    /// One that misses this feed's filter is left out of this feed only.
    func take(_ event: Event) {
        guard filter.matches(event) else { return }
        if let index = recentEvents.firstIndex(where: { $0.position == event.position }) {
            recentEvents[index] = event
        } else if let index = recentEvents.firstIndex(where: { $0.position < event.position }) {
            recentEvents.insert(event, at: index)
        } else if !moreEvents || recentEvents.isEmpty {
            recentEvents.append(event)
        }
        if recentEvents.count > AgentsModel.eventsKept {
            recentEvents.removeLast(recentEvents.count - AgentsModel.eventsKept)
            // What went is still the daemon's, and paging back brings it in.
            moreEvents = true
        }
    }

    /// `recentEvents` narrowed to `filter` and cut into days, as an Events page draws them.
    /// Worked out again only when the events, the filter or the calendar change, not on
    /// every redraw of the page (#137). Reads `recentEvents` either way, so a page asking is
    /// redrawn when they change.
    public func shown(_ filter: EventFilter, calendar: Calendar = .current) -> ShownEvents {
        let events = recentEvents
        let bus = busEvents
        if let memo, memo.revision == revision, memo.filter == filter, memo.calendar == calendar {
            return memo.shown
        }
        var shownEvents = events.filter(filter.matches)
        // The bus's events this machine's log does not have (#4732): another machine's. They
        // have no folder here, so a folder's page leaves them out.
        if filter.scope == nil, filter.folders == nil, !bus.isEmpty {
            let here = Set(events.compactMap(\.ref))
            let others = bus.filter { !($0.ref.map(here.contains) ?? false) && filter.matches($0) }
            if !others.isEmpty {
                // By when each happened, as the days cut them; stable, so this machine's keep their order.
                shownEvents = (shownEvents + others).enumerated()
                    .sorted { $0.element.at != $1.element.at ? $0.element.at > $1.element.at : $0.offset < $1.offset }
                    .map(\.element)
            }
        }
        let shown = ShownEvents(shownEvents, calendar: calendar)
        memo = (revision, filter, calendar, shown)
        return shown
    }
}
