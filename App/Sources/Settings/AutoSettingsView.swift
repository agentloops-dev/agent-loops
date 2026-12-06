import AgentsKitCore
import SwiftUI

/// Settings ▸ Agent Runtimes ▸ Auto (#2658, Story 3, Story 4): which runtimes Auto uses and in
/// what order, and what each shared value is on each runtime. The settings are the host's
/// (auto/state); a change goes to every machine (FR-017).
struct AutoSettingsView: View {
    @Environment(AppModel.self) private var model
    @State private var pendingSelection: AutoSettings?
    @State private var failedPatch: JSONValue?
    @State private var saveProblem: String?

    private var selection: AutoSettings {
        pendingSelection ?? model.userScope.auto ?? model.autoSettings
    }

    private var weighted: Bool { selection.selectionMode == .weighted }

    private var canEditSelection: Bool {
        guard model.autoSelectionWritesSupported == true,
              let host = model.thisMacHostID else { return false }
        return model.controlPlaneHosts?.first { $0.id == host }?.capabilities?.contains(Capability.autoWeights1) == true
    }

    /// The runtimes in the person's order, as the Mappings list them.
    private var order: [String] {
        let listed = model.autoMappings.runtimeIDs
        return listed.isEmpty ? model.runtimes.map(\.id) : listed
    }

    var body: some View {
        Form {
            selectionSection
            continuationSection
            Section {
                if weighted {
                    ForEach(order, id: \.self) { runtimeID in
                        runtimeRow(runtimeID)
                    }
                } else {
                    ForEach(order, id: \.self) { runtimeID in
                        runtimeRow(runtimeID)
                            .contextMenu {
                                Button("Move Up") { move(runtimeID, by: -1) }.disabled(order.first == runtimeID)
                                Button("Move Down") { move(runtimeID, by: 1) }.disabled(order.last == runtimeID)
                            }
                            .accessibilityAction(named: "Move Up") { move(runtimeID, by: -1) }
                            .accessibilityAction(named: "Move Down") { move(runtimeID, by: 1) }
                    }
                    .reorderable()
                }
            } header: {
                HStack(alignment: .firstTextBaseline) {
                    Text(LevelWords.runtimesTitle)
                    Spacer(minLength: 16)
                    // The states are from the last runtimes/list (#5145).
                    if let read = model.runtimes.map(\.checkedAt).min() { LastUpdateText(read: read) }
                }
            } footer: {
                if !weighted { Text(LevelWords.runtimesFooter) }
            }
            .paperListRow()
            ForEach(AutoField.allCases, id: \.self) { field in
                Section {
                    MappingTable(field: field, runtimeIDs: order)
                } header: {
                    Text(field == .model ? "\(LevelWords.mappingsTitle): \(LevelWords.field(field))" : LevelWords.field(field))
                } footer: {
                    if field == .model { Text(LevelWords.mappingsFooter) }
                }
                .paperListRow()
            }
        }
        .reorderContainer(for: String.self, itemID: \.self) { difference in
            guard !weighted, pendingSelection == nil else { return }
            let moving = Set(difference.sources)
            var ids = order.filter { !moving.contains($0) }
            let moved = order.filter { moving.contains($0) }
            switch difference.destination.position {
            case .before(let id): ids.insert(contentsOf: moved, at: ids.firstIndex(of: id) ?? ids.endIndex)
            case .end: ids.append(contentsOf: moved)
            }
            setOrder(ids)
        }
        .disabled(pendingSelection != nil)
        .paperForm()
        .task {
            await model.refreshRuntimes()
            await model.refreshRuntimeAllowances()
            await model.refreshAuto()
        }
    }

