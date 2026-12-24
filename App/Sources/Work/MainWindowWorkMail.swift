import AgentsKitCore
import SwiftUI

/// Work's Issues, Pull requests and Releases in the Mail layout (#10399): the list column of
/// `MailListPage` and the item's page beside it. Next and Deploys keep their pages. The read, the
/// states and the item's page are Work's own; only the rows are drawn here.
struct MainWindowWorkMail: View {
    let work: MainWindowWorkModel
    let kind: WorkList.Kind
    @Bindable var list: WorkListState

    private var selection: Binding<String?> {
        Binding(get: { work.workPlace.kind == kind ? work.workPlace.ref : nil },
                set: { ref in
                    if let ref { work.showWork(WorkPlace(kind: kind, ref: ref, fromList: true)) }
                })
    }

    /// What a failed read says, from the list and from each machine's forge.
    private var problem: String? {
        let machines = work.forgeMachines
        let errors = (list.lists ?? []).flatMap { entry in
            (entry.list.errors ?? []).map { e in
                WorkList.errorWords(e, machine: machines.count > 1 ? machines.first { $0.id == entry.host }?.name : nil)
            }
        }
        let lines = [list.problem].compactMap { $0 } + errors
        return lines.isEmpty ? nil : ([WorkLook.couldNotRead(kind)] + lines).joined(separator: ". ")
    }

    private var isReading: Bool {
        list.rows.isEmpty && (list.lists == nil || list.reading) && problem == nil
    }

    var body: some View {
        MailListPage(rows: list.rows.map(Self.row), problem: problem, isReading: isReading,
                     emptyTitle: WorkLook.emptyTitle(kind, state: list.filter.state, filtered: WorkLook.narrows(list.filter)),
                     emptyLine: WorkLook.emptyLine(kind, repos: Array(list.repos), project: work.isProjectWindow),
                     selection: selection) { _ in
            WorkView(model: work)
                .webPlaceLinks()
                .environment(\.workPageTitle, MainWindowWork.title)
        }
        .toolbar {
            ToolbarItem {
                TextField(MainWindowWork.findPrompt(kind), text: $list.filter.text)
                    .textFieldStyle(.roundedBorder)
                    .frame(width: 160)
            }
            .paperToolbarBackground()
            ToolbarItem(placement: .primaryAction) {
                WorkRefreshButton(running: list.reading || list.loadingMore) { list.asked += 1 }
            }
            .paperToolbarBackground()
        }
        .onChange(of: work.workSource, initial: true) { _, source in work.workLists.source = source }
        .workTask(id: list.ask) { await list.load(model: work) }
        .onChange(of: work.workProjects, initial: true) { _, projects in
            if list.project == nil { list.projects = projects }
        }
    }

    /// The row: the title and its state or age; number · project · labels; what the forge says of it.
    static func row(_ row: WorkList.Row) -> MailListRow<String> {
        let title = ForgeMarkdown.titleParts(row.title).map(\.text).joined()
        var line2 = [WorkList.shortRef(row.node.ref), WorkList.repoName(row.repo)]
        line2.append(contentsOf: row.labels.map(\.name))
        var preview = [WorkLook.reviewWord(row.review), WorkLook.checks(row.checks)?.accessibilityLabel,
                       row.status, row.author, WorkLook.commentsWords(row.comments).map { "\($0) comments" }]
            .compactMap { $0 }.filter { !$0.isEmpty }
        if preview.isEmpty { preview = [WorkLook.rowLine(row, compact: true)] }
        return MailListRow(id: row.id, dot: WorkLook.checks(row.checks) == .failing ? .attention : nil,
                           name: title, trailing: row.state == "open" ? WorkLook.ago(row.updated) : row.state.capitalized,
                           line2: line2.joined(separator: " · "), preview: preview.joined(separator: " · "))
    }
}
