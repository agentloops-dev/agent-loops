import Foundation
import Testing
@testable import AgentsKitCore

/// The Mac's machine group cache and words (#7972): groups by ID, members as ID lists, optimistic
/// edits put back on a refusal, and what each member's row says.
@Suite("Machine group cache")
struct MachineGroupCacheTests {
    private func fields(_ id: String, name: String? = nil, provider: String = "do", rev: Int = 1,
                        environment: DaemonAPI.MachineEnvironment = .staging,
                        install: DaemonAPI.MachineGroupInstallApproval? = nil) -> DaemonAPI.MachineGroupFields {
        DaemonAPI.MachineGroupFields(id: id, name: name ?? id, provider: ProviderID(rawValue: provider), providerGroup: "pool-" + id,
                                     environment: environment, owner: "sam", install: install, listedAt: nil, listProblem: nil,
                                     desired: 8, min: 4, max: 12, rev: rev, forgotten: nil, forgottenAt: nil)
    }

    private func summary(_ fields: DaemonAPI.MachineGroupFields, members: Int = 8, machines: Int = 4) -> DaemonAPI.MachineGroupSummary {
        DaemonAPI.MachineGroupSummary(group: fields, details: .init(memberCount: members, machineCount: machines))
    }

    private func member(_ id: String, state: String = "running", address: String? = "192.0.2.1", machine: String? = nil,
                        install: String? = nil) -> DaemonAPI.MachineGroupMember {
        DaemonAPI.MachineGroupMember(providerID: id, name: "ledger-" + id, state: state, address: address,
                                     machine: machine.map { MachineRef(rawValue: $0) }, seenAt: Date(), missingSince: nil,
                                     install: install.map { .init(state: $0, at: Date(), failure: nil) })
    }

    private func page(_ fields: DaemonAPI.MachineGroupFields, _ members: [DaemonAPI.MachineGroupMember], next: String? = nil)
        -> DaemonAPI.MachineGroup {
        DaemonAPI.MachineGroup(group: fields, details: .init(members: members, next: next))
    }

    @Test("The list replaces the groups, and a group not in it goes")
    func replace() {
        var cache = MachineGroupCache()
        cache.replace([summary(fields("a", name: "beta")), summary(fields("b", name: "alpha"))], at: Date())
        #expect(cache.groups(of: ProviderID(rawValue: "do")).map(\.name) == ["alpha", "beta"])
        cache.replace([summary(fields("b"))], at: Date())
        #expect(Array(cache.groups.keys) == ["b"])
        #expect(cache.readAt != nil)
    }

    @Test("A notice of an older revision is let go; a forgotten group goes")
    func notices() {
        var cache = MachineGroupCache()
        cache.apply(summary(fields("a", rev: 3, environment: .test)))
        cache.apply(summary(fields("a", rev: 2, environment: .production)))
        #expect(cache.groups["a"]?.environment == .test)
        var gone = fields("a", rev: 4)
        gone.forgotten = true
        cache.apply(summary(gone))
        #expect(cache.groups["a"] == nil)
    }

    @Test("Members are kept as IDs, by page")
    func members() {
        var cache = MachineGroupCache()
        cache.apply(page(fields("a"), [member("1"), member("2")], next: "2"), at: Date())
        #expect(cache.members(of: "a").map(\.providerID) == ["1", "2"])
        #expect(cache.next["a"] == "2")
        cache.apply(page(fields("a"), [member("3")]), appending: true, at: Date())
        #expect(cache.members(of: "a").map(\.providerID) == ["1", "2", "3"])
        #expect(cache.next["a"] == nil)
        cache.apply(page(fields("a"), [member("3")]), at: Date())
        #expect(cache.members(of: "a").map(\.providerID) == ["3"])
        #expect(cache.members.count == 1)
        cache.drop("a")
        #expect(cache.members.isEmpty && cache.memberIDs.isEmpty)
    }

    @Test("An edit shows at once and is put back on a refusal")
    func optimistic() {
        var cache = MachineGroupCache()
        cache.apply(summary(fields("a", environment: .test)))
        let before = cache.edit("a") { $0.environment = .staging }
        #expect(cache.groups["a"]?.environment == .staging)
        if let before { cache.restore(before) }
        #expect(cache.groups["a"]?.environment == .test)
        #expect(cache.edit("missing") { $0.name = "x" } == nil)
    }

    @Test("A member's row says its install state")
    func memberState() {
        typealias Words = MachineGroupWords
        #expect(Words.state(of: member("1", machine: "m1", install: "installed"), approved: true, possibleMatch: false) == .installed)
        #expect(Words.state(of: member("1", machine: "m1"), approved: false, possibleMatch: false) == .linked)
        #expect(Words.state(of: member("1", install: "failed"), approved: true, possibleMatch: false) == .failed)
        #expect(Words.state(of: member("1", install: "installing"), approved: true, possibleMatch: false) == .installing)
        #expect(Words.state(of: member("1", install: "waiting"), approved: true, possibleMatch: false) == .queued)
        #expect(Words.state(of: member("1", state: "off", install: "waiting"), approved: true, possibleMatch: false) == .notRunning)
        #expect(Words.state(of: member("1"), approved: false, possibleMatch: false) == .awaitingApproval)
        #expect(Words.state(of: member("1"), approved: true, possibleMatch: true) == .possibleMatch)
        #expect(Words.state(of: member("1", state: "off"), approved: true, possibleMatch: false) == .notRunning)
        #expect(Words.state(of: member("1", address: nil), approved: true, possibleMatch: false) == .noAddress)
    }

