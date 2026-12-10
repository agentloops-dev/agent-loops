import AgentsKitCore
import SwiftUI

/// What an agent has had in the background, and a subagent's own steps (057, frame C).
///
/// A subagent's words and work arrive under a session of its own, and the chat keeps
/// only the agent's. This is where the subagent's are: what it was asked, each tool
/// call, and its report. The list is everything the agent has had running lately, so a
/// finished subagent can still be read.
struct BackgroundPane: View {
    @Environment(AppModel.self) private var model
    /// In a folder's window, its session's own page of the transcript (#1089).
    @Environment(\.poppedChat) private var popped
    let agent: Agent
    let state: AgentPaneState
    /// The inspector on the approved design (#8748): `chat-sharpened`.
    @Environment(\.chatSharpened) private var sharpened

    private var chosen: BackgroundItem? {
        state.subagent.flatMap { id in agent.background.first { $0.id == id } }
    }

    var body: some View {
        Group {
            if let chosen {
                SubagentStepsView(item: chosen,
                                  entries: popped?.id == agent.id ? popped?.work.entries ?? [] : model.selection == agent.id ? model.entries : [],
                                  back: { state.subagent = nil })
            } else if sharpened {
                sharpenedList
            } else if agent.background.isEmpty {
                ContentUnavailableView("Nothing in the background", icon: SidebarPane.background.symbol,
                                       description: Text("Shells and subagents the agent starts while it works are listed here."))
                .frame(maxWidth: .infinity, maxHeight: .infinity)
            } else {
                List {
                    ForEach(agent.background.reversed()) { item in
                        BackgroundItemRow(item: item, actions: actions, stacked: true)
                    }
                }
                .listStyle(.inset)
                .scrollContentBackground(.hidden)
            }
        }
    }

    /// The approved pane (#8748): the title row with how many run, then a 46 pt `PaperRow` for
    /// each, newest first; one empty state when there are none.
    private var sharpenedList: some View {
        VStack(spacing: 0) {
            InspectorTitleRow(SidebarPane.background.title,
                              count: agent.background.isEmpty ? nil : BackgroundPaneWords.count(agent.background))
            if agent.background.isEmpty {
                ContentUnavailableView(InspectorWords.nothingInBackground, icon: SidebarPane.background.symbol,
                                       description: Text("Shells and subagents the agent starts while it works are listed here."))
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
            } else {
                List {
                    ForEach(agent.background.reversed()) { item in
                        BackgroundPaperRow(item: item, actions: actions)
                            .listRowInsets(EdgeInsets(top: 0, leading: Paper.Space.s, bottom: 0, trailing: Paper.Space.s))
                            .listRowSeparator(.hidden)
                    }
                }
                .listStyle(.inset)
                .scrollContentBackground(.hidden)
            }
        }
    }

    private var actions: BackgroundActions {
        BackgroundActions(
            stop: { [model, agent] item in await model.stopBackground(item, of: agent.id) },
            steps: { [state] item in state.subagent = item.id },
            output: { item in Task { await BackgroundOutput.open(item, of: agent, model: model) } })
    }
}

/// A task's output file, opened in TextEdit: it has no extension anything else claims,
/// and it is the runtime's file, not inside the agent's folders.
enum BackgroundOutput {
    /// The start of each copy's name: `WindowDefaults.sweep` removes old ones (#3747).
    static let prefix = "agents-output-"

    /// Read through `files/read` on the agent's host and opened from what came back
    /// (058, R11), this Mac's included. A path the host will not give is left unopened.
    @MainActor
    static func open(_ item: BackgroundItem, of agent: Agent, model: AppModel) async {
        guard let path = item.outputFilePath else { return }
        let url = URL(fileURLWithPath: path)
        guard let text = await model.textFile(at: url, on: agent.host, agentID: agent.id) else { return }
        let ext = url.pathExtension.isEmpty ? "txt" : url.pathExtension
        let local = FileManager.default.temporaryDirectory
            .appendingPathComponent("\(prefix)\(item.id)")
            .appendingPathExtension(ext)
        // store-bounds: not a store: a copy in the temporary folder, for the person's editor to open; WindowDefaults.sweep removes it
        guard (try? text.write(to: local, atomically: true, encoding: .utf8)) != nil else { return }
        // Async because this function already is: the synchronous open is not the one
        // a concurrent context is offered.
        _ = try? await NSWorkspace.shared.open([local],
                                            withApplicationAt: URL(fileURLWithPath: "/System/Applications/TextEdit.app"),
                                            configuration: NSWorkspace.OpenConfiguration())
    }
}

