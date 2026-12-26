import AgentsKitCore
import SwiftUI

/// The parts of the prompt area both apps draw (033): what the field says, what sits
/// above it, and what shows where the controls would be when there are none.
///
/// The field and the controls themselves stay each app's own, because a pointer and a
/// thumb want different things of them. The words and the order do not.
enum PromptWords {
    /// The name of the capsule that opens the model and runtime options, said once for both apps.
    static let modelAndRuntimeOptions = "Model and runtime options"

    /// What the empty field says to an agent that exists.
    ///
    /// While it works, the field says what happens to what you type rather than what the
    /// agent is doing. The state line in the transcript says that.
    static func placeholder(for agent: Agent) -> String {
        if agent.state.hasTurnInFlight { return "What do you want to do next?" }
        switch agent.state {
        // `.starting` cannot reach here — it answers true to `hasTurnInFlight`, so the
        // guard above has already returned. Named anyway, because the compiler asks and
        // because a silent `default:` is how the next new state gets the wrong words.
        case .starting, .running, .waitingOnUser: return askPlaceholder
        case .finished, .stopped: return askPlaceholder
        // What is typed waits with it, and goes when it starts (#362).
        case .queued: return "Queued: what you type goes when it starts"
        case .archived: return "Say what next, and this comes back"
        }
    }

    /// Whether what is typed now will wait rather than go.
    /// An agent held only by a question the message closes takes it now (#7853).
    @MainActor static func willQueue(_ agent: Agent, in work: AgentsModel) -> Bool { work.promptWillQueue(agent) }

    /// While the host checks out the owned documents of a prompt (#7995).
    static func preparing(_ names: [String]) -> String {
        "Preparing " + names.formatted(.list(type: .and)) + "…"
    }

    /// The prompt's own words when nothing better is on offer.
    static let askPlaceholder = "What do you want to do?"
    static func sendSymbol(willQueue: Bool) -> String { willQueue ? "arrow.up.to.line" : "arrow.up" }
    /// Where send is while the agent works and nothing is typed: the one way to stop it.
    static let stopSymbol = "stop.fill"
    /// Queue, in the one place for Send, Queue and Stop (#8745, #10122): Lucide `list-end`.
    static let queueSymbol = "text.append"
    static let stopHelp = "Stop this agent and stay on the chat"
    static func sendLabel(willQueue: Bool) -> String { willQueue ? "Queue" : "Send" }
    static func sendHelp(willQueue: Bool) -> String {
        willQueue ? "Queue this, to go when the turn ends" : "Send"
    }

    static let draftLostSomething = "A picture you had pasted was too large to keep, so it did not come back with the rest."
    static let dictationPrimerTitle = "Say it instead of typing it"
    static let dictationPrimer = "The phone listens while the button is on, and what you say becomes the words in the prompt. It is recognised on this phone where this phone can do it."
    /// Before voice mode first listens (#2444).
    static let voicePrimerTitle = "Talk to the agent"
    static let voicePrimer = "The phone listens while voice mode is on, and what you say goes to the chat after a short pause. It is recognised on this phone where this phone can do it."

    /// The runtime's name as a person knows it.
    static func runtimeName(_ id: String) -> String {
        LevelWords.runtimeName(id)
    }

    /// A started session's runtime, and the account it runs on when that is not the
    /// runtime's own sign-in, as the Runtimes rows name it: "Claude · Work" (#2259).
    static func runtimeName(_ agent: Agent, accounts: [AccountProfile]) -> String {
        let runtime = runtimeName(agent.runtimeID)
        return accounts.name(of: agent.accountID, on: agent.runtimeID).map { "\(runtime) · \($0)" } ?? runtime
    }
}

/// What the area under the prompt shows when there are no controls, which is never
/// nothing.
///
/// Six ways to have no controls, and each one says which it is. This used to be an `if`
/// with no `else`, so a runtime that advertises nothing, a fetch that failed and a
/// folder not yet chosen were all the same silent gap.
struct OptionsNote: View {
    let state: PromptControlsState
    var retry: (() -> Void)? = nil

    var body: some View {
        switch state {
        case .needsFolder:
            note("Choose a folder to see what this runtime offers.")
        case .needsRuntime:
            note("Choose a runtime to see what it offers.")
        case .loading(let name):
            note("Asking \(name) what it offers…")
        case .nothingOffered(let name):
            note("\(name) has nothing to adjust.")
        case .failed(let reason):
            // The one case that may carry the app's error treatment, and the only one
            // with something to press.
            HStack(spacing: 8) {
                Text(reason)
                    .appText(.fine)
                    .foregroundStyle(.secondary)
                    .lineLimit(2)
                if let retry {
                    Button("Try Again", action: retry)
                        .buttonStyle(.paper)
                        .appText(.fine)
                }
                Spacer(minLength: 0)
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        case .controls:
            EmptyView()
        }
    }

    private func note(_ text: String) -> some View {
        Text(text)
            .appText(.fine)
            .foregroundStyle(.secondary)
            .frame(maxWidth: .infinity, alignment: .leading)
    }
}
