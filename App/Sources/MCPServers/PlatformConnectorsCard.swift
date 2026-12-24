import AgentsKitCore
import AppKit
import AuthenticationServices
import SwiftUI

/// Which of the three platform connectors a project's admin can set up here (#10483), as the web's
/// Connectors page decides (`ConnectorSetup.tsx`): an admin, a folder in a project, a host and a
/// control plane that both know the connector, and for GitHub a repository on GitHub.
struct PlatformConnectorsShown: Equatable {
    var github = false
    var slack = false
    var whatsApp = false

    var any: Bool { github || slack || whatsApp }

    init(isAdmin: Bool, project: String?, repository: String?, forge: DaemonAPI.ConnectionProvider?,
         hostHas: (String) -> Bool, planeHas: (String) -> Bool) {
        guard isAdmin, project != nil else { return }
        func both(_ capability: String) -> Bool { hostHas(capability) && planeHas(capability) }
        github = repository != nil && (forge == nil || forge == .github) && both(Capability.connectorsGithubPlatform1)
        slack = both(Capability.connectorsSlackPlatform1)
        whatsApp = both(Capability.connectorsWhatsappPlatform1)
    }
}

/// The three platform connectors of a project (#10483), under its cards on Connectors: the Project
/// GitHub App, the Project Slack app and the Project WhatsApp inbox. Each card calls its host, as the web
/// does.
struct PlatformConnectorsCard: View {
    var host: MachineRef
    var project: String
    var repository: String?
    var shown: PlatformConnectorsShown
    var changed: () -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            Text("Platform connectors").appText(.fine).fontWeight(.semibold).foregroundStyle(.secondary)
                .textCase(.uppercase)
                .accessibilityAddTraits(.isHeader)
            if shown.github, let repository {
                ProjectGitHubAppCard(host: host, project: project, repository: repository, changed: changed)
                    .id("github:\(host.rawValue):\(project)")
            }
            if shown.slack {
                ProjectSlackAppCard(host: host, project: project, changed: changed)
                    .id("slack:\(host.rawValue):\(project)")
            }
            if shown.whatsApp {
                ProjectWhatsAppInboxCard(host: host, project: project, changed: changed)
                    .id("whatsapp:\(host.rawValue):\(project)")
            }
        }
    }
}

private struct PlatformCard<Content: View>: View {
    let title: String
    @ViewBuilder var content: Content

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            Text(title).appText(.supporting).fontWeight(.semibold)
            content
        }
        .padding(14)
        .frame(maxWidth: .infinity, alignment: .leading)
        .paperRaised(in: RoundedRectangle(cornerRadius: Paper.Radius.card))
    }
}

private struct PlatformField: View {
    let label: String
    @Binding var text: String
    var disabled = false

    var body: some View {
        VStack(alignment: .leading, spacing: 2) {
            Text(label).appText(.fine).foregroundStyle(.secondary)
            TextField(label, text: $text).textFieldStyle(.roundedBorder).labelsHidden().disabled(disabled)
        }
    }
}

private struct EventTopic: View {
    let topic: String
    var body: some View {
        HStack(spacing: 4) {
            Text("Event topic").appText(.fine).foregroundStyle(.secondary)
            Text(topic).appText(.code).textSelection(.enabled)
        }
    }
}

private struct ProjectSlackAppCard: View {
    @Environment(AppModel.self) private var model
    let host: MachineRef
    let project: String
    let changed: () -> Void

    @State private var setup: DaemonAPI.PlatformWebhookSetup?
    @State private var channel = ""
    @State private var botTokenSecret = "SLACK_BOT_TOKEN"
    @State private var signingSecret = "SLACK_SIGNING_SECRET"
    @State private var topic: String?
    @State private var problem: String?
    @State private var busy = false

