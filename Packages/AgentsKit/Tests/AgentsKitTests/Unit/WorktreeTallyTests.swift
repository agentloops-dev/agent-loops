import Foundation
import Testing
@testable import AgentsKitCore

/// A machine's worktrees (#790, #3627): the order, the words, and sizes heard after the list.
@Suite("Worktree tally")
struct WorktreeTallyTests {
    private static let gb: Int64 = 1_000_000_000

    private func worktree(_ name: String, gb: Double?, agents: Int = 0, partial: Bool = false,
                          in folder: String = "/p") -> DaemonAPI.WorktreeSummary {
        DaemonAPI.WorktreeSummary(
            name: name, root: URL(filePath: "\(folder)/.agents/worktrees/\(name)"), branch: "agents/\(name)",
            isFolderPath: false, exists: true, madeByApp: true, agents: (0..<agents).map { _ in UUID() },
            size: gb.map { DaemonAPI.WorktreeSize(bytes: Int64($0 * Double(Self.gb)), partial: partial) })
    }

    @Test func idleOnesComeFirstLargestFirstThenUnmeasuredThenByName() {
        let listed = [worktree("busy-big", gb: 9, agents: 1), worktree("b", gb: nil), worktree("small", gb: 1),
                      worktree("a", gb: nil), worktree("big", gb: 5)]
        #expect(listed.sorted(by: DaemonAPI.WorktreeSummary.cleanupOrder).map(\.name)
                == ["big", "small", "a", "b", "busy-big"])
    }

    @Test func thePageSaysHowMuchAndHowMuchIsIdle() {
        let tally = WorktreeTally([worktree("a", gb: 9, agents: 1), worktree("b", gb: 3, partial: true), worktree("c", gb: nil)])
        #expect(tally.pageLine == "Worktrees hold over 12.0 GB, 3.0 GB of it idle.")
        #expect(WorktreeTally([worktree("c", gb: nil)]).pageLine == "Measuring 1 worktree…")
        #expect(WorktreeTally([DaemonAPI.WorktreeSummary]()).pageLine == WorktreeTally.empty)
        #expect(WorktreeTally.folderLine("Agents", count: 4) == "Agents · 4 worktrees")
        #expect(WorktreeTally.folderLine("Agents", count: 1) == "Agents · 1 worktree")
    }

    @Test func removeBuildOutputSaysWhatItFreed() {
        #expect(WorktreeTally.freedWords(.init(removed: ["build", "Web/node_modules"],
                                               freed: .init(bytes: 3_200_000_000)))
                == "Freed 3.2 GB: build, Web/node_modules.")
        #expect(WorktreeTally.freedWords(.init(removed: [], freed: .init(bytes: 0))) == "No build output to remove.")
    }

    @MainActor
    @Test func aSizeHeardAfterTheListFillsItInAndFoldersHoldingMostIdleComeFirst() {
        let model = AgentsModel()
        let late = worktree("late", gb: nil, in: "/q")
        model.replaceWorktrees([
            DaemonAPI.FolderWorktrees(folder: URL(filePath: "/p"), worktrees: [worktree("a", gb: 2)]),
            DaemonAPI.FolderWorktrees(folder: URL(filePath: "/q"), worktrees: [late]),
        ])
        #expect(model.worktreesForCleanup().map(\.folder.path) == ["/p", "/q"])

        let note = DaemonAPI.WorktreesSized(sizes: [.init(root: late.root, size: .init(bytes: 7 * Self.gb))])
        #expect(model.apply(DaemonAPI.Notification.worktreesSized, try? JSONValue.encoding(note)))
        #expect(model.size(of: late)?.bytes == 7 * Self.gb)
        #expect(model.worktreesForCleanup().map(\.folder.path) == ["/q", "/p"])
    }

    /// A project window reads only its project's folders (#9171): the other folders keep what
    /// the last read said, and their sizes; the project's take the new list.
    @MainActor
    @Test func aProjectsReadReplacesOnlyItsFolders() {
        let model = AgentsModel()
        let other = worktree("o", gb: nil, in: "/q")
        model.replaceWorktrees([
            DaemonAPI.FolderWorktrees(folder: URL(filePath: "/p"), worktrees: [worktree("a", gb: 2), worktree("b", gb: 1)]),
            DaemonAPI.FolderWorktrees(folder: URL(filePath: "/q"), worktrees: [other]),
        ])
        let note = DaemonAPI.WorktreesSized(sizes: [.init(root: other.root, size: .init(bytes: 4 * Self.gb))])
        #expect(model.apply(DaemonAPI.Notification.worktreesSized, try? JSONValue.encoding(note)))

        model.replaceWorktrees([DaemonAPI.FolderWorktrees(folder: URL(filePath: "/p"), worktrees: [worktree("a", gb: 2)])]) {
            $0.path != "/p"
        }
        let listed = model.worktreesForCleanup()
        #expect(Set(listed.map(\.folder.path)) == ["/p", "/q"])
        #expect(listed.first { $0.folder.path == "/p" }?.worktrees.map(\.name) == ["a"])
        #expect(model.size(of: other)?.bytes == 4 * Self.gb)

        // A read of every folder replaces them all.
        model.replaceWorktrees([DaemonAPI.FolderWorktrees(folder: URL(filePath: "/p"), worktrees: [])])
        #expect(model.worktreesForCleanup().map(\.folder.path) == ["/p"])
    }

    // MARK: A project's window (#8756)

    @Test func aProjectSeesItsOwnFoldersAndOnlyACountOfTheOthers() {
        let all = [
            DaemonAPI.FolderWorktrees(folder: URL(filePath: "/shop-api"), worktrees: [worktree("a", gb: 2, in: "/shop-api")]),
            DaemonAPI.FolderWorktrees(folder: URL(filePath: "/docs"), worktrees: [worktree("b", gb: 1, in: "/docs"),
                                                                                worktree("c", gb: 1, in: "/docs")]),
            DaemonAPI.FolderWorktrees(folder: URL(filePath: "/shop-web"), worktrees: []),
        ]
        let split = ProjectWorktrees(all) { $0.path.hasPrefix("/shop") }
        #expect(split.groups.map(\.folder.path) == ["/shop-api"])
        #expect(split.othersCount == 2)
        #expect(ProjectWorktrees.othersLine(2, machine: "build-01")
                == "Other projects have 2 worktrees on build-01. They show in their own windows.")
        #expect(ProjectWorktrees.othersLine(1, machine: "build-01")
                == "Other projects have 1 worktree on build-01. They show in their own windows.")
        #expect(ProjectWorktrees.othersLine(0, machine: "build-01") == nil)
    }

    @Test func theHeadAndEachFolderSayHowMuchTheyHold() {
        let listed = [DaemonAPI.FolderWorktrees(folder: URL(filePath: "/p"),
                                                worktrees: [worktree("a", gb: 2, agents: 1), worktree("b", gb: 1)])]
        #expect(ProjectWorktrees.headLine(project: "shop", machine: "build-01", listed)
                == "shop’s folders on build-01 · 3.0 GB, 1.0 GB of it idle")
        #expect(ProjectWorktrees.headLine(project: "shop", machine: "build-01", [])
                == "shop’s folders on build-01")
        #expect(ProjectWorktrees.folderSummary(listed.flatMap(\.worktrees)) == "2 worktrees · 3.0 GB")
        #expect(ProjectWorktrees.folderSummary([worktree("c", gb: nil)]) == "1 worktree")
    }

    @Test func removeSaysWhatGoesAndWhatHappensToTheBranch() {
        #expect(ProjectWorktrees.removeTitle("spike-grpc") == "Remove the worktree spike-grpc?")
        #expect(ProjectWorktrees.removeMessage(.init(uncommitted: 3), machine: "build-01", branch: "agents/spike-grpc")
                == "Its folder on build-01 and its 3 uncommitted changes go. Its branch agents/spike-grpc is deleted.")
        #expect(ProjectWorktrees.removeMessage(.init(), machine: "build-01", branch: "feature/x")
                == "Its folder on build-01 goes. The branch feature/x stays.")
        #expect(ProjectWorktrees.removeMessage(.init(uncommitted: 1, unmerged: true), machine: "m", branch: nil)
                == "Its folder on m, its 1 uncommitted change and its commits that are not merged go.")
    }

    @Test func cleanUpOffersIdleCommittedOnesAndTicksOnlyThoseThatLoseNothing() {
        var dirty = worktree("dirty", gb: 1)
        dirty.status = .init(uncommitted: 2)
        var unmerged = worktree("unmerged", gb: 1)
        unmerged.status = .init(uncommitted: 0, unmerged: 2)
        var foreign = worktree("foreign", gb: 1)
        foreign.madeByApp = false
        var clean = worktree("clean", gb: 1)
        clean.status = .init(uncommitted: 0, unmerged: 0)
        let listed = [clean, worktree("busy", gb: 1, agents: 1), dirty, unmerged, foreign]
        let offered = ProjectWorktrees.cleanUpCandidates(listed)
        #expect(offered.map(\.name) == ["clean", "unmerged"])
        #expect(offered.map(ProjectWorktrees.cleanUpChecks) == [true, false])
        #expect(ProjectWorktrees.cleanUpDetail(unmerged) == "agents/unmerged · 2 commits not merged go with it · 1.0 GB")
        #expect(ProjectWorktrees.cleanUpButton(1) == "Remove 1 Worktree")
        #expect(ProjectWorktrees.cleanUpButton(3) == "Remove 3 Worktrees")
        // While it removes them, one at a time, it says how far it is (#9171).
        #expect(ProjectWorktrees.cleanUpRemoving(1, of: 1) == "Removing…")
        #expect(ProjectWorktrees.cleanUpRemoving(2, of: 3) == "Removing 2 of 3…")
        #expect(ProjectWorktrees.cleanUpRemoving(0, of: 3) == "Removing 1 of 3…")
    }

    /// The host checks at most 12 worktrees in a folder (#9141): in a folder of 14 dirty ones,
    /// the two with no status are not known to be clean, so Clean Up… offers none of them.
    @Test func cleanUpNeverOffersAWorktreeWithNoStatus() {
        let listed = (0..<14).map { i in
            var dirty = worktree("dirty-\(i)", gb: 1)
            dirty.status = i < 12 ? .init(uncommitted: 3) : nil
            return dirty
        }
        #expect(listed.filter { $0.status == nil }.count == 2)
        #expect(ProjectWorktrees.cleanUpCandidates(listed).isEmpty)
    }

    /// Clean Up… confirms only the unmerged commits the sheet showed, and only when the
    /// host's check found nothing uncommitted and no agent (#9141).
    @Test func cleanUpConfirmsOnlyTheLossTheSheetShowed() {
        var clean = worktree("clean", gb: 1)
        clean.status = .init(uncommitted: 0, unmerged: 0)
        var unmerged = worktree("unmerged", gb: 1)
        unmerged.status = .init(uncommitted: 0, unmerged: 2)
        let nothing = DaemonAPI.RemovalCheck(unmerged: true)
        #expect(!ProjectWorktrees.cleanUpConfirms(clean, check: .init()))
        #expect(ProjectWorktrees.cleanUpConfirms(unmerged, check: nothing))
        #expect(!ProjectWorktrees.cleanUpConfirms(unmerged, check: .init(uncommitted: 1, unmerged: true)))
        #expect(!ProjectWorktrees.cleanUpConfirms(unmerged, check: .init(blockedBy: [UUID()], unmerged: true)))
        #expect(!ProjectWorktrees.cleanUpConfirms(worktree("unchecked", gb: 1), check: nothing))
    }
}
