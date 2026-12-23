import AgentsKitCore
import SwiftUI
import UIKit

struct RemoteSessionsUpdateBanner: View {
    @Environment(RemoteModel.self) private var model

    var body: some View {
        if model.sessionsSnapshot == .failed {
            LastUpdateTimeline(read: model.sessionsLastRead ?? model.lastReadAt ?? .distantPast) { now in
                PaneBanner(tone: .attention, symbol: "exclamationmark.triangle",
                           line: LastUpdate.banner("Could not update sessions from \(model.macName).",
                                                   read: model.sessionsLastRead ?? model.lastReadAt, now: now),
                           primary: StripButton(title: "Try Again") { Task { await model.catchUp() } })
            }
            .paneBannerInset()
        } else if model.sessionsSnapshot == .loading, let read = model.sessionsLastRead ?? model.work.copyReadAt {
            LastUpdateTimeline(read: read) { now in
                PaneBanner(tone: .neutral, line: LastUpdate.banner("Updating sessions…", read: read, now: now))
            }
            .paneBannerInset()
        }
    }
}

/// One thing waiting for an OK under Needs You (#773), the window's `ApprovalListRow`: a
/// tap opens its Review page (#1472), pushed on an iPhone; a long press answers at once, and
/// so do Approve, a leading swipe, and Deny, a trailing one (#3763).
struct RemoteApprovalRow: View {
    @Environment(RemoteModel.self) private var model
    let approval: Approval
    let folder: FolderKey
    let place: String?

    private var item: SidebarItem { .review(approval.id, in: folder) }

    var body: some View {
        // A dot and the title with quiet rows (#9838).
        QuietNeedRow(approval: approval, place: place) { ApprovalRowLabel(approval: approval, place: place) }
            .paperTag(item)
            .swipeActions(edge: .leading, allowsFullSwipe: false) {
                if approval.actions.contains(.approve) {
                    Button(approval.word(for: .approve), icon: "checkmark") { answerNow(.approve) }
                        .tint(Paper.accent)
                }
            }
            .swipeActions(edge: .trailing, allowsFullSwipe: false) {
                if approval.actions.contains(.deny) {
                    Button(approval.word(for: .deny), icon: "xmark") { answerNow(.deny) }
                        .tint(StateTint.failure.color)
                }
            }
            .contextMenu {
                Button("Review…", icon: "doc.text.magnifyingglass") { model.sidebarItem = item }
                if approval.actions.contains(.approve) {
                    Button(approval.word(for: .approve)) { answerNow(.approve) }
                }
                if approval.actions.contains(.deny) {
                    Button(approval.word(for: .deny)) { answerNow(.deny) }
                }
                if approval.actions.contains(.requestChanges) {
                    Button(approval.word(for: .requestChanges) + "…") { model.sidebarItem = item }
                }
            }
    }

    private func answerNow(_ action: Approval.Action) {
        Task { await model.settleApproval(approval, action, for: folder) }
    }
}

/// A pull request waiting for the person's approval, under For Review (#3330), the window's
/// `ReviewPullListRow`: a tap opens its Work page, with its screenshots, or its forge page when
/// the host said no ref; Dismiss is a swipe and in
/// the long press, and takes it out for good.
struct RemoteReviewPullRow: View {
    @Environment(RemoteModel.self) private var model
    @Environment(\.openURL) private var openURL
    let pull: ReviewPull
    let folder: FolderKey
    let place: String?

    var body: some View {
        Button(action: open) {
            QuietNeedRow(title: pull.title, detail: "Pull request #\(pull.number) · \(pull.repo)", place: place,
                         since: pull.updatedAt, dot: .attention, icon: "arrow.triangle.pull", isUnread: pull.isUnread,
                         state: "pull request waiting for your approval") {
                ReviewPullRowLabel(pull: pull, place: place)
            }
        }
        .paperRowButton()
        .swipeActions(edge: .trailing, allowsFullSwipe: true) {
            Button("Dismiss", icon: "xmark") { dismissNow() }
                .tint(Paper.edge)
        }
        .contextMenu {
            Button("Open Pull Request", icon: "arrow.up.right.square", action: open)
            Button("Dismiss", icon: "xmark") { dismissNow() }
        }
        .accessibilityAction(named: "Dismiss", dismissNow)
    }

    private func dismissNow() {
        Task { await model.dismissReview(pull, in: folder.folder) }
    }

    /// Opens its Work page, else its forge page, and draws it read from then on (#3464).
    private func open() {
        if let ref = pull.ref { model.showWork(WorkPlace(kind: .pr, ref: ref)) } else { openURL(pull.url) }
        Task { await model.openReview(pull, in: folder.folder) }
    }
}

