import AgentsKitCore
import SwiftUI

/// A strip at the top when the Mac has stopped answering (#5034): grey, and orange when the
/// person must pair, or when the control plane's address refused and its account page is
/// offered.
///
/// Information, not an error. A Mac asleep in another room is the ordinary case, and
/// the remote's job is to say when it last heard rather than to look broken. What sits
/// under it is dimmed and marked stale, and nothing on those screens offers an action
/// while this is showing (FR-035).
struct StaleBanner: View {
    @Environment(RemoteModel.self) private var model
    @Environment(\.openURL) private var openURL
    var chatHost: MachineRef? = nil
    var chatReadAt: Date? = nil

    var body: some View {
        // The organisation stopped all agent work, or the Mac follows no policy it can trust
        // (#998): on every page, under whatever says how the Mac is reached.
        VStack(spacing: 0) {
            reach
            if !model.needsPairing, !model.isStale { OrgPolicyStrip(state: model.policyState) }
        }
        .remoteBannerGround()
        .animation(ResponseMotion.response, value: model.isStale)
        .animation(ResponseMotion.response, value: model.needsPairing)
    }

    @ViewBuilder
    private var reach: some View {
        if model.needsPairing {
            // Never paired, or forgotten by the Mac: the list below may still be what it
            // last knew, so the one thing to do is said here, on every screen.
            PaneBanner(tone: .attention, symbol: "qrcode.viewfinder", line: "Scan the code on the Mac to connect")
                .paneBannerInset()
        } else if model.isStale {
            // One banner, with one "Last update" that ticks (#5141, #9237), whatever the reason.
            let read = chatReadAt ?? model.lastReadAt
            let shown = StaleReach(model: model)
            LastUpdateTimeline(read: read ?? .distantPast) { now in
                let line = chatHost.flatMap { host -> String? in
                    guard model.isStale(on: host) else { return nil }
                    return shown.chatLine(machine: model.recipient(on: host), read: read, now: now)
                } ?? shown.line(read: read, now: now)
                PaneBanner(tone: shown.tone, symbol: shown.symbol, line: line,
                           primary: shown.primary(model: model),
                           second: shown.account.map { url in StripButton(title: "Open Account") { openURL(url) } })
            }
            .paneBannerInset()
        }
    }
}

/// What the stale banner says, by why nothing answers (#9237): the words, the tone, and
/// at most two actions, under one "Last update".
struct StaleReach {
    enum Why: Equatable {
        /// The hosted account was deleted (`gone`, #7626): no Try Again, because the app
        /// tries once a day by itself, and Connect to Another…, which lets this pairing go
        /// and asks for a new code, as the window's `ControlAwayStrip` offers its sheet.
        case gone(String)
        /// The control plane's address refused (suspended, over a plan's limit): a fault to
        /// act on, not a Mac asleep (#3153). Its account page, when it names one, and Try
        /// Again rather than the end of the long wait.
        case refused(String)
        /// The Mac, or the control plane where it runs elsewhere (#4916), asleep or away.
        case away(ControlPlaneReach)
    }

    let why: Why

    init(why: Why) { self.why = why }

    @MainActor
    init(model: RemoteModel) {
        if let refusal = model.controlPlaneRefusalLine {
            why = model.controlPlaneGone ? .gone(refusal) : .refused(refusal)
        } else {
            why = .away(model.controlPlaneReach)
        }
    }

    /// The account page a refusal names, to open.
    var account: URL? {
        if case .refused(let refusal) = why { return ControlRefusal.link(in: refusal) }
        return nil
    }

    /// Attention when there is something to do; neutral for a machine asleep.
    var tone: MessageTone {
        switch why {
        case .gone: .attention
        case .refused: account == nil ? .neutral : .attention
        case .away: .neutral
        }
    }

    var symbol: String? {
        if case .away = why { return MessageTone.offlineSymbol }
        return nil
    }

    /// The words, then how old what is shown is.
    func line(read: Date?, now: Date) -> String {
        switch why {
        case .gone(let refusal), .refused(let refusal): LastUpdate.banner(refusal, read: read, now: now)
        case .away(let reach): reach.banner(read: read, now: now)
        }
    }

    func chatLine(machine: String, read: Date?, now: Date) -> String {
        guard case .away = why else { return line(read: read, now: now) }
        return Self.reconnectingLine(machine: machine, read: read, now: now)
    }

    static func reconnectingLine(machine: String, read: Date?, now: Date) -> String {
        LastUpdate.banner("Reconnecting to \(machine)…", read: read, now: now)
    }

    /// The banner's one primary: Try Again for a refusal, never "Retry".
    @MainActor
    func primary(model: RemoteModel) -> StripButton? {
        switch why {
        case .gone: StripButton(title: ConnectAnother.Words.connect) { model.connectAnother() }
        case .refused: StripButton(title: "Try Again") { model.tryAgainNow() }
        case .away: nil
        }
    }
}

extension View {
    /// The banner at the top of a page that shows what was last read (#5147): every page says
    /// when the Mac stopped answering and how old what it shows is, not only the chat.
    func staleBanner() -> some View {
        safeAreaInset(edge: .top, spacing: 0) { StaleBanner() }
    }

    /// The ground under the Remote's banners at the top of a page: what scrolls under the
    /// inset does not show between them (#4737).
    func remoteBannerGround() -> some View {
        frame(maxWidth: .infinity).background(Paper.ground)
    }
}

/// What a screen looks like while it cannot be trusted: still readable and not offering
/// anything. Its banner says it is not current, in words (#9236): never faded.
extension View {
    func markedStale(_ isStale: Bool) -> some View {
        disabled(isStale)
    }
}
