import AgentsKitCore
import SwiftUI

/// The Fix column of Work ▸ Autopilot (#8278, wireframes v2): next to each reason a row waits for, the
/// action that fixes it. The first is prominent. **Show places** opens a popover with the sessions
/// that use the places; every other fix is the page's to do (`WorkNextPage.act`). Work ▸
/// Autopilot activity draws one fix on a line with the same buttons.
struct FixButtons: View {
    let fixes: [WorkNext.Fix]
    /// The room, for **Show places**.
    var room: DaemonAPI.AutopilotRoom?
    var title: (UUID) -> String? = { _ in nil }
    var openSession: (UUID) -> Void = { _ in }
    /// Draw the first fix prominent; the activity page's link is not.
    var prominent = true
    let act: (WorkNext.Fix) -> Void
    @State private var showsPlaces = false

    var body: some View {
        HStack(spacing: 6) {
            ForEach(Array(fixes.enumerated()), id: \.element) { index, fix in
                if index == 0, prominent {
                    button(fix).buttonStyle(.paperProminent)
                } else {
                    button(fix).buttonStyle(.paper)
                }
            }
        }
        .controlSize(.small)
        .fixedSize()
    }

    @ViewBuilder
    private func button(_ fix: WorkNext.Fix) -> some View {
        if fix == .showPlaces {
            Button(fix.title) { showsPlaces = true }
                .help(fix.help)
                .popover(isPresented: $showsPlaces, arrowEdge: .bottom) {
                    PlacesList(room: room, title: title) { id in
                        showsPlaces = false
                        openSession(id)
                    }
                }
        } else {
            Button(fix.title) { act(fix) }
                .help(fix.help)
        }
    }
}

/// **Show places**: the running sessions that use the folder's places, oldest first. Each opens
/// its chat.
private struct PlacesList: View {
    let room: DaemonAPI.AutopilotRoom?
    let title: (UUID) -> String?
    let open: (UUID) -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            Text(room.map(WorkNext.placesHead) ?? WorkNext.placesTitle)
                .appText(.supporting).fontWeight(.semibold)
            if let room, !room.places.isEmpty {
                ForEach(room.places, id: \.self) { id in
                    Button { open(id) } label: {
                        Text(title(id) ?? WorkNext.sessionTitle)
                            .lineLimit(1)
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .contentShape(Rectangle())
                    }
                    .paperLink()
                    .help("Open the session")
                }
            } else {
                Text(WorkNext.noPlaces).appText(.supporting).foregroundStyle(.secondary)
            }
        }
        .padding(12)
        .frame(minWidth: 240, maxWidth: 360, alignment: .leading)
    }
}

/// What **Raise estimate…** opens for: the epic, its words and its budget.
struct RaiseAsk: Identifiable, Equatable {
    var ref: String
    var title: String
    var progress: DaemonAPI.ForgeProgress?
    var budget: DaemonAPI.AutopilotBudget
    var id: String { ref }
}

/// **Raise estimate…** (#8278 with #8277): spend against the estimate, a new estimate in dollars
/// and hours, and whether that value resumes the epic. **Raise and resume** sets it with
/// `lineage/setEpicEstimate`; the page puts the row back and says why when it fails.
struct RaiseEstimateSheet: View {
    let ask: RaiseAsk
    let raise: (_ dollars: Double, _ hours: Double) -> Void
    @Environment(\.dismiss) private var dismiss
    @State private var dollars: Double
    @State private var hours: Double

    init(ask: RaiseAsk, raise: @escaping (_ dollars: Double, _ hours: Double) -> Void) {
        self.ask = ask
        self.raise = raise
        let suggested = WorkNext.Raise.suggested(ask.budget)
        _dollars = State(initialValue: suggested.dollars)
        _hours = State(initialValue: suggested.hours)
    }

