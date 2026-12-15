import SwiftUI
#if os(macOS)
import AppKit
#else
import UIKit
#endif

/// The app's surfaces: what the page is printed on, and the few ways a thing sits on it.
///
/// The theme is paper, version 2 (`specs/4926-paper-v2/spec.md`). Most of what this app
/// shows is prose — a report, a transcript, a document an agent is writing — so the ground
/// is warm near-white rather than pure white, the ink is a deep charcoal (17:1) rather than
/// pure black, and a list is rows under rules rather than a stack of glass cards. Lines, not
/// shading: a rule sets things apart, nothing on the page casts a shadow, and only what
/// floats over it (a menu, the prompt bar, a toast, a sheet) has a short one. Flat, with
/// light greys one small step from the page, and no gradients.
///
/// `StateTint` still owns the three state colours and `TextStep` the sizes. This owns
/// everything else a surface is drawn in, so no view picks a background of its own.
///
///     TOKEN      LIGHT     DARK      FOR
///     ground     #FCFBF9   #1A1A19   the page every column sits on
///     sidebar    #F8F7F4   #171716   the folders column, one small step from the page
///     raised     #FFFFFF   #212120   cards, the prompt bar, menus, sheets
///     well       #F6F5F2   #262625   what is set into the page: code, your own message
///     wash       #F1F0EC   #2E2E2C   hover; a pressed quiet button
///     rule       #D6D2C9   #3D3D3A   the line that sets things apart, 1.5:1
///     edge       #7D786E   #85817A   a field's, checkbox's or toggle's edge, 3:1 or more
///     ink        #1A1918   #F4F2ED   text, icons
///     secondary  #4A4741   #BDB9B0   second lines, speakers, section headings
///     tertiary   #625E57   #A29E95   timestamps, counts, placeholders
///     accent     #1A52C0   #86B4FF   the icon's cobalt (#156, #695): links, focus, the chosen
///                                    control; `Color.accentColor`, from the asset
///     issue      #0C6278   #73CBE0   a session label naming an issue, `#12` (#2958)
///     pull       #6C3CAE   #BEA3F2   a session label naming a pull request, `P#12` (#2958)
///     line…      pale      deep      a state's line: accent, attention, vouched, failure
///     forge…    GitHub's  own       an item's state on its forge (Work; #4618), below
///
/// `design/tokens.json` holds every value here, and `DesignTokensTests` fails when one
/// differs. Code's ink is `Packages/CodeText/Sources/CodeText/InkValues.swift`'s.
enum Paper {
    static let ground = Color(light: 0xFCFBF9, dark: 0x1A1A19)
    static let sidebar = Color(light: 0xF8F7F4, dark: 0x171716)
    /// The section rail (#8719): a step darker than the sidebar, with a rule between them.
    /// Every text colour is 4.5:1 or more on it.
    static let rail = Color(light: 0xF3F2EE, dark: 0x141413)
    static let raised = Color(light: 0xFFFFFF, dark: 0x212120)
    static let well = Color(light: 0xF6F5F2, dark: 0x262625)
    static let wash = Color(light: 0xF1F0EC, dark: 0x2E2E2C)
    static let rule = Color(light: 0xD6D2C9, dark: 0x3D3D3A)
    /// A control's edge (a field, a checkbox, a toggle's track): 3:1 or more on every
    /// surface, so a control can be found (WCAG 1.4.11). A rule is for setting apart.
    static let edge = Color(light: 0x7D786E, dark: 0x85817A)
    static let ink = Color(light: 0x1A1918, dark: 0xF4F2ED)
    /// Text a step quieter than ink, opaque so it is 4.5:1 or more on every surface, the
    /// selection too: a row's second line, a speaker, a section heading.
    static let secondary = Color(light: 0x4A4741, dark: 0xBDB9B0)
    /// Quieter still, and still 4.5:1 or more: timestamps, counts, placeholders.
    static let tertiary = Color(light: 0x625E57, dark: 0xA29E95)
    /// The picked row, with a bar in the accent at its edge.
    static let selection = Color(light: 0xEBE9E4, dark: 0x363633)
    /// The cobalt, from the asset catalogue rather than a hex here, so a control and
    /// the system's own focus rings and selections agree. The one place a view reaches it.
    static let accent = Color.accentColor
    /// The words on the accent's fill (#8719): the primary button. White on the light
    /// cobalt, the ink on the dark one, so it is 4.5:1 or more in both.
    static let onAccent = Color(light: 0xFFFFFF, dark: 0x1A1918)
    /// A label chip's hue by what the label names (`SessionLabel.Kind`, #2958): not the
    /// state tints, so a label never reads as a session needing someone or failing.
    static let issue = Color(light: 0x0C6278, dark: 0x73CBE0)
    static let pull = Color(light: 0x6C3CAE, dark: 0xBEA3F2)

