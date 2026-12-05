#if DEBUG
import AgentsKitCore
import SwiftUI

/// The component gallery (#8579, design epic #8556): a Debug-only window that draws the
/// components the Mac window uses today, from the real views and with made-up data, grouped by
/// kind, so the ones that differ show side by side. Each specimen says whether it is a standard
/// component of `docs/reference/design-system.md` and where the real one is. It reads no model
/// and changes nothing: every button here does nothing.
///
/// Window ▸ Component Gallery in a Debug build; a release build has neither the window nor the
/// menu item.
enum ComponentGalleryScene {
    static let id = "component-gallery"
    static let title = "Component Gallery"
}

/// The kinds of component, one page each.
enum GalleryPage: String, CaseIterable, Identifiable {
    case colour, type, buttons, switches, messages, states, cards, rows, sheets

    var id: String { rawValue }

    var title: String {
        switch self {
        case .colour: "Colour"
        case .type: "Type and shape"
        case .buttons: "Buttons"
        case .switches: "Switches"
        case .messages: "Messages"
        case .states: "Empty, loading and failed"
        case .cards: "Cards"
        case .rows: "Rows"
        case .sheets: "Sheets"
        }
    }

    var icon: String {
        switch self {
        case .colour: "paintpalette"
        case .type: "textformat.size"
        case .buttons: "button.horizontal"
        case .switches: "switch.2"
        case .messages: "text.bubble"
        case .states: "tray"
        case .cards: "rectangle.on.rectangle"
        case .rows: "list.bullet"
        case .sheets: "macwindow"
        }
    }
}

/// The light or dark look of the gallery's pages, apart from the app's own.
enum GalleryLook: String, CaseIterable, Identifiable {
    case system, light, dark
    var id: String { rawValue }
    var title: String { rawValue.capitalized }
    var scheme: ColorScheme? {
        switch self {
        case .system: nil
        case .light: .light
        case .dark: .dark
        }
    }
}

struct ComponentGalleryWindow: View {
    @State private var page: GalleryPage? = .buttons
    @State private var look: GalleryLook = .system

    var body: some View {
        NavigationSplitView {
            List(GalleryPage.allCases, selection: $page) { page in
                Label(page.title, icon: page.icon).tag(page)
            }
            .navigationSplitViewColumnWidth(min: 180, ideal: 200, max: 260)
        } detail: {
            ScrollView {
                VStack(alignment: .leading, spacing: 28) {
                    if let page {
                        GalleryPageView(page: page)
                    }
                }
                .padding(24)
                .frame(maxWidth: .infinity, alignment: .leading)
            }
            .paperGround()
            .navigationTitle(page?.title ?? ComponentGalleryScene.title)
            .toolbar {
                ToolbarItem {
                    Picker("Look", selection: $look) {
                        ForEach(GalleryLook.allCases) { Text($0.title).tag($0) }
                    }
                    .pickerStyle(.segmented)
                    .help("Draw the gallery light or dark")
                }
            }
        }
        .preferredColorScheme(look.scheme)
    }
}

// MARK: - A specimen

/// Whether a specimen is the design system's standard for its need.
enum GalleryStatus {
    case standard, notStandard

    var words: String {
        switch self {
        case .standard: "Standard"
        case .notStandard: "Not standard"
        }
    }

    var tint: StateTint {
        switch self {
        case .standard: .vouched
        case .notStandard: .warning
        }
    }
}

/// One component as the app draws it: its name, whether it is standard, where the real one is,
/// and what is wrong with it, over the view itself.
struct Specimen<Content: View>: View {
    let name: String
    let status: GalleryStatus
    let source: String
    var note: String?
    @ViewBuilder let content: Content

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack(alignment: .firstTextBaseline, spacing: 8) {
                Text(name).appText(.reading).fontWeight(.semibold)
                Text(status.words)
                    .appText(.fine)
                    .foregroundStyle(status.tint.style(or: .secondary))
                Spacer(minLength: 12)
                Text(source)
                    .appText(.code)
                    .foregroundStyle(Paper.tertiary)
                    .textSelection(.enabled)
            }
            if let note {
                Text(note)
                    .appText(.supporting)
                    .foregroundStyle(Paper.secondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
            // One frame round the whole specimen, also when it is several views.
            VStack(alignment: .leading, spacing: 10) { content }
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(16)
                .background(Paper.ground, in: RoundedRectangle(cornerRadius: Paper.Radius.card))
                .overlay { RoundedRectangle(cornerRadius: Paper.Radius.card).strokeBorder(Paper.rule) }
        }
        .accessibilityElement(children: .contain)
        .accessibilityLabel("\(name), \(status.words)")
    }
}

