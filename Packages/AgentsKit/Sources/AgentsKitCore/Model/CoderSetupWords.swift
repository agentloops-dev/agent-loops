import Foundation

/// The guided Coder set-up (#7801, wireframes W1–W6 of epic #7791, gate 2): the words of the
/// Mac's Connect, Choose a machine and Set up steps, and of the provider's card. The web port
/// (#7805, `Web/src/model/coderSetup.ts`) says the same.
public enum CoderSetupWords {
    /// The preset a guided connection makes (#9829).
    public static let preset = "coder-api"
    public static let steps = ["Connect", "Choose a machine", "Set up"]

    // W1: its row in Add a Provider.
    public static let rowSummary = "Connect your Coder deployment; use a workspace or make one from a template."

    // W2: Connect.
    public static let intro = "Dragon Rider puts agents on your Coder workspaces, and starts and stops them."
    public static let deployment = "Deployment"
    public static let deploymentPrompt = "https://coder.example.com"
    public static let check = "Check"
    public static let checkAgain = "Check Again"
    public static let keeps = "Keeps the connection"
    public static let keepsHelp = "The Coder key stays on this machine. It must reach the deployment."
    public static let noMachine = "Add a machine first. The Coder key stays on one of your machines. That machine calls Coder and runs coder ssh to install Dragon Rider on the workspace."
    public static let signIn = "Sign In with Coder…"
    public static let signInOff = "Sign In with Coder… is off until a machine is online."
    public static let consent = "Coder asks you to approve: run and stop your workspaces, ssh to them, read your name. No admin rights, no templates, no delete."
    public static let consentCreate = "Coder asks you to approve: run, stop and make your workspaces, ssh to them, read your name and organization. No admin rights, no template changes, no delete."
    public static let makeToo = "Also make workspaces from templates"
    public static let oauthApp = "Use the OAuth app an admin registered"
    public static let clientID = "Client ID"
    public static let clientSecret = "Client secret"
    public static let clientHelp = "With none, the machine registers its own app, when an admin has turned on dynamic client registration. The secret stays on the machine that keeps the connection."
    public static let tokenInstead = "Use a scoped token instead"
    public static let sessionInstead = "Use a session token (all of your account’s rights)"
    public static let cliInstead = "Use the Coder CLI on this machine (manual)"

    /// The line under the deployment once the carrier read it.
    public static func checked(_ found: DaemonAPI.ProviderDiscovered) -> String {
        let version = found.version.map { "✓ Coder \($0)" } ?? "✓ Coder"
        return found.method("oauth")?.available == true ? version + " · sign-in with Coder is on for Dragon Rider" : version
    }

    public static func checking(machine: String, deployment: String) -> String {
        "\(machine) is checking \(host(deployment)): version, sign-in methods, scopes…"
    }

    // W2b: waiting, and the refusals.
    public static func waiting(_ deployment: String) -> String { "Waiting for \(host(deployment))…" }
    public static let waitingHelp = "Sign in on Coder (your company’s sign-in, GitHub or a password), then choose Allow. Come back here when you are done. This ends in 10 min."
    public static let openAgain = "Open Coder Again"
    public static func asksFor(_ scopes: [String]) -> String { "Dragon Rider asks for: \(scopes.joined(separator: " · "))." }

    /// What a refusal offers next.
    public enum Fix: Equatable, Sendable { case signIn, checkAgain, token }

    /// A refusal's words and its one fix, by the control plane's data.reason (#9829).
    public static func refusal(reason: String?, words: String, deployment: String) -> (text: String, fix: Fix) {
        switch reason {
        case "denied": ("Coder did not connect: you chose Deny on \(host(deployment)).", .signIn)
        case "expired": ("That sign-in or token took too long, or ended. Sign in again.", .signIn)
        case "unreachable": (words, .checkAgain)
        case "scope_missing": (words.isEmpty ? "The token does not have the scopes Dragon Rider needs. Make one with the command below." : words, .token)
        case "disconnected": ("\(host(deployment)) did not accept the key. Connect again.", .signIn)
        default: (words, .signIn)
        }
    }

