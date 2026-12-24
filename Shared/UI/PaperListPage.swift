import SwiftUI

/// A row in a list page. A row can belong to several projects.
struct PaperListPageRow<ID: Hashable>: Identifiable {
    let id: ID
    let name: String
    let kind: String
    let state: String
    let projects: [String]

    var projectNames: String { projects.joined(separator: ", ") }

    func matches(_ query: String) -> Bool {
        query.isEmpty || [name, kind, projectNames].contains { $0.localizedStandardContains(query) }
    }
}

#if os(macOS)
/// The toolbar and table pattern for pages that open one item at a time.
struct PaperListPage<ID: Hashable>: View {
    let title: LocalizedStringKey
    let findPrompt: LocalizedStringKey
    let addTitle: LocalizedStringKey
    /// The + button's help when it cannot add here; its title otherwise.
    var addHelp: LocalizedStringKey?
    /// False on a page whose rows all belong to the page's own project (Artifacts, #10395).
    var showsProject = true
    let emptyMessage: LocalizedStringKey
    let noMatchesMessage: LocalizedStringKey
    let rows: [PaperListPageRow<ID>]
    @Binding var find: String
    let open: (ID) -> Void
    let add: (() -> Void)?

    @State private var selection: ID?

    var body: some View {
        let query = find.trimmingCharacters(in: .whitespacesAndNewlines)
        let matches = rows.filter { $0.matches(query) }
        Table(matches, selection: $selection) {
            TableColumn("Name") { row in
                Text(row.name).fontWeight(.semibold).lineLimit(1)
            }
            .width(min: 90, ideal: 104)
            TableColumn("Kind") { row in
                Text(row.kind).lineLimit(1)
            }
            .width(min: 55, ideal: 76)
            TableColumn("State") { row in
                Text(row.state).lineLimit(1)
            }
            .width(min: 55, ideal: 64)
            if showsProject {
                TableColumn("Project") { row in
                    Text(row.projects.isEmpty ? "—" : row.projectNames)
                        .lineLimit(1)
                        .help(row.projectNames)
                }
                .width(min: 60, ideal: 64)
            }
        }
        .accessibilityLabel(Text(title))
        .scrollContentBackground(.hidden)
        .overlay(alignment: .topLeading) {
            if matches.isEmpty {
                Text(query.isEmpty ? emptyMessage : noMatchesMessage)
                    .appText(.supporting)
                    .foregroundStyle(Paper.tertiary)
                    .padding(.horizontal, Paper.Space.m)
                    .padding(.top, Paper.Space.xxxl)
                    .allowsHitTesting(false)
            }
        }
        .onChange(of: selection) { _, id in
            guard let id else { return }
            selection = nil
            open(id)
        }
        .toolbar {
            ToolbarItem {
                TextField(findPrompt, text: $find)
                    .textFieldStyle(.roundedBorder)
                    .frame(width: 132)
            }
            .paperToolbarBackground()
            ToolbarItem {
                Button { add?() } label: {
                    Label { Text(addTitle) } icon: { Image(toolbarIcon: "plus") }
                }
                .paperToolbarButton()
                .help(Text(addHelp ?? addTitle))
                .disabled(add == nil)
            }
            .paperToolbarBackground()
        }
    }
}

#else
/// The Remote's list page (#10259): the Mac's pattern on a phone or a pad. Find is the page's search
/// field, a row is the name over "Kind · State" and the projects it is in, and + is the one button,
/// present only when the Remote can add (`add` is nil when it cannot).
struct PaperListPage<ID: Hashable, Link: View, Top: View>: View {
    let findPrompt: LocalizedStringKey
    let addTitle: LocalizedStringKey
    let emptyMessage: LocalizedStringKey
    let noMatchesMessage: LocalizedStringKey
    let rows: [PaperListPageRow<ID>]
    @Binding var find: String
    /// The row's link: a row is its label, and the page that opens is the caller's.
    @ViewBuilder let link: (ID, AnyView) -> Link
    /// Banners and status above the rows.
    @ViewBuilder let top: () -> Top
    let add: (() -> Void)?
    @Environment(\.dynamicTypeSize) private var typeSize

    var body: some View {
        let query = find.trimmingCharacters(in: .whitespacesAndNewlines)
        let matches = rows.filter { $0.matches(query) }
        List {
            top().listRowBackground(Color.clear)
            ForEach(matches) { row in
                link(row.id, AnyView(label(row)))
            }
            if matches.isEmpty {
                Text(query.isEmpty ? emptyMessage : noMatchesMessage)
                    .appText(.supporting)
                    .foregroundStyle(Paper.tertiary)
                    .listRowBackground(Color.clear)
            }
        }
        .searchable(text: $find, prompt: findPrompt)
        .toolbar {
            if let add {
                ToolbarItem(placement: .primaryAction) {
                    Button(action: add) { Label(addTitle, icon: "plus") }
                }
            }
        }
    }

    private func label(_ row: PaperListPageRow<ID>) -> some View {
        let detail = [row.kind, row.state].filter { !$0.isEmpty }.joined(separator: " · ")
        return PaperRow(row.name, detail: [detail, row.projectNames].filter { !$0.isEmpty }.joined(separator: " · "),
                        size: typeSize.isAccessibilitySize ? .reading : .list,
                        time: nil) { EmptyView() }
    }
}
#endif
