import AgentsKitCore
import SwiftUI

extension View {
    /// A link to a server on the session's machine (#8881, `LoopbackLink`) goes to `open`,
    /// which shows it in that machine's browser. Every other link, and every link while
    /// `open` is nil (the session runs on this machine), opens as the views above say.
    /// Put it under the window's own `openURL`, round a session's chat and panes.
    func machineLinks(open: ((URL) -> Void)?) -> some View {
        modifier(MachineLinks(open: open))
    }
}

private struct MachineLinks: ViewModifier {
    @Environment(\.openURL) private var outer
    let open: ((URL) -> Void)?

    func body(content: Content) -> some View {
        content.environment(\.openURL, OpenURLAction { url in
            if let open, LoopbackLink.isLoopback(url) {
                open(url)
            } else {
                outer(url)
            }
            return .handled
        })
    }
}
