import Foundation
import Testing
@testable import AgentsKitCore

/// The guided Google Compute Engine set-up's words and choices (#7800, specs/7796-gce-guided-setup
/// W-G1–W-G4), and its wire types as the control plane sends them (#9932, #10602).
@Suite("Google set-up words")
struct GoogleSetupWordsTests {
    typealias Words = GoogleSetupWords

    static func discovered(attached: Bool?) -> DaemonAPI.ProviderDiscovered {
        var methods = [DaemonAPI.ProviderConnectMethod(method: "oauth", available: true),
                       DaemonAPI.ProviderConnectMethod(method: "serviceAccountKey", available: true)]
        if let attached {
            methods.insert(DaemonAPI.ProviderConnectMethod(method: "attached", available: attached, reason: attached ? nil : "No compute scope.",
                                                           account: "vm@p.iam.gserviceaccount.com", project: "agents-control"), at: 0)
        }
        return DaemonAPI.ProviderDiscovered(deployment: "https://compute.googleapis.com", methods: methods)
    }

    @Test("the attached identity comes first, and is chosen only when it works")
    func ways() {
        #expect(Words.ways(Self.discovered(attached: true)) == [.attached, .oauth, .federation, .serviceAccountKey])
        #expect(Words.ways(Self.discovered(attached: nil)) == [.oauth, .federation, .serviceAccountKey])
        #expect(Words.ways(nil) == [.oauth, .federation, .serviceAccountKey])
        #expect(Words.firstWay(Self.discovered(attached: true)) == .attached)
        #expect(Words.firstWay(Self.discovered(attached: false)) == .oauth)
        #expect(Words.firstWay(nil) == .oauth)
    }

    @Test("project IDs, zones and VM names are Google's shapes")
    func names() {
        #expect(Words.projectID(" my-agents-1 ") == "my-agents-1")
        #expect(Words.projectID("short") == nil)
        #expect(Words.projectID("1-starts-with-digit") == nil)
        #expect(Words.projectID("Upper-case-id") == nil)
        #expect(Words.projectID("ends-with-dash-") == nil)
        #expect(Words.zoneName("us-west1-b") == "us-west1-b")
        #expect(Words.zoneName("US west") == nil)
        #expect(Words.vmName("agents-2") == "agents-2")
        #expect(Words.vmName("2agents") == nil)
        #expect(Words.vmName("") == nil)
        #expect(Words.nextName(["agents-1", "agents-3"]) == "agents-2")
        #expect(Words.nextName([]) == "agents-1")
    }

