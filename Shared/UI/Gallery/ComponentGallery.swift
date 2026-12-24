#if DEBUG
import AgentsKitCore
import SwiftUI
#if os(iOS)
import UIKit
#endif

/// The component gallery (#8629, epic #8625): each standard component of
/// `design/components.json` in each of its states, light and dark, drawn from the real views
/// with made-up data. The Mac (Window ▸ Component Gallery) and the Remote (Settings ▸ Component
/// Gallery) show it in a Debug build only; a release build has none of it.
///
/// `AgentsHostTests` draws each entry to a picture and compares it with the one stored in
/// `App/Tests/Gallery/Snapshots`, so a change to a token or a standard component fails until
/// its picture is drawn again and Alex approves the change (#8626). It reads no model and
/// changes nothing: every button here does nothing.
enum ComponentGallery {
    static let id = "component-gallery"
    static let title = "Component Gallery"

    /// Every entry, in the order of `design/components.json`. The tests check that each
    /// component and state there has exactly one entry here.
    @MainActor static var entries: [GalleryEntry] {
        buttons + compactButtons + requestCards + containers + messages + states + controls + artifactPreviews + macOnly + transcript
    }
}

/// One state of one component: the view, and the size its picture is drawn at.
struct GalleryEntry: Identifiable {
    /// The component's `name` in `design/components.json`.
    let component: String
    /// One of its `states` there.
    let state: String
    var width: CGFloat = 360
    var height: CGFloat = 64
    /// Why this state has no picture: the system draws it only while the person uses the
    /// control. Nil for every state that has one.
    var notDrawn: String?
    /// False for a state the system draws: the gallery shows only why there is no picture.
    var hasView = true
    var view: AnyView
    /// The entry on the sharpened Paper look (epic #8718), the only look the Mac (#8727) and the
    /// Remote (#9232) draw; nil for an entry that look does not change. A state the system draws
    /// can have one: the sharpened look draws hover itself.
    var sharpened: GallerySharpened?

    /// The sharpened picture, while that look is on (`PaperSharpened.isOn`).
    var drawnSharpened: GallerySharpened? { PaperSharpened.isOn ? sharpened : nil }

    /// Whether this client draws a picture of the state.
    var isDrawn: Bool { drawnSharpened != nil || notDrawn == nil }

    /// The name of the picture this client draws, without the look and the extension.
    var pictureName: String { drawnSharpened != nil ? sharpenedFileName : fileName }

    var id: String { "\(component)/\(state)" }

    /// The stored picture's name, without the look and the extension: `prominent-button--hover`.
    var fileName: String { "\(Self.slug(component))--\(Self.slug(state))" }

    private static func slug(_ words: String) -> String {
        words.lowercased().map { $0.isLetter || $0.isNumber ? $0 : "-" }.reduce(into: "") { out, next in
            if next == "-", out.hasSuffix("-") { return }
            out.append(next)
        }
    }

    init(_ component: String, _ state: String, width: CGFloat = 360, height: CGFloat = 64, notDrawn: String? = nil,
         @ViewBuilder _ view: () -> some View) {
        self.component = component
        self.state = state
        self.width = width
        self.height = height
        self.notDrawn = notDrawn
        self.view = AnyView(view())
    }

    /// This entry with its sharpened picture, `width` × `height`.
    func sharpened(width: CGFloat? = nil, height: CGFloat? = nil, @ViewBuilder _ view: () -> some View) -> GalleryEntry {
        var entry = self
        entry.sharpened = GallerySharpened(width: width ?? self.width, height: height ?? self.height, view: AnyView(view()))
        return entry
    }

    /// The sharpened picture's name, without the look and the extension: `button--normal--sharpened`.
    var sharpenedFileName: String { "\(fileName)--sharpened" }

    /// A state the system draws only while the control is used.
    static func system(_ component: String, _ state: String, _ why: String) -> GalleryEntry {
        var entry = GalleryEntry(component, state, notDrawn: why) { EmptyView() }
        entry.hasView = false
        return entry
    }
}

/// An entry's picture on the sharpened Paper look (#8720).
struct GallerySharpened {
    let width: CGFloat
    let height: CGFloat
    let view: AnyView
}

/// The light and dark looks every entry is drawn in.
enum GalleryLook: String, CaseIterable, Identifiable, Sendable {
    case light, dark
    var id: String { rawValue }
    var scheme: ColorScheme { self == .light ? .light : .dark }
}

/// Nothing in the gallery does anything when pressed.
@MainActor private func nothing() {}

/// A fixed moment, so a time in a picture is the same on every run.
private let galleryNow = Date(timeIntervalSinceReferenceDate: 818_000_000)

/// The request cards on the sharpened look (#8723): two sizes, two kinds and the answer's
/// states, with the words of the card spec (#8581).
@MainActor private enum SharpenedRequestCards {
    /// The sidebar list's width less `space.s` at each side (`sidebar.width` 290).
    static let compactWidth = Paper.Size.sidebarWidth - 2 * Paper.Space.s

    /// The full size, in the chat: an agent's question.
    static func question(_ answer: AskCardAnswer) -> some View {
        AskCard(icon: "questionmark.circle", title: "Which retry policy should the webhooks use?",
                asker: "Webhook retry policy · Claude") {
            Text("The webhook sender retries a failed delivery. Fixed waits are simpler; backoff is kinder to a slow server.")
                .appText(.reading).foregroundStyle(Paper.ink)
        } decline: {
            AskDecline(AskDecline.dismiss, action: nothing)
            AskDecline("Later", action: nothing)
        } buttons: {
            Button("Fixed 30 s", action: nothing).buttonStyle(.paper)
            Button("Exponential Backoff", action: nothing).buttonStyle(.paperProminent)
        }
        .askAnswer(answer)
    }

    /// The compact size, in the sidebar: a machine that asks to join, an Ask.
    static func join(_ answer: AskCardAnswer) -> some View {
        AskCard(icon: "desktopcomputer", title: "build-01 wants to join as you", asker: "Linux machine",
                size: .sidebar) {
            HStack(spacing: Paper.Space.xs) {
                Text("Check that the machine shows").appText(.supporting).foregroundStyle(Paper.ink)
                AskCode("4F7-2KQ")
            }
        } decline: {
            AskDecline("Deny", action: nothing)
        } buttons: {
            Button("Approve", action: nothing).buttonStyle(.paperProminent)
        }
        .askAnswer(answer)
        .frame(width: compactWidth)
    }