/// A heading over a group of specimens on a page.
struct GalleryHeading: View {
    let title: String
    var line: String?

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(title).appText(.title).fontWeight(.semibold)
            if let line {
                Text(line).appText(.supporting).foregroundStyle(Paper.secondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
        .accessibilityAddTraits(.isHeader)
    }
}

/// A component the gallery cannot draw alone: it is made inside one screen and needs that
/// screen's model. The gallery names it and where it is.
struct InPlaceList: View {
    let items: [(name: String, source: String, note: String)]

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            Text("Drawn by hand in their own screens (not drawn here)")
                .appText(.supporting).fontWeight(.semibold)
            ForEach(items.indices, id: \.self) { index in
                let item = items[index]
                HStack(alignment: .firstTextBaseline, spacing: 8) {
                    Text(item.name).appText(.supporting)
                    Text(item.note).appText(.supporting).foregroundStyle(Paper.secondary)
                    Spacer(minLength: 8)
                    Text(item.source).appText(.code).foregroundStyle(Paper.tertiary)
                }
            }
        }
    }
}

// MARK: - The pages

struct GalleryPageView: View {
    let page: GalleryPage

    var body: some View {
        switch page {
        case .colour: GalleryColour()
        case .type: GalleryType()
        case .buttons: GalleryButtons()
        case .switches: GallerySwitches()
        case .messages: GalleryMessages()
        case .states: GalleryStates()
        case .cards: GalleryCards()
        case .rows: GalleryRows()
        case .sheets: GallerySheets()
        }
    }
}

/// Nothing in the gallery does anything when pressed.
private func nothing() {}

struct GalleryColour: View {
    private let surfaces: [(String, Color)] = [
        ("ground", Paper.ground), ("sidebar", Paper.sidebar), ("raised", Paper.raised),
        ("well", Paper.well), ("wash", Paper.wash), ("selection", Paper.selection),
    ]
    private let inks: [(String, Color)] = [
        ("ink", Paper.ink), ("secondary", Paper.secondary), ("tertiary", Paper.tertiary),
        ("accent", Paper.accent), ("issue", Paper.issue), ("pull", Paper.pull),
    ]
    private let lines: [(String, Color)] = [
        ("rule", Paper.rule), ("edge", Paper.edge), ("lineAccent", Paper.lineAccent),
        ("lineAttention", Paper.lineAttention), ("lineWarning", Paper.lineWarning),
        ("lineVouched", Paper.lineVouched), ("lineFailure", Paper.lineFailure),
    ]
    private let tints: [(String, StateTint)] = [
        ("attention", .attention), ("warning", .warning), ("failure", .failure), ("vouched", .vouched),
    ]

    var body: some View {
        GalleryHeading(title: "Colour", line: "The Paper tokens (design/tokens.json). Every colour in the app comes from these.")
        Specimen(name: "Surfaces", status: .standard, source: "Shared/UI/Paper.swift") {
            swatches(surfaces) { color in
                RoundedRectangle(cornerRadius: Paper.Radius.control).fill(color)
                    .overlay { RoundedRectangle(cornerRadius: Paper.Radius.control).strokeBorder(Paper.rule) }
            }
        }
        Specimen(name: "Text and label hues", status: .standard, source: "Shared/UI/Paper.swift") {
            swatches(inks) { color in Text("Aa").appText(.title).foregroundStyle(color) }
        }
        Specimen(name: "Lines", status: .standard, source: "Shared/UI/Paper.swift",
                 note: "Lines are 1.5:1 or less. Meetings writes its failure words in lineFailure (MeetingPane.swift:363), which cannot be read.") {
            swatches(lines) { color in RoundedRectangle(cornerRadius: Paper.Radius.control).strokeBorder(color, lineWidth: 3) }
        }
        Specimen(name: "State tints", status: .standard, source: "Shared/UI/StateTint.swift",
                 note: "Only in text, icons and lines. Not standard in use: a failed workflow in the attention tint (ApprovalViews.swift:101); prompt-bar refusals fill with the warning tint (PromptBar.swift:1145).") {
            HStack(spacing: 20) {
                ForEach(tints.indices, id: \.self) { index in
                    Label(tints[index].0, icon: "circle.fill").foregroundStyle(tints[index].1.style(or: .primary))
                }
            }
        }
    }

