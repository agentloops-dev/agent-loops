import Foundation
import Testing
@testable import AgentsKitCore

/// The guided AWS EC2 set-up's words and choices (#7802, epic #7792 W1–W6), and its wire types.
@Suite("AWS set-up words")
struct AWSSetupWordsTests {
    typealias Words = AWSSetupWords

    static let aws = DaemonAPI.ProviderAWS(account: "123456789012", roleArn: "arn:aws:iam::123456789012:role/AgentLoopsEC2-agents",
                                           sourceMode: "instance_profile", region: "us-east-1", state: "connected",
                                           capabilities: ["list", "start", "stop"])

    static func attempt(mode: String = "instance_profile", reason: String? = nil,
                        checks: [DaemonAPI.ProviderAWSCheck]? = nil) -> DaemonAPI.ProviderAWSAttempt {
        DaemonAPI.ProviderAWSAttempt(
            attempt: "a1", expiresAt: Date(timeIntervalSince1970: 1_800), machine: MachineRef(rawValue: "m1"), machineName: "build-box",
            account: "123456789012", region: "us-east-1", sourceMode: mode, externalId: "ext-1",
            instructions: .init(roleName: "AgentLoopsEC2-agents", trustPolicy: mode == "iam_user" ? nil : "{trust}",
                                permissionsPolicy: "{permissions}", sourcePolicy: "{source}",
                                consoleUrl: "https://console.aws.amazon.com/iam/home#/roles"),
            checks: checks, reason: reason)
    }

    @Test("an account ID is 12 digits; spaces and dashes are left out")
    func accountID() {
        #expect(Words.accountID("1234-5678-9012") == "123456789012")
        #expect(Words.accountID(" 123456789012 ") == "123456789012")
        #expect(Words.accountID("12345678901") == nil)
        #expect(Words.accountID("12345678901x") == nil)
        #expect(Words.accountID("١٢٣٤٥٦٧٨٩٠١٢") == nil)
    }

    @Test("each failed check says what happened and offers its one fix")
    func refusals() {
        let trust = Words.refusal(reason: "trust_denied", problem: nil, attempt: Self.attempt())
        #expect(trust.text.hasPrefix("AWS did not let build-box take AgentLoopsEC2-agents."))
        #expect(trust.fix == .checkAgain)
        #expect(Words.refusal(reason: "account_mismatch", problem: nil, attempt: Self.attempt()).fix == .startAgain)
        #expect(Words.refusal(reason: "expired", problem: nil, attempt: nil).fix == .startAgain)
        #expect(Words.refusal(reason: "duplicate", problem: "AWS 1 already connects it.", attempt: nil).text == "AWS 1 already connects it.")
        let failed = DaemonAPI.ProviderAWSCheck(name: "describe", state: "failed", action: "ec2:DescribeInstances")
        let missing = Words.refusal(reason: "needs_permission", problem: nil, attempt: Self.attempt(checks: [failed]))
        #expect(missing.text == "The role cannot do ec2:DescribeInstances. Add it to the permissions policy, then Check Again.")
    }

    @Test("an IAM user carrier gives its key first; the steps say so")
    func iamUser() {
        let attempt = Self.attempt(mode: "iam_user")
        #expect(attempt.needsSourceKey)
        #expect(Words.adminSteps(attempt).contains("Make an IAM user"))
        #expect(Words.adminSteps(attempt).contains("the trust policy shows once"))
        var given = attempt
        given.sourceKeyGiven = true
        #expect(!given.needsSourceKey)
        #expect(!Self.attempt().needsSourceKey)
        #expect(Words.adminSteps(Self.attempt()).contains("{trust}"))
    }

    @Test("the steps say how long they stay")
    func expires() {
        let attempt = Self.attempt()
        #expect(Words.expiresLine(attempt, now: Date(timeIntervalSince1970: 0)).contains("30 min"))
        #expect(Words.expiresLine(attempt, now: Date(timeIntervalSince1970: 2_000)) == "These steps ended. Start again.")
    }