    /// A state's line (`design/tokens.json`'s `color.line`): a state shows its colour in
    /// its text, its icon and this line, never in a fill.
    static let lineAccent = Color(light: 0xA9C2EE, dark: 0x3D5687)
    static let lineAttention = Color(light: 0xE3D196, dark: 0x615326)
    static let lineWarning = Color(light: 0xEBBF9F, dark: 0x6B4A33)
    static let lineVouched = Color(light: 0xA9D3BB, dark: 0x36614D)
    static let lineFailure = Color(light: 0xEEB0B3, dark: 0x6B3A3D)

    static let priorityUrgent = Color(light: 0x8C2354, dark: 0xF0A0C5)
    static let linePriorityUrgent = Color(light: 0xD9A1BA, dark: 0x79445E)
    static let priorityLowest = Color(light: 0x426172, dark: 0xA5BDCA)
    static let linePriorityLowest = Color(light: 0xB5C5CE, dark: 0x455B67)

    /// An item's state on its forge, in GitHub's own colours (`specs/4328-work-look/parts.md`,
    /// `design/tokens.json`'s `color.forge`): the forge's state, not the app's, which is
    /// `StateTint`'s. Work draws them; the glyph or the words always go with the colour.
    static let forgeOpen = Color(light: 0x1A7F37, dark: 0x3FB950)
    static let forgeDone = Color(light: 0x8250DF, dark: 0xA371F7)
    static let forgeDraft = Color(light: 0x6E7781, dark: 0x8B949E)
    static let forgeClosed = Color(light: 0xCF222E, dark: 0xF85149)
    /// The forge's amber: an item that waits on someone, a check that still runs.
    static let forgeWaiting = Color(light: 0x9A6700, dark: 0xD29922)
    /// A notice in the amber: its fill and its edge.
    static let forgeWaitingWash = Color(light: 0xFFF8C5, dark: 0x2F2A1A)
    static let forgeWaitingRule = Color(light: 0xD4A72C, dark: 0x6B5A1E)
    /// The near-black disc under a connector's letters (GH, GL) in its set-up sheet.
    static let forgeMark = Color(light: 0x212121, dark: 0x212121)
    /// A state chip's fill under white words, GitHub's state label, as the web page draws it.
    static let forgeFillOpen = Color(light: 0x1F883D, dark: 0x238636)
    static let forgeFillDone = Color(light: 0x8250DF, dark: 0x8957E5)
    static let forgeFillClosed = Color(light: 0xCF222E, dark: 0xDA3633)
    static let forgeFillDraft = Color(light: 0x59636E, dark: 0x6E7681)

    /// A diff's added and removed lines (`design/tokens.json`'s `color.diff`, #5474): the
    /// line's wash, the bar at its edge, and the mark on the words that changed. The + and −
    /// signs always go with the colour.
    static let diffAddedWash = Color(light: 0xE6FFEC, dark: 0x1D2E1F)
    static let diffAddedBar = Color(light: 0x4AC26B, dark: 0x2EA043)
    static let diffAddedWord = Color(light: 0xABF2BC, dark: 0x22502A)
    static let diffRemovedWash = Color(light: 0xFFEBE9, dark: 0x3B2220)
    static let diffRemovedBar = Color(light: 0xFF8182, dark: 0xF85149)
    static let diffRemovedWord = Color(light: 0xFFCECB, dark: 0x73302C)