    private func swatches<S: View>(_ items: [(String, Color)], @ViewBuilder _ draw: @escaping (Color) -> S) -> some View {
        LazyVGrid(columns: [GridItem(.adaptive(minimum: 110), spacing: 12)], alignment: .leading, spacing: 12) {
            ForEach(items.indices, id: \.self) { index in
                VStack(alignment: .leading, spacing: 4) {
                    draw(items[index].1).frame(height: 40)
                    Text(items[index].0).appText(.fine).foregroundStyle(Paper.secondary)
                }
            }
        }
    }
}

struct GalleryType: View {
    private let steps: [(String, TextStep)] = [
        ("title", .title), ("reading", .reading), ("supporting", .supporting), ("fine", .fine), ("code", .code),
    ]
    private let radii: [(String, CGFloat)] = [
        ("code", Paper.Radius.code), ("control", Paper.Radius.control), ("card", Paper.Radius.card),
        ("floating", Paper.Radius.floating),
    ]

    var body: some View {
        GalleryHeading(title: "Type and shape")
        Specimen(name: "Type steps", status: .standard, source: "Shared/UI/TypeScale.swift",
                 note: "Page titles use different steps: Dashboard title, Machines reading, Deploys title bold, Connectors title semibold, Reports none.") {
            VStack(alignment: .leading, spacing: 8) {
                ForEach(steps.indices, id: \.self) { index in
                    let (name, step) = steps[index]
                    HStack(alignment: .firstTextBaseline) {
                        Text(name).appText(.fine).foregroundStyle(Paper.tertiary).frame(width: 90, alignment: .leading)
                        Text("Fix the checkout total rounding").appText(step)
                    }
                }
            }
        }
        Specimen(name: "Radii", status: .standard, source: "Shared/UI/Paper.swift") {
            HStack(spacing: 20) {
                ForEach(radii.indices, id: \.self) { index in
                    let (name, radius) = radii[index]
                    VStack(spacing: 4) {
                        RoundedRectangle(cornerRadius: radius).fill(Paper.well)
                            .overlay { RoundedRectangle(cornerRadius: radius).strokeBorder(Paper.rule) }
                            .frame(width: 80, height: 48)
                        Text(name).appText(.fine).foregroundStyle(Paper.secondary)
                    }
                }
            }
        }
        Specimen(name: "Spacing", status: .notStandard, source: "—",
                 note: "There is no spacing token. Padding in use: 10, 12, 14, 16, 18, 20, 24, 28, 32, 40. Sheet widths: 340 to 640.") {
            HStack(alignment: .bottom, spacing: 12) {
                ForEach([10, 12, 14, 16, 18, 20, 24, 28, 32, 40], id: \.self) { size in
                    VStack(spacing: 4) {
                        Paper.accent.frame(width: CGFloat(size), height: CGFloat(size))
                        Text("\(size)").appText(.fine).foregroundStyle(Paper.secondary)
                    }
                }
            }
        }
    }
}

