import SwiftUI

extension EnvironmentValues {
    /// The Mac project Sessions list draws its Needs you cards as rows under dot-rows.
    @Entry var askCardAsRow = false
}

/// The one Ask card (#5031; `specs/session-cards/spec.md`, family 4): every question to the
/// person has the same fixed head (glyph, title, asker), one body, and the same fixed foot (the
/// ways to say no as links on the left, at most two buttons on the right, the primary last).
/// The yellow left edge is the one mark of "needs you" (#5016). The window and the Remote both
/// draw it; the web page's is `Ask.tsx`.
struct AskCard<Content: View, Decline: View, Buttons: View>: View {
    /// Where the card is drawn: the chat's width, or the sidebar's narrow column (#8611).
    enum Size {
        /// In a transcript or a page: the reading face, padding 14.
        case chat
        /// A request at the top of the sidebar (a machine that asks to join, a sign-in, a
        /// lock): the supporting face, the small card's padding, and the card's small buttons.
        case sidebar
    }

    /// An SF Symbol's name, drawn as its Lucide icon (`Image(icon:)`, #4976).
    let icon: String
    let title: String
    /// Who asks, by title and runtime (#121), or a quiet fact such as +12 −3.
    var asker: String?
    /// At the foot, with the other buttons: a form card's Later on the Mac (#4234, #5670).
    var accessory: AnyView?
    /// False for a form that draws its own answers under its fields (a paged form, a secret).
    var hasFoot = true
    var size = Size.chat
    let content: Content
    let decline: Decline
    let buttons: Buttons
    /// Ask or Notice (#8581). Only the sharpened look draws it: today every card is an Ask.
    var kind = AskCardKind.ask
    /// Where the answer is (#8581). Only the sharpened look draws it.
    var answer = AskCardAnswer.loaded
    /// The foot's actions again, in its order (Deny, Later, Approve), for the VoiceOver rotor.
    var voiceOverActions: [AskCardAction] = []
    /// Called when an answer made elsewhere has shown its settled line for 4 s: take the card away.
    var onSettled: (@MainActor () -> Void)?
    /// At accessibility text sizes the heading and asker can wrap (#9232, #9261).
    @Environment(\.dynamicTypeSize) private var typeSize
    /// Only the title line (#9332): the Mac's Needs you cards during a search.
    @Environment(\.askCardTitleOnly) private var titleOnly

    init(icon: String, title: String, asker: String? = nil, accessory: AnyView? = nil, hasFoot: Bool = true,
         size: Size = .chat,
         @ViewBuilder content: () -> Content, @ViewBuilder decline: () -> Decline, @ViewBuilder buttons: () -> Buttons) {
        self.icon = icon
        self.title = title
        self.asker = asker
        self.accessory = accessory
        self.hasFoot = hasFoot
        self.size = size
        self.content = content()
        self.decline = decline()
        self.buttons = buttons()
    }

    @Environment(\.askCardAsRow) private var asRow
    @State private var showsDetails = false
    /// Opens the card before an action that requires input or a code check.
    var rowReviewAction: String?

    func reviewingFromRow(_ action: String?) -> Self {
        var card = self
        card.rowReviewAction = action
        return card
    }

    var body: some View {
        if asRow {
            row
        } else if PaperSharpened.isOn {
            sharp(titlesOnly: titleOnly)
        } else {
            today
        }
    }

    private var row: some View {
        let heading = (try? AttributedString(markdown: title)).map { String($0.characters) } ?? title
        return Button { showsDetails = true } label: {
            PaperRow(heading, detail: asker, state: "Needs you", icon: icon,
                     tint: StateTint.attention.color, time: nil, dot: .attention)
        }
        .paperRowButton()
        .contextMenu {
            Button(rowReviewAction ?? "Show Details…") { showsDetails = true }
            if hasFoot {
                decline
                if rowReviewAction == nil { buttons }
            }
        }
        .popover(isPresented: $showsDetails, arrowEdge: .trailing) {
            Group {
                if PaperSharpened.isOn { sharp(titlesOnly: false) } else { today }
            }
            .frame(width: Paper.Size.sidebarWidth)
        }
    }