    // W2c: the admin handoff.
    public static func adminTitle(_ deployment: String) -> String {
        "Ask an admin of \(host(deployment)) to turn on sign-in for Dragon Rider."
    }

    public static let adminIntro = "Coder can let you sign in here, but this deployment does not have it on. An admin does these steps once:"

    /// The steps an admin does, as Copy Steps for the Admin copies them.
    public static func adminSteps(_ method: DaemonAPI.ProviderConnectMethod?, deployment: String) -> String {
        let callback = method?.callback ?? "https://oauth.agentloops.dev/oauth/callback"
        let scopes = (method?.scopes ?? operateScopes).joined(separator: ", ")
        return """
        1. Start Coder at \(deployment) with --oauth2-provider-enable.
        2. Register the OAuth app “Dragon Rider” with the callback \(callback), and give its client ID and secret to the person who connects; or turn on dynamic client registration.
        3. Permit the scopes \(scopes) (and coder:workspaces.create, organization:read to make workspaces).
        """
    }

    public static let copySteps = "Copy Steps for the Admin"
    public static let adminAfter = "You can connect now with a scoped token. When the admin is done, choose Reconnect on the provider."
    public static let useToken = "Use a Scoped Token"

    // W2d: a scoped token.
    public static let operateScopes = ["coder:workspaces.operate", "workspace:ssh", "user:read"]
    public static let createScopes = ["coder:workspaces.create", "organization:read", "workspace:ssh", "user:read"]
    public static let tokenLead = "Make a token with the Coder CLI, with these scopes and a life of 7 days. Coder lets an owner make tokens of at most 7 days unless an admin changes it. Coder’s token page makes tokens with all of your rights, so do not use it for this."
    public static let tokenRun = "Run this in a terminal:"
    public static let tokenField = "Token"
    public static func tokenHelp(_ machine: String) -> String {
        "Dragon Rider checks the token on \(machine) and does not show it again."
    }

    public static let connectWithToken = "Connect with Token"
    public static let copy = "Copy"

    /// The token command, from discovery when it gave one.
    public static func tokenCommand(_ method: DaemonAPI.ProviderConnectMethod?, deployment: String, create: Bool) -> String {
        if let command = method?.command, !command.isEmpty { return command }
        let scopes = (create ? createScopes : operateScopes).map { "--scope \($0)" }.joined(separator: " ")
        return "coder login \(deployment) && coder tokens create --name dragon-rider --lifetime 168h \(scopes)"
    }

    // W2e: a session token.
    public static func sessionWarning(_ deployment: String) -> String {
        "A session token can do all that your account can do on \(host(deployment)), also delete workspaces and change templates. Dragon Rider uses only start, stop, ssh and make. A session can end sooner than you think: the deployment’s rules say when; then you connect again."
    }

    public static let sessionField = "Session token"
    public static let sessionHelp = "From coder login --token, or a token made on Coder’s token page."
    public static let sessionUnderstood = "I understand that this token has all my rights"
    public static let connectWithSession = "Connect with Session Token"

    // W2f: the Coder CLI on the carrier.
    public static func cliLead(_ machine: String) -> String {
        "Dragon Rider runs coder on \(machine) and uses its sign-in. Use it when your deployment permits no tokens. You make workspaces in Coder; Dragon Rider lists, starts and stops them."
    }

    public static func cliRun(_ machine: String) -> String { "First run this in a terminal on \(machine):" }
    public static func cliCommand(_ deployment: String) -> String { "coder login \(deployment) && coder config-ssh" }
    public static let useCLI = "Use Coder CLI"

    // W3: Choose a machine.
    public static func connected(_ coder: DaemonAPI.ProviderCoder) -> String {
        var who = coder.username ?? coder.userId
        if let name = coder.name, !name.isEmpty, name != who { who += " (\(name))" }
        return "✓ Connected to \(host(coder.deployment)) as \(who)"
    }