struct GalleryButtons: View {
    var body: some View {
        GalleryHeading(title: "Buttons", line: "The same row of buttons in each style the app uses. Counts are the uses in App/Sources and Shared/UI on 2026-12-05.")
        row("paper", .standard, "Paper.swift · 262 uses") { Button("Compare Digits", action: nothing).buttonStyle(.paper) }
        row("paperProminent", .standard, "Paper.swift") { Button("Approve", action: nothing).buttonStyle(.paperProminent) }
        row("paperCard and paperProminentCard", .standard, "Paper.swift", note: "For labels that wrap.") {
            Button("Open the pull request on GitHub and ask for a review", action: nothing).buttonStyle(.paperCard).frame(width: 220)
            Button("Approve this machine and let it join the control plane", action: nothing).buttonStyle(.paperProminentCard).frame(width: 220)
        }
        row("bordered", .notStandard, "26 uses", note: "Deny on every sidebar request card, Timeline's Now.") {
            Button("Deny", action: nothing).buttonStyle(.bordered)
        }
        row("borderedProminent", .notStandard, "6 uses", note: "Warm Pools, Machine scripts, Meetings.") {
            Button("Review root.sh", action: nothing).buttonStyle(.borderedProminent)
        }
        row("borderless", .notStandard, "79 uses", note: "Achievement card, Meetings, Back in Secrets.") {
            Button("See Achievements", action: nothing).buttonStyle(.borderless)
        }
        row("plain", .notStandard, "145 uses", note: "Many are rows or icons, where plain is right; some are actions (Meetings' Try again).") {
            Button("Try again", action: nothing).buttonStyle(.plain)
        }
        row("link", .notStandard, "58 uses", note: "Refresh on Runtimes, Clear on Machines, Skip in Connectors.") {
            Button("Refresh", action: nothing).buttonStyle(.link)
        }
        row("No style", .notStandard, "about 20 places", note: "Primary buttons in sheets (Resources, Add Machine, Report a Problem), Machines' bulk buttons, Retry in the browser pane.") {
            Button("Make", action: nothing)
        }
    }

    private func row<B: View>(_ name: String, _ status: GalleryStatus, _ source: String, note: String? = nil,
                              @ViewBuilder _ buttons: () -> B) -> some View {
        Specimen(name: name, status: status, source: source, note: note) {
            HStack(spacing: 12) {
                buttons()
                buttons().disabled(true)
            }
        }
    }
}

struct GallerySwitches: View {
    @State private var on = true

    var body: some View {
        GalleryHeading(title: "Switches", line: "No toggle in the app sets .toggleStyle(.switch); the look comes from where the toggle is.")
        Specimen(name: "Switch with its label", status: .standard, source: "Work/WorkTimelineView.swift",
                 note: "The documented standard. Settings ▸ Features draws its switches with no accessibility label.") {
            Toggle("On hold", isOn: $on).toggleStyle(.switch)
        }
        Specimen(name: "In a grouped Form", status: .standard, source: "Settings panes") {
            Form { Toggle("Keep this Mac awake while agents are working", isOn: $on) }
                .paperForm()
                .frame(height: 60)
        }
        Specimen(name: "Checkbox", status: .notStandard, source: "SecretAskCard.swift:85, AccountsPageView.swift:582, ReportProblemSheet.swift:39") {
            Toggle("Ask before use", isOn: $on).toggleStyle(.checkbox)
        }
    }
}

struct GalleryMessages: View {
    private let read = Date().addingTimeInterval(-300)

    var body: some View {
        GalleryHeading(title: "Messages", line: "docs/reference/design-system.md, \"Messages\".")
        Specimen(name: "PaneBanner", status: .standard, source: "Shared/UI/Messages.swift",
                 note: "For a read that failed or a state of the whole pane. Messages, Machines, Events, Docs and the sidebar draw failures in grey text instead.") {
            VStack(spacing: 10) {
                PaneBanner(tone: .neutral, "This Mac is offline.", detail: "Last update 5 min ago")
                PaneBanner(tone: .attention, "The control plane is near capacity: its load is high.") {
                    Button("Show Control Plane", action: nothing).buttonStyle(.paper)
                }
                PaneBanner(tone: .failure, "Could not read issues.", detail: "GitHub: not found") {
                    Button("Try Again", action: nothing).buttonStyle(.paper)
                }
                PaneBanner(tone: .success, "Fake machine 0001 joined.")
            }
        }
        Specimen(name: "FieldNote and SheetNote", status: .standard, source: "Shared/UI/Messages.swift") {
            VStack(alignment: .leading, spacing: 8) {
                FieldNote(text: "A name has letters, digits and - only.")
                SheetNote(text: "Could not make the machine: the provider refused the token.")
                SheetNote(tone: .attention, text: "This takes about two minutes.")
            }
        }
        Specimen(name: "Toast", status: .standard, source: "Shared/UI/Messages.swift") {
            HStack(spacing: 12) {
                Toast(tone: .neutral, text: "Archived “Fix the checkout total rounding”.", id: "a", dismiss: nothing)
                Toast(tone: .failure, text: "Could not finish that. The session is gone.", id: "b", dismiss: nothing)
            }
        }
        Specimen(name: "LastUpdateText", status: .standard, source: "Shared/UI/LastUpdateText.swift",
                 note: "Six places on the page: footer (Work), header (Dashboard, Machines), above the chart (Reports), filter row (Events), top left (Meetings), only after a failure (machine page).") {
            LastUpdateText(read: read)
        }
    }
}

