import SwiftUI
#if os(macOS)
import AppKit
#endif

/// The person's caret on a live page, with their name above it, the way a shared document
/// does, in the system accent, the colour the system already draws their own insertion
/// point in. The agent's words arrive whole, with no caret of their own (#10157).
struct CursorFlag: Hashable {
    var name: String
    var color: Color

    /// The person's, by their first name on the Mac: "Alex". A phone has no user
    /// name to ask, and whoever is holding it is "You".
    #if os(macOS)
    static let person = CursorFlag(name: personName, color: Color(nsColor: .controlAccentColor))

    private static let personName: String = {
        #if DEBUG
        // A video's window calls the person by a made-up name (#1078).
        if let name = ProcessInfo.processInfo.environment["AGENTS_PERSON_NAME"], !name.isEmpty { return name }
        #endif
        let full = NSFullUserName()
        return full.split(separator: " ").first.map(String.init) ?? NSUserName()
    }()
    #else
    static let person = CursorFlag(name: "You", color: .accentColor)
    #endif

    /// The name, as it is drawn in the pill above the person's caret.
    var label: Text {
        Text(name).stepped(.fine).fontWeight(.semibold).foregroundStyle(.white)
    }

    static let inset = EdgeInsets(top: 1, leading: 4, bottom: 1, trailing: 4)
    static let radius: CGFloat = 3
    /// Between the bottom of the flag and the top of the line it stands on.
    static let gap: CGFloat = 1
}

/// The person's flag, as a view: stood above their caret by `PassageEditor`, which is
/// the one that knows where the caret is.
struct CursorFlagLabel: View {
    let flag: CursorFlag

    var body: some View {
        flag.label
            .padding(CursorFlag.inset)
            .background(flag.color, in: RoundedRectangle(cornerRadius: CursorFlag.radius))
            .fixedSize()
            .allowsHitTesting(false)
    }
}
