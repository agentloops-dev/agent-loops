import AgentsKitCore
import SwiftUI

/// Add an MCP server that is not in the registry (#305): a name, a local command or a
/// remote URL, its env, arguments and headers. **Verify** connects before anything is
/// written; **Add** is only offered for what answered, as it answered.
extension DaemonAPI.MCPSignInTarget: @retroactive Identifiable {
    public var id: Self { self }
}

struct AddMCPByHandPane: View {
    @Environment(AppModel.self) private var model

    /// Where Add puts it; with `settings-sharpened` on, Add to changes it (#8759).
    @Binding var destination: DaemonAPI.SkillDestination
    /// The folder "this project" writes to (#8759).
    var project: CatalogProject?
    var onBack: () -> Void
    var onCancel: () -> Void
    var onAdded: () -> Void

    /// One env variable or header row.
    struct Row: Identifiable, Equatable {
        let id = UUID()
        var name = ""
        var value = ""
        var secret = false
    }

    @State private var name = ""
    @State private var kind: DaemonAPI.MCPHandServer.Kind = .command
    @State private var command = ""
    @State private var arguments = ""
    @State private var env: [Row] = []
    @State private var url = ""
    @State private var headers: [Row] = []

    @State private var verifying = false
    @State private var answer: DaemonAPI.MCPVerifyAnswer?
    /// What was verified: a change after it takes Add away until it is verified again.
    @State private var verified: DaemonAPI.MCPHandServer?
    @State private var adding = false
    @State private var addError: String?
    /// The server asked for a sign-in: Verify waits on it, then asks again (#306).
    @State private var signingIn: DaemonAPI.MCPSignInTarget?

    private var refusedBy: DaemonAPI.PolicySetBy? { OrgPolicyWords.customServersMark(model.policyState?.policy) }

    /// One project's Catalog (#8759).
    private var sharpened: Bool { model.flags.isOn(.settingsSharpened) }

    var body: some View {
        if sharpened { sharpenedBody } else { todayBody }
    }

    /// The flag on (#8759, the #8589 wireframes, section 11): the form, Add to, a failed Verify
    /// as the sheet note, and one primary: Verify, Verify Again after a failure, then Add.
    private var sharpenedBody: some View {
        PaperSheet(title: "Add a connector by hand", note: sharpenedNote, busy: verifying || adding) {
            if let mark = refusedBy {
                HStack(alignment: .firstTextBaseline) {
                    OrgPolicyLine(mark: mark)
                    Spacer()
                    AskAdminButton(kind: .mcp, name: name)
                }
            }
            ScrollView {
                VStack(alignment: .leading, spacing: 12) {
                    form
                    outcome
                }
                .frame(maxWidth: .infinity, alignment: .leading)
            }
            CatalogAddTo(kind: .connector, project: project, destination: $destination)
        } actions: {
            Button("Cancel") { onCancel() }.keyboardShortcut(.cancelAction)
            if addableID != nil {
                Button(CatalogAddToWords.Kind.connector.addButton) { Task { await add() } }
                    .keyboardShortcut(.defaultAction)
                    .buttonStyle(.paperProminent)
                    .paperBusy(adding, verb: CatalogAddToWords.adding)
                    .disabled(refusedBy != nil)
            } else {
                Button(failedVerify ? CatalogAddToWords.verifyAgain : "Verify") { Task { await verify() } }
                    .keyboardShortcut(.defaultAction)
                    .buttonStyle(.paperProminent)
                    .paperBusy(verifying, verb: CatalogAddToWords.verifying)
                    .disabled(!canVerify)
            }
        } link: {
            Button(CatalogAddToWords.back) { onBack() }.paperLink()
        }
        .sheet(item: $signingIn) { target in
            MCPSignInSheet(target: target, onSignedIn: { Task { await verify() } })
        }
        // Verified for one place: another place asks for Verify again.
        .onChange(of: destination) { answer = nil; verified = nil; addError = nil }
    }

    /// Verify did not get an answer, or Add failed: the sheet's note (#8755).
    private var sharpenedNote: PaperSheetNote? {
        if let addError { return .failure(addError) }
        if case .failed(let why)? = answer?.outcome { return .failure("It did not answer: \(why) Nothing was written.") }
        if let error = answer?.error { return .failure(MCPCatalogWords.sentence(error)) }
        return nil
    }

    private var failedVerify: Bool {
        guard let answer else { return false }
        if answer.error != nil { return true }
        if case .failed? = answer.outcome { return true }
        return false
    }

