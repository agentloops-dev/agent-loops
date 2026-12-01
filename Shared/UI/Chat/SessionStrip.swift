import AgentsKitCore
import SwiftUI

/// The Strip family of session cards (#5034, `specs/session-cards/spec.md`, family 1): what is
/// wrong with the session's place, at the top of its chat: the host, the folder, the account,
/// the allowance or the limit. One shows at a time, in that order; "+N more" opens the others
/// under it.
///
/// A strip is on the well, as the Now card is: a glyph, one line and a quiet detail, at most
/// two buttons (the primary on the right) and ⋯ for the rest. The glyph is the warning's orange
/// when something is wrong, never yellow, which is for an Ask (#5016); a state the app works
/// through by itself (a host that is away) has a grey glyph. No colour fills it (Paper v2).
///
/// The web page draws the same in `Web/src/views/Strip.tsx`, with the same words.
enum StripWords {
    static let showLess = "Show less"
    static let moreActions = "More"

    /// "+2 more", the link to the strips under the first.
    static func more(_ count: Int) -> String { "+\(count) more" }
}

/// One of a strip's buttons, or a line of its ⋯ menu.
struct StripButton {
    let title: String
    var help: String?
    var disabled = false
    let action: () -> Void
}

/// The "+N more" of the first strip in a stack, and the way to open the rest.
struct StripMore {
    let count: Int
    let isOpen: Bool
    let toggle: () -> Void
}

extension EnvironmentValues {
    /// Set on the first strip of a stack that has more than one.
    @Entry var stripMore: StripMore? = nil
}

/// Actions shared by the session and machine banners, including the stack's disclosure.
struct StripActions: View {
    let primary: StripButton?
    let second: StripButton?
    let more: [StripButton]

    @Environment(\.stripMore) private var stripMore

    var body: some View {
        controls
        moreLink
    }

    @ViewBuilder private var controls: some View {
        if let second {
            button(second).buttonStyle(.paper)
        }
        if let primary {
            button(primary).buttonStyle(.paperProminent)
        }
        if !more.isEmpty {
            Menu {
                ForEach(more.indices, id: \.self) { index in
                    let item = more[index]
                    Button(item.title, action: item.action).disabled(item.disabled)
                }
            } label: {
                Image(icon: "ellipsis")
                    .foregroundStyle(Paper.secondary)
            }
            .menuStyle(.button)
            .buttonStyle(.plain)
            .menuIndicator(.hidden)
            .fixedSize()
            .accessibilityLabel(StripWords.moreActions)
        }
    }

    private func button(_ item: StripButton) -> some View {
        Button(item.title, action: item.action)
            .disabled(item.disabled)
            .help(item.help ?? "")
            .fixedSize()
    }

    @ViewBuilder private var moreLink: some View {
        if let stripMore {
            Button(stripMore.isOpen ? StripWords.showLess : StripWords.more(stripMore.count)) {
                stripMore.toggle()
            }
            .buttonStyle(.plain)
            .appText(.fine)
            .foregroundStyle(Paper.accent)
            .fixedSize()
        }
    }
}

/// A banner's words with an optional live status below them.
struct StripStatus<Accessory: View>: View {
    let line: String
    let detail: String?
    let help: String?
    @ViewBuilder let accessory: () -> Accessory

    var body: some View {
        VStack(alignment: .leading, spacing: 2) {
            PaneBannerWords(line: line, detail: detail)
            accessory()
        }
        .help(help ?? "")
        .accessibilityHint(help ?? "")
    }
}

extension PaneBanner where Actions == StripActions {
    init<Accessory: View>(
        tone: MessageTone, symbol: String? = nil, busy: Bool = false, line: String, detail: String? = nil,
        help: String? = nil, primary: StripButton? = nil, second: StripButton? = nil, more: [StripButton] = [],
        @ViewBuilder accessory: @escaping () -> Accessory
    ) where Words == StripStatus<Accessory> {
        self.init(tone: tone, symbol: symbol, busy: busy,
                  announcement: [line, detail, help].compactMap { $0 }.joined(separator: " ")) {
            StripStatus(line: line, detail: detail, help: help, accessory: accessory)
        } actions: {
            StripActions(primary: primary, second: second, more: more)
        }
    }
}

extension PaneBanner where Words == StripStatus<EmptyView>, Actions == StripActions {
    init(tone: MessageTone, symbol: String? = nil, busy: Bool = false, line: String, detail: String? = nil,
         help: String? = nil, primary: StripButton? = nil, second: StripButton? = nil, more: [StripButton] = []) {
        self.init(tone: tone, symbol: symbol, busy: busy, line: line, detail: detail, help: help,
                  primary: primary, second: second, more: more) { EmptyView() }
    }
}

/// What can be wrong with a session's place, in the order its strips show (#5034).
enum SessionStripKind: Hashable, CaseIterable {
    case host
    case folder
    case account
    case allowance
    case limit
}

/// A session's strips, one at a time: the first of `kinds`, with "+N more" on it, and the others
/// under it once that is pressed. Nothing when there are none.
struct StripStack<Content: View>: View {
    let kinds: [SessionStripKind]
    @ViewBuilder let strip: (SessionStripKind) -> Content

    @State private var isOpen = false

    var body: some View {
        if let first = kinds.first {
            VStack(spacing: 6) {
                strip(first)
                    .environment(\.stripMore, kinds.count > 1
                        ? StripMore(count: kinds.count - 1, isOpen: isOpen, toggle: { isOpen.toggle() })
                        : nil)
                if isOpen {
                    ForEach(kinds.dropFirst(), id: \.self) { kind in
                        strip(kind)
                    }
                }
            }
            .onChange(of: kinds.count) { _, count in
                if count < 2 { isOpen = false }
            }
        }
    }
}