    public static let yourWorkspaces = "Your workspaces"
    public static let fromTemplate = "Make a workspace from a template"
    public static let noWorkspaces = "You have no workspaces here yet. Choose From a Template to make one."
    /// The two ways at the top of Choose a machine (#10565): a long workspace list never hides the template.
    public static let wayWorkspace = "Your Workspaces"
    public static let wayTemplate = "From a Template"
    public static func reading(_ deployment: String) -> String { "Reading \(host(deployment))…" }
    public static let more = "Show More"

    /// A workspace's second line: its state, its template, and whether it is out of date.
    public static func workspaceLine(_ workspace: DaemonAPI.CoderWorkspace) -> String {
        var parts = [workspace.status ?? "unknown"]
        if let template = workspace.templateDisplayName ?? workspace.templateName, !template.isEmpty { parts.append(template) }
        if workspace.outdated == true { parts.append("outdated template version") }
        return parts.joined(separator: " · ")
    }

    public static func isRunning(_ workspace: DaemonAPI.CoderWorkspace) -> Bool { workspace.status == "running" }

    public static func templateName(_ template: DaemonAPI.CoderTemplate) -> String {
        template.displayName.flatMap { $0.isEmpty ? nil : $0 } ?? template.name
    }

    public static func use(_ name: String?) -> String { name.map { "Use \($0)" } ?? "Use Workspace" }
    public static let makeWorkspace = "Make Workspace"
    /// Beside a disabled Use or Make Workspace (#10561): no project is selected, and pressing it
    /// goes to Projects to pull.
    public static func chooseProject(anyPullable: Bool) -> String {
        anyPullable ? "Choose a project to pull" : "Add a project with a Git address"
    }
    public static let back = "Back"
    public static let tryAgain = "Try Again"
    public static let openCoder = "Open Coder"

    public static func empty(_ deployment: String) -> String {
        "You have no workspaces on \(host(deployment)), and your account cannot make one here. Make a workspace in Coder, or ask an admin to let you use a template."
    }

    public static func failedRead(_ deployment: String, words: String) -> String {
        "Failed: could not read your workspaces from \(host(deployment)). \(words)"
    }

    /// Why the account cannot make workspaces (CoderCreateAccess.reason), or nil when it can or
    /// the reason is the quota (the quota box says that).
    public static func noCreate(_ access: DaemonAPI.CoderCreateAccess) -> String? {
        guard !access.allowed else { return nil }
        switch access.reason {
        case "quota": return nil
        case "no_organization": return "Your Coder account is in no organization, so it cannot make workspaces."
        case "too_many_templates": return "Your organization has over 500 templates. Make the workspace in Coder, then choose it here."
        case "templates_unread": return "Coder did not say which templates you may use, so they are not shown. Try again, or make the workspace in Coder, then choose it here."
        default: return "Your connection cannot make workspaces. Its key has no coder:workspaces.create, or your organization lets you use no template."
        }
    }

    public static let reconnectMoreRights = "Reconnect with More Rights…"

    // W3: a new workspace from a template.
    public static let template = "Template"
    public static let name = "Name"
    public static let nameHelp = "Reserved for this set-up, so a retry never makes a second workspace."
    public static let required = "Required"

    /// The quota box (Decided at gate 2: Coder gives quota credits, never a price).
    public static func quota(_ access: DaemonAPI.CoderCreateAccess) -> (text: String, over: Bool) {
        let budget = access.quotaBudget ?? 0
        guard budget > 0 else {
            return ("This deployment has no quota. Your organization pays the cloud bill for the template’s machine; Coder gives no price in dollars.", false)
        }
        let used = access.quotaConsumed ?? 0
        if access.reason == "quota" || used >= budget {
            return ("Not enough quota. You use \(used) of your \(budget) credits. Stop or delete a workspace in Coder, use another template, or ask an admin for more.", true)
        }
        return ("Quota: you use \(used) of your \(budget) credits now. Coder gives no price in dollars: your organization pays the cloud bill for the template’s machine.", false)
    }