    var body: some View {
        PlatformCard(title: "Project Slack app") {
            if let setup {
                if let topic {
                    HStack(spacing: 4) {
                        Text("Set the Slack Events API request URL to").appText(.fine)
                        Text(setup.webhookUrl).appText(.code).textSelection(.enabled)
                    }
                    EventTopic(topic: topic)
                } else {
                    PlatformField(label: "Slack channel or app inbox ID", text: $channel, disabled: busy)
                    PlatformField(label: "Bot token secret name", text: $botTokenSecret, disabled: busy)
                    PlatformField(label: "Signing secret name", text: $signingSecret, disabled: busy)
                    Button("Verify Slack Channel") { Task { await verify(setup) } }
                        .buttonStyle(.paper).disabled(busy || [channel, botTokenSecret, signingSecret].contains { $0.trimmed.isEmpty })
                }
            } else {
                Button("Prepare Slack Webhook") { Task { await prepare() } }.buttonStyle(.paper).disabled(busy)
            }
            if let problem { SheetNote(text: problem, reservesSpace: false) }
        }
    }

    private func prepare() async {
        busy = true; problem = nil
        defer { busy = false }
        switch await model.slackPlatformPrepare(on: host) {
        case .success(let made): setup = made
        case .failure(let failure): problem = failure.words
        }
    }

    private func verify(_ draft: DaemonAPI.PlatformWebhookSetup) async {
        busy = true; problem = nil
        defer { busy = false }
        let request = DaemonAPI.SlackPlatformVerify(projectId: project, hook: draft.hook, channel: channel.trimmed,
                                                    botTokenSecret: botTokenSecret.trimmed, signingSecret: signingSecret.trimmed)
        switch await model.slackPlatformVerify(request, on: host) {
        case .success(let route): topic = route.topicId; changed()
        case .failure(let failure): problem = failure.words
        }
    }
}

private struct ProjectWhatsAppInboxCard: View {
    @Environment(AppModel.self) private var model
    let host: MachineRef
    let project: String
    let changed: () -> Void

    @State private var setup: DaemonAPI.PlatformWebhookSetup?
    @State private var businessAccount = ""
    @State private var phoneNumber = ""
    @State private var accessTokenSecret = "WHATSAPP_TOKEN"
    @State private var appSecretName = "WHATSAPP_APP_SECRET"
    @State private var verifyTokenSecret = "WHATSAPP_VERIFY_TOKEN"
    @State private var topic: String?
    @State private var problem: String?
    @State private var busy = false

    private var complete: Bool {
        ![businessAccount, phoneNumber, accessTokenSecret, appSecretName, verifyTokenSecret].contains { $0.trimmed.isEmpty }
    }

    var body: some View {
        PlatformCard(title: "Project WhatsApp inbox") {
            if let setup {
                if let topic {
                    HStack(spacing: 4) {
                        Text("Use").appText(.fine)
                        Text(setup.webhookUrl).appText(.code).textSelection(.enabled)
                        Text("as the Meta callback URL.").appText(.fine)
                    }
                    EventTopic(topic: topic)
                } else {
                    PlatformField(label: "Business account ID", text: $businessAccount, disabled: busy)
                    PlatformField(label: "Phone-number ID", text: $phoneNumber, disabled: busy)
                    PlatformField(label: "Access token secret name", text: $accessTokenSecret, disabled: busy)
                    PlatformField(label: "App secret name", text: $appSecretName, disabled: busy)
                    PlatformField(label: "Verification token secret name", text: $verifyTokenSecret, disabled: busy)
                    Button("Verify WhatsApp Inbox") { Task { await verify(setup) } }
                        .buttonStyle(.paper).disabled(busy || !complete)
                }
            } else {
                Button("Prepare WhatsApp Webhook") { Task { await prepare() } }.buttonStyle(.paper).disabled(busy)
            }
            if let problem { SheetNote(text: problem, reservesSpace: false) }
        }
    }

    private func prepare() async {
        busy = true; problem = nil
        defer { busy = false }
        switch await model.whatsAppPlatformPrepare(on: host) {
        case .success(let made): setup = made
        case .failure(let failure): problem = failure.words
        }
    }

    private func verify(_ draft: DaemonAPI.PlatformWebhookSetup) async {
        busy = true; problem = nil
        defer { busy = false }
        let request = DaemonAPI.WhatsAppPlatformVerify(
            projectId: project, hook: draft.hook, businessAccount: businessAccount.trimmed, phoneNumber: phoneNumber.trimmed,
            accessTokenSecret: accessTokenSecret.trimmed, appSecretName: appSecretName.trimmed,
            verifyTokenSecret: verifyTokenSecret.trimmed)
        switch await model.whatsAppPlatformVerify(request, on: host) {
        case .success(let route): topic = route.topicId; changed()
        case .failure(let failure): problem = failure.words
        }
    }
}

