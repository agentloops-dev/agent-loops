import Foundation

/// A project window's Back and Forward (#9314): one history along its pages, as the main
/// window's was (#5784) before each project had a window of its own (#8737). Each window has
/// its own, so Back in one never moves another. Work's place (a list, or an item's page) is the
/// window's too, so a link followed in one project's Work leaves another project's Work as it was.
public struct WindowHistory: Hashable, Sendable {
    /// Every page the window went to.
    public private(set) var pages = PageHistory()
    /// Work's places in this window: the current one is what its Work page shows.
    public private(set) var work = LineageHistory<WorkPlace>()
    /// What the window's list has picked now. Its pages are noted with Work's place.
    public private(set) var pick: SidebarItem?
    /// Docs' place in this window (#9471): its list, or a doc's page.
    public private(set) var docs = DocsPlace()
    /// The conversation Messages has open in this window (#9471); nil for its list.
    public private(set) var conversation: String?

    public init() {}

    /// What Work shows now: a list, or an item's page.
    public var workPlace: WorkPlace? { work.current }

    /// The window shows a pick: a row of its list, a notification's, a link's. A Work list's
    /// row shows that list, which is as it was left (its filter, selection and scroll).
    public mutating func show(_ pick: SidebarItem?) {
        guard pick != self.pick else { return }
        self.pick = pick
        if case .work(let kind)? = pick { work.go(WorkPlace(kind: kind)) }
        note()
    }

    /// Work opens a place: an item from a list or a link, or another list. An item opened from
    /// a list when Work has no place yet puts the list first, so Back finds it (#3257).
    /// `picking` is the pick that shows Work, when the window was on another page (a session,
    /// a machine): Back goes to that page, not to a list the person never saw.
    public mutating func showWork(_ place: WorkPlace, picking: SidebarItem? = nil) {
        if let picking { pick = picking }
        if place.fromList, work.current == nil {
            work.go(WorkPlace(kind: place.kind))
            note()
        }
        work.go(place)
        note()
    }

    /// Docs went to a place (#9471): its list, or a doc's page. Back goes from a doc to the list,
    /// as from an issue to Issues.
    public mutating func showDocs(_ place: DocsPlace) {
        guard place != docs else { return }
        docs = place
        note()
    }

    /// Messages opened a conversation, or went back to its list (nil) (#9471).
    public mutating func showConversation(_ id: String?) {
        guard id != conversation else { return }
        conversation = id
        note()
    }

    /// Work's places as its page changed them: Previous and Next put an item in the place of
    /// the one on show, so Back goes to the list and not through each item (#3257).
    public mutating func setWork(_ places: LineageHistory<WorkPlace>) {
        guard places != work else { return }
        work = places
        note()
    }

    public func canGoBack(isThere: (PagePlace) -> Bool) -> Bool { pages.canGoBack(isThere: isThere) }
    public func canGoForward(isThere: (PagePlace) -> Bool) -> Bool { pages.canGoForward(isThere: isThere) }

    /// The place Back goes to, for the words of its button; nil when there is none.
    public func before(isThere: (PagePlace) -> Bool) -> PagePlace? {
        pages.places.places.prefix(max(pages.places.at, 0)).last(where: isThere)
    }

    /// Back to the nearest earlier place that is still there: the pick it shows, with Work at
    /// its place. Nil when there is none.
    public mutating func back(isThere: (PagePlace) -> Bool) -> SidebarItem? {
        guard let place = pages.back(isThere: isThere) else { return nil }
        return reopen(place)
    }

    /// Forward to the nearest later place that is still there, as `back`.
    public mutating func forward(isThere: (PagePlace) -> Bool) -> SidebarItem? {
        guard let place = pages.forward(isThere: isThere) else { return nil }
        return reopen(place)
    }

    /// A place shown again as it was left. It is the history's current place already, so it
    /// does not go on again.
    private mutating func reopen(_ place: PagePlace) -> SidebarItem {
        pick = place.item
        if let place = place.work { work.go(place) }
        if let place = place.docs { docs = place }
        if place.item == .messages { conversation = place.conversation }
        return place.item
    }

    /// A Needs you card is picked to take a key and opens no page (#8951), so it is no place.
    private mutating func note() {
        guard let pick else { return }
        if case .card = pick { return }
        pages.note(PagePlace(item: pick, work: work.current, docs: docs, conversation: conversation))
    }

    /// The words of a place Back or Forward goes to: an item by its number (*#4536*), a Work
    /// list by its name (*Issues*); nil for any other page, which the window names itself.
    public static func workTitle(_ place: PagePlace) -> String? {
        guard let work = place.work else { return nil }
        return work.ref.map(WorkList.shortRef) ?? work.kind.title
    }
}
