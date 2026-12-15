import AgentsKitCore
import SwiftUI

// The paper controls (#8720): buttons, links, rows' buttons, the selection row, the card edge and
// the sheet. Split from Paper.swift, which the Remote's widget compiles for its colours alone.

/// A small control on paper: raised capsule, hairline edge, a wash while pressed.
/// Replaces `.buttonStyle(.glass)`. It draws the sharpened look (`PaperSharpenedButton`,
/// #8720) on the Mac and, since #9232, on the Remote.
struct PaperButtonStyle<Outline: InsettableShape>: ButtonStyle {
    let outline: Outline
    /// The sharpened look's corners: `radius.control`, or `radius.card` for a card button.
    var sharpenedRadius: CGFloat = Paper.Radius.control
    /// Dimmed when it can't be used, as the prominent style is: a style of our own does
    /// not get the system's greying.
    @Environment(\.isEnabled) private var isEnabled
    @Environment(\.paperInteraction) private var interaction
    @Environment(\.paperBusy) private var busy

    func makeBody(configuration: Configuration) -> some View {
        if PaperSharpened.isOn {
            PaperSharpenedButton(configuration: configuration, kind: .standard,
                                 shape: RoundedRectangle(cornerRadius: sharpenedRadius),
                                 wraps: sharpenedRadius == Paper.Radius.card)
        } else {
            configuration.label
                .padding(.horizontal, 12)
                .padding(.vertical, 5)
                .background(configuration.isPressed || interaction == .pressed ? Paper.wash : Paper.raised, in: outline)
                .overlay(outline.paperButtonEdge(Paper.rule, lineWidth: 1))
                .contentShape(outline)
                .paperTapTarget()
                // A busy button is off (#9143) but not dimmed: it is working, not unusable.
                .opacity(isEnabled || busy?.isOn == true ? 1 : 0.4)
        }
    }
}

/// Whether the sharpened Paper look (epic #8718) draws: always, on the Mac (#8727) and on the
/// Remote (#9232, "iPhone and iPad (Approved, #9120)": one Paper, switched on for iOS). Today's
/// look goes in a later child of the Remote port epic #9231.
enum PaperSharpened {
    static let isOn = true
}

extension EnvironmentValues {
    /// A paper button that is working (`paperBusy`, #8720).
    @Entry var paperBusy: PaperBusy?
}

/// A sharpened paper button that is working: a spinner of 12 and the verb ("Adding…") in
/// place of its words, at the width of the wider of the two, so the button does not move.
struct PaperBusy: Equatable, Sendable {
    var isOn: Bool
    var verb: String
}

extension View {
    /// A paper button that can be busy (#8720): while `isOn`, it shows a spinner and `verb`
    /// and is off, so it takes no click and no key (a default button's Return, #9143); it is
    /// not dimmed, and its width stays. Make the place's other buttons off yourself.
    /// Only the sharpened look draws it; today's look shows the words as they are.
    func paperBusy(_ isOn: Bool, verb: String) -> some View {
        environment(\.paperBusy, PaperBusy(isOn: isOn, verb: verb))
            .disabled(isOn)
    }
}

/// The sharpened Paper look of a button (#8585, `docs/reference/design-system.md`, "Buttons
/// (Approved, #8585)"): 24 high (20 small, 28 large), `radius.control`, 0 × 10 padding,
/// `supporting` words. Standard: `raised` with a 1 pt `edge`, `wash` on hover, `selection`
/// pressed; destructive words in `tint.failure`, never a red fill. Prominent: the `accent`
/// fill with `on-accent` words, semibold. Off is dimmed; the system draws focus.
struct PaperSharpenedButton<Shape: InsettableShape>: View {
    enum Kind { case standard, prominent }

    let configuration: ButtonStyleConfiguration
    let kind: Kind
    let shape: Shape
    /// A card button: its words wrap, so its height is theirs.
    var wraps = false

    @Environment(\.isEnabled) private var isEnabled
    @Environment(\.paperInteraction) private var interaction
    @Environment(\.controlSize) private var controlSize
    @Environment(\.paperBusy) private var busy
    @State private var hovering = false

    private var isPressed: Bool { configuration.isPressed || interaction == .pressed }
    private var isHovered: Bool { hovering || interaction == .hover }
    private var isBusy: Bool { busy?.isOn == true }

    /// Regular 24; small 20 in a row, a table or a strip; large 28 for an empty state. On iPhone
    /// and iPad 44, and small 32 with a 44 hit area (`size.button.touch`, #9233).
    static func height(for size: ControlSize) -> CGFloat {
        Paper.Metrics.current.buttonHeight(for: size)
    }

