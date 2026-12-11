import Foundation
import Testing
@testable import AgentsKitCore

/// The connector row (#8588, #9290): a health icon, the name and its kind, the health line, one action. "Needs a secret"
/// is yellow, because it waits for the person.
@Suite("Connector row")
struct ConnectorRowTests {
    private func server(_ check: DaemonAPI.MCPCheckState, error: String? = nil, folder: String? = "/w/shop") -> DaemonAPI.MCPServerHealth {
        DaemonAPI.MCPServerHealth(name: "linear", folder: folder, transport: .http, check: check, lastError: error, tools: 41)
    }

    @Test func eachStateHasItsIconAndOneAction() {
        let cases: [(DaemonAPI.MCPCheckState, MCPHealthWords.Mark, MCPHealthWords.Action?)] = [
            (.answered, .ok, nil),
            (.checking, .checking, nil),
            (.failed, .warning, .tryAgain),
            (.missingSecret, .needsYou, .setSecret),
            (.signIn, .warning, .signIn),
            (.waiting, .quiet, .open),
            (.unchecked, .quiet, nil),
            (.oldTransport, .quiet, nil),
        ]
        for (check, mark, action) in cases {
            #expect(MCPHealthWords.mark(server(check)) == mark, "\(check)")
            #expect(MCPHealthWords.action(server(check)) == action, "\(check)")
        }
        #expect(MCPHealthWords.icon(.needsYou) == "hand.raised")
        #expect(MCPHealthWords.icon(.checking) == nil)
        #expect(MCPHealthWords.markLabel(.needsYou) == "Needs you")
    }

    @Test func theHealthLineSaysWhyItFailed() {
        #expect(MCPHealthWords.healthLine(server(.answered)) == "Answered · 41 tools")
        #expect(MCPHealthWords.healthLine(server(.failed, error: "timed out after 10 s")) == "Didn't answer: timed out after 10 s")
        #expect(MCPHealthWords.healthLine(server(.failed)) == "Didn't answer")
    }

    @Test func theActionsWordsAndWhereTheyGo() {
        #expect(MCPHealthWords.Action.setSecret.title == "Set Secret…")
        #expect(MCPHealthWords.Action.tryAgain.title == "Try Again")
        #expect(MCPHealthWords.Action.setSecret.help(folder: true) == "Set the secret it needs in Project Settings ▸ Connectors")
        #expect(MCPHealthWords.Action.open.help(folder: false) == "Approve it in Settings ▸ Agent Configuration ▸ Connectors")
    }

    @Test func aHostedConnectorHasNoActionAndSaysWhatItsCopyDoes() {
        var hosted = server(.unchecked)
        hosted.hosted = true
        #expect(MCPHealthWords.mark(hosted) == .quiet)
        #expect(MCPHealthWords.action(hosted) == nil)
    }
}
