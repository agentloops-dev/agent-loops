import AgentsKitCore
import Foundation
import Testing
@testable import Agents

/// The full look reads the login items and the other copies off the main thread (#9817):
/// `SMAppService.status` and a LaunchServices search held the window 2 s.
@Suite("Host login status off the main thread")
struct HostLoginStatusTests {
    @MainActor
    @Test("Work given to offMain runs on a thread that is not the main one")
    func offMainLeavesTheMainThread() async {
        #expect(pthread_main_np() != 0)
        let onMain = await LocalServices.offMain { pthread_main_np() != 0 }
        #expect(!onMain)
    }

    @MainActor
    @Test("Both login statuses come back from the main actor, as each job has it")
    func loginStatusesFromTheMainActor() async {
        let root = FileManager.default.temporaryDirectory.appendingPathComponent("host-login-\(UUID().uuidString)")
        let paths = HostPaths(environment: [StoreLocations.rootVariable: root.path])
        #expect(paths.scratch)
        let logins = await LocalServices(paths: paths).loginStatuses()
        #expect(logins.control == .scratch)
        #expect(logins.daemon == .scratch)
    }
}