    var body: some View {
        words
            .appText(.supporting)
            .fontWeight(kind == .prominent ? .semibold : nil)
            .foregroundStyle(ink)
            .multilineTextAlignment(wraps ? .leading : .center)
            .padding(.horizontal, 10)
            .padding(.vertical, wraps ? 5 : 0)
            // A minimum, so a large text size makes the button grow and never cuts its words.
            .frame(minHeight: Self.height(for: controlSize))
            .background(fill, in: shape)
            .overlay {
                if kind == .standard { shape.paperButtonEdge(Paper.edge, lineWidth: 1) }
            }
            .contentShape(shape)
            // The 44 pt tap on iPhone and iPad round a small button (#2897, #9233).
            .paperHitArea()
            .onHover { hovering = $0 }
            .animation(Paper.Motion.quick, value: isHovered)
            .opacity(isEnabled || isBusy ? 1 : 0.4)
            // A busy button is off (`paperBusy`, #9143), but draws as on: the system greys
            // `accentColor` in an off place, and the button is working, not unusable.
            .environment(\.isEnabled, isEnabled || isBusy)
    }

    /// The label, or while busy the spinner and the verb over it; both are always laid out,
    /// so the width is the wider one's and does not change.
    @ViewBuilder private var words: some View {
        if let busy {
            ZStack {
                configuration.label.opacity(busy.isOn ? 0 : 1)
                HStack(spacing: Paper.Space.xs) {
                    SyncedSpinner(diameter: 12, color: ink)
                    Text(busy.verb)
                }
                .opacity(busy.isOn ? 1 : 0)
                .accessibilityHidden(!busy.isOn)
            }
        } else {
            configuration.label
        }
    }

    private var ink: Color {
        switch kind {
        case .prominent: Paper.onAccent
        case .standard: configuration.role == .destructive ? (StateTint.failure.color ?? Paper.ink) : Paper.ink
        }
    }

    private var fill: Color {
        switch kind {
        case .prominent:
            isPressed ? Paper.accent.opacity(0.8) : isHovered ? Paper.accent.opacity(0.9) : Paper.accent
        case .standard:
            isPressed ? Paper.selection : isHovered ? Paper.wash : Paper.raised
        }
    }
}

extension InsettableShape {
    /// A paper button's edge (#5236): the stroke inside the shape, half a point in from it.
    /// A button often sits on a half point (a centred label, a card's padding), and the
    /// layer it draws in is cut at whole pixels, so a stroke drawn to the very edge lost
    /// its outer half pixel on the top and leading sides: a 1.5 pt accent edge showed 1 px
    /// there and 1.5 px on the others, as if cut off.
    func paperButtonEdge(_ colour: Color, lineWidth: CGFloat) -> some View {
        inset(by: Paper.buttonEdgeInset).strokeBorder(colour, lineWidth: lineWidth)
    }
}

extension Paper {
    /// How far a button's edge is drawn in from its shape: half a point, which covers the
    /// pixel cut on both a 1x and a 2x screen (#5236).
    static let buttonEdgeInset: CGFloat = 0.5
}

extension EnvironmentValues {
    /// Set on a row of small round paper buttons (a prompt bar's) so that each takes a tap
    /// of at least 44 pt on iOS, the HIG's minimum (#2897). The capsule is drawn at its
    /// own 32 pt; the space around it takes the tap too. The Mac is clicked, so it is unchanged.
    @Entry var paperTapTargets = false
}

extension View {
    /// A tap area of at least 44 pt around the paper button, while `paperTapTargets` is set on iOS.
    fileprivate func paperTapTarget() -> some View {
        modifier(PaperTapTarget())
    }
}

private struct PaperTapTarget: ViewModifier {
    @Environment(\.paperTapTargets) private var isOn

    func body(content: Content) -> some View {
        #if os(iOS)
        if isOn {
            content
                .frame(minWidth: 44, minHeight: 44)
                .contentShape(Rectangle())
        } else {
            content
        }
        #else
        content
        #endif
    }
}

extension ButtonStyle where Self == PaperButtonStyle<Capsule> {
    static var paper: Self { PaperButtonStyle(outline: Capsule()) }
}

/// `.paper` with a card's corners rather than round ends, for a button whose label
/// wraps onto several lines: a capsule that tall cuts into the text at its corners.
extension ButtonStyle where Self == PaperButtonStyle<RoundedRectangle> {
    static var paperCard: Self {
        PaperButtonStyle(outline: RoundedRectangle(cornerRadius: Paper.Radius.card), sharpenedRadius: Paper.Radius.card)
    }
}

