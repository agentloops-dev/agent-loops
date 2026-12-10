import AgentsKitCore
import SwiftUI

/// Add an MCP server from a marketplace (060, frames B and C; #687), or by hand (#305). The
/// connectors Agents makes are rows of the Agents marketplace like any other (#2155), and every
/// row shows the five levels it reaches (#1428).
struct AddMCPSheet: View {
    @Environment(AppModel.self) private var model
    @Environment(\.dismiss) private var dismiss
    /// The window's folder, for "this project" (#8759).
    @Environment(\.windowFolder) private var windowFolder

    /// Where Add puts it: where the sheet was opened, or, with `settings-sharpened` on, the
    /// project or You as Add to says (#8759).
    @State private var destination: DaemonAPI.SkillDestination
    var onAdded: () -> Void = {}

    /// The marketplace to start on, when not the last one chosen: the Agents marketplace from the
    /// Tasks slot, whose Linear and Jira connectors read the new connection (#3314).
    let startOn: String?

    /// The Agents marketplace (`skillcatalog.AgentsMarketplaceID`).
    static let agentsMarketplace = "provided:agents"

    /// query is a search to start with, such as Notion from the Docs slot (#3248).
    init(destination: DaemonAPI.SkillDestination, query: String = "", marketplace: String? = nil,
         onAdded: @escaping () -> Void = {}) {
        _destination = State(initialValue: destination)
        self.onAdded = onAdded
        startOn = marketplace
        _query = State(initialValue: query)
    }

    @State private var query = ""
    @State private var results: [DaemonAPI.MCPCatalogResult] = []
    @State private var searched = false
    @State private var searchError: DaemonAPI.MCPCatalogError?
    @State private var preview: DaemonAPI.MCPPreview?
    @State private var previewError: DaemonAPI.MCPCatalogError?
    @State private var opening: DaemonAPI.MCPCatalogResult?
    /// The result whose preview was refused, for Ask an Admin (#2355).
    @State private var refused: DaemonAPI.MCPCatalogResult?
    @State private var secretValues: [String: String] = [:]
    @State private var adding = false
    @State private var addError: String?
    @State private var byHand = false
    @State private var marketplaces: [DaemonAPI.Marketplace] = []
    @State private var managing = false
    /// A search is out: the first load draws the rows' shape (#8759).
    @State private var searching = false
    /// The result chosen in the list, which Add opens (#8759).
    @State private var picked: DaemonAPI.MCPCatalogResult?
    /// The folder "this project" writes to (#8759).
    @State private var project: CatalogProject?
    /// The marketplace last searched, kept across sheets (#687).
    @AppStorage("catalog.mcp.marketplace", store: WindowDefaults.store) private var chosen = "provided:github-mcp"

    static let size = CGSize(width: Paper.SheetWidth.wide, height: 540)

    /// One project's Catalog (#8759).
    private var sharpened: Bool { model.flags.isOn(.settingsSharpened) }

    var body: some View {
        VStack(spacing: 0) {
            if managing {
                MarketplacesPane(kind: .mcp, destination: destination, back: {
                    managing = false
                    Task { await loadMarketplaces() }
                })
            } else if byHand {
                AddMCPByHandPane(destination: $destination, project: project, onBack: { byHand = false },
                                 onCancel: { dismiss() }, onAdded: { onAdded(); dismiss() })
            } else if let preview {
                detailPane(preview)
            } else if sharpened {
                sharpenedSearchPane
            } else {
                searchPane
            }
        }
        .frame(width: Self.size.width, height: Self.size.height)
        .background(Paper.ground)
        .onAppear {
            if let startOn { chosen = startOn }
            project = model.catalogProject(for: destination, window: windowFolder)
        }
        .task { await loadMarketplaces() }
        // Another scope: the marks and the preview are for where it goes.
        .onChange(of: destination) {
            guard let shown = preview?.result else { return }
            Task { await open(shown) }
        }
        .task(id: SearchKey(query: query, marketplace: marketplace?.id, destination: destination)) {
            try? await Task.sleep(for: .milliseconds(300))
            guard !Task.isCancelled else { return }
            await search(query)
        }
    }