struct GalleryStates: View {
    var body: some View {
        GalleryHeading(title: "Empty, loading and failed",
                       line: "The standard is ContentUnavailableView(icon:). Each screen below draws its own.")
        Specimen(name: "ContentUnavailableView(icon:)", status: .standard, source: "Shared/UI/PaperIcon.swift:115") {
            ContentUnavailableView("No sessions", icon: "bubble.left.and.bubble.right",
                                   description: Text("A session you start in this folder shows here."))
        }
        Specimen(name: "WorkEmptyState", status: .notStandard, source: "Work/WorkListStates.swift:42",
                 note: "Its own copy, at the top of Goals and in the middle of Releases. Four more copies of its failed form: WorkItemPage:484, WorkFilesPage:143, WorkPlanSection:227.") {
            HStack(alignment: .top, spacing: 16) {
                WorkEmptyState(symbol: "shippingbox", title: "No releases yet",
                               line: "Lineage lists a release once an agent works on one of its issues or pull requests.")
                WorkEmptyState(symbol: "exclamationmark.triangle", title: "Could not read issues",
                               line: "GitHub: not found", action: (title: "Try again", run: nothing))
            }
            .frame(height: 220)
        }
        Specimen(name: "Loading: placeholder rows", status: .notStandard, source: "Work/WorkListStates.swift:7",
                 note: "Work only. Elsewhere: a spinner (charts, machine page), the words \"Loading…\" (Machines, Events, Audit) or \"Refreshing…\" (control plane).") {
            WorkPlaceholderRows(count: 3)
        }
        Specimen(name: "Loading: spinner", status: .notStandard, source: "ChartPageParts.swift:165, MachinePage.swift:237") {
            ProgressView().controlSize(.small)
        }
        Specimen(name: "WorkErrorStrip", status: .standard, source: "Work/WorkListStates.swift:75",
                 note: "A PaneBanner. On Issues it shows with the failed WorkEmptyState above, so the page says it twice.") {
            WorkErrorStrip(lines: ["12 forges could not update"], read: Date().addingTimeInterval(-60), retry: nothing)
        }
        InPlaceList(items: [
            ("Inspector, 10 states", "ChangesPane:225, ArtifactsPane:209, BackgroundPane:28, BrowserPane:95", "padding 24 or 20, with an icon or without"),
            ("Folder list", "FolderListView.swift:1313", "a VStack"),
            ("Machines", "MachinesListPage.swift:234", "overlay text; failure in red text"),
            ("Events", "EventsView.swift:112", "one line of text; no failed state"),
            ("Cost ▸ Spend", "SpendingView.swift:135", "a title-size sentence, with the chart's own empty line above it"),
            ("Dashboard", "DashboardView.swift:102", "left-aligned text"),
            ("Meetings", "MeetingPane.swift:16", "an icon at title size"),
            ("Settings panes", "ResourcesSettingsView.swift:29, PeoplePane.swift:78", "plain secondary text"),
        ])
    }
}

struct GalleryCards: View {
    private let soon = Date().addingTimeInterval(600)
    private let people = PeopleState()