    /// A feature's colour on Work ▸ Timeline (`design/tokens.json`'s `color.timeline.feature`,
    /// #8618): the system hues as the light appearance draws them; grey for an epic with none.
    /// A feature is not a state. The pane darkens each until white text on it has 4.5:1.
    static let timelineBlue = Color(light: 0x007AFF, dark: 0x007AFF)
    static let timelinePurple = Color(light: 0xAF52DE, dark: 0xAF52DE)
    static let timelinePink = Color(light: 0xFF2D55, dark: 0xFF2D55)
    static let timelineOrange = Color(light: 0xFF9500, dark: 0xFF9500)
    static let timelineGreen = Color(light: 0x34C759, dark: 0x34C759)
    static let timelineTeal = Color(light: 0x30B0C7, dark: 0x30B0C7)
    static let timelineIndigo = Color(light: 0x5856D6, dark: 0x5856D6)
    static let timelineMint = Color(light: 0x00C7BE, dark: 0x00C7BE)
    static let timelineBrown = Color(light: 0xA2845E, dark: 0xA2845E)
    static let timelineCyan = Color(light: 0x32ADE6, dark: 0x32ADE6)
    static let timelineRed = Color(light: 0xFF3B30, dark: 0xFF3B30)
    static let timelineGrey = Color(light: 0x8E8E93, dark: 0x8E8E93)

    /// A chart's series (`design/tokens.json`'s `color.chart`, #8719): `chart1` for every
    /// one-series chart and Input, `chart2` Output, `chart3` cache writes. `chart3` is under
    /// 3:1 on the ground in light, so its chart has a legend and a table view.
    static let chart1 = Color(light: 0x2A78D6, dark: 0x3987E5)
    static let chart2 = Color(light: 0xEB6834, dark: 0xD95926)
    static let chart3 = Color(light: 0x1BAF7A, dark: 0x199E70)

    /// Corner radii: a chart's bar, code, row (a row, the rail's chosen item; #8719),
    /// control (chips, rail), card (rows, wells), and a pill for a state badge.
    enum Radius {
        static let bar: CGFloat = 2
        static let code: CGFloat = 5
        static let row: CGFloat = 6
        /// A row and the rail's chosen item on iPhone and iPad (#9123).
        static let rowTouch: CGFloat = 10
        static let control: CGFloat = 7
        static let card: CGFloat = 10
        static let floating: CGFloat = 16
        static let pill: CGFloat = 99
    }

    /// Padding and gaps (#8608): steps of 4. Use the step the design system's Space table
    /// names, or the nearest one, not a number of the screen's own.
    enum Space {
        /// Between an icon and its words; inside a chip.
        static let xs: CGFloat = 4
        /// Between the parts of a row or a control group.
        static let s: CGFloat = 8
        /// Inside a row or a small card (a sidebar card).
        static let m: CGFloat = 12
        /// Inside a card or a toast; between the groups of a pane.
        static let l: CGFloat = 16
        /// Inside a sheet or a dialog: its edge to its content.
        static let xl: CGFloat = 20
        /// Between the sections of a sheet or a pane.
        static let xxl: CGFloat = 24
        /// Around an empty state; the edge of a wide page.
        static let xxxl: CGFloat = 32
        /// A page's edge to its content on a compact width (iPhone; iPad in Slide Over or a third), #9123.
        static let page: CGFloat = 16
        /// A page's edge to its content on iPad at a regular width (#9123).
        static let pageRegular: CGFloat = 20
    }

    /// A sidebar row's one metric set (#8613), from the Space steps: a session's, a request's
    /// and an approval's rows put their mark in the same column and their words after the
    /// same gap, and a row one level in starts where its parent's words do.
    enum SidebarRow {
        /// The column the row's leading mark sits in.
        static let mark: CGFloat = 16
        /// Between the mark and the words.
        static let gap: CGFloat = Space.s
        /// One level in: under the parent's words, past its mark and the gap.
        static let indent: CGFloat = mark + gap
    }