    private var searchPane: some View {
        PaperSheet(title: "Add a connector") {
            HStack {
                MarketplaceMenu(marketplaces: marketplaces, chosen: $chosen, manage: { managing = true })
            }
            TextField("Search connectors", text: $query)
                .textFieldStyle(.roundedBorder)
            ScrollView {
                LazyVStack(alignment: .leading, spacing: 6) {
                    if marketplace == nil && !marketplaces.isEmpty {
                        Text("Every connector marketplace is off. Manage Marketplaces… in the menu turns one on.")
                            .appText(.fine).foregroundStyle(.secondary)
                    } else if let searchError {
                        Text(MCPCatalogWords.sentence(searchError)).appText(.fine).foregroundStyle(.secondary)
                    } else if let previewError {
                        previewProblem(previewError)
                    } else if results.isEmpty && searched {
                        Text("No connectors match.").appText(.fine).foregroundStyle(.secondary)
                    } else if !searched && marketplace?.format != .file {
                        Text("Type two letters or more to search.").appText(.fine).foregroundStyle(.secondary)
                    }
                    ForEach(results) { resultRow($0) }
                }
            }
            Text("From \(marketplace?.host ?? "no marketplace"). Choose one to see exactly what would run before adding.")
                .appText(.fine).foregroundStyle(.secondary)
        } actions: {
            Button("Cancel") { dismiss() }.keyboardShortcut(.cancelAction)
            Button("Add by hand…") { byHand = true }.buttonStyle(.paperProminent)
        }
    }

    /// The search with the flag on (#8759, the #8589 wireframes, section 11): the field and the
    /// registry on one line, the results or the search's state, Add to, then the foot: Add by
    /// Hand… on the left, Cancel, Add. A click picks a row; Add (or a double click) opens what
    /// would run, before anything is written.
    private var sharpenedSearchPane: some View {
        PaperSheet(title: "Add a connector") {
            HStack(spacing: Paper.Space.s) {
                TextField("Search connectors", text: $query)
                    .textFieldStyle(.roundedBorder)
                MarketplaceMenu(marketplaces: marketplaces, chosen: $chosen, manage: { managing = true })
            }
            Group {
                if marketplace == nil && !marketplaces.isEmpty {
                    Text("Every connector marketplace is off. Manage Marketplaces… in the menu turns one on.")
                        .appText(.fine).foregroundStyle(Paper.secondary)
                        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
                } else if let state = searchState {
                    CatalogSearchState(kind: .connector, state: state, addByHand: { byHand = true },
                                       tryAgain: { Task { await search(query) } })
                } else {
                    ScrollView {
                        LazyVStack(alignment: .leading, spacing: 0) {
                            if let searchError {
                                FieldNote(text: MCPCatalogWords.sentence(searchError))
                            }
                            if let previewError { previewProblem(previewError) }
                            ForEach(results) { sharpenedRow($0) }
                        }
                    }
                }
            }
            .frame(maxHeight: .infinity)
            CatalogAddTo(kind: .connector, project: project, destination: $destination)
        } actions: {
            Button("Cancel") { dismiss() }.keyboardShortcut(.cancelAction)
            Button(CatalogAddToWords.Kind.connector.addButton) {
                if let picked { Task { await open(picked) } }
            }
            .buttonStyle(.paperProminent)
            .keyboardShortcut(.defaultAction)
            .paperBusy(opening != nil, verb: "Opening…")
            .disabled(picked == nil)
        } link: {
            Button(CatalogAddToWords.addByHand) { byHand = true }.paperLink()
        }
    }

    /// The search's state in the place of the results, or nil when there are results to show.
    private var searchState: CatalogSearchState.State? {
        if case .unreachable(let host)? = searchError { return .unreachable(host) }
        if case .timedOut(let host)? = searchError { return .unreachable(host) }
        if searchError != nil || previewError != nil || !results.isEmpty { return nil }
        if searching { return .loading }
        if searched { return .noMatch(query) }
        return marketplace?.format == .file ? .loading : .before
    }