    public static let quotaOff = "Make Workspace is off until the quota is enough."

    /// Why the wizard cannot make this template's workspace (W3 external), or nil when it can.
    public static func inCoderOnly(_ inputs: DaemonAPI.CoderTemplateInputs, template: String) -> String? {
        if let auth = inputs.externalAuth?.first(where: { !$0.authenticated }) {
            let who = auth.displayName.flatMap { $0.isEmpty ? nil : $0 } ?? auth.id
            return "\(template) needs your \(who) sign-in in Coder before it can make a workspace. Dragon Rider cannot do that step for you. Make the workspace in Coder, then choose it here."
        }
        if inputs.parameters.contains(where: { $0.required && !$0.supported }) {
            return "\(template) has an input that New Machine cannot fill. Make the workspace in Coder, then choose it here."
        }
        return nil
    }

    public static func openInCoder(_ name: String) -> String { "Open \(name) in Coder" }
    public static let comesBack = "Your new workspace shows under “Your workspaces” when Coder lists it."

    // W4: Set up.
    public static let closeNote = "You can close this. The machine shows in Machines when it joins."
    public static let cancelSetup = "Cancel Set-up"
    public static let close = "Close"
    public static let rerun = "Re-run"
    public static func cancelTitle(_ name: String) -> String { "Stop setting up \(name)?" }
    public static func cancelMessage(_ name: String, deployment: String, made: Bool) -> String {
        made ? "Dragon Rider stops after this step. \(name) stays on \(host(deployment)) and uses quota while it runs. You can delete it in Coder."
            : "Dragon Rider stops after this step. \(name) stays on \(host(deployment)) as it was."
    }

    public static func stopAndKeep(_ name: String) -> String { "Stop and Keep \(name)" }
    public static let continueSetup = "Continue Set-up"
    public static func deleteInCoder(_ name: String) -> String { "Delete \(name) in Coder" }
    public static func rerunNote(_ name: String, made: Bool) -> String {
        made ? "Re-run starts a new build of \(name). It never makes a second workspace." : "Re-run sets up \(name) again."
    }

    public static func looking(_ name: String, deployment: String) -> String {
        "Coder did not answer the create. Looking for \(name) on \(host(deployment)), so that no second workspace is made…"
    }

    public static func rerunOff(_ name: String) -> String { "Re-run is off until Dragon Rider knows if \(name) was made." }
    public static let starting = "Asking Coder…"

    /// The operation is waiting for Coder's answer to its create: no Re-run until it is known.
    public static func isLooking(_ operation: DaemonAPI.CoderOperation) -> Bool {
        operation.state == "unknown" || operation.state == "dispatched" || operation.state == "reserved"
    }

    /// The operation stopped before a set-up began: refused, a name it did not make, or cancelled.
    public static func stopped(_ operation: DaemonAPI.CoderOperation) -> String? {
        switch operation.state {
        case "failed", "mismatch": operation.reason ?? "Coder refused the workspace."
        case "cancelled": "Set-up was cancelled. \(operation.name) is kept in Coder."
        case "abandoned": "Dragon Rider stopped looking for \(operation.name). Check Coder for it."
        default: nil
        }
    }

    /// The operation was cancelled or given up: nothing runs it again, so it has no Re-run.
    public static func isCancelled(_ operation: DaemonAPI.CoderOperation) -> Bool {
        operation.state == "cancelled" || operation.state == "abandoned"
    }

    /// The step that stopped a set-up Re-run can run again (#10584): none for a cancelled one,
    /// whose failed step is the cancel's.
    public static func failedStep(_ operation: DaemonAPI.CoderOperation, setup: DaemonAPI.MachineSetup?) -> DaemonAPI.MachineSetupStep? {
        guard !isCancelled(operation), let setup else { return nil }
        return MachineSetupWords.failedStep(setup)
    }

