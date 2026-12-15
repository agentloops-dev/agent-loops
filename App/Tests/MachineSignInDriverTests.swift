import AgentsKitCore
import Testing
@testable import Agents

@Suite("Machine setup sign-in reads")
@MainActor
struct MachineSignInDriverTests {
    private let host = MachineRef(rawValue: "devbox")
    private let codex = RuntimeStatus(
        runtime: Runtime(id: "codex", name: "Codex", executable: "codex", arguments: []),
        availability: .needsSignIn(authMethods: [], fixCommand: nil))

    @Test func failedReadKeepsAnAttemptAndReportsTheReason() {
        let driver = MachineSignInDriver()
        #expect(driver.acceptRuntimeList(.success([codex]), on: host).map(\.id) == ["codex"])

        let refusal = JSONRPCError(code: -32000, message: "The machine did not answer.")
        #expect(driver.acceptRuntimeList(.failure(refusal), on: host).isEmpty)
        #expect(driver.listProblems[host] == refusal.message)

        #expect(driver.acceptRuntimeList(.success([codex]), on: host).isEmpty)
        #expect(driver.listProblems[host] == nil)
    }

    @Test func firstSuccessfulReadAfterFailureOffersSignIn() {
        let driver = MachineSignInDriver()
        let refusal = JSONRPCError(code: -32000, message: "The machine did not answer.")
        _ = driver.acceptRuntimeList(.failure(refusal), on: host)

        #expect(driver.acceptRuntimeList(.success([codex]), on: host).map(\.id) == ["codex"])
        #expect(driver.listProblems[host] == nil)
    }

    @Test func runtimeThatNeedsSignInAgainGetsAnotherAttempt() {
        let driver = MachineSignInDriver()
        _ = driver.acceptRuntimeList(.success([codex]), on: host)
        _ = driver.acceptRuntimeList(.success([]), on: host)

        #expect(driver.acceptRuntimeList(.success([codex]), on: host).map(\.id) == ["codex"])
    }
}
