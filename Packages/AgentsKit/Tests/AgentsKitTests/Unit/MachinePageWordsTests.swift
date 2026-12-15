@testable import AgentsKitCore
import Foundation
import Testing

/// A machine's row and page in a project's window (#8771).
struct MachinePageWordsTests {
    private func disk(free: Int64, total: Int64, level: DiskLevel) -> DiskAlarm {
        DiskAlarm(reading: DiskReading(volume: "Macintosh HD", mount: "/", freeBytes: free, totalBytes: total),
                  level: level, threshold: 0)
    }

    private let gb: Int64 = 1_000_000_000

    @Test func theRowHasASecondLineOnlyWhenItNeedsYouIsMadeOrFailed() {
        #expect(!MachinePageWords.rowHasSecondLine(need: nil, status: .online))
        #expect(!MachinePageWords.rowHasSecondLine(need: .offline, status: .online))
        #expect(MachinePageWords.rowHasSecondLine(need: .update, status: .online))
        #expect(MachinePageWords.rowHasSecondLine(need: nil, status: .settingUp))
        #expect(MachinePageWords.rowHasSecondLine(need: nil, status: .failed))
    }

    /// What a project window's Machines badge counts (#9498): only rows that say "Waiting for
    /// you", never a state with no fix in the list.
    @Test func theRowNeedsYouOnlyWhenOnlineWithAFix() {
        #expect(MachinePageWords.rowNeedsYou(need: .update, status: .online))
        #expect(MachinePageWords.rowNeedsYou(need: .signIn(["Claude"]), status: .online))
        #expect(MachinePageWords.rowNeedsYou(need: .setupFailed, status: .online))
        #expect(!MachinePageWords.rowNeedsYou(need: nil, status: .online))
        #expect(!MachinePageWords.rowNeedsYou(need: .offline, status: .online))
        #expect(!MachinePageWords.rowNeedsYou(need: .stopped, status: .online))
        #expect(!MachinePageWords.rowNeedsYou(need: .update, status: .settingUp))
        #expect(!MachinePageWords.rowNeedsYou(need: .update, status: .failed))
    }

    @Test func theRowSaysWhatWorksOnTheRight() {
        #expect(MachinePageWords.rowTrailing(MachineSessionCounts(working: 2, waiting: 1)) == "2 working")
        #expect(MachinePageWords.rowTrailing(MachineSessionCounts(working: 0, waiting: 1)) == "1 waiting")
        #expect(MachinePageWords.rowTrailing(MachineSessionCounts()) == "idle")
    }

    @Test func theRowsPlaceIsTheOS() {
        #expect(MachinePageWords.rowPlace(os: "macOS 27.0", platform: "darwin") == "macOS 27.0")
        #expect(MachinePageWords.rowPlace(os: nil, platform: "linux") == "Linux")
        #expect(MachinePageWords.rowPlace(os: "", platform: nil) == nil)
    }

    @Test func theHeadSaysTheStateAndTheVersion() {
        #expect(MachinePageWords.headLine(status: "Online", version: "0.31.0") == "Online · Agent Loops \(AgentsVersionWords.short("0.31.0"))")
        #expect(MachinePageWords.headLine(status: "Offline", version: nil) == "Offline")
    }

