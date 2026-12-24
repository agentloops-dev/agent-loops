#if DEBUG && targetEnvironment(simulator)
import AgentsKitCore
import SwiftUI

/// The Remote's shared rows and states (#10367) with made-up data, for a walk: launch the Debug Remote with
/// `-design-rows`. Not in a release build.
struct RemoteDesignWalk: View {
    static let argument = "-design-rows"

    var body: some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: Paper.Space.l) {
                    RemoteLargeTitle("Dragon Rider")
                    RemoteErrorBanner(title: "Cannot reach the Mac",
                                      sentence: "Last update 2m ago. It needs to be awake and on a network.", retry: {})
                    group("Needs you · 2") {
                        RemoteSessionRow("Work out what the new tier costs", project: "pricing/api", machine: "mac", age: "now", dot: .attention)
                        RemoteSessionRow("Backfill the email column", project: "agents", machine: "mac", age: "14m", dot: .attention)
                    }
                    group("Places") {
                        RemotePlaceRow("Messages", icon: "bubble.left", count: 3)
                        RemotePlaceRow("Work", icon: "list.bullet", count: 12)
                        RemotePlaceRow("Machines", icon: "server.rack", words: "2 online")
                        RemotePlaceRow("Artifacts", icon: "archivebox")
                    }
                    group("Recent") {
                        RemoteSessionRow("Split the package in two", project: "pricing/api", machine: "mac", age: "2m", dot: .working)
                        RemoteSessionRow("Wait for the checks", project: "agents", machine: "linux-1", age: "6m", dot: .idle)
                        RemoteSessionRow("Lay the remote out for a phone with a very long title that is cut", project: "agents", machine: "mac", age: "1h", dot: .done)
                        RemoteSessionRow("Fix the sign-in loop", project: "agents", machine: "devbox", age: "3h", dot: .failed)
                    }
                    group("Machines, connectors, workflows, artifacts") {
                        RemoteItemRow("mac", icon: "desktopcomputer", detail: "2 sessions", state: ("Online", .ok))
                        RemoteItemRow("devbox", icon: "server.rack", state: ("Offline", .quiet))
                        RemoteItemRow("GitHub", icon: "bolt.horizontal.circle", detail: "Answered · 3 tools", state: ("Ready", .ok))
                        RemoteItemRow("Nightly checks", icon: "flowchart", detail: "Schedule", state: ("On", .ok))
                        RemoteItemRow("Tier report", icon: "doc.text", detail: "Document · 12 KB", note: "Dec 21")
                    }
                    group("Loading") { RemoteLoadingRows(count: 2) }
                    RemoteEmptyState(icon: "flowchart", title: "No workflows yet",
                                     sentence: "A workflow runs an agent on a schedule or when something happens, such as a pull request.",
                                     action: ("New workflow", {}))
                        .frame(height: 260)
                }
            }
            .background(Paper.ground)
            .remotePageTitle("")
        }
    }

    private func group<Content: View>(_ title: String, @ViewBuilder _ content: () -> Content) -> some View {
        VStack(alignment: .leading, spacing: 0) {
            Text(title).appText(.label).foregroundStyle(Paper.secondary)
                .padding(.horizontal, Paper.Space.page).padding(.bottom, Paper.Space.xs)
            VStack(spacing: 0, content: content)
                .background(Paper.raised, in: RoundedRectangle(cornerRadius: Paper.Radius.card))
                .overlay(RoundedRectangle(cornerRadius: Paper.Radius.card).strokeBorder(Paper.rule))
                .padding(.horizontal, Paper.Space.page)
        }
    }
}
#endif
