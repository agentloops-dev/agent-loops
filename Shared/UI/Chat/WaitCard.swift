import AgentsKitCore
import SwiftUI

/// What the open agent is waiting for (042), as a card at the end of the chat (#1995):
/// "◷ Waiting for “Fix login” to finish · since 14:02 · until 15:00", with **Carry On**
/// and **End Wait** (#3052, #3152). It was a capsule over the prompt, with a line saying
/// that sending cancels the wait; a prompt ends a wait as it does everywhere else, so that
/// line went. Carry On sends that prompt itself (`EventWait.carryOnPrompt`), carrying the
/// agent on now without the event, as the block card's Carry On does; End Wait ends the
/// wait with nothing to start it again, the same whether the agent's call is still open
/// or not, and on iOS asks first (no hover there to say what it does). On a place in a line,
/// Carry On is "Carry on without build", and leaves the line (#3151).
///
/// The question cards' shape, under them, since an agent waiting on an event is very like
/// one waiting for an answer. Not tinted: nothing has gone wrong, and the chat is already
/// under Waiting. A wait only the person can settle (#3051) is the exception (#3147): its
/// session is under Needs you, so the card is tinted as a question is, heads with what it
/// asks of them ("Review requested: alexec/Agents#123"), and opens the PR or issue as its
/// main action. One view for both apps; the web page's is `WaitCard` in `Chat.tsx`.
struct WaitCard: View {
    /// The words both wait cards use (#3152), the web page's too.
    static let carryOn = "Carry On"
    static let carryOnHelp = "Carry on now, without waiting any longer."
    static let endWait = "End Wait"
    static let endWaitHelp = "End this wait. Nothing will start the agent again for it."

    let status: WaitStatus
    let eventWait: EventWait?
    /// `AgentsModel.waitEventLines`: its events in words, sessions by their titles (#2747).
    var lines: [WaitEventLine] = []
    let continueNow: () async -> Void
    let stop: () async -> Void
    var isDisabled = false

    @State private var busy = false
    @State private var confirmingEnd = false

    var body: some View {
        if let personLine, let eventWait, eventWait.isOpen {
            personAsk(personLine, eventWait)
        } else {
            waitBody
        }
    }

    /// A wait only the person can settle (#3147) is an Ask (#5031): what it asks of them as the
    /// title, how long as the asker's place, End Wait on the left, Carry On and Open on the right.
    private func personAsk(_ title: String, _ wait: EventWait) -> some View {
        TimelineView(.periodic(from: .now, by: 20)) { context in
            let total = wait.deadline.map { max(1, Int(ceil($0.timeIntervalSince(wait.since) / 60))) }
            let elapsed = max(0, Int(context.date.timeIntervalSince(wait.since) / 60))
            AskCard(icon: "questionmark.circle", title: title,
                    asker: WaitStatus.cardTime(elapsed: elapsed, total: total)) {
                ForEach(lines) { line in
                    eventLine(line)
                        .appText(.fine)
                        .fixedSize(horizontal: false, vertical: true)
                        .help(line.events.joined(separator: ", "))
                }
            } decline: {
                if status.cancellable {
                    AskDecline(Self.endWait) {
                        #if os(iOS)
                        confirmingEnd = true
                        #else
                        end()
                        #endif
                    }
                    .help(Self.endWaitHelp)
                    .disabled(busy || isDisabled)
                }
            } buttons: {
                if status.cancellable {
                    if personURL == nil {
                        Button(Self.carryOn, action: carryOn)
                            .buttonStyle(.paperProminent)
                            .help(Self.carryOnHelp)
                            .disabled(busy || isDisabled)
                    } else {
                        Button(Self.carryOn, action: carryOn)
                            .buttonStyle(.paper)
                            .help(Self.carryOnHelp)
                            .disabled(busy || isDisabled)
                    }
                }
                if let url = personURL {
                    Link("Open", destination: url)
                        .buttonStyle(.paperProminent)
                        .help("Open \(url.absoluteString) in the browser.")
                }
            }
        }
        .heldAlert("End this wait?", isPresented: $confirmingEnd) {
            Button(Self.endWait, role: .destructive) { end() }
            Button("Cancel", role: .cancel) {}
        } message: {
            Text("Nothing will start the agent again for it. Carry On starts it now instead.")
        }
    }