    var body: some View {
        GalleryHeading(title: "Cards",
                       line: "Things to act on. The chat's AskCard is the standard; the sidebar's request cards each draw their own card, with the primary button first and Deny in .bordered.")
        Specimen(name: "AskCard", status: .standard, source: "Shared/UI/Chat/AskCard.swift",
                 note: "Padding 14, the floating radius, a tinted edge, the primary last and the decline as a link.") {
            AskCard(icon: "questionmark.circle", title: "The agent needs something", asker: "Asked by “Webhook retry policy” (Claude)") {
                Text("Which retry policy should the webhooks use?").appText(.reading).fontWeight(.semibold)
            } decline: {
                Button("No thanks", action: nothing).buttonStyle(.link)
            } buttons: {
                Button("Fixed 30 s", action: nothing).buttonStyle(.paper)
                Button("Exponential backoff", action: nothing).buttonStyle(.paperProminent)
            }
            .frame(maxWidth: 520)
        }
        Specimen(name: "JoinRequestCard", status: .notStandard, source: "Shared/UI/People/JoinRequestCard.swift") {
            JoinRequestCard(request: DaemonAPI.JoinRequest(request: "r1", name: "Alexs-MacBook-Air.local", platform: "darwin",
                                                           code: "482 913", expires: soon, forUser: "u1"),
                            you: "u1", isAnswering: false, answer: { _ in })
                .frame(width: 380)
        }
        Specimen(name: "SignInRequestCard", status: .notStandard, source: "Shared/UI/SignIn/SignInRequestCard.swift") {
            SignInRequestCard(request: DaemonAPI.SignInRequest(request: "r2", name: "Sam's iPhone", kind: .iPhone,
                                                               provider: "apple", login: "sam@example.com",
                                                               code: "731 204", expires: soon),
                              isAnswering: false, answer: { _, _ in })
                .frame(width: 380)
        }
        Specimen(name: "ChannelLinkCard", status: .notStandard, source: "Shared/UI/People/ChannelLinkCard.swift") {
            ChannelLinkCard(request: DaemonAPI.ChannelLinkRequest(request: "r3", channel: "slack", identity: "U024BE7LH",
                                                                  name: "Sam", email: "sam@example.com", expires: soon),
                            people: [], isAnswering: false, answer: { _, _ in })
                .frame(width: 380)
        }
        Specimen(name: "SecretOfferCard", status: .notStandard, source: "Shared/UI/UserScope/SecretOfferCard.swift",
                 note: "Its failure line is in the warning tint; the lock card's is grey; Join, Sign-in and Channel draw none.") {
            SecretOfferCard(offer: DaemonAPI.SecretOffer(offer: "o1", name: "STRIPE_KEY", machine: "m1",
                                                         machineName: "Fake machine 0001", savedAt: "2026-12-05T11:00:00Z",
                                                         needsApproval: true, description: "The Stripe test key"),
                            isAnswering: false, failure: "Could not save it: the vault is locked.", choose: { _ in })
                .frame(width: 380)
        }
        Specimen(name: "CapReachedCard", status: .notStandard, source: "Shared/UI/People/CapReachedCard.swift",
                 note: "Says OK where the others say Dismiss, in the warning tint for a stop.") {
            CapReachedCard(reached: DaemonAPI.CapReached(user: "u2", name: "Release bot", spentUSD: 50, capUSD: 50, until: soon),
                           control: nil, people: people)
                .frame(width: 380)
        }
        Specimen(name: "AchievementCard", status: .notStandard, source: "Shared/UI/AchievementCard.swift",
                 note: "A 7 pt close button and a borderless action.") {
            AchievementCard(achievement: .firstPairing, open: nothing, dismiss: nothing)
                .frame(width: 380)
        }
        InPlaceList(items: [
            ("LockJoinCard", "Shared/UI/MachineLock/LockJoinCard.swift", "needs a machine lock request; .bordered five times"),
            ("Now card", "Shared/UI/Chat/NowCard.swift", "the ground colour, not raised"),
            ("Dashboard epic card", "Dashboard/DashboardView.swift:294", "an AskCard inside a hand-made card"),
            ("Meeting cards", "Meetings/MeetingPane.swift:319", "raised and a rule, borderless buttons"),
        ])
    }
}

struct GalleryRows: View {
    private let folder = URL(fileURLWithPath: "/tmp/shop-web")