/// The one control on a card that is the answer, and the picked choice in a question
/// card: raised paper, the accent in its text and a 1.5 pt edge, bold (Paper v2, #4977).
/// Colour never fills it: the old accent fill under the ground's colour read as white on
/// a light blue in the dark. Replaces `.buttonStyle(.glassProminent)`.
/// The sharpened look (the Mac, #8720, and the Remote, #9232) is the `accent` fill with
/// `on-accent` words instead.
struct PaperProminentButtonStyle<Outline: InsettableShape>: ButtonStyle {
    let outline: Outline
    /// The sharpened look's corners: `radius.control`, or `radius.card` for a card button.
    var sharpenedRadius: CGFloat = Paper.Radius.control
    @Environment(\.isEnabled) private var isEnabled
    @Environment(\.paperInteraction) private var interaction
    @Environment(\.paperBusy) private var busy

    func makeBody(configuration: Configuration) -> some View {
        if PaperSharpened.isOn {
            PaperSharpenedButton(configuration: configuration, kind: .prominent,
                                 shape: RoundedRectangle(cornerRadius: sharpenedRadius),
                                 wraps: sharpenedRadius == Paper.Radius.card)
        } else {
            today(configuration)
        }
    }

    private func today(_ configuration: Configuration) -> some View {
        configuration.label
            .foregroundStyle(Paper.accent)
            .fontWeight(.semibold)
            // `.paper`'s padding, so a prominent button beside plain ones — send next
            // to attach and dictate — is the same size as they are.
            .padding(.horizontal, 12)
            .padding(.vertical, 5)
            .background(configuration.isPressed || interaction == .pressed ? Paper.wash : Paper.raised, in: outline)
            .overlay(outline.paperButtonEdge(Paper.accent, lineWidth: 1.5))
            .opacity(isEnabled || busy?.isOn == true ? 1 : 0.4)
            .contentShape(outline)
            .paperTapTarget()
    }
}

extension ButtonStyle where Self == PaperProminentButtonStyle<Capsule> {
    static var paperProminent: Self { PaperProminentButtonStyle(outline: Capsule()) }
}

/// `.paperProminent` with a card's corners, as `.paperCard` is to `.paper`.
extension ButtonStyle where Self == PaperProminentButtonStyle<RoundedRectangle> {
    static var paperProminentCard: Self {
        PaperProminentButtonStyle(outline: RoundedRectangle(cornerRadius: Paper.Radius.card),
                                  sharpenedRadius: Paper.Radius.card)
    }
}

/// The words of a menu button on the sharpened look (#8720): the words and a `chevron-down`
/// of 12. Use it as a `Menu`'s label with `.paperMenu()`.
struct PaperMenuLabel: View {
    let title: String

    init(_ title: String) { self.title = title }

    var body: some View {
        HStack(spacing: Paper.Space.xs) {
            Text(title)
            Image(icon: "chevron.down").appText(.fine).frame(width: 12, height: 12)
        }
    }
}

extension View {
    /// A `Menu` drawn as a paper button (#8720), with a `PaperMenuLabel` as its label: "Later ▾".
    func paperMenu() -> some View {
        menuStyle(.button).menuIndicator(.hidden).buttonStyle(.paper).fixedSize()
    }
}

/// A split button on the sharpened look (#8720): the primary action and a menu of its other
/// forms, in one accent fill with a rule between them ("Approve ▸ Approve for This Session").
struct PaperSplitButton<MenuItems: View>: View {
    let title: String
    let action: () -> Void
    let menuLabel: String
    @ViewBuilder var menu: MenuItems

    init(_ title: String, menuLabel: String, action: @escaping () -> Void, @ViewBuilder menu: () -> MenuItems) {
        self.title = title
        self.menuLabel = menuLabel
        self.action = action
        self.menu = menu()
    }

    var body: some View {
        HStack(spacing: 0) {
            Button(title, action: action)
                .buttonStyle(PaperSplitPartStyle(edge: .leading))
            Rectangle().fill(Paper.onAccent.opacity(0.4)).frame(width: 1)
                .accessibilityHidden(true)
            Menu { menu } label: {
                Image(icon: "chevron.down").appText(.fine).frame(width: 12, height: 12)
            }
            .menuStyle(.button).menuIndicator(.hidden)
            .buttonStyle(PaperSplitPartStyle(edge: .trailing))
            .accessibilityLabel(menuLabel)
        }
        .fixedSize()
    }
}