    @Test func theTilesSayCPUMemoryDiskAndWorking() {
        let usage = DaemonAPI.MachineUsage(cpuPercent: 38.4, cpuCount: 10, memoryUsed: 21 * 1024 * 1024 * 1024,
                                           memoryTotal: 36 * 1024 * 1024 * 1024)
        #expect(MachinePageWords.cpuTile(usage) == StatTileWords(key: "CPU", value: "38%", detail: "of 10 cores"))
        #expect(MachinePageWords.cpu(4.25) == "4.2%" || MachinePageWords.cpu(4.25) == "4.3%")
        #expect(MachinePageWords.memoryTile(usage) == StatTileWords(key: "Memory", value: "21 GB", detail: "of 36 GB"))
        #expect(MachinePageWords.cpuTile(nil).value == MachinePageWords.noValue)
        let low = disk(free: 214 * gb, total: 1000 * gb, level: .low)
        #expect(MachinePageWords.diskTile(low) == StatTileWords(key: "Disk", value: "214.0 GB free", detail: "of 1000.0 GB (21%)"))
        #expect(MachinePageWords.workingTile(MachineSessionCounts(working: 2, waiting: 1))
                == StatTileWords(key: "Working", value: "2", detail: "1 waits for you"))
        #expect(MachinePageWords.workingTile(MachineSessionCounts()).detail == "None waits for you")
    }

    #if canImport(Darwin)
    @Test(arguments: [Int64(0), 1, 1024, 21_937_881_088])
    func memoryUsesTheSystemMemoryStyle(bytes: Int64) {
        #expect(MachinePageWords.memory(bytes) == ByteCountFormatter.string(fromByteCount: bytes, countStyle: .memory))
    }
    #endif

    @Test func theDiskMeterTakesItsTintFromTheFoldersLines() {
        let ok = MachinePageWords.diskMeter(disk(free: 100 * gb, total: 1000 * gb, level: .ok))
        #expect(ok.level == .normal)
        #expect(abs(ok.fill - 0.9) < 0.001)
        #expect(MachinePageWords.diskMeter(disk(free: 214 * gb, total: 1000 * gb, level: .low)).level == .nearlyOut)
        let full = MachinePageWords.diskMeter(disk(free: 1 * gb, total: 1000 * gb, level: .critical))
        #expect(full.level == .out)
        #expect(full.left == "Almost full")
    }

    @Test func offlineIsABannerWithTheAgeNotACard() {
        #expect(MachineNeedCard.of(.offline) == nil)
        #expect(MachineNeedCard.of(.stopped) == nil)
        #expect(MachineNeedCard.of(nil) == nil)
        let now = Date()
        #expect(MachinePageWords.offlineBanner(name: "build-02", read: nil, now: now)
                == "build-02 is offline. It has said nothing since this window opened.")
        #expect(MachinePageWords.offlineBanner(name: "build-02", read: now.addingTimeInterval(-180), now: now)
            .hasPrefix("build-02 is offline. These are its last values, "))
    }

    @Test func eachNeedHasOneFix() {
        #expect(MachineNeedCard.of(.setupFailed)?.fix == .tryAgain)
        #expect(MachineNeedCard.of(.update)?.fixTitle == "Show Update")
        let low = disk(free: 10 * gb, total: 1000 * gb, level: .low)
        #expect(MachineNeedCard.of(.disk(low))?.fix == .showDisks)
        #expect(MachineNeedCard.of(.capacity(.near, [.disk]))?.fix == .showDisks)
        #expect(MachineNeedCard.of(.capacity(.full, []))?.fix == .showProcesses)
        let signIn = MachineNeedCard.of(.signIn(["Claude", "Codex"]))
        #expect(signIn?.fixTitle == "Sign In to Claude…")
        #expect(signIn?.working == "Signing in…")
        #expect(MachineNeedCard.of(.signIn([])) == nil)
    }

    @Test func aSettledCardSaysWhatChanged() {
        #expect(MachineNeedCard.of(.update)?.settled(name: "ci-runner-01") == "ci-runner-01 is up to date")
        #expect(MachineNeedCard.of(.setupFailed)?.settled(name: "build-01") == "build-01 is set up")
    }

    @Test func theFoldersAreTheProjectsOnly() {
        #expect(MachinePageWords.foldersTitle(project: "shop", isThisMac: true) == "Folders of shop on this Mac")
        #expect(MachinePageWords.foldersTitle(project: "shop", isThisMac: false) == "Folders of shop on this machine")
    }

    @Test func onlyTheProjectsFoldersOnThisMachineHaveNames() {
        let server = MachineRef(rawValue: "server")
        func folder(_ name: String, project: String?, host: MachineRef = .mac) -> DaemonAPI.FolderSummary {
            var summary = DaemonAPI.FolderSummary(
                folder: Folder(folder: URL(filePath: "/work/\(name)")), name: name,
                exists: true, lastActivityAt: .distantPast, counts: [:])
            summary.project = project
            summary.host = host
            return summary
        }

        let folders = [
            folder("app", project: "shop"),
            folder("docs", project: "shop", host: server),
            folder("tools", project: "tools"),
            folder("scratch", project: nil)
        ]
        let shop = MachinePageWords.folders(folders, on: .mac, project: .project("shop"))
        #expect(shop.named.map(\.name) == ["app"])
        #expect(shop.otherCount == 2)
        let tools = MachinePageWords.folders(folders, on: .mac, project: .project("tools"))
        #expect(tools.named.map(\.name) == ["tools"])
        #expect(tools.otherCount == 2)
        let elsewhere = MachinePageWords.folders(folders, on: server, project: .project("tools"))
        #expect(elsewhere.named.isEmpty)
        #expect(elsewhere.otherCount == 1)
        #expect(MachinePageWords.folders(folders, on: .mac, project: nil).named.isEmpty)
    }

    @Test func aMeterCanTakeTheLevelItsOwnerSets() {
        #expect(AllowanceMeterWords(title: "Disk", used: 0.5, left: "Low", level: .nearlyOut).level == .nearlyOut)
        #expect(AllowanceMeterWords(title: "Claude", used: 0.85, left: "15% left").level == .nearlyOut)
    }
}
