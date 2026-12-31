import Foundation
import Testing
@testable import AgentsKitCore

/// The guided Coder set-up's words and choices (#7801, epic #7791 W1–W6), and its wire types.
@Suite("Coder set-up words")
struct CoderSetupWordsTests {
    typealias Words = CoderSetupWords

    static let coder = DaemonAPI.ProviderCoder(deployment: "https://coder.acme.dev", userId: "u1", username: "alex",
                                               name: "Alex C", method: "token", state: "connected")

    @Test("the host of a deployment, with or without its scheme and with a port")
    func host() {
        #expect(Words.host("https://coder.acme.dev") == "coder.acme.dev")
        #expect(Words.host("coder.acme.dev") == "coder.acme.dev")
        #expect(Words.host("http://127.0.0.1:3000") == "127.0.0.1:3000")
    }

    @Test("Remove promises no revoke a scoped key cannot do, and the not-revoked words decode (#10586)")
    func removeAndNotRevoked() throws {
        var coder = Self.coder
        let token = Words.removeNote(coder, machine: "Mac")
        #expect(token.contains("cannot revoke itself") && token.contains("`coder tokens remove dragon-rider`"))
        #expect(!token.contains("Dragon Rider revokes"))
        coder.method = "oauth"
        #expect(Words.removeNote(coder, machine: "Mac").hasPrefix("Dragon Rider revokes its sign-in on coder.acme.dev"))
        coder.method = "session"
        #expect(Words.removeNote(coder, machine: "Mac").contains("does not revoke it"))
        let words = "Dragon Rider did not revoke its key on coder.acme.dev: a scoped key cannot delete itself on Coder. "
            + "Revoke it with `coder tokens remove dragon-rider`, or delete it at https://coder.acme.dev/settings/tokens."
        #expect(Words.revokeCommand(in: words) == "coder tokens remove dragon-rider")
        #expect(Words.revokeCommand(in: "Revoke Dragon Rider on the OAuth2 apps page.") == nil)
        let removed = try JSONDecoder().decode(DaemonAPI.ProviderRemoved.self, from: Data(#"{"notRevoked":"x"}"#.utf8))
        #expect(removed.notRevoked == "x")
        #expect(try JSONDecoder().decode(DaemonAPI.ProviderRemoved.self, from: Data("{}".utf8)).notRevoked == nil)
    }

    @Test("each refusal says what happened and offers its one fix")
    func refusals() {
        let denied = Words.refusal(reason: "denied", words: "x", deployment: "https://coder.acme.dev")
        #expect(denied.text == "Coder did not connect: you chose Deny on coder.acme.dev.")
        #expect(denied.fix == .signIn)
        #expect(Words.refusal(reason: "unreachable", words: "No answer.", deployment: "d").fix == .checkAgain)
        #expect(Words.refusal(reason: "scope_missing", words: "", deployment: "d").fix == .token)
        #expect(Words.refusal(reason: nil, words: "The machine is offline.", deployment: "d").text == "The machine is offline.")
    }

    @Test("the card's line says the deployment, the user, the method and when the key ends")
    func accountLine() {
        var coder = Self.coder
        let now = Date(timeIntervalSince1970: 1_000_000)
        coder.expiresAt = now.addingTimeInterval(24.5 * 86_400)
        #expect(Words.accountLine(coder, now: now) == "coder.acme.dev · alex · scoped token, ends in 24 days")
        coder.method = "oauth"
        coder.expiresAt = nil
        #expect(Words.accountLine(coder, now: now) == "coder.acme.dev · alex · sign-in with Coder")
        coder.expiresAt = now.addingTimeInterval(-10)
        #expect(Words.accountLine(coder, now: now).hasSuffix(", ended"))
    }

    @Test("the chip and the note follow the connection's state")
    func chipAndNote() {
        var coder = Self.coder
        #expect(Words.chip(coder, machineOffline: false) == "Connected")
        #expect(Words.note(coder, machine: "Mac", machineOffline: false) == nil)
        #expect(Words.chip(coder, machineOffline: true) == "Offline")
        #expect(Words.note(coder, machine: "Mac", machineOffline: true)?.hasPrefix("Mac keeps the Coder connection") == true)
        coder.state = "disconnected"
        #expect(Words.chip(coder, machineOffline: false) == "Disconnected")
        #expect(Words.note(coder, machine: nil, machineOffline: false)?.contains("Reconnect as alex") == true)
        coder.state = "needs_permission"
        #expect(Words.chip(coder, machineOffline: false) == "Needs you")
    }

    @Test("the quota box: none, room, and over the budget")
    func quota() {
        #expect(!Words.quota(.init(allowed: true)).over)
        #expect(Words.quota(.init(allowed: true)).text.hasPrefix("This deployment has no quota"))
        #expect(Words.quota(.init(allowed: true, quotaConsumed: 12, quotaBudget: 40)).text.hasPrefix("Quota: you use 12 of your 40"))
        #expect(Words.quota(.init(allowed: false, reason: "quota", quotaConsumed: 40, quotaBudget: 40)).over)
    }

    @Test("an account that cannot make workspaces is told why; the quota says its own")
    func noCreate() {
        #expect(Words.noCreate(.init(allowed: true)) == nil)
        #expect(Words.noCreate(.init(allowed: false, reason: "quota")) == nil)
        #expect(Words.noCreate(.init(allowed: false, reason: "no_permission"))?.contains("coder:workspaces.create") == true)
        #expect(Words.noCreate(.init(allowed: false, reason: "too_many_templates"))?.contains("500") == true)
    }

    @Test("a template with an external sign-in or an input it cannot fill is made in Coder")
    func inCoderOnly() {
        let plain = DaemonAPI.CoderTemplateInputs(templateId: "t", versionId: "v", parameters: [.init(name: "region", required: true)])
        #expect(Words.inCoderOnly(plain, template: "k8s") == nil)
        var auth = plain
        auth.externalAuth = [.init(id: "github", displayName: "GitHub", authenticated: false)]
        #expect(Words.inCoderOnly(auth, template: "aws")?.hasPrefix("aws needs your GitHub sign-in in Coder") == true)
        var odd = plain
        odd.parameters = [.init(name: "x", required: true, supported: false)]
        #expect(Words.inCoderOnly(odd, template: "aws") != nil)
    }

    @Test("an operation that waits on Coder's answer blocks Re-run; a stopped one says why")
    func operations() {
        var op = DaemonAPI.CoderOperation(id: "op-1", provider: ProviderID(rawValue: "p"), choice: "template",
                                          name: "agents-1-x2", state: "unknown")
        #expect(Words.isLooking(op))
        #expect(Words.stopped(op) == nil)
        op.state = "created"
        #expect(!Words.isLooking(op))
        op.state = "failed"
        op.reason = "Coder: quota."
        #expect(Words.stopped(op) == "Coder: quota.")
        op.state = "cancelled"
        #expect(Words.stopped(op)?.contains("kept in Coder") == true)
    }

    @Test("the token command comes from discovery, or is made with the scope set")
    func tokenCommand() {
        let given = DaemonAPI.ProviderConnectMethod(method: "token", available: true, command: "coder tokens create …")
        #expect(Words.tokenCommand(given, deployment: "d", create: false) == "coder tokens create …")
        let made = Words.tokenCommand(nil, deployment: "https://c", create: true)
        #expect(made.contains("--scope coder:workspaces.create"))
        #expect(made.contains("--scope organization:read"))
        // Coder lets an owner make a token of at most 168h by default (#10557).
        #expect(made.contains("coder tokens create --name dragon-rider --lifetime 168h "))
    }

    @Test("a guided provider is a coder-api one with a Coder connection")
    func isGuided() {
        var provider = DaemonAPI.ProviderSummary(id: ProviderID(rawValue: "p1"), name: "Coder", kind: "commands", preset: "coder-api")
        #expect(!Words.isGuided(provider))
        provider.coder = Self.coder
        #expect(Words.isGuided(provider))
    }

    @Test("the wire types read what the control plane sends")
    func decodes() throws {
        let json = Data("""
        {"workspaces":[{"id":"w1","name":"dev-box","ownerId":"u1","organizationId":"o1","status":"running","outdated":true}],
         "create":{"allowed":false,"reason":"no_permission"},"fetchedAt":"2026-12-19T10:00:00Z",
         "operations":[{"id":"op-1","provider":"p1","choice":"existing","name":"dev-box","state":"selected","setupId":"h1",
                        "startedAt":"2026-12-19T10:00:00Z","updatedAt":"2026-12-19T10:00:00Z"}]}
        """.utf8)
        let decoder = JSONDecoder()
        decoder.dateDecodingStrategy = .iso8601
        let options = try decoder.decode(DaemonAPI.CoderOptions.self, from: json)
        #expect(options.workspaces.first.map(Words.workspaceLine) == "running · outdated template version")
        #expect(options.operations?.first?.setupId == "h1")
        #expect(Words.noCreate(options.create) != nil)
    }

    @Test("a disabled Use says it waits for a project (#10561)")
    func chooseProject() {
        #expect(Words.chooseProject(anyPullable: true) == "Choose a project to pull")
        #expect(Words.chooseProject(anyPullable: false) == "Add a project with a Git address")
    }
}
