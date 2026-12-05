import Foundation

/// The page a Work window shows (#5475, epic #5480): its kind and its ref. A window is opened, found
/// again and restored by it, so a page has one window at most. The kind is a word, not `WorkList.Kind`,
/// so the pages that come after issues, pull requests and releases are more words.
public struct WorkWindowKey: Codable, Hashable, Sendable {
    public var kind: String
    public var ref: String

    public init(kind: String, ref: String) {
        self.kind = kind
        self.ref = ref
    }

    /// An item's page, or its Files changed page, which is in the item's window. Nil for a list.
    public init?(_ place: WorkPlace) {
        guard let ref = place.ref, !ref.isEmpty, [.issue, .pr, .release].contains(place.kind) else { return nil }
        self.init(kind: place.kind.rawValue, ref: ref)
    }

    /// A page in a window of its own: an item's page, its Files changed page, or a list with no
    /// item (#7255, from the list's row in the sidebar). Nil for a list's page that is not a forge
    /// list's kind this build knows.
    public static func page(_ place: WorkPlace) -> Self? {
        if let key = Self(place) { return key }
        guard place.ref == nil || place.ref?.isEmpty == true, !place.files else { return nil }
        return list(place.kind)
    }

    /// A Work list's page with no item open (#7255): the root page of the list's row in the sidebar.
    public static func list(_ kind: WorkList.Kind) -> Self { Self(kind: kind.rawValue, ref: "") }

    /// Docs' list (#7255): the root page of Docs' row in the sidebar.
    public static let docs = Self(kind: docKind, ref: "")

    /// Messages' list (#7255): the root page of Messages' row in the sidebar.
    public static let messagesList = Self(kind: messages, ref: "")

    /// A page of Docs: its list or a doc.
    public var isDocs: Bool { kind == Self.docKind }

    /// A page of Messages: its list or a conversation.
    public var isMessages: Bool { kind == Self.messages }

    /// A doc's page (#5481), by its ref.
    public static func doc(_ ref: String) -> Self { Self(kind: docKind, ref: ref) }

    private static let docKind = "doc"

    /// The ref of the doc whose page it is; nil for a page of another kind.
    public var docRef: String? { kind == Self.docKind && !ref.isEmpty ? ref : nil }

    /// A conversation of Messages (#5482), by its key in the list (`MessagesList.key`): the same on every machine.
    public init(conversation key: String) { self.init(kind: Self.messages, ref: key) }

    /// The conversation's key in the list; nil for a different page.
    public var conversation: String? { kind == Self.messages && !ref.isEmpty ? ref : nil }

    private static let messages = "messages"

    /// The item's page, or a list's page with no ref (#7255); nil for a kind this build does not know.
    /// An item's page is from no list, so it has no Previous and Next.
    public var place: WorkPlace? {
        guard let kind = WorkList.Kind(rawValue: kind) else { return nil }
        if ref.isEmpty { return WorkPlace(kind: kind) }
        guard [.issue, .pr, .release].contains(kind) else { return nil }
        return WorkPlace(kind: kind, ref: ref)
    }

    /// The window's title: "#5243 Deploys: Deployed on a release's page…"; the ref alone before the
    /// title is read, or when the title says it.
    public static func title(_ title: String?, ref: String) -> String {
        guard let title, !title.isEmpty else { return WorkList.shortRef(ref) }
        return WorkList.titleSaysRef(title, ref) ? title : "\(WorkList.shortRef(ref)) \(title)"
    }
}
