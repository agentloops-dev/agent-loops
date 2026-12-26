import Foundation
import Testing
@testable import AgentsKitCore

/// The guided GitHub Codespaces set-up's words and choices (#7789; the #7788 wireframes), and its
/// wire types as the control plane sends them (#9739 device flow, #9740 options).
@Suite("Codespaces set-up words")
struct CodespacesSetupWordsTests {
    typealias Words = CodespacesSetupWords

    /// providers/options for a codespaces-api provider, as #9740's workspace_options gives it.
    static let options: [String: JSONValue] = {
        let json = #"""
            {"type":"object","properties":{
              "repository":{"type":"string","title":"Repository","enum":["agentloops-dev-agent/weather","alexec/dotfiles"],
                            "default":"agentloops-dev-agent/weather","x-billableOwner":"alexec","x-location":"UsWest"},
              "machine":{"type":"string","title":"Machine type","enum":["basicLinux32gb","standardLinux32gb"],"default":"basicLinux32gb",
                         "x-titles":{"basicLinux32gb":"2 cores · 8 GB RAM · 32 GB disk","standardLinux32gb":"4 cores · 16 GB RAM · 32 GB disk"},
                         "x-sizes":{"basicLinux32gb":{"cpus":2,"memoryBytes":8589934592,"storageBytes":34359738368},
                                    "standardLinux32gb":{"cpus":4,"memoryBytes":17179869184,"storageBytes":34359738368}}},
              "idleTimeout":{"type":"integer","enum":[240,120,60,30],"default":240}}}
            """#
        return (try? JSONValue.parse(Data(json.utf8)))?.objectValue?["properties"]?.objectValue ?? [:]
    }()

    static func field(_ key: String) -> [String: JSONValue]? { options[key]?.objectValue }

    @Test("the device flow's start decodes, with the code, its end and the interval")
    func started() throws {
        let json = #"""
            {"url":"https://github.com/login/device","state":"s1","machine":"m1","machineName":"Alex’s Mac",
             "userCode":"WDJB-MJHT","expiresAt":820000900,"interval":5}
            """#
        let started = try JSONDecoder().decode(DaemonAPI.ProviderOAuthStarted.self, from: Data(json.utf8))
        #expect(Words.code(started) == "WDJB-MJHT")
        #expect(Words.pause(started) == 5)
        #expect(!Words.ended(started, now: Date(timeIntervalSinceReferenceDate: 820_000_000)))
        #expect(Words.ended(started, now: Date(timeIntervalSinceReferenceDate: 820_000_901)))
        #expect(Words.waitingHelp(expiresAt: started.expiresAt, now: Date(timeIntervalSinceReferenceDate: 820_000_060))
            .hasSuffix("The code ends in 14 min."))
        var slow = started
        slow.interval = 120
        #expect(Words.pause(slow) == 30)
        slow.interval = nil
        #expect(Words.pause(slow) == 5)
        let ask = try JSONValue.encoding(DaemonAPI.ProviderOAuthStart(preset: Words.preset, flow: Words.flow))
        #expect(ask.objectValue?["flow"]?.stringValue == "device")
        #expect(ask.objectValue?["preset"]?.stringValue == "codespaces-api")
    }

    @Test("a refused Connect: pending is no failure; denied and expired say what to do")
    func refusals() {
        #expect(Words.refusal(reason: "pending", words: "x") == nil)
        #expect(Words.refusal(reason: "denied", words: "x") == "GitHub did not connect: you chose Cancel on GitHub.")
        #expect(Words.refusal(reason: "expired", words: "x")?.contains("new code") == true)
        #expect(Words.refusal(reason: nil, words: "Alex’s Mac is offline.") == "Alex’s Mac is offline.")
    }

    @Test("the card: guided only with a credential; not_installed and scope_missing need the person")
    func card() throws {
        let json = #"""
            {"id":"p1","name":"GitHub Codespaces","kind":"commands","secrets":{},"capabilities":["list","create"],"contract":1,
             "preset":"codespaces-api","workspaces":[],"current":true,
             "credential":{"method":"oauth","account":"alexec","state":"not_installed"}}
            """#
        let summary = try JSONDecoder().decode(DaemonAPI.ProviderSummary.self, from: Data(json.utf8))
        #expect(Words.isGuided(summary))
        var credential = try #require(summary.credential)
        #expect(Words.chip(credential, machineOffline: false) == "Needs you")
        #expect(Words.chip(credential, machineOffline: true) == "Offline")
        #expect(Words.accountLine(credential) == "alexec · Agent Loops Dev")
        #expect(Words.signedIn(credential) == "✓ Signed in to GitHub as alexec")
        #expect(Words.note(credential, machine: nil, machineOffline: false)?.contains("not installed") == true)
        credential.state = "scope_missing"
        credential.permissionsMissing = ["codespaces_lifecycle_admin=write"]
        #expect(Words.note(credential, machine: nil, machineOffline: false)
            == "Agent Loops Dev does not have Codespaces lifecycle admin (read and write) yet. The owner of the installation approves them once on GitHub.")
        credential.state = "connected"
        #expect(Words.note(credential, machine: nil, machineOffline: false) == nil)
        #expect(Words.chip(credential, machineOffline: false) == "Connected")
        var plain = summary
        plain.credential = nil
        #expect(!Words.isGuided(plain))
        plain.preset = "gcp-compute-api"
        plain.credential = credential
        #expect(!Words.isGuided(plain))
    }

    @Test("Choose: the first repository has its machines and payer; another has GitHub's default")
    func choose() {
        let first = "agentloops-dev-agent/weather"
        let second = "alexec/dotfiles"
        let repositories = Words.repositories(Self.field("repository"))
        #expect(repositories == [first, second])
        #expect(Words.machines(for: first, repositories: repositories, in: Self.field("machine"))
            == ["basicLinux32gb", "standardLinux32gb"])
        #expect(Words.machines(for: second, repositories: repositories, in: Self.field("machine")).isEmpty)
        #expect(Words.payer(for: first, repositories: repositories, in: Self.field("repository")) == "alexec")
        #expect(Words.payer(for: second, repositories: repositories, in: Self.field("repository")) == nil)
        #expect(Words.refused(for: first, repositories: repositories, in: Self.field("repository")) == nil)
        #expect(Words.idleChoices(Self.field("idleTimeout")) == [240, 120, 60, 30])
        #expect(Words.idleTitle(240) == "4 h")
        #expect(Words.idleTitle(30) == "30 min")
    }

    @Test("the price: GitHub's list prices by cores, and the disk by GB a month")
    func price() {
        let machine = Self.field("machine")
        #expect(Words.machineTitle("basicLinux32gb", in: machine) == "2 cores · 8 GB RAM · 32 GB disk · $0.18/hour")
        #expect(Words.machineTitle("standardLinux32gb", in: machine) == "4 cores · 16 GB RAM · 32 GB disk · $0.36/hour")
        #expect(Words.machineTitle("other", in: machine) == "other")
        #expect(Words.costLine(name: "agents-1", machine: "basicLinux32gb", payer: "alexec", idleMinutes: 30, in: machine)
            == "Paid by alexec. GitHub charges alexec about $0.18 an hour while agents-1 runs, and about $2.24 a month for its 32 GB disk until you delete it. It stops after 30 min with no agent work.")
        #expect(Words.costLine(name: "agents-1", machine: "basicLinux32gb", payer: nil, idleMinutes: nil, in: machine)
            .contains("free core hours"))
        #expect(Words.hourly(cpus: 3) == nil)
    }

    @Test("names: the next free agents-N, and GitHub's 48-character display name")
    func names() {
        #expect(Words.nextName(["agents-1", "agents-3"]) == "agents-2")
        #expect(Words.nextName([]) == "agents-1")
        #expect(Words.displayName("  agents-1 ") == "agents-1")
        #expect(Words.displayName("") == nil)
        #expect(Words.displayName(String(repeating: "a", count: 49)) == nil)
    }

    @Test("a make sends the repository, the machine when chosen, and the idle timeout")
    func values() {
        let chosen = Words.values(repository: "o/r", machine: "basicLinux32gb", idleMinutes: 240)
        #expect(chosen["repository"]?.stringValue == "o/r")
        #expect(chosen["machine"]?.stringValue == "basicLinux32gb")
        #expect(chosen["idleTimeout"]?.intValue == 240)
        let byDefault = Words.values(repository: "o/r", machine: "", idleMinutes: nil)
        #expect(byDefault["machine"] == nil)
        #expect(byDefault["idleTimeout"] == nil)
        #expect(Words.isNotInstalled("Agent Loops Dev is not installed on your account. Install it: https://…"))
    }
}
