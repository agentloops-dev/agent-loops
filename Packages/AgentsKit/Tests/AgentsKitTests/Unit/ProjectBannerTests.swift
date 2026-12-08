import Foundation
import Testing
@testable import AgentsKitCore

/// Notifications with one main window per project (#8735): the subtitle, the group in
/// Notification Centre, and which banners keep their quick answers.
@Suite("Project banners")
struct ProjectBannerTests {
    private let api = FolderKey(folder: URL(filePath: "/tmp/work/api"))

    @Test func theSubtitleIsProjectAndFolder() {
        let banner = ProjectBanner.project(.project("p1"), name: "shop", folder: "shop-api")
        #expect(banner.subtitle == "shop · shop-api")
        #expect(banner.owner == .project(.project("p1")))
    }

    @Test func aFolderInNoProjectSaysTheFolderAlone() {
        #expect(ProjectBanner.project(.folder(api), name: nil, folder: "api").subtitle == "api")
        #expect(ProjectBanner.project(.project("p1"), name: "  ", folder: "api").subtitle == "api")
        #expect(ProjectBanner.project(.project("p1"), name: "api", folder: "api").subtitle == "api")
    }

    @Test func notificationCentreGroupsByProject() {
        let one = ProjectBanner.project(.project("p1"), name: "shop", folder: "shop")
        let other = ProjectBanner.project(.project("p1"), name: "shop", folder: "shop-api")
        #expect(one.thread == other.thread)
        #expect(one.thread != ProjectBanner.project(.project("p2"), name: "docs", folder: "docs").thread)
        #expect(one.thread != ProjectBanner.project(.folder(api), name: nil, folder: "api").thread)
    }

    @Test func machineAndAccountCardsSayWhoseTheyAre() throws {
        let machine = try #require(ProjectBanner.notProject(token: "notice:disk:/System/Volumes/Data"))
        #expect(machine.owner == .machines)
        #expect(machine.subtitle == "Your machines")
        let account = try #require(ProjectBanner.notProject(token: "notice:budget:b1#reached@2026-12-08T00:00:00Z"))
        #expect(account.owner == .account)
        #expect(account.subtitle == "Your account")
        #expect(machine.thread != account.thread)
        #expect(ProjectBanner.notProject(token: "permission:\(UUID().uuidString)") == nil)
        #expect(ProjectBanner.notProject(token: "notice:\(UUID().uuidString)") == nil)
    }

    @Test func onlyAQuestionKeepsItsQuickAnswers() {
        #expect(ProjectBanner.keepsAnswers(.elicitation))
        for kind in [Need.Kind.permission, .request, .report, .guardedChange, .notice] {
            #expect(!ProjectBanner.keepsAnswers(kind))
        }
    }
}