    var body: some View {
        let b = ask.budget
        let resumes = WorkNext.Raise.resumes(b, dollars: dollars)
        PaperSheet(title: WorkNext.Raise.title(ask.ref, ask.title)) {
            Text(WorkNext.Raise.line(b)).appText(.supporting).foregroundStyle(.secondary)
                .fixedSize(horizontal: false, vertical: true)
            VStack(alignment: .leading, spacing: 4) {
                Text(WorkNext.Raise.spent(b, progress: ask.progress))
                Text(WorkNext.Raise.now(b))
            }
            .appText(.supporting)
            Form {
                TextField(WorkNext.Raise.dollarsLabel, value: $dollars, format: .number.precision(.fractionLength(0...2)))
                TextField(WorkNext.Raise.hoursLabel, value: $hours, format: .number.precision(.fractionLength(0...1)))
            }
            .formStyle(.grouped)
            SheetNote(tone: resumes ? .success : .attention, text: WorkNext.Raise.verdict(b, dollars: dollars), reservesSpace: false)
        } actions: {
            Button(WorkNext.Raise.cancel) { dismiss() }
                .keyboardShortcut(.cancelAction)
                .buttonStyle(.paper)
            Button(resumes ? WorkNext.Raise.raiseAndResume : WorkNext.Raise.raise) {
                raise(dollars, max(0, hours))
                dismiss()
            }
            .keyboardShortcut(.defaultAction)
            .buttonStyle(.paperProminent)
            .disabled(!(dollars > 0) || !(hours >= 0))
        }
        #if os(macOS)
        .frame(width: Paper.SheetWidth.regular)
        #endif
    }
}

extension WorkAutopilotHeld {
    /// **Raise and resume** (#8278): the epic's new estimate (#8277), then, when it resumes the
    /// epic, `autopilot/resume`, so its row does not wait for the next run. The status after the
    /// resume, or nil when it did not resume.
    func raise(_ ask: RaiseAsk, dollars: Double, hours: Double, model: any WorkModel) async throws -> WorkAutopilotHeld? {
        guard let node = WorkNext.itemNode(ask.ref) else { return nil }
        _ = try await model.forge(DaemonAPI.Method.lineageSetEpicEstimate,
                                  DaemonAPI.LineageSetEpicEstimateRequest(node: node, dollars: dollars, hours: hours),
                                  returning: DaemonAPI.LineageEstimateKept.self, on: folder.host)
        guard WorkNext.Raise.resumes(ask.budget, dollars: dollars), let row = WorkNext.autopilotRow(status, ask.ref) else { return nil }
        let after = try await model.forge(DaemonAPI.Method.autopilotResume,
                                          DaemonAPI.AutopilotResumeRequest(folder: folder.url, ref: row.ref),
                                          returning: DaemonAPI.AutopilotStatus.self, on: folder.host)
        return await WorkAutopilotHeld(status: after, folder: folder).withLog(model, keeping: self)
    }
}

extension WorkNext {
    /// A fix that only opens a place (#8278): a session, a page of Work, a run on the forge,
    /// Project Settings or a machine's page. The ones that write are the page's.
    @MainActor
    static func open(_ fix: Fix, model: any WorkModel, folder: Folder?, openURL: OpenURLAction) {
        let key = folder.map { FolderKey(host: $0.host, folder: $0.url) }
        switch fix {
        case let .goTo(ref): model.showWork(WorkPlace(kind: .issue, ref: ref))
        case .limits: if let key { _ = model.openOutside(.limits(key)) }
        case .turnOn: model.showWork(WorkPlace(kind: .next))
        case .machineUse: _ = model.openOutside(.machine(folder?.host ?? .mac))
        case let .openFixMain(id), let .lastLead(id), let .openLead(id): model.openWorkSession(id)
        case let .openRun(url): openURL(url)
        case .raiseEstimate, .takeOffHold, .showPlaces, .resume: break
        }
    }
}

extension View {
    /// Work ▸ Autopilot's refresh in the toolbar.
    func workRefresh(reading: Bool, refresh: @escaping () -> Void) -> some View {
        toolbar {
            ToolbarItem(placement: .primaryAction) {
                WorkRefreshButton(running: reading, action: refresh)
            }
            .paperToolbarBackground()
        }
    }

    /// Autopilot activity's refresh in the toolbar, and the Raise estimate… sheet (#8278).
    func refreshAndRaise(reading: Bool, raising: Binding<RaiseAsk?>, refresh: @escaping () -> Void,
                         raise: @escaping (RaiseAsk, Double, Double) async -> Void) -> some View {
        workRefresh(reading: reading, refresh: refresh)
        .sheet(item: raising) { ask in
            RaiseEstimateSheet(ask: ask) { dollars, hours in
                Task { await raise(ask, dollars, hours) }
            }
            .paperSheet()
        }
    }
}
