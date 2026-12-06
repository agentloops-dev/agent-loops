#if os(macOS)
import AgentsKitCore
import SwiftUI

struct WorkLineageGraph: View {
    let model: any WorkModel
    @Environment(\.dismiss) private var dismiss
    @State private var reference = ""
    @State private var selectedMachine: MachineRef?
    @State private var request: Request?
    @State private var graph: DaemonAPI.LineageGraph?
    @State private var read: Date?
    @State private var problem: String?
    @State private var reading = false

    private struct Request: Equatable {
        let node: DaemonAPI.LineageNode
        let machine: MachineRef
        let id = UUID()
    }

    private var machine: Binding<MachineRef?> {
        Binding(get: {
            let machines = model.lineageMachines
            return machines.first { $0.id == selectedMachine }?.id ?? machines.first?.id
        }, set: { selectedMachine = $0 })
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            Text("Lineage graph").appText(.title)
            if !model.lineageMachines.isEmpty {
                Picker("Machine", selection: machine) {
                    ForEach(model.lineageMachines, id: \.id) { machine in
                        Text(machine.name).tag(Optional(machine.id))
                    }
                }
                .disabled(reading)
            }
            VStack(alignment: .leading, spacing: 4) {
                Text("Node reference").accessibilityHidden(true)
                TextField("Node reference", text: $reference, prompt: Text("github:issue:owner/repo#123"))
                    .accessibilityLabel("Node reference")
                    .onSubmit(inspect)
                    .disabled(reading)
            }
            Text("Enter a full goal, lane, or issue reference. The graph shows direct links in both directions.")
                .foregroundStyle(Paper.secondary)
            if model.lineageMachines.isEmpty {
                Text("No machine can read lineage.")
            }
            if let read {
                LastUpdateText(read: read)
            }
            if let problem {
                Text(problem)
            }
            if let graph {
                results(graph)
            }
            HStack {
                if reading {
                    ProgressView().controlSize(.small).accessibilityLabel("Reading links")
                }
                Spacer()
                Button("Close") { dismiss() }.keyboardShortcut(.cancelAction).buttonStyle(.paper)
                Button("Inspect", action: inspect)
                    .keyboardShortcut(.defaultAction)
                    .disabled(reading || machine.wrappedValue == nil || reference.trimmingCharacters(in: .whitespaces).isEmpty)
                    .buttonStyle(.paperProminent)
            }
        }
        .onChange(of: reference) { clearResult() }
        .onChange(of: machine.wrappedValue) { clearResult() }
        .padding(20)
        .frame(width: 620)
        .task(id: request) {
            guard let request else { return }
            do {
                let result = try await model.lineageWalk(request.node, depth: 1, on: request.machine)
                try Task.checkCancellation()
                graph = result
                read = Date()
            } catch {
                guard !Task.isCancelled else { return }
                problem = "Could not read links. Try again."
            }
            reading = false
        }
    }

    private func clearResult() {
        request = nil
        graph = nil
        read = nil
        problem = nil
        reading = false
    }

    private func inspect() {
        guard !reading, let host = machine.wrappedValue else { return }
        clearResult()
        guard let ref = try? WireRef(parsing: reference.trimmingCharacters(in: .whitespacesAndNewlines)),
              ["goal", "lane", "issue"].contains(ref.type) else {
            problem = "Enter a full goal, lane, or issue reference."
            return
        }
        reading = true
        request = Request(node: .init(kind: ref.type, ref: ref.description), machine: host)
    }

    private func results(_ graph: DaemonAPI.LineageGraph) -> some View {
        ScrollView {
            LazyVStack(alignment: .leading, spacing: 8) {
                Text("Nodes").appText(.reading).fontWeight(.semibold)
                ForEach(graph.nodes, id: \.self) { node in
                    Text(verbatim: node.ref).appText(.code)
                }
                Text("Edges").appText(.reading).fontWeight(.semibold)
                if graph.links.isEmpty {
                    Text("No links for this node.")
                }
                ForEach(graph.links, id: \.self) { link in
                    VStack(alignment: .leading, spacing: 2) {
                        Text(verbatim: link.from.ref).appText(.code)
                        Text("↓ \(link.rel)\(link.endedAt == nil ? "" : " (ended)")")
                        Text(verbatim: link.to.ref).appText(.code)
                    }
                    Divider()
                }
                if graph.limited == true {
                    Text("The result reached the graph limit.")
                }
            }
            .textSelection(.enabled)
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .frame(height: 280)
    }
}
#endif