/// One side of a `PaperSplitButton`: the prominent look, rounded on its own side only.
private struct PaperSplitPartStyle: ButtonStyle {
    let edge: HorizontalEdge

    func makeBody(configuration: Configuration) -> some View {
        let r = Paper.Radius.control
        let corners = edge == .leading
            ? RectangleCornerRadii(topLeading: r, bottomLeading: r)
            : RectangleCornerRadii(bottomTrailing: r, topTrailing: r)
        PaperSharpenedButton(configuration: configuration, kind: .prominent,
                             shape: UnevenRoundedRectangle(cornerRadii: corners))
    }
}

extension View {
    /// Keep the row label's hit area and selection treatment when a Button opens the row.
    /// `pressed`: a list row on the Remote shows the wash while a tap opens it (lists.md section 3);
    /// the Mac's list draws the selection, so there the row stays plain.
    @ViewBuilder func paperRowButton(pressed: Bool = false) -> some View {
        if pressed {
            buttonStyle(PaperPressedRowStyle())
        } else {
            buttonStyle(.plain)
        }
    }

    /// An inline link with a local action, such as opening a pane or showing more rows. iOS has
    /// no link style: there it is a borderless button, which draws its label in the tint.
    @ViewBuilder func paperLink() -> some View {
        #if os(macOS)
        buttonStyle(.link)
        #else
        buttonStyle(.borderless)
        #endif
    }

    /// An icon control keeps its own label, hit area and accessibility modifiers. On the Mac it
    /// is a `PaperIconButtonStyle` (#8721): `isOn` draws a toggle that is on; `.inField` keeps
    /// the plain look for a glyph inside a field or a chip.
    func paperIconButton(_ look: PaperIconButtonLook = .plain, isOn: Bool = false) -> some View {
        modifier(PaperIconButtonModifier(look: look, isOn: isOn))
    }

    /// For buttons that share one Form or List row (#2065). On iOS a tap anywhere in a row with
    /// automatic-style buttons fires every one of them, so here each is borderless and takes only
    /// its own taps. A Mac row takes no taps, so its buttons stay as they are.
    @ViewBuilder func rowButtons() -> some View {
        #if os(macOS)
        self
        #else
        buttonStyle(.borderless)
        #endif
    }

    /// The answer buttons on a sidebar card (join, link, sign-in, cap): small on the Mac, and
    /// at least 44 pt on iOS, so a mis-tap does not deny a machine, a link or a sign-in (#2078).
    @ViewBuilder func cardButtons() -> some View {
        #if os(macOS)
        controlSize(.small)
        #else
        // A card's button is `size.button.touch` (44) high (#9233).
        controlSize(.large).environment(\.paperTapTargets, true)
        #endif
    }
}

/// A list row's button that shows the wash while pressed on iOS, out to the row's insets.
struct PaperPressedRowStyle: ButtonStyle {
    func makeBody(configuration: Configuration) -> some View {
        #if os(iOS)
        configuration.label
            .background((configuration.isPressed ? Paper.wash : Color.clear).padding(.horizontal, -16).padding(.vertical, -4))
        #else
        configuration.label
        #endif
    }
}

/// How `.paperIconButton()` draws on the Remote, and `.inField` on the Mac too.
enum PaperIconButtonLook {
    case plain
    case borderless
    /// A glyph that is part of a field, a chip, a tab or a picture (a search field's clear, a
    /// label's remove, a tab's close, an image's arrow): it keeps the plain look on the Mac,
    /// as it is not an icon button of its own.
    case inField
}

private struct PaperIconButtonModifier: ViewModifier {
    let look: PaperIconButtonLook
    let isOn: Bool

    func body(content: Content) -> some View {
        if PaperSharpened.isOn, look != .inField {
            content.buttonStyle(PaperIconButtonStyle(isOn: isOn))
        } else if look == .borderless {
            content.buttonStyle(.borderless)
        } else {
            content.buttonStyle(.plain)
        }
    }
}

/// An icon-only button on the sharpened Paper look (#8721; `docs/reference/design-system.md`,
/// "Buttons (Approved, #8585)"): the icon 16 in 28 × 28, or 24 × 24 at the small control size
/// (in a row), `secondary`; `wash` on hover, `selection` pressed; a toggle that is on has
/// `selection` and an `accent` icon. Off is dimmed; the system draws focus. A wider label (an
/// icon and words) keeps 6 pt each side. Use `PaperIconButton`, or `.paperIconButton()` on a
/// button that has its own label and help tag.
struct PaperIconButtonStyle: ButtonStyle {
    var isOn = false