    private var todayBody: some View {
        PaperSheet(title: "Add a connector by hand") {
            Button("‹ Registry") { onBack() }.buttonStyle(.paper)
            // Refused by the organisation's policy (#998): the form stays, Add does not, and the
            // person can ask an admin for it by the name typed (#2355).
            if let mark = refusedBy {
                HStack(alignment: .firstTextBaseline) {
                    OrgPolicyLine(mark: mark)
                    Spacer()
                    AskAdminButton(kind: .mcp, name: name)
                }
            }
            ScrollView {
                VStack(alignment: .leading, spacing: 12) {
                    form
                    outcome
                }
                .frame(maxWidth: .infinity, alignment: .leading)
            }
            Text(footnote).appText(.fine).foregroundStyle(.secondary)
                .fixedSize(horizontal: false, vertical: true)
        } actions: {
            Button("Cancel") { onCancel() }.buttonStyle(.paper).keyboardShortcut(.cancelAction)
            Button(verifying ? "Verifying…" : "Verify") { Task { await verify() } }
                .buttonStyle(.paper)
                .disabled(verifying || !canVerify)
            Button(addLabel) { Task { await add() } }
                .keyboardShortcut(.defaultAction)
                .buttonStyle(.paperProminent)
                .disabled(adding || addableID == nil || refusedBy != nil)
        }
        .sheet(item: $signingIn) { target in
            MCPSignInSheet(target: target, onSignedIn: { Task { await verify() } })
        }
    }

    // MARK: The form

    @ViewBuilder private var form: some View {
        labelled("Name") {
            TextField("my-server", text: $name).textFieldStyle(.roundedBorder)
        }
        Picker("Runs as", selection: $kind) {
            Text("Local command").tag(DaemonAPI.MCPHandServer.Kind.command)
            Text("Remote URL").tag(DaemonAPI.MCPHandServer.Kind.url)
        }
        .pickerStyle(.segmented)
        .fixedSize()
        switch kind {
        case .command:
            labelled("Command") {
                TextField("npx", text: $command).textFieldStyle(.roundedBorder).appText(.code)
            }
            labelled("Arguments") {
                TextField("-y @scope/server@1.0.0", text: $arguments).textFieldStyle(.roundedBorder)
                    .appText(.code)
            }
            rows("Environment", add: "Add variable", rows: $env, header: false)
        case .url:
            labelled("URL") {
                TextField("https://example.com/mcp", text: $url).textFieldStyle(.roundedBorder)
                    .appText(.code)
            }
            rows("Headers", add: "Add header", rows: $headers, header: true)
        }
    }

