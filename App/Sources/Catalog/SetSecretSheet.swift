import AgentsKitCore
import SwiftUI

/// Set or replace a secret. The value is sealed in `~/.agents-secrets/sealed.json` and never
/// shown again (060, frame E).
struct SetSecretSheet: View {
    @Environment(AppModel.self) private var model
    @Environment(\.dismiss) private var dismiss

    let serverName: String
    let names: [String]
    var replacing = false
    var onSaved: () -> Void = {}

    @State private var values: [String: String] = [:]
    @State private var saving = false
    @State private var failure: String?

    var body: some View {
        // The shared foot (#9180): a failure is the sheet's note, the primary says Try Again
        // and shows Saving… while it runs, and Cancel is off then (the seal cannot be stopped).
        PaperSheet(title: title, note: .failure(ifAny: failure), busy: saving,
                   primary: PaperSheetPrimary(title: replacing ? "Replace" : "Save", busyVerb: UserScopeWords.saving,
                                              isEnabled: !names.contains { (values[$0] ?? "").isEmpty }) {
                       Task { await save() }
                   }) {
            Text("\(serverName) needs \(names.count == 1 ? "this" : "these"). The value is sealed in your secrets on this machine, and it is not shown again.")
                .appText(.fine)
                .foregroundStyle(.secondary)
                .fixedSize(horizontal: false, vertical: true)
            ForEach(names, id: \.self) { name in
                SecureField(name, text: binding(name))
                    .textFieldStyle(.roundedBorder)
            }
        }
        .interactiveDismissDisabled(saving)
        .frame(width: Paper.SheetWidth.narrow)
        .paperSheet()
    }

    private var title: String {
        let verb = replacing ? "Replace" : "Set"
        return "\(verb) \(names.joined(separator: ", "))"
    }

    private func binding(_ name: String) -> Binding<String> {
        Binding(get: { values[name, default: ""] }, set: { values[name] = $0 })
    }

    private func save() async {
        saving = true
        failure = nil
        defer { saving = false }
        for name in names {
            if let error = await model.mcpSetSecret(name: name, value: values[name] ?? "") {
                failure = MCPCatalogWords.sentence(error)
                return
            }
        }
        onSaved()
        dismiss()
    }
}