    /// What Set up says of the step that failed (#10584): its name and the control plane's words.
    public static func failedLine(_ step: DaemonAPI.MachineSetupStep) -> String {
        let name = MachineSetupWords.name(step)
        guard let error = step.error?.trimmingCharacters(in: .whitespacesAndNewlines), !error.isEmpty else { return "\(name) failed." }
        return "\(name) failed: \(error)"
    }

    /// A step as a stopped set-up shows it (#9893, #10584): no step runs there, so one that ran,
    /// or failed when the cancel stopped it, shows as waiting with its words.
    public static func shown(_ step: DaemonAPI.MachineSetupStep, stopped: Bool, cancelled: Bool) -> DaemonAPI.MachineSetupStep {
        guard stopped, step.state == .running || cancelled && step.state == .failed else { return step }
        var step = step
        if step.state == .failed, let error = step.error { step.detail = error }
        step.state = .waiting
        step.error = nil
        return step
    }

    /// New Machine… opens Set up again for this operation (#10584): its create is not known yet,
    /// or its workspace is and no machine joined from its set-up, which runs or failed, in the
    /// last six hours.
    public static func reopens(_ operation: DaemonAPI.CoderOperation, now: Date = Date()) -> Bool {
        guard operation.cancelRequested != true, now.timeIntervalSince(operation.updatedAt) < 6 * 3600 else { return false }
        if isLooking(operation) { return true }
        guard ["created", "adopted", "selected"].contains(operation.state), let setup = operation.setup else { return false }
        return !MachineSetupWords.isReady(setup)
    }

    /// The workspace was made by this set-up (not one the person had).
    public static func made(_ operation: DaemonAPI.CoderOperation) -> Bool { operation.choice == "template" }

    // W5: Done.
    public static func ready(_ name: String) -> String { "\(name) is ready." }
    public static let readyLine = "Agents can work on it now. Dragon Rider starts it again when a session needs it."
    public static let addAnother = "Add Another Workspace"
    public static let done = "Done"
    public static let showMachine = "Show Machine"

    // W6: the card.
    public static let connectedChip = "Connected"
    public static let reconnect = "Reconnect…"

    /// The card's chip for the connection's state.
    public static func chip(_ coder: DaemonAPI.ProviderCoder, machineOffline: Bool) -> String {
        if machineOffline { return "Offline" }
        switch coder.state {
        case "connected": return connectedChip
        case "expired", "disconnected": return "Disconnected"
        case "needs_permission": return "Needs you"
        case "carrier_offline": return "Offline"
        case "unreachable": return "Unreachable"
        default: return "Checking"
        }
    }

    /// "coder.acme.dev · alex · scoped token, ends in 24 days" (Decided at gate 2).
    public static func accountLine(_ coder: DaemonAPI.ProviderCoder, now: Date = Date()) -> String {
        var parts = [host(coder.deployment)]
        if let user = coder.username ?? coder.name, !user.isEmpty { parts.append(user) }
        var how = methodWords(coder.method)
        if let ends = coder.expiresAt {
            let days = Int((ends.timeIntervalSince(now) / 86_400).rounded(.down))
            how += ends <= now ? ", ended" : days < 1 ? ", ends today" : days == 1 ? ", ends tomorrow" : ", ends in \(days) days"
        }
        parts.append(how)
        return parts.joined(separator: " · ")
    }

    public static func methodWords(_ method: String) -> String {
        switch method {
        case "oauth": "sign-in with Coder"
        case "token": "scoped token"
        case "session": "session token"
        case "cli": "Coder CLI"
        default: method
        }
    }