    /// Today's look, drawn nowhere since #9232; it goes in a later child of epic #9231.
    private var today: some View {
        VStack(alignment: .leading, spacing: Paper.Space.s) {
            // The question has the card's whole width (#5670): the asker goes on a line of its
            // own under it, and Later goes to the card's foot.
            HStack(alignment: .firstTextBaseline, spacing: Paper.Space.s) {
                Image(icon: icon)
                    .tinted(.attention)
                    .accessibilityHidden(true)
                VStack(alignment: .leading, spacing: 2) {
                    // An agent's question may be markdown (**bold**, `code`).
                    Text((try? AttributedString(markdown: title)) ?? AttributedString(title))
                        .appText(size == .sidebar ? .supporting : .reading).fontWeight(.semibold)
                        .fixedSize(horizontal: false, vertical: true)
                    if let asker {
                        Text(asker)
                            .appText(.fine)
                            .foregroundStyle(.secondary)
                            .lineLimit(1)
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
            }
            content
            if hasFoot {
                foot
            } else if let accessory {
                // A card that draws its own answers: Later on a row of its own at the bottom.
                Divider().overlay(Paper.rule)
                accessory
            }
        }
        // A sidebar's rows are one line; a card's words wrap.
        .lineLimit(nil)
        .padding(size == .sidebar ? Paper.Space.m : 14)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(Paper.raised, in: RoundedRectangle(cornerRadius: Paper.Radius.floating))
        .overlay(RoundedRectangle(cornerRadius: Paper.Radius.floating).strokeBorder(Paper.rule))
        .paperEdge(StateTint.attention.color ?? Paper.rule, cornerRadius: Paper.Radius.floating)
        .clipShape(RoundedRectangle(cornerRadius: Paper.Radius.floating))
        .accessibilityElement(children: .contain)
        .accessibilityLabel(title)
    }

    @ViewBuilder private var foot: some View {
        Divider().overlay(Paper.rule)
        // A narrow column (the phone, the sidebar, a large text size) puts the buttons under
        // the words.
        let row = ViewThatFits(in: .horizontal) {
            HStack(spacing: 10) {
                HStack(spacing: 4) { decline }
                    .appText(.fine)
                Spacer(minLength: 8)
                if let accessory { accessory }
                buttons
            }
            VStack(alignment: .trailing, spacing: 8) {
                HStack(spacing: 4) { decline }
                    .appText(.fine)
                    .frame(maxWidth: .infinity, alignment: .leading)
                if let accessory { accessory }
                HStack(spacing: 10) { buttons }
            }
        }
        if size == .sidebar {
            // The sidebar's small buttons on the Mac, and 44 pt taps on the Remote.
            row.cardButtons()
        } else {
            row
        }
    }
    // MARK: The sharpened look (#8723, `docs/reference/design-system.md`, "Cards (Approved, #8581)")

    private var compact: Bool { size == .sidebar }

    /// The card on the sharpened look: `radius.card`, `raised` with a 1 pt `rule`, no shadow,
    /// the 3 pt edge of its kind. Compact in the sidebar (`space.m` inside, `supporting`
    /// title), full in the chat (`space.l`, `reading` title, at most `reading.width`).
    @ViewBuilder private func sharp(titlesOnly: Bool) -> some View {
        let shape = RoundedRectangle(cornerRadius: Paper.Radius.card)
        let inside = compact ? Paper.Space.m : Paper.Space.l
        Group {
            if case .answeredElsewhere(let line) = answer {
                AskSettledLine(line: line, onSettled: onSettled)
            } else if titlesOnly {
                sharpTitleLine
            } else {
                VStack(alignment: .leading, spacing: compact ? Paper.Space.s : Paper.Space.m) {
                    sharpHead
                    content
                        .lineLimit(compact ? 3 : nil)
                    if case .failed(let words) = answer {
                        SheetNote(tone: .failure, text: words, reservesSpace: false)
                    }
                    if hasFoot {
                        sharpFoot
                    } else if let accessory {
                        Divider().overlay(Paper.rule)
                        accessory
                    }
                }
            }
        }
        .lineLimit(nil)
        .padding(inside)
        // The edge takes 3 pt of the leading padding's room.
        .padding(.leading, 3)
        .frame(maxWidth: compact ? .infinity : Paper.Size.readingWidth, alignment: .leading)
        .background(Paper.raised, in: shape)
        .overlay(shape.strokeBorder(Paper.rule))
        .paperEdge(edge, cornerRadius: Paper.Radius.card)
        .clipShape(shape)
        .accessibilityElement(children: .contain)
        .accessibilityLabel(voiceOverLabel)
        .accessibilityActions {
            ForEach(voiceOverActions) { action in
                Button(action.title, action: action.action)
            }
        }
        .onChange(of: answer) { _, now in
            if let words = now.announcement { AccessibilityNotification.Announcement(words).post() }
        }
    }

    /// Yellow while it waits on the person (an Ask, also after a failed answer); the plain
    /// `rule` for a Notice and once it is settled, as yellow is only "needs you" (#5016).
    private var edge: Color {
        if case .answeredElsewhere = answer { return Paper.rule }
        switch kind {
        case .ask: return StateTint.attention.color ?? Paper.rule
        case .notice: return Paper.rule
        }
    }

    private var iconTint: StateTint {
        switch kind {
        case .ask: .attention
        case .notice(let tint): tint
        }
    }

    private var sharpHead: some View {
        HStack(alignment: .firstTextBaseline, spacing: Paper.Space.s) {
            Image(icon: icon)
                .frame(width: 16, height: 16)
                .tinted(iconTint)
                .foregroundStyle(Paper.secondary)
                .accessibilityHidden(true)
            VStack(alignment: .leading, spacing: 2) {
                Text((try? AttributedString(markdown: title)) ?? AttributedString(title))
                    .appText(compact ? .supporting : .reading).fontWeight(.semibold)
                    .foregroundStyle(Paper.ink)
                    .lineLimit(compact && !typeSize.isAccessibilitySize ? 2 : nil)
                    .fixedSize(horizontal: false, vertical: true)
                if let asker {
                    Text(asker)
                        .appText(.fine)
                        .foregroundStyle(Paper.secondary)
                        .lineLimit(typeSize.isAccessibilitySize ? nil : 1)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        }
    }

    /// The card folded to its title line (#9332): the icon and the title, one line, no asker,
    /// body or foot. The foot's actions stay VoiceOver actions.
    private var sharpTitleLine: some View {
        HStack(alignment: .firstTextBaseline, spacing: Paper.Space.s) {
            Image(icon: icon)
                .frame(width: 16, height: 16)
                .tinted(iconTint)
                .foregroundStyle(Paper.secondary)
                .accessibilityHidden(true)
            Text((try? AttributedString(markdown: title)) ?? AttributedString(title))
                .appText(.supporting).fontWeight(.semibold)
                .foregroundStyle(Paper.ink)
                .lineLimit(1)
                .truncationMode(.tail)
                .frame(maxWidth: .infinity, alignment: .leading)
        }
    }

    /// One foot (#8581): the ways to say no or not now as links on the left, at most two
    /// buttons on the right, the primary last. While it answers, a spinner and the verb take
    /// the links' place and the buttons are off; the foot keeps its size.
    @ViewBuilder private var sharpFoot: some View {
        Divider().overlay(Paper.rule)
        let links = HStack(spacing: Paper.Space.s) { decline }
            .appText(.fine)
            .opacity(answering == nil ? 1 : 0)
            .allowsHitTesting(answering == nil)
            .accessibilityHidden(answering != nil)
            .overlay(alignment: .leading) {
                if let answering {
                    HStack(spacing: Paper.Space.xs) {
                        SyncedSpinner(diameter: 12, color: Paper.secondary)
                        Text(answering).appText(.fine).foregroundStyle(Paper.secondary)
                    }
                    .fixedSize()
                }
            }
        #if os(iOS)
        ViewThatFits(in: .horizontal) {
            HStack(spacing: Paper.Space.s) {
                links.fixedSize(horizontal: true, vertical: false)
                Spacer(minLength: Paper.Space.s)
                if let accessory { accessory }
                HStack(spacing: Paper.Space.s) { buttons }
                    .fixedSize(horizontal: true, vertical: false)
                    .disabled(answering != nil)
            }
            VStack(alignment: .leading, spacing: Paper.Space.s) {
                links.frame(maxWidth: .infinity, alignment: .leading)
                if let accessory { accessory }
                VStack(spacing: Paper.Space.s) { buttons }
                    .environment(\.askButtonsFillWidth, true)
                    .disabled(answering != nil)
            }
        }
        #else
        ViewThatFits(in: .horizontal) {
            HStack(spacing: Paper.Space.s) {
                links
                Spacer(minLength: Paper.Space.s)
                if let accessory { accessory }
                buttons.disabled(answering != nil)
            }
            VStack(alignment: .trailing, spacing: Paper.Space.s) {
                links.frame(maxWidth: .infinity, alignment: .leading)
                if let accessory { accessory }
                HStack(spacing: Paper.Space.s) { buttons }.disabled(answering != nil)
            }
        }
        #endif
    }

    private var answering: String? {
        if case .answering(let verb) = answer { return verb }
        return nil
    }

    /// The state first, then the title and the source (#8581): "Needs you. build-01 wants to
    /// join as you. Linux machine." The body's own words follow as the card's children.
    private var voiceOverLabel: String {
        let state: String = switch (kind, answer) {
        case (_, .answeredElsewhere): AskCardAnswer.settledWord
        case (.notice, _): AskCardKind.noticeWord
        case (.ask, _): WaitingForYouLabel.words
        }
        let plainTitle = (try? AttributedString(markdown: title)).map { String($0.characters) } ?? title
        return [state, plainTitle, asker].compactMap { $0 }.map(Self.sentence).joined(separator: " ")
    }

    private static func sentence(_ words: String) -> String {
        let trimmed = words.trimmingCharacters(in: .whitespaces)
        guard let last = trimmed.last, !".?!…".contains(last) else { return trimmed }
        return trimmed + "."
    }
}

extension EnvironmentValues {
    /// Ask cards show only their title line (#9332): the Mac's Needs you cards while the
    /// rail's search is on, so the matches are not under them.
    @Entry var askCardTitleOnly = false
    /// The labels in an Ask foot fill their buttons when it stacks on the Remote.
    @Entry var askButtonsFillWidth = false
}

extension AskCard {
    /// This card as an Ask or a Notice (#8581).
    func askKind(_ kind: AskCardKind) -> Self {
        var card = self
        card.kind = kind
        return card
    }

    /// This card in one state of its answer (#8581). `onSettled` takes the card away once an
    /// answer made elsewhere has shown for its 4 s.
    func askAnswer(_ answer: AskCardAnswer, onSettled: (@MainActor () -> Void)? = nil) -> Self {
        var card = self
        card.answer = answer
        card.onSettled = onSettled
        return card
    }

    /// The foot's actions as VoiceOver custom actions, in the foot's order (#8581).
    func askVoiceOverActions(_ actions: [AskCardAction]) -> Self {
        var card = self
        card.voiceOverActions = actions
        return card
    }
}

/// A card keeps its fields and shows the failed action with “Again”.
struct AskAnswerAttempt {
    private(set) var card = AskCardAnswer.loaded
    private var attempted: String?

    var isSending: Bool {
        if case .answering = card { return true }
        return false
    }

    mutating func begin(_ id: String, verb: String) -> Bool {
        guard !isSending else { return false }
        attempted = id
        card = .answering(verb: verb)
        return true
    }

    mutating func finish(_ failure: String?) {
        if let failure { card = .failed(failure) }
    }

    func title(_ title: String, id: String) -> String {
        if case .failed = card, attempted == id { return String(localized: "\(title) Again") }
        return title
    }
}

/// Keeps a brief record of asks that leave without a successful answer from this chat.
struct AskSettlements {
    private var local: Set<UUID> = []
    private(set) var lines: [UUID: String] = [:]

    mutating func update(from before: [UUID: String], to after: [UUID: String]) {
        for (id, title) in before where after[id] == nil {
            if local.remove(id) == nil { lines[id] = title }
        }
        for id in after.keys { lines[id] = nil }
    }

    mutating func began(_ id: UUID) {
        local.insert(id)
    }

    mutating func failed(_ id: UUID, title: String, pending: Bool) {
        if pending {
            local.remove(id)
        } else {
            lines[id] = title
        }
    }

    mutating func dismiss(_ id: UUID) {
        lines[id] = nil
    }
}

/// The two kinds of card (#8581). An Ask waits on the person: a yellow edge, and it counts in
/// the Sessions badge, the Dock badge and the Needs you header. A Notice asks no answer (cap
/// reached, an achievement, a secret offer with nothing to choose): a plain edge, its icon in
/// its own tint, and it never counts.
enum AskCardKind: Equatable, Sendable {
    case ask
    case notice(StateTint)

    /// The word VoiceOver says first on a Notice.
    static let noticeWord = "Notice"

    /// Whether it counts in the badges and the Needs you header.
    var counts: Bool { self == .ask }
}

/// Where a card's answer is (#8581). Answered here and dismissed are not states of the card:
/// it leaves, and the place shows a `Toast` ("Denied build-01.", "Dismissed." with Undo).
enum AskCardAnswer: Equatable, Sendable {
    /// As drawn: it waits.
    case loaded
    /// The answer is on its way: a spinner and the verb ("Approving…") in the links' place,
    /// the buttons off.
    case answering(verb: String)
    /// The answer did not get there: a sheet note above the foot, what happened then what to
    /// do. The same buttons try again, and the edge stays yellow.
    case failed(String)
    /// Answered on another device, or seen on a reload: one settled line for 4 s
    /// ("build-01 joined as you · Approved on Sam's iPhone"), then it leaves.
    case answeredElsewhere(String)

    /// The word VoiceOver says first on a settled line.
    static let settledWord = "Answered"

    /// What VoiceOver announces when the card comes to this state.
    var announcement: String? {
        switch self {
        case .loaded: nil
        case .answering(let verb): verb
        case .failed(let words): words
        case .answeredElsewhere(let line): line
        }
    }
}

/// One of the foot's actions, again as a VoiceOver custom action.
struct AskCardAction: Identifiable {
    let title: String
    let action: () -> Void
    var id: String { title }

    init(_ title: String, action: @escaping () -> Void) {
        self.title = title
        self.action = action
    }
}

/// A code to compare (#8581): mono bold in a `well` chip, `radius.code`, never broken over
/// lines, and spelt out one character at a time by VoiceOver.
struct AskCode: View {
    let code: String
    /// The lock's digits: large.
    var large = false

    init(_ code: String, large: Bool = false) {
        self.code = code
        self.large = large
    }

    var body: some View {
        Text(code)
            .appText(large ? .title : .code).fontWeight(.bold)
            .monospaced()
            .foregroundStyle(Paper.ink)
            .lineLimit(1)
            .fixedSize()
            .padding(.horizontal, large ? Paper.Space.m : 6)
            .padding(.vertical, large ? Paper.Space.s : 2)
            .background(Paper.well, in: RoundedRectangle(cornerRadius: Paper.Radius.code))
            .speechSpellsOutCharacters()
    }
}

/// An answer made elsewhere (#8581): a green check and one line, for 4 s, then
/// `onSettled` takes the card away. The seconds wait while the pointer, the focus or
/// VoiceOver is on it, so a card does not go from under a click.
struct AskSettledLine: View {
    let line: String
    let onSettled: (@MainActor () -> Void)?

    @Environment(\.accessibilityVoiceOverEnabled) private var voiceOver
    @AccessibilityFocusState private var focused: Bool
    @State private var hovering = false

    private var held: Bool { voiceOver || focused || hovering }

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: Paper.Space.s) {
            Image(icon: "checkmark.circle")
                .frame(width: 16, height: 16)
                .tinted(.vouched)
                .accessibilityHidden(true)
            Text(line)
                .appText(.supporting)
                .foregroundStyle(Paper.ink)
                .fixedSize(horizontal: false, vertical: true)
                .frame(maxWidth: .infinity, alignment: .leading)
        }
        .accessibilityFocused($focused)
        .onHover { hovering = $0 }
        .task(id: held) {
            guard let onSettled, !held else { return }
            try? await Task.sleep(for: .seconds(4))
            if !Task.isCancelled { onSettled() }
        }
    }
}


extension AskCard where Decline == EmptyView {
    init(icon: String, title: String, asker: String? = nil, size: Size = .chat,
         @ViewBuilder content: () -> Content, @ViewBuilder buttons: () -> Buttons) {
        self.init(icon: icon, title: title, asker: asker, size: size, content: content, decline: { EmptyView() },
                  buttons: buttons)
    }
}

extension AskCard where Decline == EmptyView, Buttons == EmptyView {
    /// An Ask whose body draws its own answers (a form, a secret, a hand-off): no foot.
    init(icon: String, title: String, asker: String? = nil, accessory: AnyView? = nil, size: Size = .chat,
         @ViewBuilder content: () -> Content) {
        self.init(icon: icon, title: title, asker: asker, accessory: accessory, hasFoot: false, size: size,
                  content: content, decline: { EmptyView() }, buttons: { EmptyView() })
    }
}

/// One of the Ask's ways not to answer yes: a link on the foot's left ("No thanks", "Dismiss").
struct AskDecline: View {
    /// Dismiss (#5295; was No, because…, #4039): the card goes with no answer (the wire's
    /// cancel), and the person replies in the prompt. The same word on every client.
    static let dismiss = "Dismiss"
    /// No thanks: an answer that says no, which the agent reads (#4039).
    static let noThanks = "No thanks"

    /// What each way out does, as help (#9206): the foot can offer both, and the words alone
    /// do not say how they differ.
    static let noThanksHelp = "Tell the agent no. It gets your answer and goes on without one."
    static let dismissHelp = "Close this card with no answer. Reply to the agent in the prompt."

    /// The help for one of the foot's words, or nil for a word with none.
    static func help(for title: String) -> String? {
        switch title {
        case noThanks: noThanksHelp
        case dismiss: dismissHelp
        default: nil
        }
    }

    let title: String
    let action: () -> Void
    /// The sharpened look (#8720) underlines the words on hover: accent words, no edge.
    @State private var hovering = false
    @Environment(\.paperInteraction) private var interaction

    init(_ title: String, action: @escaping () -> Void) {
        self.title = title
        self.action = action
    }

    var body: some View {
        Button(action: action) {
            Text(title).underline(PaperSharpened.isOn && (hovering || interaction == .hover))
        }
        .buttonStyle(.plain)
        .foregroundStyle(.tint)
        .help(Self.help(for: title) ?? "")
        .onHover { hovering = $0 }
    }
}

/// The one label over every Ask, in the yellow of needs you (#5016). The sharpened chat
/// (#8744, #8581) says "Waiting for you" in the `label` step, in sentence case.
struct WaitingForYouLabel: View {
    static let words = "Needs you"
    /// Over the chat's Asks on the approved design (#8581, "What changes from today" 3).
    static let chatWords = "Waiting for you"

    @Environment(\.chatSharpened) private var sharpened

    var body: some View {
        if sharpened {
            Text(Self.chatWords)
                .appText(.label)
                .tinted(.attention)
                .frame(maxWidth: .infinity, alignment: .leading)
                .accessibilityAddTraits(.isHeader)
        } else {
            Text(Self.words.uppercased())
                .appText(.fine).fontWeight(.semibold)
                .kerning(0.6)
                .tinted(.attention)
                .frame(maxWidth: .infinity, alignment: .leading)
                .accessibilityAddTraits(.isHeader)
                .accessibilityLabel(Self.words)
        }
    }
}

extension View {
    /// ⌘↩ on an Ask's primary in the sharpened chat (#8744, #8581): never on a card that
    /// approves another device or person (join, sign-in, lock, channel link), which do not
    /// use it. Off the sharpened chat, nothing.
    func askPrimaryKey() -> some View {
        modifier(AskPrimaryKey())
    }
}

private struct AskPrimaryKey: ViewModifier {
    @Environment(\.chatSharpened) private var sharpened

    func body(content: Content) -> some View {
        if sharpened {
            content.keyboardShortcut(.return, modifiers: .command)
        } else {
            content
        }
    }
}