    private var selectionSection: some View {
        Section {
            Picker("Method", selection: Binding(get: { selection.selectionMode ?? .ordered }, set: { mode in
                save(.object(["selectionMode": .string(mode.rawValue)]))
            })) {
                Text("Ordered").tag(AutoSelectionMode.ordered)
                Text("Weighted").tag(AutoSelectionMode.weighted)
            }
            .disabled(!canEditSelection || model.userScope.settings == nil)
            if let saveProblem {
                LabeledContent {
                    if let failedPatch {
                        Button("Retry") { save(failedPatch) }
                    }
                } label: {
                    Text(saveProblem)
                }
            }
        } header: {
            HStack(alignment: .firstTextBaseline) {
                Text("Runtime selection")
                Spacer(minLength: 16)
                if let read = model.userScope.readAt { LastUpdateText(read: read) }
            }
        } footer: {
            if !canEditSelection, model.autoSelectionWritesSupported != nil, !model.controlPlaneAway {
                Text("Update this machine and the control plane to edit weighted selection.")
            } else if let revision = model.userScope.auto?.selectionRevision, revision != model.autoSettings.selectionRevision {
                Text("Settings are saved and waiting for this machine.")
            } else if weighted {
                Text("A higher weight gives an eligible runtime a greater chance. A weight of 0 leaves it out.")
            } else {
                Text("Auto tries the included runtimes in this order.")
            }
        }
        .paperListRow()
    }

    private var continuationSection: some View {
        Section {
            Picker("When allowance runs out", selection: Binding<AllowanceContinuation?>(
                get: { selection.allowanceContinuation },
                set: { choice in
                    guard let choice, choice != selection.allowanceContinuation else { return }
                    save(.object(["allowanceContinuation": .string(choice.rawValue)]))
                }
            )) {
                if selection.allowanceContinuation == nil {
                    Text("Use existing settings").tag(nil as AllowanceContinuation?)
                }
                ForEach(AllowanceContinuation.allCases, id: \.self) { choice in
                    Text(choice.title).tag(Optional(choice))
                }
            }
        } footer: {
            if selection.allowanceContinuation == nil {
                Text("Existing folder and workflow waits apply until you choose an option.")
            } else {
                Text("This choice applies to future allowance stops.")
            }
        }
        .disabled(!model.allowanceContinuationWritesSupported || model.userScope.settings == nil)
        .paperListRow()
    }

    private func save(_ patch: JSONValue) {
        let continuation = patch["allowanceContinuation"]?.stringValue.flatMap(AllowanceContinuation.init(rawValue:))
        guard pendingSelection == nil, continuation == nil ? canEditSelection : model.allowanceContinuationWritesSupported else { return }
        var wanted = selection
        if let mode = patch["selectionMode"]?.stringValue {
            wanted.selectionMode = AutoSelectionMode(rawValue: mode)
        }
        if let weights = patch["weights"]?.objectValue {
            var values = wanted.weights ?? [:]
            for (id, weight) in weights {
                values[id] = weight.intValue
            }
            wanted.weights = values
        }
        if let continuation { wanted.allowanceContinuation = continuation }
        pendingSelection = wanted
        failedPatch = nil
        saveProblem = nil
        Task {
            if let failure = await model.userScope.patchAuto(patch, on: model.controlRequests) {
                saveProblem = failure
                failedPatch = patch
            }
            pendingSelection = nil
        }
    }

    private func runtimeRow(_ runtimeID: String) -> some View {
        let status = model.runtimes.first { $0.id == runtimeID }
        let name = PromptWords.runtimeName(runtimeID)
        let included = Binding(get: { !model.autoSettings.excluded.contains(runtimeID) }, set: { on in
            Task { await model.setAutoSettings(model.autoSettings.including(runtimeID, on)) }
        })
        let label = VStack(alignment: .leading, spacing: 1) {
            Text(name)
            Text(LevelWords.state(status, allowances: model.runtimeAllowances))
                .appText(.fine)
                .foregroundStyle(.secondary)
        }
        return HStack(spacing: 10) {
            if weighted {
                label
                Spacer(minLength: 8)
                Toggle(LevelWords.include, isOn: included)
                    .toggleStyle(.switch)
                    .labelsHidden()
                    .accessibilityLabel("\(LevelWords.include) \(name)")
                weightControls(runtimeID)
            } else {
                Image(icon: "line.3.horizontal")
                    .foregroundStyle(.tertiary)
                    .accessibilityHidden(true)
                Toggle(isOn: included) { label }
                    .toggleStyle(.switch)
                    .accessibilityLabel("\(LevelWords.include) \(name)")
            }
        }
    }