    /// The card's note for a state that needs the person, and whether Reconnect… fixes it.
    public static func note(_ coder: DaemonAPI.ProviderCoder, machine: String?, machineOffline: Bool) -> String? {
        let place = host(coder.deployment)
        if machineOffline || coder.state == "carrier_offline" {
            return "\(machine ?? "The machine") keeps the Coder connection and is offline. Workspaces cannot start or stop until it is back."
        }
        switch coder.state {
        case "expired":
            let when = coder.expiresAt.map { " on \($0.formatted(date: .abbreviated, time: .omitted))" } ?? ""
            return "\(place) did not accept the key: it ended\(when). Reconnect as \(coder.username ?? "you") to start and stop its workspaces."
        case "disconnected":
            return "\(place) did not accept the key: it ended, or Coder revoked it. Reconnect as \(coder.username ?? "you") to start and stop its workspaces."
        case "needs_permission":
            return "Coder does not let this connection make workspaces any more (no coder:workspaces.create, or your template access was removed). Start and stop still work."
        case "unreachable":
            return "\(machine ?? "The machine") cannot reach \(place). The last list stays."
        default:
            return nil
        }
    }

    /// Remove's note for a guided Coder provider (Decided at gate 2). A scoped key cannot
    /// delete itself on Coder (#10586), so for a token it promises no revoke; a session is the
    /// person's own sign-in and is never revoked.
    public static func removeNote(_ coder: DaemonAPI.ProviderCoder, machine: String?) -> String {
        let machine = machine ?? "its machine"
        let stay = "The workspaces stay on Coder; Dragon Rider deletes no workspace."
        switch coder.method {
        case "token":
            return "Dragon Rider forgets its key on \(machine). A scoped key cannot revoke itself on Coder, so the key stays live until you revoke it: `coder tokens remove \(keyName)`. \(stay)"
        case "session", "cli":
            return "Dragon Rider forgets the session on \(machine). It is your own Coder sign-in, so Dragon Rider does not revoke it. \(stay)"
        default:
            return "Dragon Rider revokes its sign-in on \(host(coder.deployment)) and forgets it on \(machine). \(stay) If Coder does not answer, Dragon Rider says how to revoke it."
        }
    }

    /// The name that Dragon Rider's scoped-token command gives the key (#10557).
    public static let keyName = "dragon-rider"

    /// The banner's line after Remove or Reconnect when a key or grant stays live (#10586);
    /// its detail is the control plane's words.
    public static let notRevokedLine = "The Coder key is still live"

    /// The banner's button that copies the revoke command.
    public static let copyRevokeCommand = "Copy Command"

    /// The `coder tokens remove …` command in the control plane's words, between backticks;
    /// nil when there is none (an OAuth grant).
    public static func revokeCommand(in words: String) -> String? {
        let parts = words.components(separatedBy: "`")
        return stride(from: 1, to: parts.count, by: 2).map { parts[$0] }.first { $0.hasPrefix("coder tokens remove ") }
    }

    /// The provider's name: Coder and the deployment's host.
    public static func providerName(_ deployment: String) -> String { "Coder \(host(deployment))" }

    /// A workspace's page in Coder, `/@owner/name`.
    public static func workspacePage(_ deployment: String, owner: String?, name: String) -> URL? {
        guard let owner, !owner.isEmpty else { return URL(string: deployment + "/workspaces") }
        return URL(string: "\(deployment)/@\(owner)/\(name)")
    }

    /// The host of a deployment's address, for the words: `coder.acme.dev`.
    public static func host(_ deployment: String) -> String {
        let trimmed = deployment.trimmingCharacters(in: .whitespacesAndNewlines)
        let withScheme = trimmed.contains("://") ? trimmed : "https://" + trimmed
        guard let parts = URLComponents(string: withScheme), let host = parts.host, !host.isEmpty else { return trimmed }
        return parts.port.map { "\(host):\($0)" } ?? host
    }

    /// A guided Coder provider: one with a Coder connection.
    public static func isGuided(_ provider: DaemonAPI.ProviderSummary) -> Bool {
        provider.coder != nil && provider.preset == preset
    }

    /// A new set-up operation's ID (#9830): letters, digits, - and _.
    public static func newOperation() -> String { "op-" + UUID().uuidString.lowercased() }
}