    /// A sheet's or a dialog's width (#8608); its height comes from its content.
    enum SheetWidth {
        /// Asks one thing: a confirmation, a name, one field.
        static let narrow: CGFloat = 420
        /// A form: set-up, a connector, a new session.
        static let regular: CGFloat = 520
        /// A list or a long form: settings pages, a picker of many items.
        static let wide: CGFloat = 640
        /// A sheet with a rail: Project Settings (#8719).
        static let settings: CGFloat = 820
    }

    /// The sizes of the window's parts (#8719). The break points are rules, not tokens.
    enum Size {
        /// A one-line row in the sidebar or a list.
        static let rowHeight: CGFloat = 28
        /// A row with a second line: a request, a machine.
        static let rowHeightTwoLine: CGFloat = 46
        /// The section rail.
        static let railWidth: CGFloat = 56
        /// A rail button: icon 20, the label under it in `fine`.
        static let railItemWidth: CGFloat = 40
        static let railItemHeight: CGFloat = 44
        /// The sidebar column, and the narrowest and widest it gets.
        static let sidebarWidth: CGFloat = 290
        static let sidebarWidthMin: CGFloat = 240
        static let sidebarWidthMax: CGFloat = 360
        /// The widest a transcript, a doc or a page's column gets.
        static let readingWidth: CGFloat = 760
        /// The widest a toolbar button's words get, as Back's place name (#9475).
        static let toolbarLabelWidthMax: CGFloat = 160

        // iPhone and iPad (#9123, #9126): the touch sizes. The Mac uses the sizes above.
        /// A one-line row, and a two-line row (a session, #8914).
        static let rowHeightTouch: CGFloat = 44
        static let rowHeightTwoLineTouch: CGFloat = 60
        /// The section rail on iPad, and its buttons.
        static let railWidthTouch: CGFloat = 72
        static let railItemWidthTouch: CGFloat = 60
        static let railItemHeightTouch: CGFloat = 56
        /// The least hit area of a control, both ways (Apple's 44 pt).
        static let hit: CGFloat = 44
        /// A card's or a sheet's button, and a small one (its hit area stays `hit`).
        static let buttonTouch: CGFloat = 44
        static let buttonTouchSmall: CGFloat = 32
        /// A pill: model, level, Charge to, Reach (its hit area stays `hit`).
        static let pillTouch: CGFloat = 28
        /// The section's list column on iPad.
        static let listWidthTouch: CGFloat = 320
        /// The narrowest the chat gets on iPad before the list hides.
        static let chatWidthMinTouch: CGFloat = 380
        /// The narrowest the chat and the inspector each get before the inspector opens over the chat,
        /// and the inspector's width over the chat.
        static let inspectorWidthMinTouch: CGFloat = 320
        static let inspectorOverlayWidthTouch: CGFloat = 360
    }

    /// Motion (#8719): few and short, no bounce. Sheets, popovers and the inspector use the
    /// system's own. With Reduce Motion, a change that moved becomes a cross-fade of `quick`
    /// or less, or none.
    enum Motion {
        /// Hover, press, a badge that changes.
        static let quick = Animation.easeOut(duration: 0.12)
        /// A group that folds, a rail section that changes, a banner that comes or goes.
        static let standard = Animation.easeInOut(duration: 0.2)
    }

    /// Depth. Only what floats over the page casts a shadow; cards, buttons and rows have
    /// none, only a rule. The ink's colour in the light, black in the dark.
    struct Shadow {
        let color: Color
        let radius: CGFloat
        let y: CGFloat

        /// Menus, the prompt bar, toasts: `0 4px 12px`, 10% light and 40% dark.
        static let floating = Shadow(color: Color(light: 0x1A1918, dark: 0x000000, lightAlpha: 0.10, darkAlpha: 0.40),
                                     blur: 12, y: 4)
        /// Sheets and dialogs, over a dimmed page: `0 12px 32px`, 18% light and 55% dark.
        static let sheet = Shadow(color: Color(light: 0x1A1918, dark: 0x000000, lightAlpha: 0.18, darkAlpha: 0.55),
                                  blur: 32, y: 12)