    /// The compact size, a Notice: a bot at its cap.
    static var cap: some View {
        AskCard(icon: "dollarsign.circle", title: "review-bot stopped at its cap", asker: "Bots", size: .sidebar) {
            Text("It spent $20.00 of $20.00 today. It starts work again at midnight UTC.")
                .appText(.supporting).foregroundStyle(Paper.ink)
        } decline: {
            AskDecline(AskDecline.dismiss, action: nothing)
        } buttons: {
            Button("Group and Cap…", action: nothing).buttonStyle(.paper)
        }
        .askKind(.notice(.failure))
        .frame(width: compactWidth)
    }

    /// Loaded: the full Ask, the compact Ask and Notice, and an answer that failed (it still waits).
    static var waiting: some View {
        VStack(alignment: .leading, spacing: Paper.Space.m) {
            question(.loaded)
            HStack(alignment: .top, spacing: Paper.Space.m) {
                VStack(spacing: Paper.Space.m) {
                    join(.loaded)
                    cap
                }
                join(.failed("Could not approve it: the control plane did not answer. Try again."))
            }
        }
        .padding(Paper.Space.s)
    }

    /// Answering, answered elsewhere, and answered here or dismissed (the card leaves; a toast).
    static var answered: some View {
        VStack(alignment: .leading, spacing: Paper.Space.m) {
            HStack(alignment: .top, spacing: Paper.Space.m) {
                join(.answering(verb: "Approving…"))
                join(.answeredElsewhere("build-01 joined as you · Approved on Sam's iPhone"))
            }
            Toast(tone: .success, text: "build-01 joined as you.", id: "answered", dismiss: nothing)
            Toast(tone: .neutral, text: "Dismissed.", id: "dismissed", undo: true, dismiss: nothing) {
                Button("Undo", action: nothing)
            }
        }
        .padding(Paper.Space.s)
    }
}

// MARK: - The entries

extension ComponentGallery {
    private static let pressedOrHoverNote = "Paper buttons draw no hover look; the system draws focus."

    @MainActor private static var buttons: [GalleryEntry] {
        /// Each state of one button component: today's look, and the sharpened one (#8720),
        /// which `sharp` draws with more of its kinds.
        func button(_ name: String, _ draw: @escaping () -> some View, height: CGFloat = 52,
                    sharp: @escaping () -> some View, sharpHeight: CGFloat) -> [GalleryEntry] {
            [
                GalleryEntry(name, "normal", height: height) { draw() }
                    .sharpened(width: 480, height: sharpHeight) { sharp() },
                GalleryEntry.system(name, "hover", pressedOrHoverNote)
                    .sharpened(width: 480, height: sharpHeight) { sharp().environment(\.paperInteraction, .hover) },
                GalleryEntry(name, "pressed", height: height) { draw().environment(\.paperInteraction, .pressed) }
                    .sharpened(width: 480, height: sharpHeight) { sharp().environment(\.paperInteraction, .pressed) },
                GalleryEntry(name, "disabled", height: height) { draw().disabled(true) }
                    .sharpened(width: 480, height: sharpHeight) { sharp().disabled(true) },
                GalleryEntry.system(name, "focused", pressedOrHoverNote),
            ]
        }
        func buttons() -> some View {
            HStack(spacing: Paper.Space.s) {
                Button("Compare Digits", action: nothing)
                Button("Cancel", action: nothing)
            }
            .buttonStyle(.paper)
        }
        func cards() -> some View {
            HStack(alignment: .top, spacing: Paper.Space.s) {
                Button("Open the pull request on GitHub and ask for a review", action: nothing)
                    .buttonStyle(.paperCard).frame(width: 160)
                Button("Approve this machine and let it join", action: nothing)
                    .buttonStyle(.paperProminentCard).frame(width: 160)
            }
        }
        /// Standard, destructive, menu and link; then small, regular and large.
        func sharpButtons() -> some View {
            VStack(alignment: .leading, spacing: Paper.Space.m) {
                HStack(spacing: Paper.Space.s) {
                    AskDecline("Not Now", action: nothing)
                    Button("Cancel", action: nothing)
                    Button("Remove Machine", role: .destructive, action: nothing)
                    Menu { Button("In an Hour", action: nothing) } label: { PaperMenuLabel("Later") }
                        .paperMenu()
                }
                HStack(spacing: Paper.Space.s) {
                    Button("Retry", action: nothing).controlSize(.small)
                    Button("Compare Digits", action: nothing)
                    Button("Add Folder", action: nothing).controlSize(.large)
                }
            }
            .buttonStyle(.paper)
        }
        /// Primary, split and busy.
        func sharpProminent() -> some View {
            HStack(spacing: Paper.Space.s) {
                Button("Approve", action: nothing).buttonStyle(.paperProminent)
                PaperSplitButton("Approve", menuLabel: "More Ways to Approve", action: nothing) {
                    Button("Approve for This Session", action: nothing)
                }
                Button("Add", action: nothing).buttonStyle(.paperProminent).paperBusy(true, verb: "Adding…")
            }
        }
        return button("Button", buttons, sharp: sharpButtons, sharpHeight: 88)
            + button("Primary button", { Button("Approve", action: nothing).buttonStyle(.paperProminent) },
                     sharp: sharpProminent, sharpHeight: 52)
            + button("Card button", cards, height: 88, sharp: cards, sharpHeight: 88)
    }

    @MainActor private static var compactButtons: [GalleryEntry] {
        func icons() -> some View {
            HStack(spacing: Paper.Space.m) {
                Button(action: nothing) {
                    Label("Close", icon: "xmark").labelStyle(.iconOnly)
                }
                .paperIconButton()
                Button(action: nothing) {
                    Label("Reload", icon: "arrow.clockwise").labelStyle(.iconOnly)
                }
                .paperIconButton(.borderless)
            }
        }
        /// The sharpened icon buttons (#8721): on their own (28), a toggle that is on, and in a row (24).
        func sharpIcons() -> some View {
            HStack(spacing: Paper.Space.s) {
                PaperIconButton("Reload", icon: "arrow.clockwise", shortcut: KeyboardShortcut("r"), action: nothing)
                PaperIconButton("Show Inspector", icon: "sidebar.right", isOn: true, action: nothing)
                Divider().frame(height: 20)
                HStack(spacing: Paper.Space.xs) {
                    PaperIconButton("Pin to Folder", icon: "pin", action: nothing)
                    PaperIconButton("Archive", icon: "archivebox", action: nothing)
                }
                .controlSize(.small)
            }
        }
        func link() -> some View {
            Button("Show Logs", action: nothing).paperLink()
        }
        return [
            GalleryEntry("Icon button", "normal") { icons() }
                .sharpened { sharpIcons() },
            GalleryEntry.system("Icon button", "hover", "The system draws the pointer's icon.")
                .sharpened { sharpIcons().environment(\.paperInteraction, .hover) },
            GalleryEntry.system("Icon button", "pressed", "The system draws the icon while pressed.")
                .sharpened { sharpIcons().environment(\.paperInteraction, .pressed) },
            GalleryEntry("Icon button", "disabled") { icons().disabled(true) }
                .sharpened { sharpIcons().disabled(true) },
            GalleryEntry.system("Icon button", "focused", "The system draws focus."),
            GalleryEntry("Link", "normal") { link() },
            GalleryEntry("Link", "disabled") { link().disabled(true) },
            GalleryEntry.system("Link", "focused", "The system draws focus."),
        ]
    }