/// One request to the person under Needs You (#3864), the window's `RequestListRow`: a tap
/// opens the session that asked it, where its card takes the answer. A secret's use (#4017)
/// has no card: Approve is a leading swipe, Deny a trailing one, and the long press has
/// all its answers, as an approval's row has. A terminal's agents-secret (#4179) has no session
/// to open: its long press has Approve, Approve for 1 Hour and Deny.
struct RemoteRequestRow: View {
    @Environment(RemoteModel.self) private var model
    let request: NeedRequest
    let place: String?

    var body: some View {
        if let id = request.askedBy {
            let asker = model.work.agent(id)?.title
            answers(quiet(asker: asker) { RequestRowLabel(request: request, asker: asker, place: place) }
                .paperTag(SidebarItem.session(id)))
        } else if request.isTerminal {
            answers(quiet(asker: nil) { RequestRowLabel(request: request, place: place) })
        }
    }

    /// A dot and the title with quiet rows (#9838): yellow for attention.
    private func quiet(asker: String?, @ViewBuilder full: @escaping () -> RequestRowLabel) -> some View {
        QuietNeedRow(title: request.title(asker: asker), detail: request.line(asker: asker), place: place,
                     since: request.askedAt, dot: .attention, icon: request.symbol,
                     state: "Needs you", full: full)
    }

    private func answers(_ row: some View) -> some View {
        row
            .swipeActions(edge: .leading, allowsFullSwipe: false) {
                if let use = request.secretUse, use.awayActions.contains(.once) {
                    Button(NeedRequest.Action.once.word, icon: "checkmark") { answerNow(.once) }
                        .tint(Paper.accent)
                }
            }
            .swipeActions(edge: .trailing, allowsFullSwipe: false) {
                if request.secretUse != nil {
                    Button(NeedRequest.Action.deny.word, icon: "xmark") { answerNow(.deny) }
                        .tint(StateTint.failure.color)
                }
            }
            .contextMenu {
                if let use = request.secretUse {
                    ForEach(use.awayActions, id: \.self) { action in
                        Button(action.word, role: action == .deny ? .destructive : nil) { answerNow(action) }
                    }
                }
            }
    }

    private func answerNow(_ action: NeedRequest.Action) {
        Task { await model.answerSecretUse(request, action) }
    }
}

/// A workflow that has stopped working, under Needs You (#989), the window's
/// `FailedWorkflowRow`: a tap opens the run's agent, or the workflow when no agent ran;
/// Dismiss is a swipe and in the long press.
struct RemoteFailedWorkflowRow: View {
    @Environment(RemoteModel.self) private var model
    let approval: Approval
    let folder: FolderKey
    let place: String?

    var body: some View {
        QuietNeedRow(approval: approval, place: place) { ApprovalRowLabel(approval: approval, place: place) }
            .paperTag(item)
            .swipeActions(edge: .trailing, allowsFullSwipe: true) {
                if approval.actions.contains(.dismiss) {
                    Button(approval.word(for: .dismiss), icon: "xmark") { dismissNow() }
                        .tint(Paper.edge)
                }
            }
            .contextMenu {
                if approval.agentID != nil {
                    Button("Open Workflow", icon: "flowchart") { model.sidebarItem = workflow }
                }
                if approval.actions.contains(.dismiss) {
                    Button(approval.word(for: .dismiss), icon: "xmark") { dismissNow() }
                }
            }
    }

    private var item: SidebarItem { approval.agentID.map(SidebarItem.session) ?? workflow }

    private var workflow: SidebarItem {
        let id = model.work.workflows(in: folder.folder).first { $0.workflowID == approval.key }?.id
            ?? folder.folder.path + "/" + approval.key
        return .workflow(id, in: folder)
    }

    private func dismissNow() {
        Task { await model.settleApproval(approval, .dismiss, for: folder) }
    }
}

extension View {
    /// Red when the page has something wrong to say (#587): the row has no figure at its
    /// end to colour, which is only a session's.
    /// `tint` is the attention orange for a page that only warns (#4161).
    /// With quiet rows (#9838) the icon is grey (tertiary) and never warns: trouble
    /// shows on the rail's badge and on the page (#9832).
    func activityIcon(_ systemImage: String, warns: Bool = false, tint: StateTint = .failure) -> some View {
        modifier(ActivityIcon(systemImage: systemImage, warns: warns, tint: tint))
    }
}

private struct ActivityIcon: ViewModifier {
    @Environment(\.paperRowIcons) private var grey
    let systemImage: String
    let warns: Bool
    let tint: StateTint

    func body(content: Content) -> some View {
        HStack(spacing: 8) {
            Image(icon: systemImage)
                .sidebarMark(grey ? AnyShapeStyle(Paper.tertiary)
                             : warns ? tint.style(or: .primary) : AnyShapeStyle(Paper.accent))
                .frame(width: 20)
                .accessibilityHidden(true)
            content
        }
    }
}

