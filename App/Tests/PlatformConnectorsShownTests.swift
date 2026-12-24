import AgentsKitCore
import Testing
@testable import Agents

@Suite("Platform connectors shown (#10483)")
struct PlatformConnectorsShownTests {
    private func shown(admin: Bool = true, project: String? = "p", repository: String? = "o/r",
                       forge: DaemonAPI.ConnectionProvider? = nil, host: Set<String> = PlatformConnectorsShownTests.all,
                       plane: Set<String> = PlatformConnectorsShownTests.all)
        -> PlatformConnectorsShown {
        PlatformConnectorsShown(isAdmin: admin, project: project, repository: repository, forge: forge,
                                hostHas: { host.contains($0) }, planeHas: { plane.contains($0) })
    }

    static let all: Set<String> = [Capability.connectorsGithubPlatform1, Capability.connectorsSlackPlatform1,
                                           Capability.connectorsWhatsappPlatform1]

    @Test func adminWithEverythingSeesAllThree() {
        let s = shown()
        #expect(s.github && s.slack && s.whatsApp)
    }

    @Test func memberOrNoProjectSeesNone() {
        #expect(!shown(admin: false).any)
        #expect(!shown(project: nil).any)
    }

    @Test func githubNeedsARepositoryAndTheGitHubForge() {
        #expect(!shown(repository: nil).github)
        #expect(!shown(forge: .gitlab).github)
        #expect(shown(repository: nil).slack)
    }

    @Test func bothHostAndPlaneMustKnowTheConnector() {
        #expect(!shown(host: [Capability.connectorsSlackPlatform1]).github)
        #expect(!shown(plane: []).any)
        #expect(shown(host: [Capability.connectorsSlackPlatform1], plane: Self.all).slack)
    }
}