    @MainActor private static var requestCards: [GalleryEntry] {
        func card(answered: Bool) -> some View {
            AskCard(icon: "questionmark.circle", title: "Which retry policy should the webhooks use?",
                    asker: "Asked by “Webhook retry policy” (Claude)") {
                if answered {
                    Text("Answered: Exponential backoff").appText(.supporting).foregroundStyle(Paper.secondary)
                }
            } decline: {
                AskDecline("No thanks", action: nothing)
            } buttons: {
                Button("Fixed 30 s", action: nothing).buttonStyle(.paper)
                Button("Exponential backoff", action: nothing).buttonStyle(.paperProminent)
            }
        }
        return [
            GalleryEntry("Request card", "waiting", width: 480, height: 150) { card(answered: false) }
                .sharpened(width: 600, height: 560) { SharpenedRequestCards.waiting },
            GalleryEntry("Request card", "answered", width: 480, height: 170) { card(answered: true).disabled(true) }
                .sharpened(width: 600, height: 300) { SharpenedRequestCards.answered },
            GalleryEntry("Request card", "inert", width: 480, height: 150) { card(answered: false).disabled(true) }
                .sharpened(width: 560, height: 170) { SharpenedRequestCards.question(.loaded).disabled(true) },
        ]
    }

    @MainActor private static var containers: [GalleryEntry] {
        func sheet(busy: Bool = false, note: PaperSheetNote? = nil, primary: String = "Declare") -> some View {
            PaperSheet(title: "Declare a resource", note: note, busy: busy) {
                Text("A resource is something only one agent may use at a time, such as a simulator or a port.")
                    .appText(.supporting).foregroundStyle(Paper.secondary)
                    .fixedSize(horizontal: false, vertical: true)
            } actions: {
                Button("Cancel", action: nothing).disabled(busy)
                Button(primary, action: nothing).buttonStyle(.paperProminent)
                    .paperBusy(busy, verb: "Declaring…")
            } link: {
                AskDecline("About resources", action: nothing)
            }
        }
        return [
            GalleryEntry("Section", "normal", width: 420, height: 150) {
                Form {
                    Section("Machines") {
                        LabeledContent("Name", value: "Fake machine 0001")
                        LabeledContent("Provider", value: "DigitalOcean")
                    }
                }
                .paperForm()
            },
            GalleryEntry("Sheet", "open", width: 460, height: 150) { sheet(busy: false) },
            GalleryEntry("Sheet", "busy", width: 460, height: 150) { sheet(busy: true) },
            GalleryEntry("Sheet", "failed", width: 460, height: 200) {
                sheet(note: .failure("Could not declare simulator: the machine is offline."), primary: "Try Again")
            },
            GalleryEntry("Sheet", "warning", width: 460, height: 200) {
                sheet(note: .warning("An agent holds simulator now. It keeps it until it is done."), primary: "Declare Anyway")
            },
        ]
    }

    @MainActor private static var messages: [GalleryEntry] {
        let tones: [(String, MessageTone)] = [("info", .neutral), ("warning", .attention), ("failure", .failure)]
        var entries: [GalleryEntry] = [
            GalleryEntry("Banner", "info", width: 480) {
                PaneBanner(tone: .neutral, "This Mac is offline.", detail: "Last update 5 min ago").closes(nothing)
            },
            GalleryEntry("Banner", "success", width: 480) { PaneBanner(tone: .success, "Fake machine 0001 joined.") },
            GalleryEntry("Banner", "warning", width: 480) {
                PaneBanner(tone: .warning, "The control plane is near capacity.") {
                    Button("Show Control Plane", action: nothing).buttonStyle(.paper)
                }
            },
            GalleryEntry("Banner", "failure", width: 480) {
                PaneBanner(tone: .failure, "Could not read issues.", detail: "GitHub: not found") {
                    Button("Try Again", action: nothing).buttonStyle(.paper)
                }
            },
            GalleryEntry("Banner", "busy", width: 480) {
                PaneBanner(tone: .neutral, symbol: nil, busy: true, announcement: "Reading issues…") {
                    Text("Reading issues…").appText(.supporting)
                } actions: {
                    EmptyView()
                }
            },
        ]
        // The banners on the sharpened look (#8724): the same views, which the Mac draws sharpened.
        entries = entries.map { entry in entry.sharpened { entry.view } }
        entries += tones.map { name, tone in
            GalleryEntry("Field note", name, height: 44) { FieldNote(tone: tone, text: "A name has letters, digits and - only.") }
        }
        entries += tones.map { name, tone in
            GalleryEntry("Sheet note", name, height: 44) { SheetNote(tone: tone, text: "Could not make the machine: the token was refused.") }
        }
        entries += [("info", MessageTone.neutral), ("success", .success), ("failure", .failure)].map { name, tone in
            GalleryEntry("Toast", name, width: 420, height: 72) {
                Toast(tone: tone, text: "Archived “Fix the checkout total rounding”.", id: name, dismiss: nothing)
            }
        }
        entries.append(.system("Alert", "open", "SwiftUI's native alert (.heldAlert), drawn by the system."))
        return entries
    }

    @MainActor private static var states: [GalleryEntry] {
        [
            GalleryEntry("Empty state", "empty", width: 360, height: 200) {
                ContentUnavailableView("No sessions", icon: "bubble.left.and.bubble.right",
                                       description: Text("A session you start in this folder shows here."))
            },
            GalleryEntry("Loading", "first load", width: 420, height: 110) {
                VStack(alignment: .leading, spacing: 0) { WorkPlaceholderRows(count: 3) }
                    .transaction { $0.animation = nil }
            },
            GalleryEntry.system("Loading", "refresh", "A spinning ProgressView or SyncedSpinner, which moves."),
            GalleryEntry("Last update", "just now", height: 36) { LastUpdateText(read: Date()) },
            GalleryEntry("Last update", "minutes", height: 36) { LastUpdateText(read: Date().addingTimeInterval(-5 * 60)) },
            GalleryEntry("Last update", "hours", height: 36) { LastUpdateText(read: Date().addingTimeInterval(-3 * 3_600)) },
            // Days ago is a date, which would change with today's: a read in another year
            // (15 Jun 2020, midday UTC, so no time zone moves its day) says the same every day.
            GalleryEntry("Last update", "days", height: 36) { LastUpdateText(read: Date(timeIntervalSinceReferenceDate: 613_915_200)) },
        ]
    }