/// A folder's long-press menu: New Session, Open Folder, its hidden views and Pin. Folder
/// management (Agent Configuration, Project, the Drop Box, Archive, Export and Import) is
/// Mac + web (#2798).
private struct FolderMenuItems: View {
    @Environment(RemoteModel.self) private var model
    let summary: DaemonAPI.FolderSummary
    /// The project's other folders (#3278): with any, Folders lists them, to open one.
    /// Managing them is the Mac's and the web page's (#2798).
    var others: [DaemonAPI.FolderSummary] = []

    var body: some View {
        NewSessionButton(folder: summary.key)
        // The folder alone (#1089): a scene of its own on an iPad, a screen on an iPhone.
        OpenFolderButton(key: summary.key)
        if !others.isEmpty {
            Menu(SidebarProjects.foldersMenu) {
                ForEach([summary] + others, id: \.key) { folder in
                    let state = SidebarProjects.state(offline: model.hostIsOffline(folder.host),
                                                      workspaceState: model.controlHost(folder.host)?.workspace?.workspaceState)
                    Menu(SidebarProjects.folderLine(folder, machine: model.hostLabel(folder.host), state: state)) {
                        Button(SidebarProjects.openFolder) { model.sidebarItem = .folder(folder.key) }
                    }
                }
            }
        }
        ShowHiddenViewsButton(summary: summary)
        // Work at Once, Sessions and Policy (#2798 kept the rest of it on the Mac and the web).
        Button(RemoteProjectSettingsWords.menuItem, icon: "gearshape") {
            model.projectSettingsFolder = summary.key
        }
        .disabled(model.hostIsOffline(summary.host))
        // To the top of the sidebar, as the window's Pin.
        Button {
            Task { await model.setPinned(!summary.folder.isPinned, for: summary) }
        } label: {
            Label(summary.folder.isPinned ? "Unpin" : "Pin",
                  icon: summary.folder.isPinned ? "pin.slash" : "pin")
        }
        .disabled(model.isStale(on: summary.host))
    }
}

/// New session in a folder: its page, the start form (029, #366).
struct NewSessionButton: View {
    @Environment(RemoteModel.self) private var model
    let folder: FolderKey

    var body: some View {
        Button {
            model.sidebarItem = .folder(folder)
        } label: {
            Label("New Session", icon: "plus")
        }
        .disabled(model.isStale)
    }
}

/// The Runtimes row under Activity, as the window's: the title alone (#587), how many of
/// the Mac's runtimes work said to VoiceOver, and none working turns the row's icon red
/// (#379).
struct RuntimesRow: View {
    @Environment(RemoteModel.self) private var model
    /// Quiet rows (#9838): the title only; VoiceOver keeps the words.
    @Environment(\.paperRowIcons) private var titleOnly

    var title = "Runtimes"

    var body: some View {
        let tally = RuntimeTally(model.runtimes, allowances: model.runtimeAllowances)
        VStack(alignment: .leading, spacing: 2) {
            HStack {
                Text(title)
                Spacer()
            }
            // An allowance nearly used up (#3956): the runtime, in grey under the title.
            // On course to run out before the week resets (#5000) says so in the same place.
            // Else how many are available (#8546), as the window's row.
            if !titleOnly, let line = tally.map({ $0.lowWords ?? $0.availableWords }) {
                Text(line).appText(.fine).foregroundStyle(Paper.secondary).lineLimit(1)
                    .accessibilityHidden(true)
            }
        }
        .accessibilityElement(children: .combine)
        // VoiceOver hears the line with the reset (#5000), in place of the grey line.
        .accessibilityValue(tally.map { [$0.noneWorking ? "None of \($0.total) working"
                                                        : "\($0.working) of \($0.total) working", $0.lowDetail]
                                .compactMap { $0 }.joined(separator: ", ") } ?? "")
        .accessibilityHint("Opens Runtimes")
    }
}

/// The regular iPad sidebar's search field (#176).
struct SidebarSearchField: ViewModifier {
    @Environment(RemoteModel.self) private var model
    @Environment(\.padSessionSearch) private var padSessionSearch
    let isOn: Bool

    func body(content: Content) -> some View {
        if isOn, let padSessionSearch {
            content.searchable(text: Bindable(model).sidebarSearch, isPresented: padSessionSearch,
                               prompt: "Search")
        } else if isOn {
            content.searchable(text: Bindable(model).sidebarSearch, prompt: "Search")
        } else {
            content
        }
    }
}

/// Quiet rows (#9838), as the Mac's (#9835, #9836): in a sidebar list, a row with
/// status is the title and its dot at the right, and a row without is a grey icon and the title.
/// A long press says the rest; VoiceOver keeps the full words.
private struct RemoteQuietRows: ViewModifier {

    func body(content: Content) -> some View {
        content.paperRowQuiet()
    }
}

extension View {
    /// Draws the sidebar list's rows quiet (#9838).
    func remoteQuietRows() -> some View {
        modifier(RemoteQuietRows())
    }
}
