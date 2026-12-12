import AgentsKitCore
import SwiftUI

/// The Welcome window’s checklist for a newcomer (#982): from a fresh install to a first agent at
/// work, and on to a paired phone or browser. It blocks nothing, ticks each step from
/// what is really so, and goes once every step is done or it is dismissed.
///
/// Before pairing, the window shows `FirstOpenView` and nothing else, so the first step
/// is always ticked here: it says how far the person has come.
struct GetStartedCard: View {
    @Environment(AppModel.self) private var model
    let addProject: () -> Void
    /// Its own view of the control plane, for its list of clients: held only while the
    /// card shows, as File ▸ Add a Machine… holds one only while its sheet is open.
    @State private var control: ControlSettingsModel?
    @State private var pairingDevice = false

    private var pairedDevice: Bool {
        control?.clients.contains(where: GetStarted.isDeviceOrBrowser) == true
    }

    var body: some View {
        let facts = model.getStartedFacts(pairedDevice: pairedDevice)
        VStack(alignment: .leading, spacing: 10) {
            HStack(alignment: .firstTextBaseline) {
                Text("Get started").fontWeight(.semibold)
                Text("\(facts.doneCount) of \(GetStarted.Step.allCases.count)")
                    .appText(.fine)
                    .foregroundStyle(.secondary)
                    .monospacedDigit()
                Spacer(minLength: 0)
                Button {
                    model.dismissGetStarted()
                } label: {
                    Image(icon: "xmark")
                        // Decorative: the button's label is said below.
                        .glyph(size: 10, weight: .semibold)
                        .foregroundStyle(.secondary)
                }
                .buttonStyle(.plain)
                .help("Dismiss Get started")
                .accessibilityLabel("Dismiss Get started")
            }
            ForEach(GetStarted.Step.allCases) { step in
                ChecklistRow(title: step.title, how: step.how, isDone: facts.isDone(step)) {
                    action(for: step)
                }
            }
        }
        .appText(.supporting)
        .padding(12)
        .background(Paper.raised, in: RoundedRectangle(cornerRadius: Paper.Radius.card))
        .overlay { RoundedRectangle(cornerRadius: Paper.Radius.card).strokeBorder(Paper.rule) }
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Get started")
        .onChange(of: facts) { _, now in model.reweighGetStarted(pairedDevice: now.pairedDevice) }
        .task {
            guard control == nil, let endpoint = ControlConfig.endpoint,
                  let made = ControlSettingsModel(endpoint: endpoint) else { return }
            control = made
            await made.start()
        }
        .onDisappear {
            control?.stop()
            control = nil
        }
        .sheet(isPresented: $pairingDevice) {
            if let control { PairClientSheet(control: control) }
        }
    }

    @ViewBuilder private func action(for step: GetStarted.Step) -> some View {
        switch step {
        case .host:
            // Always ticked here: before pairing, the window is `FirstOpenView`.
            EmptyView()
        case .runtime:
            Button("Install") { model.isOfferingInstall = true }
                .buttonStyle(.paper)
                .help("Install an agent runtime on this Mac")
        case .folder:
            Button("New Project…", action: addProject)
                .buttonStyle(.paper)
        case .firstAgent:
            Button("New Session") { newSession() }
                .buttonStyle(.paper)
                .disabled(model.newSessionFolder == nil)
        case .device:
            Button("Pair a Device…") { pairingDevice = true }
                .buttonStyle(.paper)
                .disabled(control == nil)
        }
    }

    private func newSession() {
        guard let folder = model.newSessionFolder else { return }
        _ = model.showInProjectWindow(folder: folder)
    }
}