        /// A CSS blur is twice SwiftUI's radius.
        init(color: Color, blur: CGFloat, y: CGFloat) {
            self.color = color
            radius = blur / 2
            self.y = y
        }
    }

    /// Keyboard focus: a ring in the accent, `gap` from the control.
    enum Focus {
        static let width: CGFloat = 2
        static let gap: CGFloat = 2
    }
}

extension Paper {
    /// The sizes that one kind of screen draws (#9233, `docs/reference/design-system.md`, "Touch
    /// sizes"): `pointer` on the Mac, `touch` on iPhone and iPad. Shared views read `current`, so
    /// one view has the Mac's sizes on the Mac and the `-touch` tokens on the Remote.
    struct Metrics: Equatable, Sendable {
        /// A one-line row, and a two-line row (a session, #8914).
        var rowHeight: CGFloat
        var rowHeightTwoLine: CGFloat
        /// A row's and a group header's corners.
        var rowRadius: CGFloat
        /// A pill: model, level, Charge to, Reach. Nil: its words and padding give its height.
        var pillHeight: CGFloat?
        /// A paper button: regular, small (in a row, a table, a strip) and large.
        var buttonHeight: CGFloat
        var buttonHeightSmall: CGFloat
        var buttonHeightLarge: CGFloat
        /// An icon button: regular (on its own) and small (in a row).
        var iconButton: CGFloat
        var iconButtonSmall: CGFloat
        /// The least hit area round a control, both ways. Nil: the control's own size (the
        /// Mac is clicked, and its controls are at least 20).
        var hit: CGFloat?

        /// The Mac.
        static let pointer = Metrics(
            rowHeight: Size.rowHeight, rowHeightTwoLine: Size.rowHeightTwoLine, rowRadius: Radius.row,
            pillHeight: nil, buttonHeight: 24, buttonHeightSmall: 20, buttonHeightLarge: 28,
            iconButton: 28, iconButtonSmall: 24, hit: nil)

        /// iPhone and iPad (#9123): a small button and a pill keep a 44 hit area round them.
        static let touch = Metrics(
            rowHeight: Size.rowHeightTouch, rowHeightTwoLine: Size.rowHeightTwoLineTouch, rowRadius: Radius.rowTouch,
            pillHeight: Size.pillTouch, buttonHeight: Size.buttonTouch, buttonHeightSmall: Size.buttonTouchSmall,
            buttonHeightLarge: Size.buttonTouch, iconButton: Size.buttonTouch, iconButtonSmall: Size.buttonTouchSmall,
            hit: Size.hit)

        /// This platform's sizes.
        static var current: Metrics {
            #if os(iOS)
            touch
            #else
            pointer
            #endif
        }

        /// A paper button's height at a control size.
        func buttonHeight(for size: ControlSize) -> CGFloat {
            switch size {
            case .mini, .small: buttonHeightSmall
            case .large, .extraLarge: buttonHeightLarge
            default: buttonHeight
            }
        }

        /// An icon button's side at a control size.
        func iconButton(for size: ControlSize) -> CGFloat {
            switch size {
            case .mini, .small: iconButtonSmall
            default: iconButton
            }
        }
    }
}

extension View {
    /// One of Paper's shadows, for what floats.
    func paperShadow(_ shadow: Paper.Shadow) -> some View {
        self.shadow(color: shadow.color, radius: shadow.radius, y: shadow.y) // design-token-ignore shadow: This applies the Paper shadow token.
    }
}

extension Color {
    /// A colour that follows the appearance. Paper's only constructor, so a hex value
    /// appears nowhere outside this file.
    init(light: UInt32, dark: UInt32, lightAlpha: CGFloat = 1, darkAlpha: CGFloat = 1) {
        #if os(macOS)
        self.init(nsColor: NSColor(name: nil) { appearance in
            let isDark = appearance.bestMatch(from: [.darkAqua, .aqua]) == .darkAqua
            return NSColor(hex: isDark ? dark : light).withAlphaComponent(isDark ? darkAlpha : lightAlpha)
        })
        #else
        self.init(uiColor: UIColor { traits in
            let isDark = traits.userInterfaceStyle == .dark
            return UIColor(hex: isDark ? dark : light).withAlphaComponent(isDark ? darkAlpha : lightAlpha)
        })
        #endif
    }
}

