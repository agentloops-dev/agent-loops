import AgentsKitCore
import SwiftUI

/// Settings ▸ Agents ▸ Agent Settings, and a folder's Project Settings ▸ Agent Settings
/// (#10659): the session total for starts by agents, notice limits (yours only) and, on the
/// Mac, the commit trailers. Yours are kept on this Mac's host (`agentSettings/setYours`); a
/// folder's in its `.agents/folder.json` (`agentSettings/setFolder`). A folder's value comes
/// before yours, and yours before the default; the machine reads them, this pane draws and
/// asks. One view for the Mac and the Remote.
struct AgentSettingsPane<Capacity: View>: View {
    @Environment(\.dismiss) private var dismiss
    /// The machine that keeps the settings, or nil while it can't be reached.
    let host: DaemonClient?
    /// Moves when the machine says the settings changed (`agentSettings/changed`).
    let revision: Int
    /// The folder whose own settings this changes; nil changes yours.
    var summary: DaemonAPI.FolderSummary?
    /// The folder's machine is offline: the rows are drawn, not changed.
    var offline = false
    /// The project's Session capacity (#8907), drawn after the session total.
    let capacity: Capacity

    @State private var state: DaemonAPI.AgentSettingsState?
    @State private var problem: String?
    @State private var isSaving = false
    /// The trailer whose last save failed, and why (#6373).
    @State private var trailerFailure: (key: String, line: String)?
    /// When the machine was last read (#5139).
    @State private var readAt: Date?

    private var folder: String? { summary?.folder.folder.absoluteString }
    private var editable: Bool { state != nil && !isSaving && !offline && host != nil }

    private struct Reload: Hashable {
        var folder: String?
        var connected: Bool
        var revision: Int
        var waiting: [GuardedChange]
    }