    private func labelled(_ label: String, @ViewBuilder _ field: () -> some View) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: 10) {
            Text(label).appText(.fine).foregroundStyle(.secondary).frame(width: 84, alignment: .trailing)
            field()
        }
    }

    private func rows(_ title: String, add: String, rows: Binding<[Row]>, header: Bool) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack {
                Text(title).appText(.fine).foregroundStyle(.secondary).frame(width: 84, alignment: .trailing)
                Button(add) { rows.wrappedValue.append(Row()) }.buttonStyle(.paper).appText(.fine)
                Spacer()
            }
            ForEach(rows) { $row in
                VStack(alignment: .leading, spacing: 2) {
                    HStack(spacing: 6) {
                        Spacer().frame(width: 84)
                        TextField(header ? "Header" : "NAME", text: $row.name)
                            .textFieldStyle(.roundedBorder).frame(width: 160)
                        if row.secret {
                            SecureField("value (empty keeps the one already set)", text: $row.value)
                                .textFieldStyle(.roundedBorder)
                        } else {
                            TextField("value", text: $row.value).textFieldStyle(.roundedBorder)
                        }
                        Toggle("Secret", isOn: $row.secret)
                            .toggleStyle(.switch)
                            .accessibilityLabel("Secret")
                            .appText(.fine)
                        Button {
                            rows.wrappedValue.removeAll { $0.id == row.id }
                        } label: {
                            Image(icon: "minus.circle")
                        }
                        .paperIconButton()
                        .accessibilityLabel("Remove \(row.name.isEmpty ? (header ? "header" : "variable") : row.name)")
                    }
                    if row.secret, !row.name.isEmpty {
                        Text("Sealed in your secrets as ${\(secretName(row, header: header))}; mcp.json names it.")
                            .appText(.fine).foregroundStyle(.secondary)
                            .padding(.leading, 90)
                    }
                }
            }
        }
    }

    // MARK: What Verify found

    @ViewBuilder private var outcome: some View {
        if let answer, !(sharpened && failedVerify && answer.entry == nil) {
            VStack(alignment: .leading, spacing: 6) {
                if let error = answer.error, !sharpened {
                    SheetNote(text: MCPCatalogWords.sentence(error), reservesSpace: false)
                }
                switch answer.outcome {
                case .answered(let serverName, let version, let tools):
                    Label(answeredLine(serverName, version, tools.count), icon: "checkmark.circle")
                        .appText(.fine)
                    if !tools.isEmpty {
                        Text(tools.joined(separator: " · ")).appText(.code).foregroundStyle(.secondary)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                    if verified != current {
                        FieldNote(tone: .neutral, text: "Changed since it was verified. Verify again to add it.")
                    }
                case .authRequired:
                    // A person is needed: attention, on the icon only (#4737).
                    FieldNote(tone: .attention, text: "This connector asks you to sign in before it answers. Once you have, it is verified again. Nothing was written.")
                    Button("Sign in…") { signingIn = .url(name: current.name, url: current.url) }
                        .buttonStyle(.paper).appText(.fine)
                case .failed(let why):
                    if !sharpened {
                        SheetNote(text: "It did not answer: \(why) Nothing was written.", reservesSpace: false)
                    }
                case nil:
                    EmptyView()
                }
                if let entry = answer.entry, let text = Self.pretty(entry, name: current.name) {
                    Text("What would be written").appText(.fine).foregroundStyle(.secondary)
                    Text(text).appText(.code).textSelection(.enabled)
                        .padding(8)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .background(Paper.raised, in: RoundedRectangle(cornerRadius: Paper.Radius.control))
                }
            }
            .padding(10)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(Paper.well, in: RoundedRectangle(cornerRadius: Paper.Radius.control))
        }
        // The sheet's note (#4737): its two lines are kept, so nothing moves when Add fails.
        if !sharpened { SheetNote(text: addError) }
    }

    private func answeredLine(_ serverName: String?, _ version: String?, _ count: Int) -> String {
        let who = [serverName, version].compactMap { $0 }.joined(separator: " ")
        let tools = count == 1 ? "1 tool" : "\(count) tools"
        return who.isEmpty ? "It answered, with \(tools)." : "\(who) answered, with \(tools)."
    }

    private static func pretty(_ entry: [String: JSONValue], name: String) -> String? {
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.prettyPrinted, .sortedKeys, .withoutEscapingSlashes]
        guard let data = try? encoder.encode([name: JSONValue.object(entry)]) else { return nil }
        return String(data: data, encoding: .utf8)
    }

    // MARK: Actions

    private var footnote: String {
        "Verify connects before anything is written. Secrets are sealed in your own store, which only agentsd opens."
    }

    private var addLabel: String {
        switch destination {
        case .personal: "Add to ~/.agents"
        case .folder: "Add to folder"
        }
    }

    private var current: DaemonAPI.MCPHandServer {
        func values(_ rows: [Row], header: Bool) -> [DaemonAPI.MCPHandValue] {
            rows.filter { !$0.name.isEmpty || !$0.value.isEmpty }.map {
                .init(name: $0.name.trimmingCharacters(in: .whitespaces), value: $0.value, secret: $0.secret)
            }
        }
        switch kind {
        case .command:
            return .init(name: name.trimmingCharacters(in: .whitespaces), kind: .command,
                         command: command.trimmingCharacters(in: .whitespaces),
                         args: DaemonAPI.MCPHandServer.splitArguments(arguments), env: values(env, header: false))
        case .url:
            return .init(name: name.trimmingCharacters(in: .whitespaces), kind: .url,
                         url: url.trimmingCharacters(in: .whitespaces), headers: values(headers, header: true))
        }
    }

    private var canVerify: Bool {
        let server = current
        guard !server.name.isEmpty else { return false }
        return server.kind == .command ? !server.command.isEmpty : !server.url.isEmpty
    }

    /// The verified server to add, while the form still says what was verified.
    private var addableID: UUID? {
        guard let id = answer?.verifyID, verified == current else { return nil }
        return id
    }

    private func secretName(_ row: Row, header: Bool) -> String {
        DaemonAPI.MCPHandServer.defaultSecretName(server: name.trimmingCharacters(in: .whitespaces),
                                                  value: row.name.trimmingCharacters(in: .whitespaces), header: header)
    }

    private func verify() async {
        verifying = true
        addError = nil
        defer { verifying = false }
        let server = current
        answer = await model.mcpVerify(server, for: destination)
        verified = server
        if case .authRequired = answer?.outcome, signingIn == nil {
            signingIn = .url(name: server.name, url: server.url)
        }
    }

    private func add() async {
        guard let id = addableID else { return }
        adding = true
        defer { adding = false }
        switch await model.mcpAddByHand(id, to: destination) {
        case .success:
            onAdded()
        case .failure(let error):
            addError = MCPCatalogWords.sentence(error)
            // The verify is spent: ask for another.
            answer?.verifyID = nil
        }
    }
}
