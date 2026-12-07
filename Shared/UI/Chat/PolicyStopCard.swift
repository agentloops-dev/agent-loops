import AgentsKitCore
import SwiftUI

/// A rule of the policy stopped this agent (#2957, FR-025, frame E), on the record as a Line
/// (#5036): **Stopped by a policy**, the rule, and one link to where it can be changed (your
/// layer, a folder's; Spending for an organisation's budget, or Organisation Policy). It opens
/// to the layer that decides, its value, and why. At the organisation's budget, **Ask for More**
/// asks an admin to raise it for today (#3262), as an Ask at the end of the chat while it can be
/// raised (`PolicyStopAsk`, #5031), and this line then says where the request stands. The web
/// page's is `Web/src/views/chat/PolicyStopCard.tsx`.
struct PolicyStopCard: View {
    let refusal: DaemonAPI.PolicyRefusal
    let entryID: UUID
    @Environment(\.chatActions) private var actions

    private var action: PolicyLayersWords.StopAction { PolicyLayersWords.stopAction(refusal) }
    private var asked: DaemonAPI.BudgetRequest? { PolicyStopAsks.shared.asked[entryID] }

    var body: some View {
        RecordLine(head: PolicyLayersWords.stopTitle,
                   detail: asked.map(PolicyLayersWords.asked) ?? refusal.rule.map(PolicyLayersWords.ruleTitle),
                   action: actions.openPolicy.map { open in
                       StripButton(title: PolicyLayersWords.stopActionTitle(action)) { open(action) }
                   },
                   openHelp: ("Show why", "Hide why")) {
            VStack(alignment: .leading, spacing: 4) {
                if asked != nil, let rule = refusal.rule {
                    Text(PolicyLayersWords.ruleTitle(rule)).appText(.reading)
                }
                if let line = PolicyLayersWords.stopLine(refusal) {
                    Label(line, icon: "lock.fill")
                        .appText(.fine).foregroundStyle(.secondary)
                }
                Text(refusal.words)
                    .appText(.reading)
                    .foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
    }
}

/// Ask for More's answers, by the policy stop's entry: the record and its Ask say the same (#5031).
@MainActor @Observable
final class PolicyStopAsks {
    static let shared = PolicyStopAsks()
    var asked: [UUID: DaemonAPI.BudgetRequest] = [:]
    var openBudget: BudgetAskTarget?

    func request(for target: BudgetAskTarget) -> DaemonAPI.BudgetRequest? {
        asked.values.filter { $0.budget == target.budget && $0.until == target.until }
            .max { $0.at < $1.at }
    }

    /// A request as the control plane last said it (#5528): its holder's answer reaches the
    /// stop that asked it, so the line says it was approved or refused.
    func heard(_ request: DaemonAPI.BudgetRequest) {
        for (entry, asked) in asked where asked.id == request.id {
            self.asked[entry] = request
        }
    }

    /// The policy stop the agent is still stopped by: the last one, with no message of the
    /// person's after it, while the agent does not run, at the organisation's budget, not asked
    /// yet from here.
    func raisable(_ entries: [TranscriptEntry], agent: Agent) -> (id: UUID, refusal: DaemonAPI.PolicyRefusal)? {
        guard agent.state != .running, agent.state != .starting, agent.state != .archived else { return nil }
        for entry in entries.reversed() {
            switch entry.kind {
            case .userMessage:
                return nil
            case .policyStopped(let refusal):
                guard asked[entry.id] == nil, PolicyLayersWords.canAskForMore(refusal) else { return nil }
                return (entry.id, refusal)
            default:
                continue
            }
        }
        return nil
    }
}

/// A policy stop that can be raised (#3262), as an Ask (#5031): Ask for More the primary, and
/// where to change the rule on the left. At a project's, cost centre's or the organisation's
/// Stop budget (#5528) it asks the budget's holder for an amount more, with a reason, so the
/// card has those two fields. The web page's is `PolicyStopAsk` in `PolicyStopCard.tsx`.
struct PolicyStopAsk: View {
    let refusal: DaemonAPI.PolicyRefusal
    let entryID: UUID
    let askForMore: @MainActor (DaemonAPI.PolicyAskForMore) async throws -> DaemonAPI.BudgetRequest
    let openPolicy: (@MainActor (PolicyLayersWords.StopAction) -> Void)?
    private var action: PolicyLayersWords.StopAction { PolicyLayersWords.stopAction(refusal) }

    var body: some View {
        BudgetAskForm(title: PolicyLayersWords.stopTitle, symbol: PolicyLayersWords.stopSymbol,
                      rule: refusal.rule.map(PolicyLayersWords.ruleTitle), words: refusal.words,
                      budget: PolicyLayersWords.budgetOf(refusal), askForMore: askForMore,
                      accepted: { PolicyStopAsks.shared.asked[entryID] = $0 }) {
            if let openPolicy {
                AskDecline(PolicyLayersWords.stopActionTitle(action)) { openPolicy(action) }
            }
        }
    }
}

struct BudgetAskTarget: Identifiable {
    let budget: String
    let until: Date
    let words: String
    /// The window it shows over, by `BudgetAskPresentation.window` (#8735); nil is the main window.
    var window: String?

    var id: String { "\(budget)#\(until.timeIntervalSinceReferenceDate)" }
}

/// The same Ask opens from the reached notice and the session's budget strip.
struct BudgetAskPresentation: ViewModifier {
    /// Which window this is (#8735): it shows only the Ask meant for it. Nil is the main window.
    var window: String?
    let askForMore: @MainActor (DaemonAPI.PolicyAskForMore) async throws -> DaemonAPI.BudgetRequest

    func body(content: Content) -> some View {
        let asks = PolicyStopAsks.shared
        // Read here, so the body follows it.
        let open = asks.openBudget.flatMap { $0.window == window ? $0 : nil }
        let here = Binding(get: { open }, set: { asks.openBudget = $0 })
        content.sheet(item: here) { target in
            VStack {
                if let request = asks.request(for: target) {
                    Text(PolicyLayersWords.asked(request)).appText(.reading)
                    Button("Done") { asks.openBudget = nil }.buttonStyle(.paperProminent)
                } else if target.until <= Date() {
                    Text("This budget period ended.").appText(.reading)
                    Button("Done") { asks.openBudget = nil }.buttonStyle(.paper)
                } else {
                    BudgetAskForm(title: PolicyLayersWords.askForMore, symbol: "dollarsign.circle",
                                  rule: nil, words: target.words, budget: target.budget,
                                  askForMore: askForMore, accepted: { request in
                                      asks.asked[UUID()] = request
                                  }) {
                        AskDecline("Cancel") { asks.openBudget = nil }
                    }
                }
            }
            .padding()
            #if os(macOS)
            .frame(width: 430)
            #else
            .presentationDetents([.medium, .large])
            #endif
            .paperSheet()
        }
    }
}

private struct BudgetAskForm<Decline: View>: View {
    let title: String
    let symbol: String
    let rule: String?
    let words: String
    let budget: String?
    let askForMore: @MainActor (DaemonAPI.PolicyAskForMore) async throws -> DaemonAPI.BudgetRequest
    let accepted: (DaemonAPI.BudgetRequest) -> Void
    @ViewBuilder let decline: () -> Decline
    @State private var asking = false
    @State private var problem: String?
    @State private var amount = ""
    @State private var why = ""

    private var canSend: Bool { !asking && (budget == nil || PolicyLayersWords.amount(amount) != nil) }

    var body: some View {
        AskCard(icon: symbol, title: title) {
            if let rule {
                Text(rule).appText(.reading)
            }
            Text(words)
                .appText(.supporting)
                .foregroundStyle(.secondary)
                .fixedSize(horizontal: false, vertical: true)
            if budget != nil {
                TextField(PolicyLayersWords.amountTitle, text: $amount, prompt: Text(PolicyLayersWords.amountPrompt))
                    .textFieldStyle(.roundedBorder)
                    #if os(iOS)
                    .keyboardType(.decimalPad)
                    #endif
                    .disabled(asking)
                TextField(PolicyLayersWords.reasonTitle, text: $why, prompt: Text(PolicyLayersWords.reasonPrompt))
                    .textFieldStyle(.roundedBorder)
                    .onSubmit { if canSend { Task { await ask() } } }
                    .disabled(asking)
            }
            if let problem {
                Text(problem).appText(.fine).tinted(.failure)
                    .fixedSize(horizontal: false, vertical: true)
            }
        } decline: {
            decline()
        } buttons: {
            Button(PolicyLayersWords.askForMore) { Task { await ask() } }
                .buttonStyle(.paperProminent)
                .help(budget == nil ? PolicyLayersWords.askForMoreHelp : PolicyLayersWords.askBudgetHelp)
                .disabled(!canSend)
        }
    }

    private func ask() async {
        guard canSend else { return }
        asking = true
        defer { asking = false }
        do {
            let reason = why.trimmingCharacters(in: .whitespacesAndNewlines)
            let ask = DaemonAPI.PolicyAskForMore(why: reason.isEmpty ? nil : reason, budget: budget,
                                                 amount: budget == nil ? nil : PolicyLayersWords.amount(amount))
            accepted(try await askForMore(ask))
            problem = nil
        } catch {
            problem = PolicyLayersWords.askRefusal(error)
        }
    }
}
