import AgentsKitCore
import SwiftUI

extension EnvironmentValues {
    /// The chat on the approved design (#8742, epic #8741; the chat spec #8582): the Mac sets
    /// it in its chat and inspector. The Remote draws it everywhere (#9232, "iPhone and iPad
    /// (Approved, #9120)"), so every scene and sheet of the Remote has it without a modifier.
    @Entry var chatSharpened = ChatLook.sharpenedByDefault
    /// The meta line under the person's message that heads a turn: "#3 · 10:58" (#8742). Nil
    /// for a message that heads no turn.
    @Entry var turnHeadMeta: String? = nil
}

/// Where the chat draws the approved design without being told (#9232).
enum ChatLook {
    /// On for the Remote, whose every view is on the approved design. Off on the Mac, which
    /// sets `chatSharpened` where it draws the chat, so its gallery keeps both looks.
    #if os(iOS)
    static let sharpenedByDefault = true
    #else
    static let sharpenedByDefault = false
    #endif
}

/// Your message's state on the approved design (#8742).
enum ChatMessageState: Equatable {
    case sent
    /// The bar emptied and the host has not taken it yet: dashed, a spinner, "Sending…".
    case sending
    /// It did not go: the `line.failure` edge and the reason, with Try Again and Edit.
    case notSent(String)
    /// It waits for the turn to end: dashed, with Send Now, Edit and Remove.
    case queued
}

/// Your message on the approved design (#8742): not a card, a `well` at the right,
/// `radius.card`, `space.m` inside, at most 600 wide. Under it, a line for a state that is not
/// sent (#10465: a sent message has none), with the state's ways on as buttons. Nothing in it
/// moves but the spinner (#5189).
struct ChatMessage<Words: View>: View {
    /// The widest a message gets (the chat spec, #8582).
    static var maxWidth: CGFloat { 600 }

    let state: ChatMessageState
    /// Over the well: "From Lead: checkout epic", for another agent's message.
    var from: String?
    /// Under it, for a sent message: the turn's "#3 · 10:58", a VoiceOver heading.
    var meta: String?
    let words: () -> Words
    /// The state's ways on, after the meta's words.
    var buttons: AnyView?

    init(state: ChatMessageState, from: String? = nil, meta: String? = nil, @ViewBuilder words: @escaping () -> Words,
         buttons: AnyView? = nil) {
        self.state = state
        self.from = from
        self.meta = meta
        self.words = words
        self.buttons = buttons
    }

    var body: some View {
        VStack(alignment: .trailing, spacing: Paper.Space.xs) {
            if let from {
                Text(from).appText(.fine).foregroundStyle(Paper.tertiary)
            }
            words()
                .environment(\.textFillsWidth, false)
                .appText(.reading)
                .foregroundStyle(state == .sent ? Paper.ink : Paper.secondary)
                .padding(Paper.Space.m)
                .paperWell(in: RoundedRectangle(cornerRadius: Paper.Radius.card))
                .overlay { edge }
                .frame(maxWidth: Self.maxWidth, alignment: .trailing)
            metaLine
        }
        .padding(.leading, Paper.Space.xxxl)
        .frame(maxWidth: .infinity, alignment: .trailing)
    }

    @ViewBuilder private var edge: some View {
        let shape = RoundedRectangle(cornerRadius: Paper.Radius.card)
        switch state {
        case .sent:
            EmptyView()
        case .sending, .queued:
            shape.strokeBorder(Paper.edge, style: StrokeStyle(lineWidth: 1, dash: [4, 3]))
        case .notSent:
            shape.strokeBorder(Paper.lineFailure, lineWidth: 1)
        }
    }

    @Environment(\.dynamicTypeSize) private var dynamicTypeSize

    @ViewBuilder private var metaLine: some View {
        switch state {
        case .sent:
            // No meta line on the page (#10465). The turn's head stays a heading, so the
            // rotor still lists the turns (#8582).
            if let meta {
                Color.clear
                    .frame(width: 0, height: 0)
                    .accessibilityElement()
                    .accessibilityLabel(meta)
                    .accessibilityAddTraits(.isHeader)
                    .accessibilityHeading(.h3)
            }
        case .sending:
            HStack(spacing: Paper.Space.xs) {
                ProgressView().controlSize(.mini)
                Text("Sending…").appText(.fine).foregroundStyle(Paper.tertiary)
            }
        case .notSent(let why):
            let layout = dynamicTypeSize.isAccessibilitySize
                ? AnyLayout(VStackLayout(alignment: .leading, spacing: Paper.Space.s))
                : AnyLayout(HStackLayout(alignment: .firstTextBaseline, spacing: Paper.Space.s))
            layout {
                Label {
                    Text("Not sent: \(why)")
                } icon: {
                    Image(icon: "xmark.circle")
                }
                .appText(.fine)
                .foregroundStyle(StateTint.failure.style(or: Paper.ink))
                buttons
            }
        case .queued:
            HStack(alignment: .firstTextBaseline, spacing: Paper.Space.s) {
                Text("Queued · goes when the turn ends").appText(.fine).foregroundStyle(Paper.tertiary)
                buttons
            }
        }
    }
}

/// A way on in a message's meta line: Try Again, Edit, Send Now, Remove. Plain words in the
/// link style, at the meta's size.
struct ChatMessageButton: View {
    let title: String
    var help: String?
    var disabled = false
    let action: () -> Void

    init(_ title: String, help: String? = nil, disabled: Bool = false, action: @escaping () -> Void) {
        self.title = title
        self.help = help
        self.disabled = disabled
        self.action = action
    }

    var body: some View {
        Button(action: action) {
            Text(title)
                .appText(.fine)
                .paperHitArea()
        }
        .paperLink()
        .disabled(disabled)
        .help(help ?? "")
        .fixedSize()
    }
}