    /// One result: the plug, its name, what it does and who publishes it. A click picks it.
    private func sharpenedRow(_ result: DaemonAPI.MCPCatalogResult) -> some View {
        PaperRow(result.title, detail: result.description, trailingWords: result.publisher.label,
                 lead: { PaperRowIcon(icon: "bolt.horizontal.circle") },
                 trailing: { PaperRowTime(text: result.publisher.label) })
            .paperRowSelected(picked?.id == result.id)
            .contentShape(Rectangle())
            .onTapGesture(count: 2) { picked = result; Task { await open(result) } }
            .onTapGesture { picked = result }
            .accessibilityAddTraits(.isButton)
            .accessibilityAction { picked = result }
    }

    /// Why the chosen connector cannot be shown; the organisation's refusal offers Ask an Admin.
    private func previewProblem(_ error: DaemonAPI.MCPCatalogError) -> some View {
        HStack(alignment: .firstTextBaseline) {
            Text(MCPCatalogWords.sentence(error)).appText(.fine)
                .foregroundStyle(error.policyWords == nil ? AnyShapeStyle(.secondary) : AnyShapeStyle(.primary))
                .fixedSize(horizontal: false, vertical: true)
            Spacer()
            if error.policyWords != nil, let refused {
                AskAdminButton(kind: .mcp, name: refused.title, source: refused.id)
            }
        }
    }

    private func resultRow(_ result: DaemonAPI.MCPCatalogResult) -> some View {
        Button {
            Task { await open(result) }
        } label: {
            VStack(alignment: .leading, spacing: 2) {
                HStack {
                    Text(result.title).fontWeight(.semibold)
                    if result.known {
                        Text("known").appText(.fine).padding(.horizontal, 6)
                            .background(Paper.well, in: Capsule())
                            .overlay(Capsule().strokeBorder(Paper.lineAccent))
                    }
                    Text(result.publisher.label).appText(.fine).foregroundStyle(.secondary)
                    Spacer()
                    Text(result.version).appText(.fine).foregroundStyle(.secondary)
                }
                Text(result.description).appText(.fine).foregroundStyle(.secondary).lineLimit(2)
                HStack {
                    ConnectorLevels(levels: result.levels)
                    ForEach(result.runs, id: \.self) { run in
                        Text(run.rawValue).appText(.fine)
                            .padding(.horizontal, 6).background(Paper.well, in: Capsule())
                    }
                    if let host = result.remoteHost {
                        Text("remote · \(host)").appText(.fine).tinted(.warning)
                    }
                }
            }
            .padding(8)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(Paper.raised, in: RoundedRectangle(cornerRadius: Paper.Radius.control))
        }
        .paperRowButton()
        .disabled(opening?.id == result.id)
    }

    private func detailPane(_ preview: DaemonAPI.MCPPreview) -> some View {
        PaperSheet(title: preview.result.title, note: sharpened ? .failure(ifAny: addError) : nil, busy: adding) {
            if !sharpened {
                HStack {
                    Button("‹ Results") { self.preview = nil; secretValues = [:] }.buttonStyle(.paper)
                    Spacer()
                }
            }
            ConnectorLevels(levels: preview.result.levels)
            Text(preview.commandOrURL).appText(.code)
            if let host = preview.host {
                Text(host).appText(.fine).foregroundStyle(.secondary)
            }
            ForEach(preview.variables, id: \.name) { variable in
                VStack(alignment: .leading, spacing: 4) {
                    HStack {
                        Text(variable.name).appText(.code)
                        Text(variable.kind == .secret ? "secret" : "optional").appText(.fine)
                        if variable.alreadySet { Text("set").appText(.fine).foregroundStyle(.secondary) }
                    }
                    Text(variable.description).appText(.fine).foregroundStyle(.secondary)
                    if variable.kind == .secret && !variable.alreadySet {
                        SecureField(variable.name, text: Binding(
                            get: { secretValues[variable.name] ?? "" },
                            set: { secretValues[variable.name] = $0 }))
                        .textFieldStyle(.roundedBorder)
                    }
                }
                .padding(8)
                .background(Paper.raised, in: RoundedRectangle(cornerRadius: Paper.Radius.control))
            }
            if sharpened {
                CatalogAddTo(kind: .connector, project: project, destination: $destination)
            }
            if let addError, !sharpened {
                HStack(alignment: .firstTextBaseline) {
                    SheetNote(text: addError, reservesSpace: false)
                    Spacer()
                    if GovernanceWords.refusedByPolicy(addError) {
                        AskAdminButton(kind: .mcp, name: preview.result.title, source: preview.result.id)
                    }
                }
            }
            Spacer()
        } actions: {
            Button("Cancel") { dismiss() }.keyboardShortcut(.cancelAction).buttonStyle(.paper)
            Button(addLabel()) { Task { await add(preview) } }
                .keyboardShortcut(.defaultAction)
                .buttonStyle(.paperProminent)
                .paperBusy(adding, verb: CatalogAddToWords.adding)
                .disabled(!canAdd(preview))
        } link: {
            if sharpened {
                Button(CatalogAddToWords.back) { self.preview = nil; secretValues = [:]; addError = nil }.paperLink()
                if addError.map(GovernanceWords.refusedByPolicy) == true {
                    AskAdminButton(kind: .mcp, name: preview.result.title, source: preview.result.id)
                }
            }
        }
    }