    /// The agent's own wait, as a part of the Now card (#5033), on one line (#10516): the
    /// waiting mark, what it waits for and how long is left. No bar, no events, no buttons: a
    /// message ends the wait, as it does everywhere else.
    private var waitBody: some View {
        TimelineView(.periodic(from: .now, by: 20)) { context in
            WaitLine(what: status.what, left: eventWait?.deadline.map { $0.timeIntervalSince(context.date) },
                     kind: eventWait.map { WaitKind.of($0) })
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    /// What a wait for the person asks of them (`EventWait.personLine`, #3147).
    /// The resource whose line this wait is a place in (#2361): Carry On then names it and
    /// leaves the line (#3151).
    private var lineResource: ResourceName? { eventWait?.lineResource }
    private var isLineWait: Bool { lineResource != nil }
    private var personLine: String? { isLineWait ? nil : eventWait?.personLine }
    private var personURL: URL? { isLineWait ? nil : eventWait?.personURL }

    private func carryOn() {
        busy = true
        Task {
            await continueNow()
            busy = false
        }
    }

    private func end() {
        busy = true
        Task {
            await stop()
            busy = false
        }
    }

    /// One of the card's event lines (#2747): "GitHub · PR merged (repo alexec/Agents)",
    /// the parenthesised arguments a link to the PR or issue they name, when they name
    /// one (#3077).
    @ViewBuilder
    private func eventLine(_ line: WaitEventLine) -> some View {
        HStack(spacing: 5) {
            Text(line.source).foregroundStyle(.secondary)
            Text("·").foregroundStyle(.tertiary)
            Text(line.words).fontWeight(.medium)
            if !line.arguments.isEmpty {
                let words = "(\(line.arguments.joined(separator: ", ")))"
                if let url = line.url {
                    Link(destination: url) { Text(words).underline() }
                } else {
                    Text(words).foregroundStyle(.secondary)
                }
            }
        }
    }
}

/// One line for a wait (#10516): the waiting mark, "Waiting for “Fix login” to finish" in bold
/// and "for up to 1h30m" quiet. No border, bar, events or buttons; a message ends the wait.
struct WaitLine: View {
    let what: String
    /// Seconds to the deadline; nil with none.
    var left: TimeInterval?
    var kind: WaitKind?

    @Environment(\.chatSharpened) private var sharpened

    var body: some View {
        let time = what.hasPrefix("until ") ? nil : WaitStatus.timeLeft(left)
        let words = WaitStatus.oneLine(what: what)
        // One line that opens to all of it on a click (#10536), at the size of the messages.
        NowOpening(help: words + (time.map { " for up to \($0)" } ?? "")) { isOpen in
            HStack(alignment: isOpen ? .top : .center, spacing: 8) {
                WaitingBeacon(size: 14, kind: kind ?? .agents)
                    .frame(width: 18)
                    .padding(.top, isOpen ? 3 : 0)
                    .accessibilityHidden(true)
                Text("\(Text(words).fontWeight(.semibold).foregroundStyle(Paper.ink))\(Text(time.map { " for up to \($0)" } ?? "").foregroundStyle(.secondary))")
                    .appText(sharpened ? .reading : .supporting)
                    .lineLimit(isOpen ? nil : 1)
                    .truncationMode(.tail)
                    .multilineTextAlignment(.leading)
                    .fixedSize(horizontal: false, vertical: isOpen)
                Spacer(minLength: 0)
            }
            .accessibilityElement(children: .combine)
        }
    }
}

/// A wait on sessions (`wait_for_event` on `agent.ended`): the same one line (#10516). The web
/// page's is `BlockWaitCard` in `Chat.tsx`.
struct BlockWaitCard: View {
    let block: Block
    /// When it began to wait: its report's time.
    let since: Date
    /// What it waits for, "“Fix login” to finish".
    let what: String

    var body: some View {
        TimelineView(.periodic(from: .now, by: 20)) { context in
            WaitLine(what: what, left: block.deadline.map { $0.timeIntervalSince(context.date) }, kind: .agents)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}