    @MainActor private static var controls: [GalleryEntry] {
        let field = TextField("Name", text: .constant("fake-machine-0001"))
            .frame(width: 240)
        let picker = Picker("Region", selection: .constant("nyc3")) {
            Text("New York 3").tag("nyc3")
            Text("Amsterdam 3").tag("ams3")
        }
        .frame(width: 260)
        return [
            GalleryEntry("Switch", "on", height: 44) { Toggle("On hold", isOn: .constant(true)).switchStyle() },
            GalleryEntry("Switch", "off", height: 44) { Toggle("On hold", isOn: .constant(false)).switchStyle() },
            GalleryEntry("Switch", "disabled", height: 44) { Toggle("On hold", isOn: .constant(true)).switchStyle().disabled(true) },
            GalleryEntry("Picker", "normal", height: 44) { picker },
            GalleryEntry("Picker", "disabled", height: 44) { picker.disabled(true) },
            GalleryEntry("Field", "normal", height: 44) { field },
            GalleryEntry.system("Field", "focused", "The system draws the focus ring while the person types."),
            GalleryEntry("Field", "disabled", height: 44) { field.disabled(true) },
            GalleryEntry("Field", "failure", height: 64) {
                VStack(alignment: .leading, spacing: Paper.Space.xs) {
                    field
                    FieldNote(text: "A name has letters, digits and - only.")
                }
            },
            GalleryEntry("Chip", "normal", height: 36) {
                PageChip(title: "Open", count: 3, warns: false, on: false, action: nothing)
            },
            GalleryEntry("Chip", "attention", height: 40) {
                PageChip(title: "Failing", count: 3, warns: true, on: false, action: nothing)
            },
        ]
    }

    /// Components with a gallery entry on the Mac only. The tests take these
    /// from `entries` to get the Remote's, so they check the Remote's tiers on the Mac too.
    @MainActor static var macOnly: [GalleryEntry] {
        #if os(macOS)
        let projects = ["payments-api", "shop-web", "data-pipeline"].enumerated().map { index, name in
            DaemonAPI.Project(id: "p\(index + 1)", name: name,
                              repository: DaemonAPI.ProjectRepository(url: "https://github.com/example/\(name).git", branch: "main"))
        }
        let list = MachineProjectList(projects: projects, readAt: Date().addingTimeInterval(-60))
        func section(search: Bool) -> some View {
            Form {
                MachineProjectsSection(list: .success(list), selection: .constant(["p1"]),
                                       note: "The machine pulls these projects after its set-up.", allowsSearch: search)
            }
            .paperForm()
        }
        return macButtons + paperRows + groupHeaders + popoverAndHelpTag + [
            GalleryEntry("Machine project choices", "normal", width: 420, height: 300) { section(search: false) },
            GalleryEntry("Machine project choices", "filtered", width: 420, height: 380) { section(search: true) },
        ] + settings + toolbar + chatLines + startIn + pageFigures + listPages + mailListPages
        #else
        return []
        #endif
    }

    #if os(macOS)
    @MainActor private static var listPages: [GalleryEntry] {
        let rows = [
            PaperListPageRow(id: 1, name: "build-01", kind: "Linux · GCE", state: "Online", projects: ["shop-web"]),
            PaperListPageRow(id: 2, name: "build-02", kind: "Linux · GCE", state: "Stopped", projects: ["payments-api"]),
        ]
        func page(_ rows: [PaperListPageRow<Int>], find: String = "") -> some View {
            PaperListPage(title: "Machines", findPrompt: "Find machines", addTitle: "Add Machine…",
                          emptyMessage: "No machines.", noMatchesMessage: "No machines match.",
                          rows: rows, find: .constant(find), open: { _ in }, add: nothing)
        }
        return [
            GalleryEntry("List page", "rows", width: 540, height: 128) { page(rows) },
            GalleryEntry("List page", "empty", width: 540, height: 128) { page([]) },
            GalleryEntry("List page", "no matches", width: 540, height: 128) { page(rows, find: "build-03") },
        ]
    }

    /// The Mail layout's list page (#10397).
    @MainActor private static var mailListPages: [GalleryEntry] {
        let rows: [MailListRow<Int>] = [
            MailListRow(id: 1, name: "This Mac", trailing: "Online", line2: "macOS 27 · Apple silicon",
                        preview: "4 sessions working · payments-api, shop-web"),
            MailListRow(id: 2, dot: .failure, name: "lane-runner-4", trailing: "Set-up failed", line2: "Linux · DigitalOcean",
                        preview: "Install Go 1.25 failed: no space left on device. Retry or fix set-up."),
            MailListRow(id: 3, dot: .attention, name: "mini-studio", trailing: "Asks to join", line2: "macOS 27 · Apple silicon",
                        preview: "Asked 5 min ago from 192.168.1.40. Approve it to run sessions."),
        ]
        func page(problem: String? = nil) -> some View {
            MailListPage(rows: rows, problem: problem, emptyTitle: "No machines", emptyLine: "Machines run your sessions.",
                         selection: .constant(2)) { _ in
                Text("lane-runner-4").appText(.title).padding(Paper.Space.l).frame(maxWidth: .infinity, alignment: .topLeading)
            }
        }
        return [
            GalleryEntry("Mail list page", "rows", width: 720, height: 300) { page() },
            GalleryEntry("Mail list page", "failed read", width: 720, height: 300) { page(problem: "Could not read machines.") },
        ]
    }

    /// The destructive button and the menu and split buttons (#8720): today's look, and the
    /// sharpened one.
    @MainActor private static var macButtons: [GalleryEntry] {
        func destructive() -> some View {
            HStack(spacing: Paper.Space.s) {
                Button("Cancel", action: nothing)
                Button("Remove Machine", role: .destructive, action: nothing)
            }
            .buttonStyle(.paper)
        }
        func menu() -> some View {
            Menu { Button("In an Hour", action: nothing) } label: { PaperMenuLabel("Later") }
                .paperMenu()
        }
        func split() -> some View {
            PaperSplitButton("Approve", menuLabel: "More Ways to Approve", action: nothing) {
                Button("Approve for This Session", action: nothing)
            }
        }
        return [
            GalleryEntry("Destructive button", "normal", height: 52) { destructive() }
                .sharpened(height: 52) { destructive() },
            GalleryEntry("Destructive button", "disabled", height: 52) { destructive().disabled(true) }
                .sharpened(height: 52) { destructive().disabled(true) },
            GalleryEntry("Menu and split button", "menu", height: 52) { menu() }
                .sharpened(height: 52) { menu() },
            GalleryEntry("Menu and split button", "split", height: 52) { split() }
                .sharpened(height: 52) { split() },
        ]
    }

