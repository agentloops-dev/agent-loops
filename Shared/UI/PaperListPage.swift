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

#endif
