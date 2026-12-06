import AgentsKitCore
import SwiftUI

/// The charge picker on the Mac and Remote.
struct ChargePicker: View {
    let cost: String?
    let offersFeatures: Bool
    let load: (String) async throws -> DaemonAPI.ForgeList
    let choose: (DaemonAPI.LineageNode, DaemonAPI.ForgeItem?) async throws -> Void

    @Environment(\.dismiss) private var dismiss
    @State private var query = ""
    @State private var items: [DaemonAPI.ForgeItem] = []
    @State private var selection: DaemonAPI.LineageNode?
    @State private var loading = true
    @State private var saving = false
    @State private var problem: String?

    private var features: [String] {
        guard offersFeatures else { return [] }
        return Set(items.compactMap(\.feature)).sorted()
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            Text("Charge to…").appText(.title)
            TextField("Search issues and epics", text: $query)
            if loading {
                ProgressView()
            } else if items.isEmpty, problem == nil {
                Text("No open issues match.").foregroundStyle(.secondary)
            }
            List(selection: $selection) {
                ForEach(features, id: \.self) { feature in
                    Text("feature:\(feature)").tag(DaemonAPI.LineageNode(kind: "feature", ref: feature))
                }
                ForEach(items, id: \.node) { item in
                    Text(item.title).tag(item.node)
                }
            }
            if let cost {
                Text("\(cost) spent so far. This also moves Unassigned spend in open months.")
                    .appText(.fine)
                    .foregroundStyle(.secondary)
            }
            if let problem { SheetNote(text: problem, reservesSpace: false) }
            HStack {
                Spacer()
                Button("Cancel") { dismiss() }.keyboardShortcut(.cancelAction)
                Button(offersFeatures ? "Charge" : "Choose") { Task { await save() } }
                    .keyboardShortcut(.defaultAction)
                    .disabled(selection == nil || saving || loading)
            }
        }
        .padding(20)
        .frame(idealWidth: 480, idealHeight: 420)
        .task(id: query) { await search(query) }
    }

    private func search(_ asked: String) async {
        selection = nil
        loading = true
        problem = nil
        do {
            if !asked.isEmpty { try await Task.sleep(for: .milliseconds(250)) }
            let answer = try await load(asked)
            guard !Task.isCancelled else { return }
            items = answer.items
            problem = answer.errors?.first?.message
        } catch {
            guard !Task.isCancelled else { return }
            items = []
            problem = error.localizedDescription
        }
        loading = false
    }

    private func save() async {
        guard let selection else { return }
        saving = true
        defer { saving = false }
        do {
            try await choose(selection, items.first { $0.node == selection })
            dismiss()
        } catch {
            problem = error.localizedDescription
        }
    }
}