    @Test("a key file gives its account and project; a configuration file its pool")
    func files() {
        let key = Data(#"{"type":"service_account","client_email":"a@p.iam.gserviceaccount.com","private_key":"-----","project_id":"p-123456"}"#.utf8)
        #expect(Words.keyFile(key)?.account == "a@p.iam.gserviceaccount.com")
        #expect(Words.keyFile(key)?.project == "p-123456")
        #expect(Words.keyFile(Data(#"{"type":"external_account"}"#.utf8)) == nil)
        let config = Data(#"{"type":"external_account","audience":"//iam.googleapis.com/projects/1/locations/global/workloadIdentityPools/pool/providers/gh"}"#.utf8)
        #expect(Words.configFile(config) == "pool/providers/gh")
        #expect(Words.configFile(key) == nil)
    }

    @Test("the new provider's commands name the project, the zone and the way, and no label")
    func commands() {
        let commands = Words.commands(project: "my-agents-1", zone: "us-west1-b", way: .serviceAccountKey).objectValue
        #expect(commands?["preset"]?.stringValue == "gcp-compute-api")
        #expect(commands?["project"]?.stringValue == "my-agents-1")
        #expect(commands?["zone"]?.stringValue == "us-west1-b")
        #expect(commands?["credential"]?.stringValue == "serviceAccountKey")
        #expect(commands?["label"] == nil)
    }

    @Test("each check state says what to do, and Copy Message for Admin names the project and the role")
    func checks() {
        let ok = DaemonAPI.ProviderGoogleCheck(project: "p-123456", state: "connected", computeOn: true, canList: true)
        #expect(Words.usable(ok))
        #expect(Words.checkLine(ok) == "✓ Compute Engine is on · ✓ you can list VMs")
        let off = DaemonAPI.ProviderGoogleCheck(project: "p-123456", state: "api_disabled", computeOn: false)
        #expect(!Words.usable(off))
        #expect(Words.problem(off) == "Compute Engine is not turned on in “p-123456”.")
        #expect(Words.pageButton(off) == "Turn It On in Google Cloud")
        #expect(Words.adminMessage(off, account: nil).contains("compute.googleapis.com?project=p-123456"))
        let denied = DaemonAPI.ProviderGoogleCheck(project: "p-123456", state: "permission_denied",
                                                   permission: "compute.instances.list")
        #expect(Words.problem(denied).contains("compute.instances.list"))
        let message = Words.adminMessage(denied, account: "alex@example.com")
        #expect(message.contains("alex@example.com") && message.contains("Compute Instance Admin (v1)") && message.contains("p-123456"))
        let given = DaemonAPI.ProviderGoogleCheck(project: "p", state: "permission_denied", message: "From the carrier.")
        #expect(Words.adminMessage(given, account: nil) == "From the carrier.")
        #expect(Words.needsReconnect("disconnected") && Words.needsReconnect("scope_missing") && !Words.needsReconnect("api_disabled"))
    }

    @Test("a machine type shows its cost from the options, and none it does not have")
    func costs() throws {
        let schema = try JSONValue.parse(Data(#"""
            {"enum":["e2-small","n2-standard-8"],"x-titles":{"e2-small":"e2-small · 2 vCPUs · 2 GB"},
             "x-costs":{"e2-small":"about $12/month"},"x-prices":"Prices of 2026-12.",
             "x-sizes":{"e2-small":{"zones":["us-west1-b"]}}}
            """#.utf8)).objectValue
        #expect(Words.machineTitle("e2-small", in: schema) == "e2-small · 2 vCPUs · 2 GB · about $12/month")
        #expect(Words.machineTitle("n2-standard-8", in: schema) == "n2-standard-8")
        #expect(Words.costLine("e2-small", in: schema).contains("about $12/month"))
        #expect(Words.costLine("n2-standard-8", in: schema).contains("no price for n2-standard-8"))
        #expect(Words.offered("e2-small", zone: "us-west1-b", in: schema))
        #expect(!Words.offered("e2-small", zone: "us-east1-b", in: schema))
        #expect(Words.offered("n2-standard-8", zone: "us-east1-b", in: schema))
    }

    @Test("a closed port 22 gives its firewall command to copy")
    func firewall() {
        let line = "Port 22 is closed on network ‘default’. Run gcloud compute firewall-rules create agents-ssh --allow tcp:22 --target-tags agents-ssh."
        #expect(Words.firewallCommand(line) == "gcloud compute firewall-rules create agents-ssh --allow tcp:22 --target-tags agents-ssh")
        #expect(Words.firewallCommand("Joined.") == nil)
    }

    @Test("the card: guided only with a credential; chip, account line and notes")
    func card() throws {
        let json = #"""
            {"id":"p1","name":"Google Cloud p","kind":"commands","secrets":{},"capabilities":["list","create"],"contract":1,
             "preset":"gcp-compute-api","workspaces":[],"current":true,
             "credential":{"method":"oauth","account":"alex@example.com","state":"disconnected"}}
            """#
        let summary = try JSONDecoder().decode(DaemonAPI.ProviderSummary.self, from: Data(json.utf8))
        #expect(Words.isGuided(summary))
        let credential = try #require(summary.credential)
        #expect(Words.chip(credential, machineOffline: false) == "Disconnected")
        #expect(Words.chip(credential, machineOffline: true) == "Offline")
        #expect(Words.accountLine(credential) == "alex@example.com · Google sign-in")
        #expect(Words.note(credential, machine: nil, machineOffline: false) == Words.disconnected)
        #expect(Words.removeNote(credential, machine: "build-box").contains("Third-party access"))
        var plain = summary
        plain.credential = nil
        #expect(!Words.isGuided(plain))
    }

    @Test("a projects read and a check decode as the control plane sends them")
    func wire() throws {
        let json = #"""
            {"deployment":"https://compute.googleapis.com","methods":[],"provider":"p1",
             "projects":[{"id":"p-123456","name":"Agents","number":"42"}],"nextCursor":"c2","more":false,
             "check":{"project":"p-123456","state":"connected","createProven":false,"computeOn":true,"canList":true}}
            """#
        let read = try JSONDecoder().decode(DaemonAPI.ProviderDiscovered.self, from: Data(json.utf8))
        #expect(read.projects?.first.map(Words.projectTitle) == "Agents (p-123456)")
        #expect(read.nextCursor == "c2")
        #expect(read.check?.state == "connected")
        let ask = try JSONValue.encoding(DaemonAPI.ProviderDiscover(preset: Words.preset, deployment: nil,
                                                                    provider: ProviderID(rawValue: "p1"), read: "projects"))
        #expect(ask.objectValue?["deployment"] == nil)
        #expect(ask.objectValue?["read"]?.stringValue == "projects")
    }
}