    /// The popover's content on paper and the help tag (#8724).
    @MainActor private static var popoverAndHelpTag: [GalleryEntry] {
        [
            GalleryEntry("Popover", "open", width: 320, height: 130) {
                PaperPopoverContent {
                    Text("build-01").appText(.supporting).fontWeight(.semibold)
                    Text("Online · 3 sessions · macOS 27").appText(.supporting).foregroundStyle(Paper.secondary)
                    Button("Open Machine", action: nothing)
                }
                .background(Paper.raised)
            },
            GalleryEntry.system("Help tag", "normal", "The system draws a tool tip while the pointer rests on the control."),
        ]
    }

    /// The window toolbar's icon buttons (#8866), on the Mac only.
    @MainActor private static var toolbar: [GalleryEntry] {
        func buttons(on: Bool) -> some View {
            HStack(spacing: Paper.Space.xs) {
                Button(action: nothing) { Label("Reload", icon: "arrow.clockwise") }
                    .paperToolbarButton()
                Button(action: nothing) { Label("Show Inspector", icon: "sidebar.right") }
                    .paperToolbarButton(isOn: on)
            }
            .padding(.horizontal, Paper.Space.s)
        }
        return [
            GalleryEntry("Toolbar", "normal", width: 200, height: 52) { buttons(on: false) },
            GalleryEntry("Toolbar", "on", width: 200, height: 52) { buttons(on: true) },
        ]
    }

    /// The settings section and row (#8725), with each state of the switch.
    @MainActor private static var settings: [GalleryEntry] {
        func row(_ isOn: Bool, _ state: PaperSettingState = .ready) -> some View {
            PaperSettingsSection("Notifications") {
                PaperSettingsRow("Ask before a push", help: "An agent waits for you before it pushes a branch.",
                                 isOn: .constant(isOn), state: state)
            }
        }
        let regions = [(value: "nyc3", title: "New York 3"), (value: "ams3", title: "Amsterdam 3"),
                       (value: "sfo3", title: "San Francisco 3")]
        let looks = [(value: "system", title: "System"), (value: "light", title: "Light"), (value: "dark", title: "Dark")]
        return [
            GalleryEntry("Settings section", "normal", width: 480, height: 230) {
                PaperSettingsSection("Agents", note: "These apply to every project in this window.") {
                    PaperSettingsRow("Keep the Mac awake", help: "While an agent works.", isOn: .constant(true))
                    PaperSettingsRow("Show costs", isOn: .constant(false))
                }
            },
            GalleryEntry("Settings row", "off", width: 480, height: 110) { row(false) },
            GalleryEntry("Settings row", "on", width: 480, height: 110) { row(true) },
            GalleryEntry.system("Settings row", "focused", "The system draws the focus ring round the switch."),
            GalleryEntry("Settings row", "locked", width: 480, height: 126) { row(true, .locked(by: "Set by the policy of Acme")) },
            GalleryEntry("Settings row", "saving", width: 480, height: 110) { row(true, .saving) },
            GalleryEntry("Settings row", "failed", width: 480, height: 136) {
                row(false, .failed("Could not save: the control plane is offline."))
            },
            GalleryEntry("Settings row", "checkbox", width: 480, height: 110) {
                PaperSettingsSection("Projects") {
                    PaperSettingsRow("payments-api", help: "The machine pulls it after its set-up.", checked: .constant(true))
                }
            },
            GalleryEntry("Settings row", "radio group", width: 480, height: 130) {
                PaperSettingsSection("Machines") {
                    PaperSettingsRow("Region", help: "Where new machines start.", selection: .constant("nyc3"),
                                     choices: regions, style: .radioGroup)
                }
            },
            GalleryEntry("Settings row", "segmented", width: 480, height: 110) {
                PaperSettingsSection("This app") {
                    PaperSettingsRow("Appearance", selection: .constant("system"), choices: looks, style: .segmented)
                }
            },
        ]
    }

    /// `PaperRow` (#8722) in each state of the approved row spec (#8583), at the sidebar's width.
    @MainActor private static var paperRows: [GalleryEntry] {
        let name = "Row"
        func entry(_ state: String, height: CGFloat = 40, width: CGFloat = 300,
                   @ViewBuilder _ row: () -> some View) -> GalleryEntry {
            GalleryEntry(name, state, width: width, height: height) {
                row().padding(.horizontal, Paper.Space.s).frame(maxHeight: .infinity).background(Paper.sidebar)
            }
        }
        let attention = StateTint.attention.color
        let pin = PaperRowMark(icon: "pin", name: "Pinned")
        let muted = PaperRowMark(icon: "bell.slash", name: "Muted")
        let workflow = PaperRowMark(icon: "bolt", name: "Started by a workflow")
        let agent = PaperRowMark(icon: "sparkles", name: "Started by an agent")
        return [
            entry("normal") { PaperRow("Retry failed Stripe webhooks", icon: "checkmark", tint: Paper.accent, time: "4 min") },
            entry("hover") {
                PaperRow("Retry failed Stripe webhooks", icon: "checkmark", tint: Paper.accent, time: "4 min")
                    .environment(\.paperInteraction, .hover)
            },
            entry("selected") {
                PaperRow("Fix the checkout total rounding", icon: "checkmark", tint: Paper.accent, time: "2 h")
                    .paperRowSelected()
            },
            entry("selected, window behind") {
                PaperRow("Fix the checkout total rounding", icon: "checkmark", tint: Paper.accent, time: "2 h")
                    .paperRowSelected()
                    .environment(\.appearsActive, false)
            },
            entry("unread") {
                PaperRow("Add Apple Pay to checkout", isUnread: true, icon: "checkmark", tint: Paper.accent, time: "now")
            },
            entry("place and marks") {
                PaperRow("Move the cache to Redis and drop the old store", place: "payments-api",
                         marks: [pin, muted, workflow, agent], icon: "pause.circle", tint: Paper.accent, time: "Tue")
            },
            entry("needs you", height: 58) {
                PaperRow("Which database for the cache?", detail: "Question · shop", state: "Needs you",
                         startsWithState: true, icon: "questionmark.circle", tint: attention, time: "4 min")
            },
            entry("indented", height: 128) {
                VStack(spacing: 0) {
                    PaperRow("Checkout epic", level: 0, icon: "checkmark", tint: Paper.accent, time: "1 h")
                    PaperRow("Card form", level: 1, icon: "checkmark", tint: Paper.accent, time: "1 h")
                    PaperRow("Card form tests", level: 2, icon: "checkmark", tint: Paper.accent, time: "2 h")
                    PaperRow("Snapshot fixtures", level: 3, icon: "checkmark", tint: Paper.accent, time: "3 h")
                }
            },
            entry("drop target") {
                PaperRow("Retry failed Stripe webhooks", icon: "checkmark", tint: Paper.accent, time: "4 min")
                    .paperRowDropTarget()
            },
            entry("machine offline") {
                PaperRow("Rotate the deploy keys", availability: .offline(machine: "build-01"),
                         icon: "checkmark", tint: Paper.accent, time: "3 Dec")
            },
            entry("folder missing") {
                PaperRow("Clean up the docs site", availability: .folderMissing,
                         icon: "checkmark", tint: Paper.accent, time: "3 Dec")
            },
            entry("search match") {
                PaperRow("Price cache for 5 minutes", icon: "checkmark", tint: Paper.accent, time: "Tue")
                    .paperRowMatch("cache")
            },
            entry("reading size", height: 96, width: 480) {
                PaperRow("Add Apple Pay to checkout", detail: "The card form now offers Apple Pay when the browser supports it, and the tests cover both paths.",
                         size: .reading, icon: "checkmark", tint: Paper.accent, time: "4 min")
            },
        ]
    }