    func makeBody(configuration: Configuration) -> some View {
        PaperIconButtonBody(configuration: configuration, isOn: isOn)
    }
}

private struct PaperIconButtonBody: View {
    let configuration: ButtonStyleConfiguration
    let isOn: Bool

    @Environment(\.isEnabled) private var isEnabled
    @Environment(\.paperInteraction) private var interaction
    @Environment(\.controlSize) private var controlSize
    @State private var hovering = false

    private var isPressed: Bool { configuration.isPressed || interaction == .pressed }
    private var isHovered: Bool { hovering || interaction == .hover }

    /// 28 on its own (the toolbar, a pane's bar); 24 small, in a row. On iPhone and iPad 44, and
    /// small 32 with a 44 hit area (#9233).
    static func side(for size: ControlSize) -> CGFloat {
        Paper.Metrics.current.iconButton(for: size)
    }

    var body: some View {
        let side = Self.side(for: controlSize)
        let shape = RoundedRectangle(cornerRadius: Paper.Radius.control)
        configuration.label
            .glyph(size: 16)
            .foregroundStyle(isOn ? Paper.accent : Paper.secondary)
            .padding(.horizontal, 6)
            .frame(minWidth: side, minHeight: side)
            .background(fill, in: shape)
            .contentShape(shape)
            .paperHitArea()
            .onHover { hovering = $0 }
            .animation(Paper.Motion.quick, value: isHovered)
            .opacity(isEnabled ? 1 : 0.4)
    }

    private var fill: Color {
        if isPressed || isOn { return Paper.selection }
        return isHovered ? Paper.wash : .clear
    }
}

/// An icon-only button (#8721): it always has a label, which VoiceOver reads, and a help tag
/// that says the label and its key ("Close (⌘W)"). Drawn with `.paperIconButton()`: the
/// sharpened look on the Mac, today's plain look on the Remote. `isOn` is a toggle's state.
struct PaperIconButton: View {
    let title: String
    let icon: String
    var shortcut: KeyboardShortcut?
    var isOn = false
    var look: PaperIconButtonLook = .plain
    let action: () -> Void

    init(_ title: String, icon: String, shortcut: KeyboardShortcut? = nil, isOn: Bool = false,
         look: PaperIconButtonLook = .plain, action: @escaping () -> Void) {
        self.title = title
        self.icon = icon
        self.shortcut = shortcut
        self.isOn = isOn
        self.look = look
        self.action = action
    }

    /// The help tag: the label, and the key when there is one.
    var help: String {
        guard let shortcut else { return title }
        return "\(title) (\(shortcut.glyphs))"
    }

    var body: some View {
        Button(action: action) {
            Label(title, icon: icon).labelStyle(.iconOnly)
        }
        .paperIconButton(look, isOn: isOn)
        .help(help)
        .keyboardShortcut(shortcut)
        .accessibilityAddTraits(isOn ? .isSelected : [])
    }
}

extension View {
    /// A window toolbar's icon button (#8866). On the Mac it is a `PaperIconButtonStyle`,
    /// icon only: the icon in 28 × 28, `wash` on hover, `selection` pressed, and `isOn` for a
    /// toggle that is on. Put `.paperToolbarBackground` on its toolbar item too, so the
    /// system's glass does not draw under it. On the Remote the system draws the button. Keep
    /// its `Image(toolbarIcon:)`: AppKit draws a toolbar item's asset symbol empty (#4976).
    func paperToolbarButton(isOn: Bool = false) -> some View {
        modifier(PaperToolbarButtonModifier(isOn: isOn))
    }
}

private struct PaperToolbarButtonModifier: ViewModifier {
    let isOn: Bool

    func body(content: Content) -> some View {
        if PaperSharpened.isOn {
            content
                .labelStyle(.iconOnly)
                .buttonStyle(PaperIconButtonStyle(isOn: isOn))
                .accessibilityAddTraits(isOn ? .isSelected : [])
        } else {
            content
        }
    }
}

extension ToolbarContent {
    /// On the Mac the toolbar item has no shared glass background, so its
    /// `paperToolbarButton()`s draw on the window's paper (#8866). On the Remote the system
    /// draws the glass.
    func paperToolbarBackground() -> some ToolbarContent {
        PaperToolbarBackground(content: self)
    }
}

private struct PaperToolbarBackground<Content: ToolbarContent>: ToolbarContent {
    let content: Content

    var body: some ToolbarContent {
        content.sharedBackgroundVisibility(PaperSharpened.isOn ? .hidden : .automatic)
    }
}

