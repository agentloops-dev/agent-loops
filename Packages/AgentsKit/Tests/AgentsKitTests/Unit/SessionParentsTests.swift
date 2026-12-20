import Foundation
import Testing
@testable import AgentsKitCore

/// A session under a lead (#7539, spec 7535): the tree by parent behind the flag. Agents set the
/// parent; no client offers a control for it (#10092).
@MainActor
@Suite("Session parents")
struct SessionParentsTests {
    private let shop = URL(filePath: "/tmp/work/shop-demo")
    private let t0 = Date(timeIntervalSince1970: 1_800_000_000)

    private func session(_ title: String, at offset: Double, lead: Bool = false, by starter: Agent? = nil,
                         under parent: Agent? = nil, top: Bool = false, state: AgentState = .finished) -> Agent {
        var made = Agent(runtimeID: "claude", cwd: shop, title: title, state: state,
                         createdAt: t0.addingTimeInterval(offset), lastActivityAt: t0.addingTimeInterval(offset))
        if state == .finished { made.endedReason = .endTurn }
        if lead { made.persona = LeadProgress.persona }
        made.startedByAgent = starter?.id
        if let parent { made.parent = SessionParent(id: parent.id, setAt: t0) }
        if top { made.parent = SessionParent(id: nil, setAt: t0) }
        return made
    }

    /// With the flag, a parent wins over the starter, and a parent with no id is the top; the
    /// subtree goes with a moved lead. Without the flag, the tree is the starter's, as before.
    @Test func theTreeFollowsTheParentOnlyWithTheFlag() {
        let director = session("Plan the spring release", at: 1, lead: true)
        let billing = session("Billing page", at: 2, lead: true, by: director)
        let docs = session("Docs refresh", at: 3, lead: true, by: director, under: billing)
        let guide = session("Write the setup guide", at: 4, by: docs)
        let logo = session("Try a new logo", at: 5, by: billing, top: true)
        let list = [logo, guide, docs, billing, director]

        let on = SidebarTree.nest(list, starter: { _ in nil }, followsParent: true)
        #expect(on.tops.map(\.id) == [logo.id, director.id])
        #expect(on.children[director.id]?.map(\.id) == [billing.id])
        #expect(on.children[billing.id]?.map(\.id) == [docs.id])
        #expect(on.children[docs.id]?.map(\.id) == [guide.id])

        let off = SidebarTree.nest(list, starter: { _ in nil })
        #expect(off.tops.map(\.id) == [director.id])
        #expect(off.children[director.id]?.map(\.id) == [billing.id, docs.id])
        #expect(off.children[billing.id]?.map(\.id) == [logo.id])
    }

    /// A parent not in the list puts the session at the top; a loop the daemon never made
    /// is cut, so no session is lost from the list.
    @Test func aParentNotListedOrALoopIsTheTop() {
        let gone = session("Archived lead", at: 1, lead: true)
        let child = session("Fix invoice totals", at: 2, under: gone)
        var a = session("A", at: 3, lead: true)
        let b = session("B", at: 4, lead: true, under: a)
        a.parent = SessionParent(id: b.id, setAt: t0)
        let nested = SidebarTree.nest([child, a, b], starter: { _ in nil }, followsParent: true)
        // The loop is cut at its first session in the list: B stays under A.
        #expect(nested.tops.map(\.id) == [child.id, a.id])
        #expect(nested.children[a.id]?.map(\.id) == [b.id])
    }

    /// The index the sidebar's drag reads: each session under its effective parent, archived
    /// ones too, and every level once.
    @Test func theIndexHoldsEachSessionUnderItsParent() {
        let director = session("Plan the spring release", at: 1, lead: true)
        let docs = session("Docs refresh", at: 2, lead: true, under: director)
        let logo = session("Try a new logo", at: 3, under: docs)
        let old = session("Old task", at: 4, under: director, state: .archived)
        let plain = session("Tax line", at: 5)
        let index = SessionParents.Index([director, docs, logo, old, plain])

        #expect(index.children(of: director.id).map(\.id).sorted { $0.uuidString < $1.uuidString }
            == [docs.id, old.id].sorted { $0.uuidString < $1.uuidString })
        #expect(index.parent(of: logo.id) == docs.id)
        #expect(index.descendants(of: director.id).map(\.id) == [docs.id, logo.id, old.id])
        #expect(index.descendants(of: plain.id).isEmpty)
    }

    /// The record's parent comes and goes on the wire as the schema says.
    @Test func theParentIsReadAndWritten() throws {
        let lead = UUID()
        let json = """
        {"id":"\(UUID().uuidString)","runtimeID":"claude","cwd":"file:///tmp/work/shop-demo/","state":"finished",
         "createdAt":"2027-01-15T08:00:00Z","lastActivityAt":"2027-01-15T08:00:00Z",
         "parent":{"id":"\(lead.uuidString)","setAt":"2027-01-15T08:00:00Z","setBy":"person"}}
        """
        let agent = try StoreCoding.decoder.decode(Agent.self, from: Data(json.utf8))
        #expect(agent.parent?.id == lead)
        #expect(SessionPlacement(of: agent) == .under(lead))
        let again = try StoreCoding.decoder.decode(Agent.self, from: StoreCoding.encoder.encode(agent))
        #expect(again.parent == agent.parent)

        let request = DaemonAPI.SetParentRequest(agentID: agent.id, placement: .top, expectedRevision: 4)
        let sent = try JSONSerialization.jsonObject(with: JSONEncoder().encode(request)) as? [String: Any]
        #expect(sent?["placement"] as? String == "top")
        #expect(sent?["parentID"] == nil)
        #expect(sent?["expectedRevision"] as? Int == 4)
    }
}
