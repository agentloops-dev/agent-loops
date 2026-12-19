import Foundation
import Testing
@testable import AgentsKitCore

/// A session's work refs and a project's capacity on a client (#7938, epic #7932): the keys made
/// from cached forge items as the daemon makes them, the words of each row, the one edit Save
/// Refs sends, any live session as a parent, and the capacity words.
@Suite("Session work refs")
struct SessionWorkRefsTests {
    private let t0 = Date(timeIntervalSince1970: 1_800_000_000)

    private func item(_ kind: String, _ ref: String, url: String?, title: String = "T") -> DaemonAPI.ForgeItem {
        DaemonAPI.ForgeItem(node: .init(kind: kind, ref: ref), title: title, state: "open", url: url, updatedAt: t0)
    }

    private func key(_ provider: String, _ instance: String, _ scopeKind: String, _ scope: String,
                     _ kind: String, _ id: String) -> SessionRefKey {
        SessionRefKey(provider: provider, instance: instance, scopeKind: scopeKind, scopeID: scope, itemKind: kind, itemID: id)
    }

    /// The same keys as the daemon's forgeWorkRefs: the URL's host, a repository scope, Jira's
    /// project and Linear's workspace and team; the old and the full lineage forms alike.
    @Test func cachedItemsKeyAsTheDaemonKeysThem() {
        #expect(SessionWorkRefs.input(of: item("issue", "github:northstar/search#421",
                                               url: "https://github.com/northstar/search/issues/421"))?.key
                == key("github", "github.com", "repository", "northstar/search", "issue", "421"))
        #expect(SessionWorkRefs.input(of: item("pr", "github:pr:northstar/search#428", url: nil))?.key
                == key("github", "github.com", "repository", "northstar/search", "pullRequest", "428"))
        #expect(SessionWorkRefs.input(of: item("pr", "gitlab:platform/tools/search!7",
                                               url: "https://git.example.org/platform/tools/search/-/merge_requests/7"))?.key
                == key("gitlab", "git.example.org", "repository", "platform/tools/search", "pullRequest", "7"))
        #expect(SessionWorkRefs.input(of: item("issue", "jira:issue:ops#OPS-42",
                                               url: "https://acme.atlassian.net/browse/OPS-42"))?.key.scopeKind == "project")
        #expect(SessionWorkRefs.input(of: item("issue", "linear:issue:eng#ENG-4",
                                               url: "https://linear.app/acme/issue/ENG-4/title"))?.key
                == key("linear", "linear.app", "team", "acme/eng", "issue", "ENG-4"))
        // A forge on a port keeps it, as the daemon's url.Host does.
        #expect(SessionWorkRefs.input(of: item("issue", "forgejo:issue:acme/app#1",
                                               url: "http://127.0.0.1:61731/acme/app/issues/1"))?.key
                == key("forgejo", "127.0.0.1:61731", "repository", "acme/app", "issue", "1"))
        // A GitLab item with no URL has no host to key it by; a release is not a work ref.
        #expect(SessionWorkRefs.input(of: item("issue", "gitlab:platform/tools#42", url: nil)) == nil)
        #expect(SessionWorkRefs.input(of: item("release", "github:northstar/search/release/v1", url: nil)) == nil)
    }

    /// A ref finds its cached item by the node the item is kept under, and back.
    @Test func aRefFindsItsCachedItemsNode() {
        let cached = item("pr", "gitlab:mr:platform/search#7", url: "https://gitlab.com/platform/search/-/merge_requests/7")
        let ref = SessionWorkRefs.input(of: cached)!
        #expect(SessionWorkRefs.node(of: ref) == cached.node)
        let issue = item("issue", "github:issue:northstar/search#421", url: "https://github.com/northstar/search/issues/421")
        #expect(SessionWorkRefs.node(of: SessionWorkRefs.input(of: issue)!) == issue.node)
        let group = SessionRefInput(key: key("gitlab", "git.example.org", "group", "platform/tools", "issue", "42"))
        #expect(SessionWorkRefs.node(of: group) == nil)
        // A release ref is the release node, as the daemon's refNode makes it (#9858).
        let release = SessionRefInput(key: key("github", "github.com", "repository", "Northstar/Search", "release", "v1.24.0"))
        #expect(SessionWorkRefs.node(of: release) == .init(kind: "release", ref: "github:release:northstar/search#v1.24.0"))
    }

    @Test func aRowSaysItsForgeScopeAndItem() {
        let issue = SessionRefInput(key: key("github", "github.com", "repository", "northstar/search", "issue", "421"))
        #expect(SessionWorkRefs.coordinate(issue) == "GitHub · northstar/search · Issue #421")
        let pull = SessionRefInput(key: key("github", "github.com", "repository", "northstar/search", "pullRequest", "428"))
        #expect(SessionWorkRefs.coordinate(pull) == "GitHub · northstar/search · PR #428")
        let group = SessionRefInput(key: key("gitlab", "git.example.org", "group", "platform/tools", "issue", "42"))
        #expect(SessionWorkRefs.coordinate(group) == "GitLab · git.example.org · Group platform/tools · Issue #42")
        let mr = SessionRefInput(key: key("gitlab", "gitlab.com", "repository", "a/b", "pullRequest", "3"))
        #expect(SessionWorkRefs.coordinate(mr) == "GitLab · gitlab.com · a/b · MR !3")
        let release = SessionRefInput(key: key("github", "github.com", "repository", "northstar/search", "release", "v1.24.0"))
        #expect(SessionWorkRefs.item(release) == "Release v1.24.0")
        #expect(SessionWorkRefs.coordinate(release) == "GitHub · northstar/search · Release v1.24.0")
        #expect(SessionWorkRefs.summary(0) == "No work refs")
        #expect(SessionWorkRefs.summary(1) == "1 work ref")
        #expect(SessionWorkRefs.count(3) == "3 of 32 refs")
    }

    @Test func findMatchesTitleNumberOrAddress() {
        let found = item("issue", "github:northstar/search#421", url: "https://github.com/northstar/search/issues/421",
                         title: "Search results show duplicate rows")
        #expect(SessionWorkRefs.matches(found, words: "duplicate"))
        #expect(SessionWorkRefs.matches(found, words: "#421"))
        #expect(SessionWorkRefs.matches(found, words: "421"))
        #expect(SessionWorkRefs.matches(found, words: "https://github.com/northstar/search/issues/421"))
        #expect(!SessionWorkRefs.matches(found, words: "42"))
    }

    /// The edit adds, removes, restores and keeps labels, and sends one request with the
    /// revision it opened on; nothing changed sends nothing.
    @Test func anEditIsOneRequestWithItsRevision() {
        let a = SessionRefInput(key: key("github", "github.com", "repository", "n/s", "issue", "1"))
        let b = SessionRefInput(key: key("github", "github.com", "repository", "n/s", "pullRequest", "2"))
        let c = SessionRefInput(key: key("github", "github.com", "repository", "n/s", "issue", "3"))
        var edit = SessionWorkRefs.Edit(confirmed: [SessionWorkRef(ref: a, owner: .person, addedAt: t0),
                                                    SessionWorkRef(ref: b, owner: .agent, addedAt: t0)], revision: 7)
        #expect(edit.isEmpty)
        edit.add(a)
        #expect(edit.isEmpty, "a ref it has adds nothing")
        edit.remove(b.key)
        edit.add(c)
        edit.keepAsLabel("OPS-42")
        #expect(edit.count == 2)
        #expect(edit.rows.map(\.change) == [.none, .removed, .added])
        let request = edit.request(agentID: UUID())
        #expect(request.add == [c])
        #expect(request.remove == [b.key])
        #expect(request.keepLabels == ["OPS-42"])
        #expect(request.expectedRevision == 7)
        edit.add(b)
        edit.remove(c.key)
        #expect(edit.request(agentID: UUID()).add.isEmpty)
        #expect(edit.request(agentID: UUID()).remove.isEmpty)
    }

    @Test func anEditStopsAtTheMost() {
        var edit = SessionWorkRefs.Edit(confirmed: [], revision: nil)
        for n in 0..<(SessionWorkRefs.most + 3) {
            edit.add(SessionRefInput(key: key("github", "github.com", "repository", "n/s", "issue", "\(n)")))
        }
        #expect(edit.count == SessionWorkRefs.most)
        #expect(edit.isFull)
    }

    /// With the flag, any live session is a parent; without it, only a lead. The tree checks stay.
    @Test func anyLiveSessionCanBeAParentWithTheFlag() {
        let folder = URL(filePath: "/tmp/work/shop")
        let parent = Agent(runtimeID: "claude", cwd: folder, title: "Search rollout", state: .waitingOnUser,
                           createdAt: t0, lastActivityAt: t0)
        var child = Agent(runtimeID: "claude", cwd: folder, title: "Search index", state: .running,
                          createdAt: t0.addingTimeInterval(1), lastActivityAt: t0)
        child.parent = SessionParent(id: nil, setAt: t0)
        let archived = Agent(runtimeID: "claude", cwd: folder, title: "Old", state: .archived, createdAt: t0, lastActivityAt: t0)
        let all = [parent, child, archived]

        #expect(SessionParents.choices(for: child, folder: folder, in: all).isEmpty)
        let any = SessionParents.choices(for: child, folder: folder, in: all, anyRole: true)
        #expect(any.map(\.lead.id) == [parent.id])
        #expect(any.first?.refusal == nil)
        let index = SessionParents.Index(all)
        #expect(index.refusal(moving: parent, under: parent, anyRole: true) == .itself)
        #expect(index.refusal(moving: child, under: archived, anyRole: true) == .notLead("Old"))
    }

    @Test func capacitySaysUseWaitsAndLimits() {
        #expect(ProjectCapacityWords.use(1, of: 1) == "1 of 1 in use")
        #expect(SessionWorkRefs.waitWords("waiting for a working place") == "Waiting for a working place.")
        #expect(ProjectCapacityWords.row(machine: "Mac Studio", wait: "waiting for a total place")
                == "Mac Studio · Waiting for a total place")
        #expect(ProjectCapacityWords.refusal(total: 0) != nil)
        #expect(ProjectCapacityWords.refusal(total: 2) == nil)
        let over = DaemonAPI.ProjectAdmissionSummary(active: true, available: true,
                                                     limits: .init(working: 3, total: 5, pending: 5),
                                                     working: 2, total: 6, readAt: t0)
        #expect(ProjectCapacityWords.over(over)?.hasPrefix("Total 6 of 5") == true)
        #expect(ProjectCapacityWords.lastConfirmed(over) == "Last confirmed · Total 6 of 5")
    }

    /// The summary decodes what the daemon writes.
    @Test func admissionSummaryDecodesTheWire() throws {
        let json = #"{"preparing":false,"active":true,"available":true,"limits":{"working":1,"total":2,"pending":5},"working":1,"total":2,"readAt":"2026-12-01T10:00:00Z"}"#
        let decoded = try StoreCoding.decoder.decode(DaemonAPI.ProjectAdmissionSummary.self, from: Data(json.utf8))
        #expect(decoded.limits.working == 1)
        #expect(decoded.total == 2)
    }
}