/// A picked sidebar row (Paper v2, #4977, #4993): the selection grey with a 3px bar in the
/// accent at its leading edge, inset as the system's sidebar selection is. The row's text
/// stays ink. The Mac's sidebar and the Remote's both draw it, in place of the system's
/// accent fill. Every chosen row draws it (#8613): the sidebars, the settings rails, the
/// Command Menu and Events. `inset` is how far it sits in from the row's edges: the system's
/// sidebar inset in a `List`, none where the row's own frame is already inset (a rail).
struct PaperSelectionRow: View {
    var inset: CGFloat = 10

    var body: some View {
        // The bar is clipped to the row's rounded shape, so its top and bottom follow the
        // row's corners (#5237). A 3px shape cannot have a 7px corner of its own: SwiftUI
        // makes its radius 1.5, and the bar was a straight line past the row's curve.
        Paper.selection
            .overlay(alignment: .leading) {
                Paper.accent.frame(width: 3)
            }
            .clipShape(RoundedRectangle(cornerRadius: Paper.Radius.control))
            .padding(.horizontal, inset)
    }
}

/// The tinted edge of a card (#5669; `docs/reference/design-system.md`, "Edges"): a 3 pt
/// band of the card's own rounded shape at its leading side, so it follows the corners and
/// thins to nothing round them. It is the card's shape less the same shape moved 3 pt in,
/// which is what the web's `box-shadow: inset 3px 0 0` draws. A 3 pt bar cannot have the
/// card's radius, so a bar was a straight line that stopped short of the curved border.
struct PaperEdge: Shape {
    var cornerRadius: CGFloat
    var width: CGFloat = 3

    func path(in rect: CGRect) -> Path {
        let card = RoundedRectangle(cornerRadius: cornerRadius).path(in: rect)
        return card.subtracting(card.offsetBy(dx: width, dy: 0))
    }
}

extension View {
    /// Draws `PaperEdge` in `color` over the card, on its leading side in either direction.
    /// Put it after the card's border, so the edge is on top of it.
    func paperEdge(_ color: Color?, cornerRadius: CGFloat) -> some View {
        overlay {
            if let color {
                PaperEdge(cornerRadius: cornerRadius)
                    .fill(color)
                    .flipsForRightToLeftLayoutDirection(true)
                    .accessibilityHidden(true)
            }
        }
    }
}

/// A sheet laid out the same way every time (#8585, #8755): the title (action + object, in
/// sentence case), the body, a sheet note when there is one, then the foot: one link on the
/// left, Cancel, then the primary. Give Cancel `.keyboardShortcut(.cancelAction)` (Esc and ⌘.)
/// and the primary `.keyboardShortcut(.defaultAction)` (Return).
///
/// States: busy (`busy`: the body is off; the primary shows its verb with `.paperBusy`);
/// failed (`note` with the failure tone: the body and its choices stay, the primary says
/// Try Again); warning (`note` with the warning tone: the primary says what will happen).
///
/// On iPhone and iPad (#9234; `docs/reference/design-system.md`, "Sheets and Settings") the
/// sheet is the platform's: an inline title in its own bar, Cancel top left and the primary top
/// right (a spinner in its place while busy), the note and the link at the foot, on Paper's
/// ground. `size` gives its detents, and on iPad its form sheet's width. Give a sheet that has
/// a primary `PaperSheetPrimary` (the `primary:` initializer), so the bar can place it; it is
/// the same Cancel and primary on the Mac.
struct PaperSheet<Content: View, Actions: View, FootLink: View>: View {
    let title: String
    /// The sheet note above the foot: why the action failed, or a warning about it.
    var note: PaperSheetNote?
    /// The action is running: the body takes no input until it ends.
    var busy = false
    /// How big it opens on iPhone and iPad; the Mac sets its own width.
    var size: PaperSheetSize = .form
    /// Cancel and the primary, when given as values (the `primary:` initializer).
    var primary: PaperSheetPrimary?
    /// Cancel's action; nil dismisses the sheet.
    var cancel: (@MainActor () -> Void)?
    @ViewBuilder var content: Content
    @ViewBuilder var actions: Actions
    /// The foot's one link on the left: help, Back, or a way to say not now (`AskDecline`).
    @ViewBuilder var link: FootLink

    @Environment(\.dismiss) private var dismiss

    init(title: String, note: PaperSheetNote? = nil, busy: Bool = false, size: PaperSheetSize = .form,
         @ViewBuilder content: () -> Content, @ViewBuilder actions: () -> Actions,
         @ViewBuilder link: () -> FootLink) {
        self.title = title
        self.note = note
        self.busy = busy
        self.size = size
        self.content = content()
        self.actions = actions()
        self.link = link()
    }

