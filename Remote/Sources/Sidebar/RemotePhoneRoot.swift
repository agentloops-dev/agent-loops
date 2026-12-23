import AgentsKitCore
import SwiftUI

/// The iPhone's first screen (#10257, epic #10005): the iPad's one sidebar for all projects
/// (`RemotePadSidebar`), in place of the tab bar. A row pushes its page: a page row's list
/// (`RemotePadPage`), a session's chat, a pinned page. Settings is the gear in its bar.
struct RemotePhoneRoot: View {
    @State private var showsSettings = false
    @State private var searchingSessions = false

    var body: some View {
        RemotePadSidebar(settings: $showsSettings)
            .environment(\.padSessionSearch, $searchingSessions)
            .sheet(isPresented: $showsSettings) { RemoteSettings() }
    }
}