    @Test("a check step reads as its state, its detail and the action it needs")
    func checkLine() {
        #expect(Words.checkLine(.init(name: "assume_role", state: "passed")) == "Passed")
        #expect(Words.checkLine(.init(name: "stop_dry_run", state: "failed", action: "ec2:StopInstances", detail: "Denied"))
            == "Failed · Denied · needs ec2:StopInstances")
        #expect(Words.checkName("start_dry_run") == "Start, as a dry run")
    }

    @Test("a row says why it cannot be set up, and its primary follows its state")
    func rows() {
        let stopped = DaemonAPI.ProviderAWSInstance(instanceId: "i-1", name: "dev", state: "stopped", instanceType: "t3.large",
                                                    privateIp: "10.0.0.4", eligibility: "eligible")
        #expect(Words.unusable(stopped) == nil)
        #expect(Words.instanceLine(stopped) == "i-1 · t3.large · stopped · 10.0.0.4")
        #expect(Words.primary(stopped) == "Start and Set Up")
        var running = stopped
        running.state = "running"
        #expect(Words.primary(running) == "Set Up")
        var enrolled = running
        enrolled.eligibility = "enrolled"
        #expect(Words.primary(enrolled) == "Link")
        var store = running
        store.eligibility = "instance_store"
        #expect(Words.unusable(store)?.hasPrefix("instance store") == true)
        var linked = running
        linked.eligibility = "linked"
        linked.machineName = "dev-box"
        #expect(Words.unusable(linked) == "Added as dev-box")
        #expect(Words.title(.init(instanceId: "i-2", state: "pending", eligibility: "transitional")) == "i-2")
    }

    @Test("the cost before Start: about how much for a known type, and who pays always")
    func cost() {
        var instance = DaemonAPI.ProviderAWSInstance(instanceId: "i-1", name: "dev", state: "stopped", instanceType: "t3.micro",
                                                     eligibility: "eligible")
        let known = Words.cost(instance, account: "123456789012")
        #expect(known.hasPrefix("t3.micro costs about $0.0104 an hour"))
        #expect(known.hasSuffix("AWS bills account 123456789012 while dev runs, and for its disks while it is stopped."))
        instance.instanceType = "x9.huge"
        #expect(Words.cost(instance, account: "1").hasPrefix("AWS bills account 1"))
    }

    @Test("a page AWS did not give says why; only disconnected asks to Reconnect")
    func pageProblems() {
        let fine = DaemonAPI.ProviderAWSInstances(provider: ProviderID(rawValue: "p"))
        #expect(Words.pageProblem(fine, machine: "Mac") == nil)
        let throttled = DaemonAPI.ProviderAWSInstances(provider: ProviderID(rawValue: "p"), reason: "throttled", retryAfterSeconds: 12)
        #expect(Words.pageProblem(throttled, machine: "Mac")?.contains("12 s") == true)
        #expect(Words.needsReconnect("disconnected"))
        #expect(!Words.needsReconnect("unreachable"))
    }

    @Test("the card's chip, line and note follow the connection")
    func card() {
        var aws = Self.aws
        #expect(Words.chip(aws, machineOffline: false) == "Connected")
        #expect(Words.chip(aws, machineOffline: true) == "Offline")
        #expect(Words.accountLine(aws) == "Account 123456789012 · us-east-1 · tag agents · role AgentLoopsEC2-agents")
        #expect(Words.note(aws, machine: "Mac", machineOffline: false) == nil)
        aws.state = "needs_permission"
        aws.capabilities = ["list", "start"]
        #expect(Words.chip(aws, machineOffline: false) == "Needs you")
        #expect(Words.note(aws, machine: "Mac", machineOffline: false)?.hasPrefix("The role cannot do ec2:StopInstances.") == true)
        aws.state = "disconnected"
        #expect(Words.note(aws, machine: "Mac", machineOffline: false)?.contains("Reconnect") == true)
        aws.tagValue = "ci"
        #expect(Words.checked(aws).contains("tag agents=ci"))
    }

    @Test("guided is a summary with aws and the preset; manual has the preset alone")
    func guided() {
        var summary = DaemonAPI.ProviderSummary(id: ProviderID(rawValue: "p"), name: "AWS", kind: "commands", preset: "aws-ec2-api")
        #expect(Words.isManual(summary))
        #expect(!Words.isGuided(summary))
        summary.aws = Self.aws
        #expect(Words.isGuided(summary))
        #expect(!Words.isManual(summary))
    }

    @Test("the wire types read what the control plane writes")
    func decodes() throws {
        let decoder = JSONDecoder()
        decoder.dateDecodingStrategy = .iso8601
        let page = """
            {"provider":"p1","generation":2,"fetchedAt":"2026-12-25T10:00:00Z","nextCursor":"c2",
             "instances":[{"instanceId":"i-0abc","name":"dev","state":"running","instanceType":"t3.large",
               "rootDeviceType":"ebs","eligibility":"enrolled","machine":"m2","machineName":"dev"}]}
            """
        let decoded = try decoder.decode(DaemonAPI.ProviderAWSInstances.self, from: Data(page.utf8))
        #expect(decoded.instances.first?.machine == MachineRef(rawValue: "m2"))
        #expect(decoded.generation == 2)
        let setup = """
            {"steps":[],"startedAt":"2026-12-25T10:00:00Z",
             "aws":{"operationId":"h1","provider":"p1","partition":"aws","account":"123456789012","region":"us-east-1",
                    "instanceId":"i-0abc","generation":2,"needsTrust":"SHA256:x","start":{"state":"done"}}}
            """
        let made = try decoder.decode(DaemonAPI.MachineSetup.self, from: Data(setup.utf8))
        #expect(made.aws?.needsTrust == "SHA256:x")
        #expect(made.aws?.start?.state == .done)
        let install = try JSONValue.encoding(DaemonAPI.MachineAWSInstall(
            aws: .init(provider: ProviderID(rawValue: "p1"), instanceId: "i-0abc", generation: 2, start: true)))
        #expect(install["destination"]?.stringValue == "i-0abc")
        #expect(install["aws"]?["start"] == .bool(true))
    }
}
