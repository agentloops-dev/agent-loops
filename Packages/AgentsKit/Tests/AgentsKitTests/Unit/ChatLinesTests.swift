import Foundation
import Testing
@testable import AgentsKitCore

/// The words and sizes of the chat's Lines on the approved design (#8743).
@Suite("The chat's Lines")
struct ChatLinesTests {
    private func call(_ kind: String?, output: JSONValue? = nil) -> ToolCall {
        ToolCall(title: "x", kind: kind, rawOutput: output)
    }

    @Test func aRunSaysItsCountsByKindInTheOrderTheyCame() {
        let calls = [call("read"), call("search"), call("read"), call("execute"), call("read"), call("search"), call("read")]
        #expect(ChatLines.counts(calls) == "Read 4 files, searched 2 times, ran 1 command")
    }

    @Test func aKindItDoesNotKnowIsAToolUsed() {
        #expect(ChatLines.counts([call(nil), call("mcp"), call("edit")]) == "Used 2 tools, edited 1 file")
        #expect(ChatLines.counts([]) == "")
    }

    @Test func theExitCodeComesFromTheOutput() {
        #expect(ChatLines.exitCode(call("execute", output: .object(["exit_code": .int(1)]))) == 1)
        #expect(ChatLines.exitCode(call("execute", output: .object(["metadata": .object(["exitCode": .int(2)])]))) == 2)
        #expect(ChatLines.exitCode(call("execute", output: .string("ok"))) == nil)
    }

    @Test func aFailureSaysFailedAndItsExitCode() {
        #expect(ChatLines.callLine("Run swift test", failed: true, exitCode: 1) == "Failed: Run swift test · exit 1")
        #expect(ChatLines.callLine("Run swift test", failed: true, exitCode: nil) == "Failed: Run swift test")
        #expect(ChatLines.callLine("Run swift test", failed: false, exitCode: 1) == "Run swift test")
        #expect(ChatLines.outputLabel(exitCode: 0) == "Output · exit 0")
    }

    @Test func aWellOffersAllItsLinesOnlyPastWhatItShows() {
        let short = (1...14).map(String.init).joined(separator: "\n")
        let long = (1...120).map(String.init).joined(separator: "\n")
        #expect(ChatLines.wellHeight == 260)
        #expect(ChatLines.showAll(short) == nil)
        #expect(ChatLines.showAll(long) == "Show all 120 lines")
        #expect(ChatLines.lineCount("") == 0)
    }

    @Test func aDiffFoldsAfterFortyLines() {
        #expect(ChatLines.diffMore(40) == nil)
        #expect(ChatLines.diffMore(62) == "Show 22 more lines")
        #expect(ChatLines.diffShown(62, open: false) == 40)
        #expect(ChatLines.diffShown(62, open: true) == 62)
        #expect(ChatLines.diffRest(62, inChanges: true) == nil)
        let counts = ChatLines.diffCounts(added: 12, removed: 3)
        #expect(counts.added == "+12")
        #expect(counts.removed == "\u{2212}3")
    }

    /// #9164: Show all on a 3,000-line edit made one transcript row of every line, and the
    /// window did not answer for minutes. An open diff stops at 400 lines; the rest is in Changes.
    @Test func anOpenDiffStopsAtFourHundredLines() {
        #expect(ChatLines.diffMore(4000) == "Show 360 more lines")
        #expect(ChatLines.diffShown(4000, open: true) == 400)
        #expect(ChatLines.diffShown(400, open: true) == 400)
        #expect(ChatLines.diffRest(400, inChanges: true) == nil)
        #expect(ChatLines.diffRest(4000, inChanges: true) == "3600 more lines are in Changes")
        #expect(ChatLines.diffRest(4000, inChanges: false) == "3600 more lines are not shown")
        #expect(ChatLines.diffRest(401, inChanges: true) == "1 more line is in Changes")
    }

    @Test func aPlanSaysHowManyStepsAreDone() {
        let plan = Plan(entries: [PlanEntry(content: "a", status: .completed), PlanEntry(content: "b", status: .completed),
                                  PlanEntry(content: "c", status: .inProgress), PlanEntry(content: "d")])
        #expect(ChatLines.planDone(plan) == "2 of 4 done")
        #expect(ChatLines.planWindow(plan) == 0..<4)
        #expect(ChatLines.stepWord(.inProgress) == "Now")
    }

    @Test func aLongPlanShowsTheThreeDoneBeforeNow() {
        let entries = (0..<20).map { PlanEntry(content: "\($0)", status: $0 < 8 ? .completed : $0 == 8 ? .inProgress : .pending) }
        #expect(ChatLines.planWindow(Plan(entries: entries)) == 5..<17)
        // Near the end, the window keeps twelve steps.
        let late = (0..<20).map { PlanEntry(content: "\($0)", status: $0 < 19 ? .completed : .inProgress) }
        #expect(ChatLines.planWindow(Plan(entries: late)) == 8..<20)
    }
}
