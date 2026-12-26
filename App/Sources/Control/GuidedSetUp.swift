import AgentsKitCore
import SwiftUI

/// What the guided New Machine sheets share (Google Compute Engine #7800, GitHub Codespaces
/// #7789): the header with its step, the Set up step's progress and buttons, and the provider's
/// row for the machine being made, read again every 3 s until it is ready.
@MainActor
struct GuidedSetUpTracker {
    let control: ControlSettingsModel
    let provider: ProviderID

    var summary: DaemonAPI.ProviderSummary? { control.providers.first { $0.id == provider } }

    /// The provider's row for the machine: the set-up shows on it while it joins.
    func workspace(_ name: String) -> DaemonAPI.MachineInfo? {
        summary?.workspaces.first { $0.id == name || $0.name == name }
    }

    func joined(_ name: String) -> DaemonAPI.ControlMachine? {
        guard let row = workspace(name) else { return nil }
        if let host = row.host { return control.hosts.first { $0.id == host } }
        return row.setupId.flatMap { id in control.hosts.first { $0.id.rawValue == id } }
    }

    func setup(_ name: String) -> DaemonAPI.MachineSetup? {
        joined(name)?.setup ?? workspace(name)?.setup
    }

    /// A set-up of this provider that has not ended: Set up shows it again (after Close).
    var open: DaemonAPI.MachineInfo? {
        summary?.workspaces.first { $0.joining == true && $0.setup != nil }
    }

    func state(_ name: String) -> GuidedSetUpState {
        let steps = setup(name)
        let row = workspace(name)
        return GuidedSetUpState(steps: steps, ready: steps.map(MachineSetupWords.isReady) ?? false,
                                failed: steps.flatMap(MachineSetupWords.failedStep) != nil || row?.state == "failed",
                                reason: row?.reason, host: joined(name)?.id)
    }

    /// While Set up shows `name`: the machines and the providers every 3 s, until it is ready.
    func follow(_ name: String, showing: @MainActor () -> Bool) async {
        while !Task.isCancelled {
            try? await Task.sleep(for: .seconds(3))
            guard showing(), !Task.isCancelled else { return }
            await control.refresh()
            if let steps = setup(name), MachineSetupWords.isReady(steps) { return }
        }
    }
}

/// Where a machine's set-up is: its steps, whether it is ready or failed, and its host once it joined.
struct GuidedSetUpState {
    var steps: DaemonAPI.MachineSetup?
    var ready: Bool
    var failed: Bool
    var reason: String?
    var host: MachineRef?
}

/// A guided New Machine sheet's header: the kind, the provider, how it is connected, the step.
struct GuidedSetUpHeader: View {
    let kind: AddProviderSheet.Kind
    let title: String?
    let connected: String
    /// 0-based; past the last step is Done.
    let step: Int
    let steps: [String]
    /// Reconnect…, for an admin.
    var reconnect: (() -> Void)?

    var body: some View {
        HStack(alignment: .top, spacing: 10) {
            // Decorative: the kind's name is beside it.
            Image(icon: kind.symbol).glyph(size: 17).foregroundStyle(.secondary)
                .frame(width: 24).accessibilityHidden(true)
            VStack(alignment: .leading, spacing: 2) {
                Text(title ?? kind.title).fontWeight(.semibold)
                Text(connected).appText(.supporting).foregroundStyle(.secondary)
                Text(step >= steps.count ? "Done" : "Step \(step + 1) of \(steps.count) · \(steps[step])")
                    .appText(.fine).foregroundStyle(.secondary)
            }
            Spacer()
            if let reconnect {
                Button("Reconnect…") { reconnect() }.paperLink()
            }
        }
    }
}

/// The Set up step's body: ready, or the failure's reason, then the steps and a note under them.
struct GuidedSetUpProgress<Extra: View>: View {
    let state: GuidedSetUpState
    let readyTitle: String
    let readyLine: String
    /// Under the steps: what Re-run does when it failed, else that the sheet can close.
    let note: String
    let starting: String
    /// More sections under the steps, such as a command to copy.
    @ViewBuilder var extra: () -> Extra

    var body: some View {
        if state.ready {
            SheetNote(tone: .success, text: readyTitle, reservesSpace: false)
            Text(readyLine).appText(.supporting).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
        } else if let reason = state.reason, state.failed {
            SheetNote(tone: .failure, text: reason, reservesSpace: false)
        }
        if let steps = state.steps, !state.ready {
            Form {
                Section("Set-up") {
                    ForEach(steps.steps) { step in
                        TimelineView(.periodic(from: .now, by: 1)) { context in SetupStepRow(step: step, now: context.date) }
                    }
                }
                extra()
            }
            .formStyle(.grouped)
            .frame(minHeight: 260)
            Text(note).appText(.fine).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
        } else if state.steps == nil, !state.failed {
            HStack(spacing: 8) {
                ProgressView().controlSize(.small)
                Text(starting).foregroundStyle(.secondary)
            }
        }
    }
}

/// The Set up step's buttons: Done and Show Machine when ready, Close and Re-run when it
/// failed, else Close (the set-up goes on).
struct GuidedSetUpActions: View {
    let state: GuidedSetUpState
    let sending: Bool
    let starting: String
    let close: () -> Void
    let show: (MachineRef) -> Void
    let rerun: () -> Void

    var body: some View {
        if state.ready {
            Button("Done") { close() }.buttonStyle(.paper)
            if let host = state.host {
                Button("Show Machine") { show(host) }.buttonStyle(.paperProminent).keyboardShortcut(.defaultAction)
            }
        } else if state.failed {
            Button("Close") { close() }.buttonStyle(.paper).keyboardShortcut(.cancelAction)
            Button("Re-run") { rerun() }
                .buttonStyle(.paperProminent).keyboardShortcut(.defaultAction)
                .disabled(sending).paperBusy(sending, verb: starting)
        } else {
            Button("Close") { close() }.buttonStyle(.paperProminent).keyboardShortcut(.defaultAction)
        }
    }
}

extension DaemonAPI.ProviderOptions {
    /// The New Machine form's fields, by key.
    var fields: [String: JSONValue] { schema["properties"]?.objectValue ?? [:] }
    func field(_ key: String) -> [String: JSONValue]? { fields[key]?.objectValue }
}
