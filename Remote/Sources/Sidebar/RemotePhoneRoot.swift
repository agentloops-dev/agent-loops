import AgentsKitCore
import SwiftUI

/// The iPhone's first screen (#10257, epic #10005): the iPad's one sidebar for all projects
/// (`RemotePadSidebar`), in place of the tab bar. A row pushes its page: a page row's list
/// (`RemotePadPage`), a session's chat, a pinned page. Settings is the gear in its bar.
struct RemotePhoneRoot: View {
    @Environment(RemoteModel.self) private var model
    @State private var showsSettings = false
    @State private var searchingSessions = false

    var body: some View {
        RemotePadSidebar(settings: $showsSettings)
            .environment(\.padSessionSearch, $searchingSessions)
            .sheet(isPresented: $showsSettings) { RemoteSettings() }
            .onChange(of: model.settingsDestination) { _, asked in if asked != nil { showsSettings = true } }
    }
}
