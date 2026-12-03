import Foundation
import Testing
@testable import AgentsKitCore

/// Add a Machine… and Where agents run (#2131): the name it takes and the slot's words. The web
/// page's addMachine.test.mjs is the same.
@Suite("Add a Machine")
struct AddMachineTests {
    @Test func aNameIsLettersDigitsAndDashes() {
        #expect(AddMachine.validName("build-2"))
        #expect(AddMachine.validName(" devbox "))
        #expect(!AddMachine.validName("2-build"))
        #expect(!AddMachine.validName("build 2"))
        #expect(!AddMachine.validName(""))
        #expect(!AddMachine.validName(String(repeating: "b", count: 64)))
    }

    @Test func whereAgentsRunSaysWhatElseIsYours() {
        #expect(WhereAgentsRun.line(others: [], providers: []) == "Agents run where this folder is.")
        #expect(WhereAgentsRun.line(others: ["devbox", "build-2"], providers: ["Docker"])
            == "Agents run where this folder is. Your other machines: devbox, build-2. Providers: Docker.")
        #expect(WhereAgentsRun.title(onThisMac: true, hostName: "alex-mbp") == "This Mac")
        #expect(WhereAgentsRun.title(onThisMac: false, hostName: "devbox") == "devbox")
    }
}