    var body: some View {
        #if os(iOS)
        touchBody
        #else
        pointerBody
        #endif
    }

    private func cancelNow() {
        if let cancel { cancel() } else { dismiss() }
    }

    /// The Mac's sheet: title, body, note, then the foot.
    private var pointerBody: some View {
        VStack(alignment: .leading, spacing: Paper.Space.m) {
            Text(title).appText(.reading).fontWeight(.semibold)
                .accessibilityAddTraits(.isHeader)
            content
                .disabled(busy)
            if let note {
                SheetNote(tone: note.tone, text: note.text, reservesSpace: false)
                    .paperSheetNoteWell()
            }
            HStack(spacing: Paper.Space.s) {
                link
                Spacer(minLength: 0)
                if let primary {
                    Button("Cancel") { cancelNow() }
                        .keyboardShortcut(.cancelAction)
                        .disabled(busy)
                    Button(primary.title(failed: note?.tone == .failure)) { primary.action() }
                        .buttonStyle(.paperProminent)
                        .keyboardShortcut(.defaultAction)
                        .disabled(!primary.isEnabled)
                        .paperBusy(busy, verb: primary.busyVerb)
                } else {
                    actions
                }
            }
            // Every action is a paper button; the primary one sets `.paperProminent` itself.
            .buttonStyle(.paper)
        }
        .padding(Paper.Space.xl)
    }

    #if os(iOS)
    /// The iPhone's and iPad's sheet (#9234): the bar holds the title, Cancel and the primary.
    private var touchBody: some View {
        NavigationStack {
            content
                .disabled(busy)
                .safeAreaInset(edge: .bottom, spacing: 0) { touchFoot }
                .navigationTitle(title)
                .navigationBarTitleDisplayMode(.inline)
                .toolbar {
                    if let primary {
                        ToolbarItem(placement: .cancellationAction) {
                            Button("Cancel", role: .cancel) { cancelNow() }
                                .disabled(busy)
                        }
                        ToolbarItem(placement: .confirmationAction) {
                            if busy {
                                ProgressView()
                                    .accessibilityLabel(primary.busyVerb)
                            } else {
                                Button(primary.title(failed: note?.tone == .failure)) { primary.action() }
                                    .disabled(!primary.isEnabled)
                            }
                        }
                    }
                }
        }
        // A sheet that is working is not pulled away: what it does would go on unseen.
        .interactiveDismissDisabled(busy)
        .presentationDetents(size.detents)
        .presentationSizing(PaperFormSheetSizing(width: size.formWidth))
        .paperSheet()
    }