    /// `PaperGroupHeader` (#8722) in each state of the approved row spec (#8583).
    @MainActor private static var groupHeaders: [GalleryEntry] {
        let name = "Group header"
        func entry(_ state: String, @ViewBuilder _ header: () -> some View) -> GalleryEntry {
            GalleryEntry(name, state, width: 300, height: 40) {
                header().padding(.horizontal, Paper.Space.s).frame(maxHeight: .infinity).background(Paper.sidebar)
            }
        }
        func folderMenu() -> some View {
            Button("Rename Folder…", action: nothing)
        }
        return [
            entry("project") { PaperGroupHeader("Shop", kind: .project, isExpanded: .constant(true), count: 15) },
            entry("folder") { PaperGroupHeader("shop-web", kind: .folder, isExpanded: .constant(true), count: 6) },
            entry("smart group") { PaperGroupHeader("Working", kind: .smart, isExpanded: .constant(true), count: 3) },
            entry("needs you") { PaperGroupHeader("Needs you", kind: .needsYou, isExpanded: .constant(true), count: 4) },
            entry("folded") {
                PaperGroupHeader("infra", kind: .project, isExpanded: .constant(false), count: 6,
                                 summary: "1 working · 1 unread")
            },
            entry("folded, needs you") {
                PaperGroupHeader("infra", kind: .project, isExpanded: .constant(false), count: 6,
                                 summary: "1 working", needsYouCount: 2)
            },
            entry("hover") {
                PaperGroupHeader("shop-web", kind: .folder, isExpanded: .constant(true), count: 6,
                                 onNewSession: nothing) { folderMenu() }
                    .environment(\.paperInteraction, .hover)
            },
            entry("pinned") {
                PaperGroupHeader("payments-api", kind: .folder, isExpanded: .constant(true), count: 3, isPinned: true)
            },
            entry("machine offline") {
                PaperGroupHeader("data-pipeline", kind: .folder, isExpanded: .constant(true), count: 2,
                                 availability: .offline(machine: "build-01"))
            },
            entry("folder missing") {
                PaperGroupHeader("docs-site", kind: .folder, isExpanded: .constant(true), count: 1,
                                 availability: .folderMissing)
            },
            entry("drop target") {
                PaperGroupHeader("Pinned", kind: .smart, isExpanded: .constant(true), count: 2).paperRowDropTarget()
            },
            GalleryEntry.system(name, "focused", "The list draws the focus ring of the header that has the keyboard."),
        ]
    }

    #endif

