import AgentsKitCore
import SwiftUI

/// The charge picker on the Mac and Remote.
struct ChargePicker: View {
    let cost: String?
    let offersFeatures: Bool
    var costCentre: String? = nil
    var current: DaemonAPI.LineageNode? = nil
    var canChoose = true
    var clear: (() -> Void)? = nil
    let load: (String) async throws -> DaemonAPI.ForgeList
    let choose: (DaemonAPI.LineageNode, DaemonAPI.ForgeItem?) async throws -> Void

    @Environment(\.dismiss) private var dismiss
    @State private var query = ""
    @State private var items: [DaemonAPI.ForgeItem] = []
    @State private var selection: DaemonAPI.LineageNode?
    @State private var loading = true
    @State private var saving = false
    @State private var problem: String?
    @State private var readCount = 0
    @State private var clearing = false
    @State private var listedQuery: String?

    private var features: [String] {
        guard offersFeatures else { return [] }
        return Set(items.compactMap(\.feature)).sorted()
    }

    var body: some View {
        #if os(iOS)
        touchBody
        #else
        pointerBody
        #endif
    }

    #if os(iOS)
    private var touchBody: some View {
        PaperSheet(title: "Charge to", busy: saving, size: .question,
                   primary: PaperSheetPrimary(title: "Done", busyVerb: "Charging",
                                               isEnabled: !canChoose || selection == nil || !loading) {
            if clearing {
                clear?()
                dismiss()
            } else if selection == nil || !canChoose {
                dismiss()
            } else {
                Task { await save() }
            }
        }) {
            List {
                if canChoose {
                    TextField("Search issues and epics", text: $query)
                        .appText(.reading)
                }
                Section("Cost centre") {
                    if let current, !canChoose {
                        Label(current.ref, icon: "checkmark")
                    } else {
                        LabeledContent(costCentre ?? "Unassigned") {
                            if selection == nil && (current == nil || clearing) {
                                Image(icon: "checkmark").accessibilityLabel("Selected")
                            }
                        }
                    }
                }
                .paperListRow()
                if canChoose {
                    Section(query.isEmpty ? "Recent" : "Search results") {
                        if loading {
                            ProgressView(items.isEmpty ? "Loading issues" : "Refreshing issues")
                        }
                        if let problem {
                            SheetNote(text: problem, reservesSpace: false)
                            Button("Try Again") { readCount += 1 }
                        } else if items.isEmpty, !loading {
                            Text("No open issues match.").foregroundStyle(Paper.secondary)
                        }
                        ForEach(features, id: \.self) { feature in
                            choice("feature:\(feature)", node: .init(kind: "feature", ref: feature))
                        }
                        ForEach(items, id: \.node) { item in
                            choice(item.title, node: item.node)
                        }
                    }
                    .paperListRow()
                }
                if clear != nil {
                    Button("Clear Choice") {
                        selection = nil
                        clearing = true
                    }
                    .paperListRow()
                }
                if let cost, canChoose {
                    Text("\(cost) spent so far. This also moves Unassigned spend in open months.")
                        .appText(.fine)
                        .foregroundStyle(Paper.secondary)
                }
            }
            .paperForm()
        }
        .task(id: Search(query: query, readCount: readCount)) {
            if canChoose { await search(query) }
        }
    }

    private struct Search: Equatable {
        let query: String
        let readCount: Int
    }

    private func choice(_ title: String, node: DaemonAPI.LineageNode) -> some View {
        let selected = !clearing && (selection ?? current) == node
        return Button {
            selection = node
            clearing = false
        } label: {
            HStack {
                Text(title)
                Spacer(minLength: Paper.Space.s)
                if selected { Image(icon: "checkmark").accessibilityHidden(true) }
            }
        }
        .accessibilityLabel(title)
        .accessibilityValue(selected ? "Selected" : "")
        .disabled(loading)
    }
    #endif

    private var pointerBody: some View {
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
        if let listedQuery, listedQuery != asked {
            selection = nil
            items = []
        }
        listedQuery = asked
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
            problem = (error as? JSONRPCError)?.message ?? error.localizedDescription
        }
        loading = false
    }

    private func save() async {
        guard let selection, !saving, !loading else { return }
        saving = true
        defer { saving = false }
        do {
            try await choose(selection, items.first { $0.node == selection })
            dismiss()
        } catch {
            problem = (error as? JSONRPCError)?.message ?? error.localizedDescription
        }
    }
}