    /// The note, the link and, with no `primary`, the sheet's own actions, over the home indicator.
    @ViewBuilder private var touchFoot: some View {
        let hasActions = primary == nil && ObjectIdentifier(Actions.self) != ObjectIdentifier(EmptyView.self)
        let hasLink = ObjectIdentifier(FootLink.self) != ObjectIdentifier(EmptyView.self)
        if note != nil || hasActions || hasLink {
            VStack(alignment: .leading, spacing: Paper.Space.s) {
                if let note {
                    SheetNote(tone: note.tone, text: note.text, reservesSpace: false)
                        .paperSheetNoteWell()
                }
                if hasActions || hasLink {
                    HStack(spacing: Paper.Space.s) {
                        link
                        Spacer(minLength: 0)
                        if primary == nil { actions }
                    }
                    .buttonStyle(.paper)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .paperPageEdge()
            .padding(.vertical, Paper.Space.s)
            .background(Paper.ground)
        }
    }
    #endif
}

extension PaperSheet where FootLink == EmptyView {
    /// A sheet with no link in its foot.
    init(title: String, note: PaperSheetNote? = nil, busy: Bool = false, size: PaperSheetSize = .form,
         @ViewBuilder content: () -> Content, @ViewBuilder actions: () -> Actions) {
        self.init(title: title, note: note, busy: busy, size: size, content: content, actions: actions) { EmptyView() }
    }
}

extension PaperSheet where Actions == EmptyView {
    /// A sheet whose foot is Cancel and `primary` (#9234): on the Mac at the foot's right, on
    /// iPhone and iPad in the bar (Cancel top left, the primary top right). The primary says
    /// Try Again while the note is a failure, and shows its busy verb while `busy`.
    init(title: String, note: PaperSheetNote? = nil, busy: Bool = false, size: PaperSheetSize = .form,
         primary: PaperSheetPrimary, cancel: (@MainActor () -> Void)? = nil,
         @ViewBuilder content: () -> Content, @ViewBuilder link: () -> FootLink) {
        self.init(title: title, note: note, busy: busy, size: size, content: content, actions: { EmptyView() }, link: link)
        self.primary = primary
        self.cancel = cancel
    }
}

extension PaperSheet where Actions == EmptyView, FootLink == EmptyView {
    /// A sheet whose foot is Cancel and `primary`, with no link.
    init(title: String, note: PaperSheetNote? = nil, busy: Bool = false, size: PaperSheetSize = .form,
         primary: PaperSheetPrimary, cancel: (@MainActor () -> Void)? = nil,
         @ViewBuilder content: () -> Content) {
        self.init(title: title, note: note, busy: busy, size: size, primary: primary, cancel: cancel,
                  content: content) { EmptyView() }
    }
}

/// A sheet's primary action (#9234): its words, the verb it shows while it works, and whether
/// it can be pressed. A failed sheet's primary says Try Again (#8755).
struct PaperSheetPrimary {
    var title: String
    /// What it shows while the sheet is busy: "Creating…".
    var busyVerb: String
    var isEnabled = true
    var action: @MainActor () -> Void

    static let tryAgain = "Try Again"

    /// The words on the button: Try Again after a failure, else its own.
    func title(failed: Bool) -> String { failed ? Self.tryAgain : title }
}

/// How big a sheet opens on iPhone and iPad (#9234; `docs/reference/design-system.md`,
/// "Sheets and Settings"): medium for one question, large for a form or settings. On iPad
/// (regular width) a form sheet at `sheet-width.regular` (520) or `sheet-width.wide` (640).
enum PaperSheetSize: CaseIterable, Sendable {
    /// One question or a short choice: opens at the medium detent, and pulls up to large.
    case question
    /// A form or settings: the large detent; 520 on iPad.
    case form
    /// A list or a long form (a picker of many, Settings): the large detent; 640 on iPad.
    case wide

    /// Whether it opens at the medium detent (else large).
    var opensAtMedium: Bool { self == .question }

    /// The width of its form sheet on iPad.
    var formWidth: CGFloat {
        switch self {
        case .question, .form: Paper.SheetWidth.regular
        case .wide: Paper.SheetWidth.wide
        }
    }

    #if os(iOS)
    /// The detents it may take; the first is where it opens.
    var detents: Set<PresentationDetent> { opensAtMedium ? [.medium, .large] : [.large] }
    #endif
}

#if os(iOS)
/// A form sheet of a set width on iPad (#9234): the system's form sheet height, the width from
/// `PaperSheetSize`. In a compact width the system's sheet takes the whole width as before.
struct PaperFormSheetSizing: PresentationSizing {
    let width: CGFloat

    func proposedSize(for root: PresentationSizingRoot, context: PresentationSizingContext) -> ProposedViewSize {
        var size = FormPresentationSizing.form.proposedSize(for: root, context: context)
        size.width = width
        return size
    }
}

extension View {
    /// A sheet of the Remote's own (a `NavigationStack` with its bar) at `size` (#9234): its
    /// detents, its form sheet's width on iPad, and Paper's ground.
    func paperSheet(_ size: PaperSheetSize) -> some View {
        presentationDetents(size.detents)
            .presentationSizing(PaperFormSheetSizing(width: size.formWidth))
            .paperSheet()
    }
}
#endif

/// A `PaperSheet`'s note above its foot (#8755): a failure (the choices stay, the primary says
/// Try Again) or a warning (the primary says what will happen).
struct PaperSheetNote: Equatable, Sendable {
    var tone: MessageTone
    var text: String

    static func failure(_ text: String) -> Self { Self(tone: .failure, text: text) }
    static func warning(_ text: String) -> Self { Self(tone: .warning, text: text) }
    /// A failure when there is one, else nothing.
    static func failure(ifAny text: String?) -> Self? { text.map { Self(tone: .failure, text: $0) } }
}

private extension View {
    /// The sheet note's well (#8585): `well`, a `rule` edge, `radius.control`.
    func paperSheetNoteWell() -> some View {
        padding(.horizontal, Paper.Space.s)
            .padding(.vertical, Paper.Space.xs)
            .background(Paper.well, in: RoundedRectangle(cornerRadius: Paper.Radius.control))
            .overlay(RoundedRectangle(cornerRadius: Paper.Radius.control).strokeBorder(Paper.rule, lineWidth: 1))
    }
}