    @Test("A possible match has the member's name, no group and no provider")
    func possibleMatches() {
        var free = DaemonAPI.ControlMachine(id: MachineRef(rawValue: "h1"), name: "ledger-8", platform: "linux", version: "1",
                                            state: "online", reach: "direct", machineID: nil)
        var grouped = free
        grouped.id = MachineRef(rawValue: "h2")
        grouped.group = "other"
        #expect(MachineGroupWords.possibleMatches(member("8"), among: [free, grouped]).map(\.id.rawValue) == ["h1"])
        free.name = "elsewhere"
        #expect(MachineGroupWords.possibleMatches(member("8"), among: [free]).isEmpty)
    }

    @Test("The rows and sheets say the group in words")
    func words() {
        let approval = DaemonAPI.MachineGroupInstallApproval(approvedBy: "sam", approvedAt: Date(), newMembers: true,
                                                             ssh: .init(user: "loops"))
        #expect(MachineGroupWords.groupLine(fields("a"), counts: .init(memberCount: 8, machineCount: 4))
            == "Staging · 8 members · Install approval required")
        #expect(MachineGroupWords.groupLine(fields("a", install: approval), counts: .init(memberCount: 8, machineCount: 4))
            == "Staging · 8 members · 4 installed")
        #expect(MachineGroupWords.membersLine(fields("a"), listed: 8) == "8 listed · Desired 8 · Min 4 · Max 12")
        #expect(MachineGroupWords.installLine(approval, approver: "you") == "Approved by you · Install on new members is on")
        #expect(MachineGroupWords.installLine(nil) == "Approval required · Agent Loops lists members")
        #expect(MachineGroupWords.sessionsLine(.test) == "Sessions allowed")
        #expect(MachineGroupWords.sessionsLine(.staging) == "Sessions blocked by policy · agentsd reports its version")
        #expect(MachineGroupWords.runningStop(2) == "2 running sessions will stop.")
        #expect(MachineGroupWords.allowedLine() == "The effective policy allows Development and Test.")
        #expect(MachineGroupWords.sshProblem(user: "loops", port: "") == nil)
        #expect(MachineGroupWords.sshProblem(user: "", port: "") != nil)
        #expect(MachineGroupWords.sshProblem(user: "a@b", port: "") != nil)
        #expect(MachineGroupWords.sshProblem(user: "loops", port: "70000") != nil)
        #expect(MachineGroupWords.copyPublicKey == "Copy Public Key")
        #expect(MachineGroupWords.keyMissingNote(carrier: "box") == "box has no SSH public key to show. "
            + "Make one on it with ssh-keygen -t ed25519 and update or restart agentsd there. Then add the key to the pool template.")
        #expect(MachineGroupWords.removeNote(machines: 4, environment: .staging)
            == "Agent Loops stops listing this group. The 4 linked machines keep their Staging environment.")
        #expect(MachineGroupWords.nameProblem(String(repeating: "x", count: 65)) != nil)
    }

    @Test("A page of hundreds counts its installs and says how many failed (#8128)")
    func installCounts() throws {
        let counts = DaemonAPI.MachineGroupInstallCounts(installed: 312, installing: 4, queued: 180, failed: 4)
        #expect(MachineGroupWords.membersLine(fields("a"), listed: 500, installs: counts)
            == "500 listed · 312 installed · 4 installing · 180 queued · 4 failed · Desired 8 · Min 4 · Max 12")
        #expect(MachineGroupWords.membersLine(fields("a"), listed: 3, installs: .init(installed: 3))
            == "3 listed · 3 installed · Desired 8 · Min 4 · Max 12")
        #expect(MachineGroupWords.failedLine(count: 4, named: member("1")) == "Install failed on 4 members after 3 attempts.")
        #expect(MachineGroupWords.failedLine(count: 1, named: member("1")) == "Install failed on ledger-1 after 3 attempts.")
        #expect(MachineGroupWords.failedLine(count: 1, named: nil) == "Install failed on 1 member after 3 attempts.")
        #expect(MachineGroupWords.matchedLine(4, of: 500) == "4 of 500 members match")

        var cache = MachineGroupCache()
        var first = page(fields("a"), [member("1", install: "failed")], next: "1")
        first.installCounts = counts
        first.matched = 4
        cache.apply(first, at: Date())
        #expect(cache.installCounts["a"] == counts && cache.matched["a"] == 4)
        cache.drop("a")
        #expect(cache.installCounts["a"] == nil && cache.matched["a"] == nil)

        let wire = try JSONEncoder().encode(DaemonAPI.MachineGroupGet(id: "a", install: .failed, search: "web"))
        let object = try JSONSerialization.jsonObject(with: wire) as? [String: String]
        #expect(object == ["id": "a", "install": "failed", "search": "web"])
    }

    @Test("The Machines page asks for a group and an environment")
    func listChoice() {
        var choice = MachineListChoice()
        choice.group = "g1"
        choice.environment = .staging
        #expect(choice.narrowed)
        let query = choice.query()
        #expect(query.group == "g1" && query.environment == .staging)
        var inGroup = DaemonAPI.ControlMachine(id: MachineRef(rawValue: "h1"), name: "a", platform: "linux", version: "1",
                                               state: "online", reach: "direct", machineID: nil)
        inGroup.group = "g1"
        inGroup.environment = .staging
        let plain = DaemonAPI.ControlMachine(id: MachineRef(rawValue: "h2"), name: "b", platform: "linux", version: "1",
                                             state: "online", reach: "direct", machineID: nil)
        #expect(choice.filtered([inGroup, plain]).map(\.id.rawValue) == ["h1"])
        #expect(MachineListChoice(environment: .development).filtered([inGroup, plain]).map(\.id.rawValue) == ["h2"])
        #expect(!choice.cleared.narrowed)
    }
}