/// The words of the approved Background pane (#8748).
enum BackgroundPaneWords {
    /// "2 running", or how many there are when none runs.
    static func count(_ items: [BackgroundItem]) -> String {
        let running = items.filter(\.isRunning).count
        if running > 0 { return "\(running) running" }
        return items.count == 1 ? "1 item" : "\(items.count) items"
    }

    /// The second line: "pnpm dev · 12:04", "Failed: exit 1 · 0:37", "Stopping…".
    static func detail(_ item: BackgroundItem, now: Date = Date()) -> String {
        if item.isStopping { return "Stopping…" }
        let what = item.detail.flatMap { $0 == item.name ? nil : $0 }
        var parts: [String] = []
        if item.state == .failed {
            parts.append(item.summary.map { "Failed: \($0)" } ?? "Failed")
        } else if let ended = BackgroundWords.ended(item) {
            parts.append(ended)
        }
        if parts.isEmpty, let what { parts.append(what) }
        parts.append(BackgroundWords.age(item, now: now))
        return parts.joined(separator: " · ")
    }
}

/// One thing in the background, as a 46 pt `PaperRow` (#8582, #8748): a spinner while it runs,
/// `circle-x` when it failed; the name, then the command or how it ended and how long; Stop,
/// Log (its output) and Steps at the right. VoiceOver has the buttons as the row's actions.
private struct BackgroundPaperRow: View {
    let item: BackgroundItem
    let actions: BackgroundActions

    var body: some View {
        TimelineView(.periodic(from: .now, by: 1)) { context in
            PaperRow(item.name, detail: BackgroundPaneWords.detail(item, now: context.date),
                     state: item.isRunning ? "running" : BackgroundWords.ended(item)) {
                lead
            } trailing: {
                buttons
            }
        }
        .help(item.command ?? "\(BackgroundWords.noun(item)): \(item.name)")
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("\(item.name), \(BackgroundPaneWords.detail(item))")
        .modifier(BackgroundRowActions(item: item, actions: actions))
    }

    @ViewBuilder
    private var lead: some View {
        if item.isRunning {
            ProgressView().controlSize(.small).frame(width: 16, height: 16)
        } else if item.state == .failed {
            PaperRowIcon(icon: "xmark.circle", tint: StateTint.failure.color)
        } else {
            PaperRowIcon(icon: BackgroundWords.symbol(item))
        }
    }

    @ViewBuilder
    private var buttons: some View {
        HStack(spacing: Paper.Space.xs) {
            if item.outputFilePath != nil, let output = actions.output {
                Button("Log") { output(item) }
                    .help(item.isRunning ? "Open what it has printed so far" : "Open what it printed")
            }
            if item.kind == .subagent, let steps = actions.steps {
                Button("Steps") { steps(item) }
                    .help(item.isRunning ? "See what this subagent is doing" : "See what this subagent did")
            }
            if item.isRunning, item.canStop, let stop = actions.stop {
                Button("Stop") { Task { await stop(item) } }
                    .disabled(!item.offersStop)
                    .help("Stop \(item.name), and nothing else the agent is doing")
            }
        }
        .buttonStyle(.paper)
        .controlSize(.small)
        .appText(.fine)
    }
}

/// The row's buttons as VoiceOver actions: the row is one element.
private struct BackgroundRowActions: ViewModifier {
    let item: BackgroundItem
    let actions: BackgroundActions

    func body(content: Content) -> some View {
        content
            .accessibilityAction(named: "Log") {
                if item.outputFilePath != nil { actions.output?(item) }
            }
            .accessibilityAction(named: "Steps") {
                if item.kind == .subagent { actions.steps?(item) }
            }
            .accessibilityAction(named: "Stop") {
                if item.isRunning, item.canStop, item.offersStop, let stop = actions.stop { Task { await stop(item) } }
            }
    }
}