    private func weightControls(_ runtimeID: String) -> some View {
        let weight = selection.weights?[runtimeID] ?? 1
        let label = PromptWords.runtimeName(runtimeID)
        return HStack(spacing: 8) {
            Text("Weight")
            TextField("Weight for \(label)", value: Binding(get: { weight }, set: { value in
                guard value != weight else { return }
                guard (0...100).contains(value) else {
                    failedPatch = nil
                    saveProblem = "Enter a whole number from 0 to 100."
                    return
                }
                save(.object(["weights": .object([runtimeID: .int(value)])]))
            }), format: .number.grouping(.never))
            .labelsHidden()
            .textFieldStyle(.roundedBorder)
            .frame(width: 54)
            Button("Reset") { save(.object(["weights": .object([runtimeID: .null])])) }
                .accessibilityLabel("Reset weight for \(label)")
                .disabled(selection.weights?[runtimeID] == nil)
        }
        .fixedSize(horizontal: true, vertical: false)
        .disabled(!canEditSelection)
    }

    private func move(_ runtimeID: String, by step: Int) {
        var ids = order
        guard let i = ids.firstIndex(of: runtimeID), ids.indices.contains(i + step) else { return }
        ids.swapAt(i, i + step)
        setOrder(ids)
    }

    private func setOrder(_ ids: [String]) {
        guard ids != order else { return }
        var s = model.autoSettings
        s.order = ids
        Task { await model.setAutoSettings(s) }
    }
}

/// One field's table: a row for each runtime, a column for each value; each cell the
/// runtime's own setting, its mark, and a menu of the runtime's own choices (FR-014–FR-016).
private struct MappingTable: View {
    let field: AutoField
    let runtimeIDs: [String]

    var body: some View {
        let levels = LevelWords.levels(field)
        Grid(alignment: .leading, horizontalSpacing: 12, verticalSpacing: 8) {
            GridRow {
                Text(LevelWords.runtimeField).appText(.fine).foregroundStyle(.secondary)
                ForEach(levels, id: \.self) { level in
                    Text(LevelWords.level(field, level)).appText(.fine).foregroundStyle(.secondary)
                }
            }
            Divider()
            ForEach(runtimeIDs, id: \.self) { runtimeID in
                GridRow(alignment: .firstTextBaseline) {
                    Text(PromptWords.runtimeName(runtimeID))
                    ForEach(levels, id: \.self) { level in
                        MappingCell(runtimeID: runtimeID, field: field, level: level)
                    }
                }
            }
        }
        .padding(.vertical, 4)
    }
}

private struct MappingCell: View {
    @Environment(AppModel.self) private var model
    let runtimeID: String
    let field: AutoField
    let level: String

    var body: some View {
        let cell = model.autoMappings.cell(runtimeID, field, level)
        let choices = model.autoMappings.choices.filter { $0.runtimeID == runtimeID && $0.field == field }
        VStack(alignment: .leading, spacing: 1) {
            if let cell, !choices.isEmpty {
                Menu {
                    ForEach(choices, id: \.self) { choice in
                        Button {
                            set(choice.native)
                        } label: {
                            if choice.native == cell.native {
                                Label(choice.words, icon: "checkmark")
                            } else {
                                Text(choice.words)
                            }
                        }
                    }
                    if cell.mark == .yours {
                        Divider()
                        Button(LevelWords.reset) { set(nil) }
                    }
                } label: {
                    Text(cell.words).lineLimit(1)
                }
                .menuStyle(.button)
                .buttonStyle(.plain)
                .fixedSize()
                .accessibilityLabel("\(PromptWords.runtimeName(runtimeID)), \(LevelWords.level(field, level))")
                .accessibilityValue(cell.words)
            } else {
                Text(cell?.words ?? "—").lineLimit(1)
            }
            if let cell {
                Text(LevelWords.markLine(cell))
                    .appText(.fine)
                    .foregroundStyle((cell.mark == .dropped ? StateTint.warning : .none).style(or: .secondary))
                    .lineLimit(2)
                    .help(cell.note ?? "")
            }
        }
        .appText(.fine)
    }

    private func set(_ native: NativeSetting?) {
        let s = model.autoSettings.overriding(runtimeID, field, level, with: native)
        Task { await model.setAutoSettings(s) }
    }
}
