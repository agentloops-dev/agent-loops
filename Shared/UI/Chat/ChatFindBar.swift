import AgentsKitCore
import SwiftUI

/// Find in Chat (#1532): a field over the open chat that finds what was said in it, prompts
/// and replies, and goes from one match to the next. The host searches the whole transcript
/// (`agents/find`); going to a match brings its turn into the chat first.
///
/// Starts at the newest match. Return and ↑ go back through the chat, ⇧Return and ↓ come
/// forward, Escape closes it.
struct ChatFindBar: View {
    /// Said in the count's place when the host could not search (#1680): away, or too old
    /// for `agents/find`. The page says the same (`findFailed` in `Web/src/views/Chat.tsx`).
    static let failed = "Could not search this chat"

    let agentID: UUID
    let search: @MainActor (String) async -> DaemonAPI.FindResult?
    let go: @MainActor (DaemonAPI.FindMatch) async -> Void
    let close: () -> Void

    @State private var text = ""
    @State private var result: DaemonAPI.FindResult?
    /// The match on show, by its place in `result.matches`.
    @State private var at: Int?
    /// The last search did not reach the host, or the host could not do it (#1680).
    @State private var searchFailed = false
    @FocusState private var focused: Bool
    /// The approved design (#8582, #8747): a level-1 bar at the top of the column.
    @Environment(\.chatSharpened) private var sharpened

    var body: some View {
        HStack(spacing: 8) {
            Image(icon: "magnifyingglass")
                .foregroundStyle(.tertiary)
            TextField("Find in Chat", text: $text)
                .textFieldStyle(.plain)
                .appText(.supporting)
                .focused($focused)
                .onSubmit { step(back: true) }
                .onKeyPress(.upArrow) { step(back: true); return .handled }
                .onKeyPress(.downArrow) { step(back: false); return .handled }
                .onKeyPress(.escape) { close(); return .handled }
            if let words = count {
                Text(words)
                    .appText(.fine)
                    .foregroundStyle(.secondary)
                    .monospacedDigit()
                    .fixedSize()
            }
            Button { step(back: true) } label: { Image(icon: "chevron.up") }
                .help("Earlier match")
                .accessibilityLabel("Earlier match")
                .disabled((at ?? 0) == 0)
            Button { step(back: false) } label: { Image(icon: "chevron.down") }
                .help("Later match")
                .accessibilityLabel("Later match")
                .disabled(at.map { $0 >= (result?.matches.count ?? 0) - 1 } ?? true)
            Button("Done", action: close)
                .appText(.supporting)
        }
        .paperIconButton(.borderless)
        .padding(.horizontal, 12)
        .padding(.vertical, sharpened ? 8 : 6)
        .modifier(FindBarLevel(sharpened: sharpened))
        .chatColumn()
        .padding(.vertical, sharpened ? 8 : 6)
        .onAppear { focused = true }
        // A pause in the typing, then the host is asked; a newer word cancels the ask.
        .task(id: text) {
            let words = text.trimmingCharacters(in: .whitespacesAndNewlines)
            guard !words.isEmpty else {
                result = nil
                at = nil
                searchFailed = false
                return
            }
            try? await Task.sleep(for: .milliseconds(250))
            guard !Task.isCancelled else { return }
            let found = await search(words)
            guard !Task.isCancelled else { return }
            // Not the last search's count: that would be read as this one's (#1680).
            guard let found else {
                result = nil
                at = nil
                searchFailed = true
                return
            }
            searchFailed = false
            result = found
            at = found.matches.isEmpty ? nil : found.matches.count - 1
            if let at { await go(found.matches[at]) }
        }
        .onChange(of: agentID) { close() }
        // Said to VoiceOver as it changes, as the page's aria-live says it (#1680).
        .onChange(of: count) { _, words in
            if let words { AccessibilityNotification.Announcement(words).post() }
        }
    }

    /// "3 of 12", "No matches", "Couldn't search this chat", or nothing before anything is
    /// typed. "12+" when older matches were left out.
    private var count: String? {
        if searchFailed { return Self.failed }
        guard let result else { return nil }
        guard let at else { return "No matches" }
        return "\(at + 1) of \(result.matches.count)\(result.more ? "+" : "")"
    }

    private func step(back: Bool) {
        guard let result, let at else { return }
        let next = back ? at - 1 : at + 1
        guard result.matches.indices.contains(next) else { return }
        self.at = next
        Task { await go(result.matches[next]) }
    }
}

/// The find bar's ground: a well before the approved design; level 1 on it (#8580): `raised`,
/// a rule and `shadow.floating`, rounded as the prompt bar is.
private struct FindBarLevel: ViewModifier {
    let sharpened: Bool

    func body(content: Content) -> some View {
        if sharpened {
            content.paperRaised(in: RoundedRectangle(cornerRadius: Paper.Radius.floating))
        } else {
            content.paperWell(in: Capsule())
        }
    }
}
