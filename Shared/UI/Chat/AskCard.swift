import SwiftUI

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

    var body: some View {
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

    let title: String
    let action: () -> Void
    /// The sharpened look (#8720) underlines the words on hover: accent words, no edge.
    private var sharpened = PaperSharpened()
    @State private var hovering = false
    @Environment(\.paperInteraction) private var interaction

    init(_ title: String, action: @escaping () -> Void) {
        self.title = title
        self.action = action
    }

    var body: some View {
        Button(action: action) {
            Text(title).underline(sharpened.isOn && (hovering || interaction == .hover))
        }
        .buttonStyle(.plain)
        .foregroundStyle(.tint)
        .onHover { hovering = $0 }
    }
}

/// The one label over every Ask, in the yellow of needs you (#5016).
struct WaitingForYouLabel: View {
    static let words = "Needs you"

    var body: some View {
        Text(Self.words.uppercased())
            .appText(.fine).fontWeight(.semibold)
            .kerning(0.6)
            .tinted(.attention)
            .frame(maxWidth: .infinity, alignment: .leading)
            .accessibilityAddTraits(.isHeader)
            .accessibilityLabel(Self.words)
    }
}