/// The project's GitHub App: Create GitHub App… posts its manifest through an authentication session
/// and takes the `agents://` hand-back, as the agents' bot does (#3858); Install on GitHub opens the
/// install page; Verify Repository checks the install and takes the event topic.
private struct ProjectGitHubAppCard: View {
    @Environment(AppModel.self) private var model
    @Environment(\.webAuthenticationSession) private var session
    let host: MachineRef
    let project: String
    let repository: String
    let changed: () -> Void

    @State private var organisation: String
    @State private var installURL: String?
    @State private var topic: String?
    @State private var problem: String?
    @State private var busy = false

    init(host: MachineRef, project: String, repository: String, changed: @escaping () -> Void) {
        self.host = host; self.project = project; self.repository = repository; self.changed = changed
        _organisation = State(initialValue: repository.split(separator: "/").first.map(String.init) ?? "")
    }

    var body: some View {
        PlatformCard(title: "Project GitHub App") {
            Text(repository).appText(.fine).foregroundStyle(.secondary)
            if let topic {
                EventTopic(topic: topic)
            } else {
                if installURL == nil {
                    PlatformField(label: "GitHub organisation", text: $organisation, disabled: busy)
                }
                HStack(spacing: 8) {
                    if let installURL {
                        Button("Install on GitHub") {
                            if let url = URL(string: installURL) { NSWorkspace.shared.open(url) }
                        }.buttonStyle(.paper)
                    } else {
                        Button("Create GitHub App\u{2026}") { Task { await create() } }
                            .buttonStyle(.paper).disabled(busy || organisation.trimmed.isEmpty)
                    }
                    Button("Verify Repository") { Task { await verify() } }.buttonStyle(.paper).disabled(busy)
                }
            }
            if busy {
                HStack(spacing: 6) {
                    ProgressView().controlSize(.small)
                    Text("Waiting for GitHub\u{2026}").appText(.fine).foregroundStyle(.secondary)
                }
            }
            if let problem { SheetNote(text: problem, reservesSpace: false) }
        }
        .task(id: "\(host.rawValue):\(project):\(repository)") { await readStatus() }
    }

    private func readStatus() async {
        let request = DaemonAPI.GitHubPlatformInstall(projectId: project, repository: repository)
        switch await model.githubPlatformStatus(request, on: host) {
        case .success(let status): installURL = status.installUrl; topic = status.topicId
        case .failure(let failure): problem = failure.words
        }
    }

    private func create() async {
        busy = true; problem = nil
        defer { busy = false }
        // An empty origin: the host hands back to the app's `agents://` address, as for the bot.
        let started: DaemonAPI.ConnectionBotStart
        switch await model.githubPlatformStart(.init(organisation: organisation.trimmed, origin: ""), on: host) {
        case .success(let s): started = s
        case .failure(let failure): problem = failure.words; return
        }
        guard let address = started.formURL else { problem = "The machine gave no manifest to post."; return }
        let callback: URL
        do {
            callback = try await session.authenticate(
                using: address, callback: .customScheme(DaemonAPI.ConnectionSignInCompleteRequest.callbackScheme),
                preferredBrowserSession: nil, additionalHeaderFields: [:])
        } catch let error as ASWebAuthenticationSessionError where error.code == .canceledLogin {
            return
        } catch {
            problem = error.localizedDescription
            return
        }
        guard let request = DaemonAPI.ConnectionBotCompleteRequest(callback: callback) else {
            problem = "GitHub came back with no answer. Try again."
            return
        }
        switch await model.githubPlatformComplete(request, on: host) {
        case .success(let app): installURL = app.installUrl
        case .failure(let failure): problem = failure.words
        }
    }

    private func verify() async {
        busy = true; problem = nil
        defer { busy = false }
        let request = DaemonAPI.GitHubPlatformInstall(projectId: project, repository: repository)
        switch await model.githubPlatformInstall(request, on: host) {
        case .success(let route): topic = route.topicId; changed()
        case .failure(let failure): problem = failure.words; topic = nil
        }
    }
}

private extension String {
    var trimmed: String { trimmingCharacters(in: .whitespacesAndNewlines) }
}