    var body: some View {
        GalleryHeading(title: "Rows", line: "No sidebar row uses .paperRow(); each kind of row has its own spacing.")
        Specimen(name: "RequestRowLabel", status: .standard, source: "Shared/UI/ApprovalViews.swift:51") {
            RequestRowLabel(request: NeedRequest(id: UUID(), kind: .decide, source: "ask_question",
                                                 title: "Which retry policy should the webhooks use?",
                                                 folder: folder, askedBy: nil, askedAt: Date().addingTimeInterval(-60)),
                            asker: "Webhook retry policy", place: "payments-api")
        }
        Specimen(name: "ApprovalRowLabel", status: .standard, source: "Shared/UI/ApprovalViews.swift:9",
                 note: "A failed workflow's mark is in the attention tint, not failure.") {
            VStack(alignment: .leading, spacing: 10) {
                ApprovalRowLabel(approval: Approval(kind: .mcpServer, key: "k1", title: "github", digest: nil,
                                                    line: "A new connector in .agents/mcp.json", actions: [.approve, .deny]),
                                 place: "shop-web")
                ApprovalRowLabel(approval: Approval(kind: .workflow, key: "k2", title: "Nightly backfill", digest: nil,
                                                    line: "Stopped working: the script exited 1", actions: [.dismiss]),
                                 place: "data-pipeline")
            }
        }
        Specimen(name: "PaperSelectionRow", status: .standard, source: "Shared/UI/Paper.swift:445",
                 note: "The sidebar's selection. Settings' rails fill with the accent; the Command Menu uses the tint at 18%; Events uses the system selection.") {
            Text("Fix the checkout total rounding")
                .padding(.horizontal, 20).padding(.vertical, 6)
                .frame(width: 340, alignment: .leading)
                .background { PaperSelectionRow() }
        }
        Specimen(name: ".paperRow()", status: .standard, source: "Shared/UI/Paper.swift · 14 uses") {
            Text("Retry failed Stripe webhooks").frame(maxWidth: 340, alignment: .leading).paperRow()
        }
        InPlaceList(items: [
            ("Session row (AgentRow)", "AgentList/AgentRow.swift", "spacing 6 or 12; unreachable by opacity 0.55 alone"),
            ("Folder, pinned and Work rows", "Folders/FolderListView.swift:709", "leading 22, vertical 2"),
            ("For Review row", "Sidebar/SidebarSmartRows.swift:338", "a tap gesture, not list selection"),
            ("Machine row", "Folders/FolderListView.swift", "a red icon and \"<name> is offline\" on each offline machine"),
            ("Work item row", "Shared/UI/Work/WorkItemRow.swift", "two lines with chips"),
            ("Event card", "Events/EventsView.swift:137", "hand-made cards in a stack"),
        ])
    }
}

struct GallerySheets: View {
    var body: some View {
        GalleryHeading(title: "Sheets", line: "PaperSheet is the frame; one sheet uses it. The others set their own padding (18 to 28), width (340 to 640), title step and footer.")
        Specimen(name: "PaperSheet", status: .standard, source: "Shared/UI/Paper.swift:490 · Install your agents only") {
            PaperSheet(title: "Declare a resource") {
                Text("A resource is something only one agent may use at a time, such as a simulator or a port.")
                    .appText(.supporting).foregroundStyle(Paper.secondary)
            } actions: {
                Button("Cancel", action: nothing).buttonStyle(.paper)
                Button("Declare", action: nothing).buttonStyle(.paperProminent)
            }
            .frame(width: 460)
        }
        InPlaceList(items: [
            ("New Machine", "Shared/UI/NewMachineSheet.swift:240", "padding 28, width 480, Cancel .paper"),
            ("Add a Machine", "Control/AddMachineSheet.swift:93", "padding 28, primary with no style"),
            ("Pair a Client", "Settings/PairClientSheet.swift:76", "padding 24, title .title"),
            ("Connect to a control plane", "Control/ConnectSheet.swift:133", "padding 24, title .reading semibold"),
            ("Declare a resource", "Settings/ResourcesSettingsView.swift:181", "padding 20, .columns form"),
            ("Add a skill", "Catalog/AddSkillSheet.swift:102", "padding 18"),
        ])
    }
}
#endif