    var body: some View {
        Form {
            Section {
                VStack(alignment: .leading, spacing: 6) {
                    Text(AgentSettingsWords.intro)
                        .appText(.fine).foregroundStyle(.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                    if let problem {
                        Text(problem).appText(.fine).tinted(.failure)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
            }
            .paperListRow()
            // A change from outside the app to the folder's file waits for your OK.
            if let summary, let pending = state?.pending {
                Section {
                    #if os(macOS)
                    GuardedChangeQuestion(change: pending, key: summary.key, leaving: { dismiss() })
                    #else
                    GuardedChangeQuestion(change: pending, key: summary.key)
                    #endif
                }
                .paperListRow()
            }
            if let state {
                helpers(state)
                if !(capacity is EmptyView) {
                    Section {
                        capacity
                    } header: {
                        Text(ProjectCapacityWords.title)
                    }
                    .paperListRow()
                }
                if summary == nil { notices(state) }
                #if os(macOS)
                // Mac only (#6373): the Remote has no Commit trailers group.
                CommitTrailersSection(yours: state.yours, folder: summary == nil ? nil : (state.folder ?? DaemonAPI.AgentSettings()),
                                      editable: editable, failure: trailerFailure, readAt: readAt) { trailer, on in
                    Task { await save(trailer, on) }
                }
                #endif
            } else if problem == nil {
                Text("Loading…").appText(.supporting).foregroundStyle(.secondary).paperListRow()
            }
        }
        .paperForm()
        .refreshable { await load() }
        .task(id: Reload(folder: folder, connected: host != nil, revision: revision,
                         waiting: summary?.guardedChanges ?? [])) { await load() }
    }

    // MARK: Sections

    private func helpers(_ state: DaemonAPI.AgentSettingsState) -> some View {
        Section {
            numberRow(AgentSettingsWords.helpersRow, range: 1...1000, own: own(state)?.helpers?.mostNotArchived,
                      inForce: AgentSettingsWords.value(scoped(state), state.yours, { $0.helpers?.mostNotArchived },
                                                        default: AgentSettingsWords.defaultMostNotArchived)) { value in
                edit { $0.helpers = value.map { DaemonAPI.HelperSettings(mostNotArchived: $0) } }
            }
        } header: {
            Text(AgentSettingsWords.helpersTitle)
        } footer: {
            Text(AgentSettingsWords.helpersFoot).appText(.fine).foregroundStyle(.secondary)
        }
        .paperListRow()
    }

    private func notices(_ state: DaemonAPI.AgentSettingsState) -> some View {
        let limits = state.yours.noticeLimits
        return Section {
            numberRow(AgentSettingsWords.burstRow, range: 1...20, own: limits?.burst,
                      inForce: limits?.burst ?? AgentSettingsWords.defaultBurst) { value in
                edit { s in
                    var n = s.noticeLimits ?? DaemonAPI.NoticeLimitSettings()
                    n.burst = value
                    s.noticeLimits = n.burst == nil && n.waitMinutes == nil ? nil : n
                }
            }
            numberRow(AgentSettingsWords.waitRow, range: 1...1440, own: limits?.waitMinutes,
                      inForce: limits?.waitMinutes ?? AgentSettingsWords.defaultWaitMinutes) { value in
                edit { s in
                    var n = s.noticeLimits ?? DaemonAPI.NoticeLimitSettings()
                    n.waitMinutes = value
                    s.noticeLimits = n.burst == nil && n.waitMinutes == nil ? nil : n
                }
            }
        } header: {
            Text(AgentSettingsWords.noticesTitle)
        } footer: {
            Text(AgentSettingsWords.noticesFoot).appText(.fine).foregroundStyle(.secondary)
        }
        .paperListRow()
    }

    /// One number: a stepper on the value in force, and, where this pane's own value is set,
    /// **Use yours** on a folder (back to nil).
    private func numberRow(_ title: String, range: ClosedRange<Int>, own: Int?, inForce: Int,
                           set: @escaping (Int?) -> Void) -> some View {
        HStack {
            Stepper(value: Binding(get: { inForce }, set: { set(min(max($0, range.lowerBound), range.upperBound)) }),
                    in: range) {
                LabeledContent(title, value: "\(inForce)")
            }
            .disabled(!editable)
            if summary != nil, own != nil {
                Button(AgentSettingsWords.useYours) { set(nil) }
                    .paperLink()
                    .disabled(!editable)
            }
        }
    }

    // MARK: Reading and saving

    /// The settings this pane changes: the folder's, or yours.
    private func own(_ state: DaemonAPI.AgentSettingsState) -> DaemonAPI.AgentSettings? {
        summary == nil ? state.yours : state.folder
    }

    /// The folder's settings where this pane is a folder's; nil for yours.
    private func scoped(_ state: DaemonAPI.AgentSettingsState) -> DaemonAPI.AgentSettings? {
        summary == nil ? nil : state.folder
    }

    private func load() async {
        guard let host else {
            problem = "The machine cannot be reached."
            return
        }
        do {
            state = try await host.agentSettings(folder: folder)
            readAt = .now
            problem = nil
        } catch {
            problem = PeopleWords.refusal(error)
        }
    }

    private func edit(_ change: (inout DaemonAPI.AgentSettings) -> Void) {
        guard let state else { return }
        var settings = own(state) ?? DaemonAPI.AgentSettings()
        change(&settings)
        Task { await send(settings) }
    }

    @discardableResult
    private func send(_ settings: DaemonAPI.AgentSettings) async -> Bool {
        guard let host else { return false }
        isSaving = true
        defer { isSaving = false }
        do {
            if let folder {
                state = try await host.setFolderAgentSettings(folder, settings, project: summary?.project)
            } else {
                state = try await host.setYourAgentSettings(settings)
            }
            problem = nil
            return true
        } catch {
            problem = "\(AgentSettingsWords.notSaved) \(PeopleWords.refusal(error))"
            await load()
            return false
        }
    }

    #if os(macOS)
    /// Sets one trailer. A save that fails says so under the trailer's switch.
    private func save(_ trailer: CommitTrailerWords.Trailer, _ on: Bool) async {
        guard let state else { return }
        let wasOn = CommitTrailerWords.isOn(trailer, yours: state.yours, folder: scoped(state))
        let settings = CommitTrailerWords.setting(own(state) ?? DaemonAPI.AgentSettings(), trailer, on: on)
        guard let host else { return }
        isSaving = true
        defer { isSaving = false }
        do {
            if let folder {
                self.state = try await host.setFolderAgentSettings(folder, settings, project: summary?.project)
            } else {
                self.state = try await host.setYourAgentSettings(settings)
            }
            trailerFailure = nil
        } catch {
            trailerFailure = (trailer.key, CommitTrailerWords.failed(trailer, wasOn: wasOn, reason: PeopleWords.refusal(error)))
            await load()
        }
    }
    #endif
}

extension AgentSettingsPane where Capacity == EmptyView {
    init(host: DaemonClient?, revision: Int, summary: DaemonAPI.FolderSummary? = nil, offline: Bool = false) {
        self.init(host: host, revision: revision, summary: summary, offline: offline) { EmptyView() }
    }
}

extension AgentSettingsPane {
    init(host: DaemonClient?, revision: Int, summary: DaemonAPI.FolderSummary?, offline: Bool,
         @ViewBuilder capacity: () -> Capacity) {
        self.host = host
        self.revision = revision
        self.summary = summary
        self.offline = offline
        self.capacity = capacity()
    }
}
