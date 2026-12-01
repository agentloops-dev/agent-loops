import AgentsKitCore
import SwiftUI

/// Across the top of the window when the control plane cannot be reached (058, frame H): a
/// strip (#5034), grey, or orange when the address refused and Open Account shows. Above every
/// page, not one session's, so it is the window's and not in a chat's stack.
///
/// Every host's folders stay listed under it, greyed. Agents keep working on their
/// hosts; the window catches up when the control plane is back.
struct ControlAwayStrip: View {
    @Environment(AppModel.self) private var model
    @Environment(\.openURL) private var openURL
    @Environment(\.openSettings) private var openSettings
    @State private var connecting = false

    var body: some View {
        if model.controlPlaneGone, let line = model.controlPlaneAwayLine {
            gone(line)
        } else {
            away
        }
    }

    /// The hosted account was deleted (`gone`, #7626): no Try Again, because the window tries
    /// once a day by itself, and Connect to Another… (Settings ▸ Control plane's sheet) in
    /// its place. This Mac keeps its folders and agents.
    private func gone(_ line: String) -> some View {
        let read = model.controlPlaneAwayReadAt
        return LastUpdateTimeline(read: read ?? .distantPast) { now in
            PaneBanner(tone: .attention, line: LastUpdate.banner(line, read: read, now: now),
                  primary: StripButton(title: ConnectAnother.Words.connect) { connectAnother() },
                  second: nil)
        }
        .paneBannerInset()
        .sheet(isPresented: $connecting) {
            if let host = HostScenes.model { ConnectAnotherSheet(host: host).paperSheet() }
        }
    }

    /// The sheet over this window when this Mac's host is here to join; else Settings ▸
    /// Control plane, where the person connects the window and its machines to another.
    private func connectAnother() {
        if HostScenes.model != nil {
            connecting = true
        } else {
            model.settingsPaneAsked = .controlPlane
            openSettings()
        }
    }

    private var away: some View {
        let line = model.controlPlaneAwayLine ?? "Can’t reach the control plane. Your agents are still working."
        // A hosted account's refusal names its account page (#3153): one click to it.
        let account = model.controlPlaneAwayLine.flatMap(ControlRefusal.link(in:))
        // How old what the window shows is (#5141): after the words, ticking.
        let read = model.controlPlaneAwayReadAt
        return LastUpdateTimeline(read: read ?? .distantPast) { now in
            PaneBanner(tone: account == nil ? .neutral : .attention,
                  symbol: account == nil ? MessageTone.offlineSymbol : nil,
                  line: LastUpdate.banner(line, read: read, now: now),
                  primary: StripButton(title: "Try Again") { model.tryControlPlaneAgain() },
                  second: account.map { url in StripButton(title: "Open Account") { openURL(url) } })
        }
        .paneBannerInset()
    }
}