#if os(macOS)
extension NSColor {
    /// Paper for AppKit views that take an `NSColor` rather than a `Color` — the
    /// terminal. Dynamic, like the `Color`s, so the appearance can change under them.
    static let paperGround = NSColor(light: 0xFCFBF9, dark: 0x1A1A19)
    static let paperInk = NSColor(light: 0x1A1918, dark: 0xF4F2ED)
    static let paperSelection = NSColor(light: 0xEBE9E4, dark: 0x363633)

    private convenience init(light: UInt32, dark: UInt32) {
        self.init(name: nil) { appearance in
            let isDark = appearance.bestMatch(from: [.darkAqua, .aqua]) == .darkAqua
            return NSColor(hex: isDark ? dark : light)
        }
    }
}

private extension NSColor {
    convenience init(hex: UInt32) {
        self.init(srgbRed: CGFloat((hex >> 16) & 0xFF) / 255,
                  green: CGFloat((hex >> 8) & 0xFF) / 255,
                  blue: CGFloat(hex & 0xFF) / 255, alpha: 1)
    }
}
#else
extension UIColor {
    /// Paper for the phone's terminal, which takes a `UIColor` (034). The same values
    /// as the Mac's, dynamic in the same way.
    static let paperGround = UIColor(light: 0xFCFBF9, dark: 0x1A1A19)
    static let paperInk = UIColor(light: 0x1A1918, dark: 0xF4F2ED)
    static let paperSelection = UIColor(light: 0xEBE9E4, dark: 0x363633)

    private convenience init(light: UInt32, dark: UInt32) {
        self.init { traits in UIColor(hex: traits.userInterfaceStyle == .dark ? dark : light) }
    }
}

private extension UIColor {
    convenience init(hex: UInt32) {
        self.init(red: CGFloat((hex >> 16) & 0xFF) / 255,
                  green: CGFloat((hex >> 8) & 0xFF) / 255,
                  blue: CGFloat(hex & 0xFF) / 255, alpha: 1)
    }
}
#endif

extension View {
    /// The page: ground under the whole column and under the toolbar above it.
    ///
    /// No foreground is set. The system's secondary and tertiary label colours are
    /// translucent, so they already pick up this ground, and a foreground set
    /// here would override the tint every link and control draws in.
    func paperGround() -> some View {
        #if os(macOS)
        // The ground runs on up under the window's toolbar, which draws none of its
        // own. A painted toolbar background is a view of SwiftUI's across the whole
        // title bar, and over the detail it kept the window from being dragged (#456).
        self
            .background(Paper.ground)
            .toolbarBackgroundVisibility(.hidden, for: .windowToolbar)
        #else
        self
            .background(Paper.ground)
            .toolbarBackground(Paper.ground, for: .navigationBar)
        #endif
    }

    /// A thing that floats above the page: raised paper with a rule round it and the
    /// short `floating` shadow. Replaces `.glassEffect(.regular, in:)`.
    func paperRaised(in shape: some InsettableShape) -> some View {
        self
            .background(Paper.raised, in: shape)
            .overlay(shape.strokeBorder(Paper.rule, lineWidth: 1))
            .paperShadow(.floating)
    }

    /// A pill on the page: the prompt bar's model, level and permission pills, a filter
    /// chip, an "ending soon" tag. Raised paper with a rule round it and no shadow, because
    /// nothing on the page casts one (#8918). A capsule that floats over the page (Jump to
    /// end, a "3 new" button) uses `paperRaised(in: .capsule)` with a reason; the design
    /// lint's `pill-shadow` rule asks for one.
    /// On iPhone and iPad it is at least `size.pill.touch` (28) high (#9233); a pill you press
    /// also takes `paperHitArea()`, inside its button's label.
    func paperPill() -> some View {
        self
            .frame(minHeight: Paper.Metrics.current.pillHeight)
            .background(Paper.raised, in: .capsule)
            .overlay(Capsule().strokeBorder(Paper.rule, lineWidth: 1))
    }