    private func addLabel() -> String {
        if sharpened { return addError == nil ? CatalogAddToWords.Kind.connector.addButton : CatalogAddToWords.tryAgain }
        switch destination {
        case .personal: return "Add to ~/.agents"
        case .folder: return "Add to folder"
        }
    }

    private func canAdd(_ preview: DaemonAPI.MCPPreview) -> Bool {
        if case .unmanaged = preview.destinationState { return false }
        for v in preview.variables where v.kind == .secret && v.required && !v.alreadySet {
            if (secretValues[v.name] ?? "").isEmpty { return false }
        }
        return preview.problems.isEmpty
    }

    private func search(_ query: String) async {
        let trimmed = query.trimmingCharacters(in: .whitespacesAndNewlines)
        // A file (#2155) is short and lists all of itself with nothing typed; a registry needs two letters.
        guard trimmed.count >= 2 || marketplace?.format == .file else {
            results = []; searched = false; searchError = nil; picked = nil; return
        }
        guard let marketplace else {
            results = []; searched = false; searchError = nil; picked = nil
            return
        }
        searching = true
        defer { searching = false }
        let answer = await model.mcpSearch(trimmed, marketplace: marketplace.id, destination: destination)
        guard trimmed == query.trimmingCharacters(in: .whitespacesAndNewlines) else { return }
        if let picked, !answer.results.contains(where: { $0.id == picked.id }) { self.picked = nil }
        results = answer.results
        searchError = answer.error
        previewError = nil
        searched = true
    }

    private var marketplace: DaemonAPI.Marketplace? {
        MarketplaceMenu(marketplaces: marketplaces, chosen: .constant(chosen), manage: {}).current
    }

    private func loadMarketplaces() async {
        if let answer = await model.marketplaces(.mcp, for: destination) { marketplaces = answer.marketplaces }
    }

    private func open(_ result: DaemonAPI.MCPCatalogResult) async {
        opening = result
        defer { opening = nil }
        let answer = await model.mcpPreview(result, for: destination, run: result.runs.first)
        if let preview = answer.preview {
            self.preview = preview
            previewError = nil
            refused = nil
        } else {
            previewError = answer.error
            refused = result
        }
    }

    private func add(_ preview: DaemonAPI.MCPPreview) async {
        adding = true
        defer { adding = false }
        let replace = {
            switch preview.destinationState {
            case .managedSame, .managedOther: return true
            default: return false
            }
        }()
        switch await model.mcpAdd(preview.previewID, to: destination, secrets: secretValues, plain: [:], replace: replace) {
        case .success:
            onAdded()
            dismiss()
        case .failure(let error):
            addError = MCPCatalogWords.sentence(error)
        }
    }
}

/// A search runs again when the words, the marketplace or where it adds to change.
struct SearchKey: Hashable {
    var query: String
    var marketplace: String?
    var destination: DaemonAPI.SkillDestination?
}
