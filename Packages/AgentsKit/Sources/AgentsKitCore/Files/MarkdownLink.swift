import Foundation

/// Where a link on a Markdown page goes, read against the page's own file.
///
/// Foundation's Markdown reader keeps a relative link such as `other.md` or `../docs/a.md`
/// as a URL with no scheme and no base. Handed to the system as it is, macOS refuses it
/// with error -50 (a bad parameter), and the reader is left on the page with an alert.
/// Read here against the document, it names the file beside the page.
public enum MarkdownLink: Equatable, Sendable {
    /// A file on the page's host, by its full path: a relative link, an absolute path, or a
    /// `file:` link. Any `#fragment` is dropped.
    case file(URL)
    /// Only a `#fragment` of the page itself: nothing to open.
    case samePage
    /// A link with a scheme of its own (`https:`, `mailto:`, `agents:`), for the app to open.
    case other(URL)

    /// Where `link` goes, from the page whose file is `document`.
    public static func target(of link: URL, onPage document: URL) -> MarkdownLink {
        if link.isFileURL { return .file(withoutFragment(link)) }
        if link.scheme != nil { return .other(link) }
        let path = link.path(percentEncoded: false)
        if path.isEmpty { return .samePage }
        if path.hasPrefix("/") { return .file(URL(filePath: path).standardizedFileURL) }
        let folder = document.deletingLastPathComponent()
        return .file(URL(filePath: path, relativeTo: folder).standardizedFileURL.absoluteURL)
    }

    private static func withoutFragment(_ url: URL) -> URL {
        URL(filePath: url.path(percentEncoded: false)).standardizedFileURL
    }
}

public extension MarkdownLink {
    /// The document a relative link names, as Docs names it, from the document Docs names `docRef`
    /// (`<forge>:doc:<repo>#<path>`, #8175): `../explanation/direction.md` on `…#docs/goals/a.md` is
    /// `…#docs/explanation/direction.md`. Nil for a link with a scheme, a `file:` link, a link to only
    /// a `#fragment`, or a ref with no path.
    static func docRef(of link: URL, onDoc docRef: String) -> String? {
        guard !link.isFileURL, link.scheme == nil, let hash = docRef.firstIndex(of: "#") else { return nil }
        let path = docRef[docRef.index(after: hash)...]
        guard !path.isEmpty, case .file(let file) = target(of: link, onPage: URL(filePath: "/" + path)) else { return nil }
        let named = file.path(percentEncoded: false)
        guard named.count > 1 else { return nil }
        return String(docRef[...hash]) + String(named.dropFirst())
    }
}