    #if os(iOS)
    /// A page's edge to its content on iPhone and iPad (#9233): `space.page` (16) at a compact
    /// width, `space.page-regular` (20) at a regular one.
    func paperPageEdge(_ edges: Edge.Set = .horizontal) -> some View {
        modifier(PaperPageEdge(edges: edges))
    }
    #endif

    /// The least hit area round a control (#9233): 44 × 44 on iPhone and iPad (`size.hit`), round
    /// a small button or a pill that is drawn smaller. Put it inside the button's label, after
    /// what draws the control, so the space round it takes the press. The Mac is unchanged.
    @ViewBuilder func paperHitArea() -> some View {
        if let hit = Paper.Metrics.current.hit {
            frame(minWidth: hit, minHeight: hit).contentShape(Rectangle())
        } else {
            self
        }
    }

    /// Something set into the page: a code block, your own message, a diff.
    /// Replaces `.background(.quaternary.opacity(…), in:)`.
    func paperWell(in shape: some Shape) -> some View {
        background(Paper.well, in: shape)
    }

    /// A sheet: the same ground as the page it came from, so opening one is turning to
    /// another page rather than a system window appearing over paper.
    func paperSheet() -> some View {
        paperGround().presentationBackground(Paper.ground)
    }

    /// A popover: raised paper, as everything else that floats is.
    func paperPopover() -> some View {
        presentationBackground(Paper.raised)
    }

    /// A settings form: grouped as before, on the ground, its sections on raised paper
    /// rather than the system's cool fill.
    func paperForm() -> some View {
        self
            .formStyle(.grouped)
            .scrollContentBackground(.hidden)
            .background(Paper.ground)
    }

    /// A row in a system `List`, where the list rather than the row draws the fill.
    /// Raised paper, which is what a grouped cell is: a card set on the page.
    func paperListRow() -> some View {
        listRowBackground(Paper.raised)
    }

    /// A row in a list you can go into: no fill until the pointer is on it, and a
    /// hairline under it. Replaces the interactive glass card.
    func paperRow(cornerRadius: CGFloat = Paper.Radius.card) -> some View {
        modifier(PaperHoverRow(cornerRadius: cornerRadius))
    }
}

/// How the component gallery (#8629) draws a paper control that a picture cannot point at
/// or press: its hover or pressed state. Nil, as everywhere outside the gallery, draws the
/// control as the pointer has it.
enum PaperInteraction: Sendable {
    case hover, pressed
}

extension EnvironmentValues {
    /// Set only by the component gallery (#8629).
    @Entry var paperInteraction: PaperInteraction?
}

private struct PaperHoverRow: ViewModifier {
    let cornerRadius: CGFloat
    @State private var hovering = false
    @Environment(\.paperInteraction) private var interaction

    private var isHovered: Bool { hovering || interaction == .hover }

    func body(content: Content) -> some View {
        content
            .background(isHovered ? Paper.wash : .clear,
                        in: RoundedRectangle(cornerRadius: cornerRadius))
            .overlay(alignment: .bottom) {
                Rectangle()
                    .fill(Paper.rule)
                    .frame(height: 1)
                    .padding(.horizontal, cornerRadius)
                    .opacity(isHovered ? 0 : 1)
            }
            .contentShape(RoundedRectangle(cornerRadius: cornerRadius))
            .onHover { hovering = $0 }
            .animation(.easeOut(duration: 0.12), value: isHovered)
    }
}

#if os(iOS)
private struct PaperPageEdge: ViewModifier {
    let edges: Edge.Set
    @Environment(\.horizontalSizeClass) private var sizeClass

    func body(content: Content) -> some View {
        content.padding(edges, Paper.Space.page(for: sizeClass))
    }
}

extension Paper.Space {
    /// A page's edge at a width (#9123): `page` at a compact width or none, `pageRegular` at a
    /// regular one.
    static func page(for sizeClass: UserInterfaceSizeClass?) -> CGFloat {
        sizeClass == .regular ? pageRegular : page
    }
}
#endif
