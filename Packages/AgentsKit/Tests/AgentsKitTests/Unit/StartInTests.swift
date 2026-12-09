import Foundation
import Testing
@testable import AgentsKitCore

/// Start in (⌃⌘P, #8746): the project's folders as headers, their machines as rows.
@Suite("Start in")
struct StartInTests {
    private let build01 = MachineRef(rawValue: "build-01")
    private let build02 = MachineRef(rawValue: "build-02")

    private func summary(_ path: String, host: MachineRef = .mac) -> DaemonAPI.FolderSummary {
        let url = URL(filePath: path)
        var summary = DaemonAPI.FolderSummary(folder: Folder(folder: url), name: url.lastPathComponent,
                                               exists: true, lastActivityAt: Date(timeIntervalSince1970: 0), counts: [:])
        summary.host = host
        summary.project = "shop"
        return summary
    }

    private func folders(_ summaries: [DaemonAPI.FolderSummary]) -> [StartIn.Folder] {
        StartIn.folders(summaries, machine: { $0 == .mac ? "This Mac" : $0.rawValue },
                        isOffline: { $0 == build02 }, home: "/Users/me")
    }

    @Test func foldersAreHeadersAndTheirMachinesRows() throws {
        let listed = folders([summary("/Users/me/code/shop/web"), summary("/srv/shop/api", host: build01),
                              summary("/srv/shop/web", host: build01), summary("/srv/shop/docs", host: build02)])
        try #require(listed.map(\.name) == ["web", "api", "docs"])
        let web = listed[0], docs = listed[2] // index-ok: three names required above
        #expect(web.rows.map(\.machine) == ["This Mac", "build-01"])
        #expect(web.rows.map(\.path) == ["~/code/shop/web", "/srv/shop/web"])
        #expect(web.rows.map(\.icon) == ["laptopcomputer", "server.rack"])
        #expect(docs.rows.map(\.isOffline) == [true])
        #expect(StartIn.hasMenu(listed))
    }

    @Test func oneFolderOnOneMachineHasNoMenu() {
        let listed = folders([summary("/Users/me/code/shop/web")])
        #expect(!StartIn.hasMenu(listed))
        #expect(!StartIn.hasMenu([]))
        // The same folder on a second machine is a second place to start.
        #expect(StartIn.hasMenu(folders([summary("/Users/me/code/shop/web"), summary("/srv/web", host: build01)])))
    }

    @Test func archivedFoldersAndRepeatsAreLeftOut() throws {
        var archived = summary("/srv/shop/old", host: build01)
        archived.folder.archivedAt = Date()
        let web = summary("/Users/me/code/shop/web")
        let listed = folders([web, web, archived])
        let only = try #require(listed.first)
        #expect(listed.map(\.name) == ["web"])
        #expect(only.rows.count == 1)
    }

    @Test func theChosenRowIsFound() throws {
        let listed = folders([summary("/Users/me/code/shop/web"), summary("/srv/shop/api", host: build01)])
        let found = try #require(StartIn.row(FolderKey(host: build01, folder: URL(filePath: "/srv/shop/api")), in: listed))
        #expect(found.folder.name == "api")
        #expect(found.row.machine == "build-01")
        #expect(StartIn.row(nil, in: listed) == nil)
    }

    @Test func thePillDropsTheMachineWhenNarrowAndItsHelpTagHasAll() {
        #expect(StartIn.title(folder: "web", machine: "This Mac", isNarrow: false) == "web · This Mac")
        #expect(StartIn.title(folder: "web", machine: "This Mac", isNarrow: true) == "web")
        let row = StartIn.Row(key: FolderKey(folder: URL(filePath: "/Users/me/web")), machine: "This Mac",
                              path: "~/web", isOffline: false)
        #expect(StartIn.help(folder: "web", row: row, hasMenu: true) == "Starts in web on This Mac, ~/web. Start in… (⌃⌘P)")
        #expect(StartIn.help(folder: "web", row: row, hasMenu: false) == "Starts in web on This Mac, ~/web")
    }

    @Test func voiceOverSaysTheStateOfARow() {
        let row = StartIn.Row(key: FolderKey(folder: URL(filePath: "/a")), machine: "This Mac", path: "/a", isOffline: false)
        let off = StartIn.Row(key: FolderKey(host: build02, folder: URL(filePath: "/a")), machine: "build-02",
                              path: "/a", isOffline: true)
        #expect(StartIn.spoken(folder: "web", row: row, isChosen: true) == "web, This Mac, selected")
        #expect(StartIn.spoken(folder: "docs", row: off, isChosen: false) == "docs, build-02 offline, dimmed")
    }

    @Test func onlyThisMacsPathsStartAtHome() {
        #expect(StartIn.path(URL(filePath: "/Users/me/web"), on: .mac, home: "/Users/me") == "~/web")
        #expect(StartIn.path(URL(filePath: "/Users/me"), on: .mac, home: "/Users/me/") == "~")
        #expect(StartIn.path(URL(filePath: "/Users/meg/web"), on: .mac, home: "/Users/me") == "/Users/meg/web")
        #expect(StartIn.path(URL(filePath: "/Users/me/web"), on: build01, home: "/Users/me") == "/Users/me/web")
    }
}