    @MainActor private static var artifactPreviews: [GalleryEntry] {
        [
            preview("document", type: "text/markdown", title: "README.md", Data("# Payments API\n\nRetries failed **Stripe** webhooks.".utf8)),
            preview("image", type: "image/png", title: "chart.png", GalleryPictures.png),
            // PDFKit draws a page after the view is laid out, so a picture of it is blank or not
            // as it happens: the gallery draws it, the tests do not.
            preview("PDF", type: "application/pdf", title: "report.pdf", GalleryPictures.pdf,
                    notDrawn: "PDFKit draws its pages later than a picture is taken; see it in the gallery."),
            preview("text", type: "application/json", title: "plan.json", Data(#"{"steps":["read","fix","test"]}"#.utf8)),
            preview("other", type: "application/zip", title: "build.zip", Data([0x50, 0x4B, 0x03, 0x04])),
        ]
    }

    @MainActor private static func preview(_ state: String, type: String, title: String, _ data: Data,
                                           notDrawn: String? = nil) -> GalleryEntry {
        let layer = GalleryPictures.layer(type: type, title: title, data: data)
        return GalleryEntry("Stored file preview", state, width: 360, height: 180, notDrawn: notDrawn) {
            if let layer { StoredArtifactPreview(layer: layer) } else { Text("No layer") }
        }
    }

    @MainActor private static var transcript: [GalleryEntry] {
        let reply = TranscriptEntry(id: GalleryPictures.id(1), at: galleryNow,
                                    kind: .agentMessage(messageID: "m1", text: "The webhooks now retry with exponential backoff, up to five times."))
        func run(_ status: String, id: Int) -> TranscriptItem {
            .toolRun(id: GalleryPictures.id(id), calls: [
                ToolCall(toolCallID: "t\(id)", title: "Run swift test", kind: "execute", status: status),
            ])
        }
        return [
            GalleryEntry("Notice or transcript row", "normal", width: 480, height: 72) { TranscriptRow(item: .entry(reply)) },
            GalleryEntry("Notice or transcript row", "working", width: 480, height: 56) { TranscriptRow(item: run("in_progress", id: 2)) },
            GalleryEntry("Notice or transcript row", "failure", width: 480, height: 56) { TranscriptRow(item: run("failed", id: 3)) },
        ]
    }

    /// The chat's Lines on the approved design (#8743): Mac only until
    /// the chat's port epic.
    /// Start in (#8746): the folder pill and its list, for project `shop` with `web` on this Mac
    /// and build-01, `api` on build-01 and `docs` on build-02, offline (#8586).
    @MainActor private static var startIn: [GalleryEntry] {
        let name = "Start in picker"
        let build01 = MachineRef(rawValue: "build-01"), build02 = MachineRef(rawValue: "build-02")
        let web = FolderKey(folder: URL(filePath: "/Users/me/code/shop/web"))
        func row(_ key: FolderKey, _ machine: String, offline: Bool = false) -> StartIn.Row {
            StartIn.Row(key: key, machine: machine, path: key.host == .mac ? "~/code/shop/web" : key.folder.path(percentEncoded: false),
                        isOffline: offline)
        }
        let folders = [
            StartIn.Folder(name: "web", rows: [row(web, "This Mac"),
                                                row(FolderKey(host: build01, folder: URL(filePath: "/srv/shop/web")), "build-01")]),
            StartIn.Folder(name: "api", rows: [row(FolderKey(host: build01, folder: URL(filePath: "/srv/shop/api")), "build-01")]),
            StartIn.Folder(name: "docs", rows: [row(FolderKey(host: build02, folder: URL(filePath: "/srv/shop/docs")), "build-02",
                                                    offline: true)]),
        ]
        func pill(_ title: String, hasMenu: Bool) -> some View {
            StartInPillLabel(title: title, hasMenu: hasMenu).frame(maxWidth: .infinity, maxHeight: .infinity)
        }
        return [
            GalleryEntry(name, "one place", width: 200, height: 40) { pill("web · This Mac", hasMenu: false) },
            GalleryEntry(name, "pill", width: 200, height: 40) { pill("web · This Mac", hasMenu: true) },
            GalleryEntry(name, "narrow", width: 200, height: 40) { pill("web", hasMenu: true) },
            GalleryEntry(name, "open", width: StartInList.width + 20, height: 330) {
                StartInList(folders: folders, current: web, project: "shop", choose: { _ in }, addFolder: nothing)
                    .background(Paper.raised)
            },
        ]
    }

    /// The pages' figures (#8770): the stat tile, the bar chart and the allowance meter; and a
    /// report's locked project chip (#8773).
    @MainActor private static var pageFigures: [GalleryEntry] {
        let tiles = [
            StatTileWords(key: "This month", value: "$612", detail: "30 days · Nov 6 to Dec 5"),
            StatTileWords(key: "Sessions", value: "48", detail: "12 more than last month"),
            StatTileWords(key: "Merged", value: "31", detail: "65 % of sessions"),
            StatTileWords(key: "Cycle time", value: "3 h 10 min", detail: "P85 · 41 items"),
        ]
        func grid() -> some View {
            StatTileGrid { ForEach(tiles, id: \.key) { StatTile($0) } }.padding(Paper.Space.s)
        }
        func dollars(_ value: Double) -> String { value.formatted(.currency(code: "USD").locale(Locale(identifier: "en_US"))) }
        func hours(_ value: Double) -> String { value.formatted(.number.precision(.fractionLength(1))) + " h" }
        let spend = BarSeries(title: "Spend by day", barName: "Day", valueName: "Spend", bars: zip(
            ["Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"], [18.4, 26.1, 41.75, 22.3, 30.9, 6.2, 3.8]
        ).map { BarSeries.Bar($0, value: $1, valueText: dollars($1)) })
        let cycle = BarSeries(title: "Cycle time by week", barName: "Week", valueName: "Cycle time", bars: zip(
            ["Oct 27", "Nov 3", "Nov 10", "Nov 17", "Nov 24", "Dec 1"], [2.5, 4.1, 3.2, 7.8, 2.9, 3.6]
        ).map { BarSeries.Bar($0, value: $1, valueText: hours($1)) }, rule: .p85)
        func chart(_ series: BarSeries, table: Bool = false, picked: String? = nil,
                   format: @escaping (Double) -> String) -> some View {
            BarChart(series, showsTable: table, picked: picked, format: format).padding(Paper.Space.m)
        }
        let tokens = StackedBarSeries(title: "Tokens a day", barName: "Day", parts: ["Input", "Output", "Cache writes"],
                                      bars: zip(["Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"],
                                                [[1.2, 0.3, 0.1], [2.0, 0.5, 0.2], [2.9, 0.9, 0.5], [1.6, 0.4, 0.2],
                                                 [2.2, 0.6, 0.3], [0.4, 0.1, 0.0], [0.2, 0.1, 0.0]]).map { day, values in
                                          StackedBarSeries.Bar(day, values: values.map { $0 * 1_000_000 },
                                                               valueTexts: values.map { "\($0)M" })
                                      },
                                      format: { ($0 / 1_000_000).formatted(.number.precision(.fractionLength(1))) + "M" })
        func stacked(table: Bool = false, picked: String? = nil) -> some View {
            StackedBarChart(tokens, showsTable: table, picked: picked).padding(Paper.Space.m)
        }
        func meter(_ used: Double, _ left: String) -> some View {
            AllowanceMeter(AllowanceMeterWords(title: "Claude Max, 5-hour window", used: used, left: left))
                .padding(Paper.Space.m)
                .frame(maxWidth: .infinity, alignment: .leading)
        }
        return [
            GalleryEntry("Stat tile", "one line", width: 900, height: 110) { grid() },
            GalleryEntry("Stat tile", "two across", width: 480, height: 200) { grid() },
            GalleryEntry("Bar chart", "average", width: 480, height: 260) { chart(spend, format: dollars) },
            GalleryEntry("Bar chart", "P85", width: 480, height: 260) { chart(cycle, format: hours) },
            GalleryEntry("Bar chart", "tip", width: 480, height: 260) { chart(spend, picked: "Wed", format: dollars) },
            GalleryEntry("Bar chart", "table", width: 480, height: 320) { chart(spend, table: true, format: dollars) },
            GalleryEntry("Bar chart", "picked", width: 480, height: 260) {
                BarChart(cycle, selection: .constant("Nov 17"), format: hours).padding(Paper.Space.m)
            },
            GalleryEntry("Report project chip", "locked", width: 240, height: 44) {
                ReportProjectChip(name: "shop").frame(maxWidth: .infinity, maxHeight: .infinity)
            },
            GalleryEntry("Project achievement card", "earned", width: 320, height: 92) {
                ProjectAchievementCard(achievement: .firstAgent, at: galleryNow).padding(Paper.Space.s)
            },
            GalleryEntry("Project achievement card", "unearned", width: 320, height: 92) {
                ProjectAchievementCard(achievement: .firstWorkflow, at: nil).padding(Paper.Space.s)
            },
            GalleryEntry("Stacked bar chart", "legend", width: 480, height: 280) { stacked() },
            GalleryEntry("Stacked bar chart", "tip", width: 480, height: 300) { stacked(picked: "Wed") },
            GalleryEntry("Stacked bar chart", "table", width: 480, height: 340) { stacked(table: true) },
            GalleryEntry("Allowance meter", "normal", width: 300, height: 90) { meter(0.62, "$19 left of $50") },
            GalleryEntry("Allowance meter", "nearly out", width: 300, height: 90) { meter(0.86, "$7 left of $50") },
            GalleryEntry("Allowance meter", "out", width: 300, height: 90) { meter(1, "None left · resets at 4:00 PM") },
            GalleryEntry("Allowance meter", "beside", width: 560, height: 70) {
                meter(0.62, "$19 left of $50").environment(\.windowIsNarrow, false)
            },
        ] + pageStates
    }

    /// The states of every page (#8775): first load, refreshing, an offline machine, empty.
    @MainActor private static var pageStates: [GalleryEntry] {
        func padded(_ view: some View) -> some View {
            view.padding(Paper.Space.m).frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        }
        let name = "Page states"
        return [
            GalleryEntry(name, "first load rows", width: 480, height: 300) {
                padded(PageFirstLoad(.rows, reading: PageStateWords.reading(7, of: 12)))
            },
            GalleryEntry(name, "first load tiles", width: 480, height: 230) {
                padded(PageFirstLoad(.tiles(4), reading: PageStateWords.reading(7, of: 12)).environment(\.windowIsNarrow, true))
            },
            GalleryEntry(name, "first load bars", width: 480, height: 220) { padded(PageFirstLoad(.bars)) },
            GalleryEntry(name, "updating", width: 480, height: 50) { padded(PageUpdating(machines: (7, 12))) },
            GalleryEntry(name, "offline machine", width: 520, height: 70) {
                padded(MissingMachinesStrip(offline: ["gpu-01"], total: 4))
            },
            GalleryEntry(name, "empty", width: 480, height: 260) {
                padded(PageEmpty("No machines in shop", icon: "desktopcomputer",
                                 line: "Add a folder of shop to a machine, and it shows here.") {
                    Button("Add Machine…") {}
                })
            },
        ]
    }

    @MainActor private static var chatLines: [GalleryEntry] {
        func call(_ title: String, _ kind: String, _ status: String = "completed", output: JSONValue? = nil) -> ToolCall {
            ToolCall(toolCallID: title, title: title, kind: kind, status: status, rawOutput: output)
        }
        let running: TranscriptItem = .toolRun(id: GalleryPictures.id(4), calls: [
            call("Read Package.swift", "read"), call("Read Sources/Retry.swift", "read"),
            call("Search for backoff", "search"), call("Run swift test", "execute", "in_progress"),
        ])
        let failed: TranscriptItem = .toolRun(id: GalleryPictures.id(5), calls: [
            call("Read Sources/Retry.swift", "read"),
            call("Run swift test", "execute", "failed", output: .object(["exit_code": .int(1)])),
        ])
        let output = (1...22).map { "Test Case 'RetryTests.test\($0)' passed (0.00\($0) seconds)." }.joined(separator: "\n")
        let diff = ToolCallContent.Diff(path: "Sources/Webhooks/Retry.swift",
                                        oldText: "let attempts = 3\nlet delay = 1.0\nfunc send() {}\n",
                                        newText: "let attempts = 5\nlet delay = 1.0\nlet factor = 2.0\nfunc send() {}\n")
        let plan = Plan(entries: [
            PlanEntry(content: "Read the webhook code", status: .completed),
            PlanEntry(content: "Add the backoff", status: .completed),
            PlanEntry(content: "Run the tests", status: .inProgress),
            PlanEntry(content: "Write the release note"),
        ])
        return [
            GalleryEntry("Chat line", "tool run", width: 480, height: 40) {
                TranscriptRow(item: running)
            },
            GalleryEntry("Chat line", "failed call", width: 480, height: 90) {
                TranscriptRow(item: failed)
            },
            GalleryEntry("Chat line", "result well", width: 480, height: 320) {
                ResultWell(label: ChatLines.outputLabel(exitCode: 0), text: output)
            },
            GalleryEntry("Chat line", "diff", width: 480, height: 170) {
                ChatDiff(diff: diff)
            },
            GalleryEntry("Chat line", "plan", width: 480, height: 140) {
                VStack(alignment: .leading, spacing: 6) {
                    RecordLine(head: "Plan", detail: ChatLines.planDone(plan))
                    PlanSteps(plan: plan)
                }
            },
        ].map { entry in
            var sharpened = entry
            sharpened.view = AnyView(entry.view.environment(\.chatSharpened, true))
            return sharpened
        }
    }
}

private extension View {
    /// A switch with its label shown, as `design/components.json` asks; the Remote's default.
    @ViewBuilder func switchStyle() -> some View {
        #if os(macOS)
        toggleStyle(.switch)
        #else
        self
        #endif
    }
}

/// Made-up files for the previews: drawn here, so the gallery reads nothing from disk.
enum GalleryPictures {
    static func id(_ n: Int) -> UUID {
        UUID(uuidString: String(format: "00000000-0000-0000-0000-%012d", n)) ?? UUID()
    }

    /// A stored layer from its parts: the type has no public initialiser, as the wire decodes it.
    static func layer(type: String, title: String, data: Data) -> DaemonAPI.StoredArtifactLayer? {
        let json: [String: Any] = ["mediaType": type, "digest": "sha256:0", "title": title, "size": data.count,
                                   "data": data.base64EncodedString()]
        guard let encoded = try? JSONSerialization.data(withJSONObject: json) else { return nil }
        return try? JSONDecoder().decode(DaemonAPI.StoredArtifactLayer.self, from: encoded)
    }

    /// Three bars, as a chart's picture.
    @MainActor static var png: Data {
        #if os(macOS)
        let image = NSImage(size: CGSize(width: 120, height: 80), flipped: false) { rect in
            NSColor.paperSelection.setFill()
            rect.fill()
            NSColor.paperInk.setFill()
            for (index, height) in [30.0, 55, 42].enumerated() {
                NSRect(x: 15 + Double(index) * 35, y: 10, width: 20, height: height).fill()
            }
            return true
        }
        guard let tiff = image.tiffRepresentation, let bitmap = NSBitmapImageRep(data: tiff) else { return Data() }
        return bitmap.representation(using: .png, properties: [:]) ?? Data()
        #else
        let renderer = UIGraphicsImageRenderer(size: CGSize(width: 120, height: 80))
        return renderer.pngData { context in
            UIColor(Paper.selection).setFill()
            context.fill(CGRect(x: 0, y: 0, width: 120, height: 80))
            UIColor(Paper.ink).setFill()
            for (index, height) in [30.0, 55, 42].enumerated() {
                context.fill(CGRect(x: 15 + Double(index) * 35, y: 70 - height, width: 20, height: height))
            }
        }
        #endif
    }

    /// One page with one line on it.
    @MainActor static var pdf: Data {
        let data = NSMutableData()
        var box = CGRect(x: 0, y: 0, width: 200, height: 120)
        guard let consumer = CGDataConsumer(data: data as CFMutableData),
              let context = CGContext(consumer: consumer, mediaBox: &box, nil) else { return Data() }
        context.beginPDFPage(nil)
        #if os(macOS)
        context.setFillColor(NSColor.paperInk.cgColor)
        #else
        context.setFillColor(UIColor(Paper.ink).cgColor)
        #endif
        context.fill(CGRect(x: 20, y: 50, width: 160, height: 20))
        context.endPDFPage()
        context.closePDF()
        return data as Data
    }
}
#endif
