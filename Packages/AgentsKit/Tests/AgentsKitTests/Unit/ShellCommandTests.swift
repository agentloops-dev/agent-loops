import Foundation
import Testing
@testable import AgentsKitCore

/// Run a shell command from a reply (#1533): which blocks run, what is typed, and what Tell
/// the Agent says the shell printed.
@Suite("Shell commands in replies")
struct ShellCommandTests {
    @Test func aShellBlockIsItsCommand() {
        #expect(ShellCommand.runnable(tag: "bash", text: "swift test\n") == "swift test")
        #expect(ShellCommand.runnable(tag: "SH", text: "cd Web\nnpm test") == "cd Web\nnpm test")
        #expect(ShellCommand.runnable(tag: "zsh title=run", text: "make") == "make")
    }

    @Test func otherBlocksAndEmptyOnesDoNotRun() {
        #expect(ShellCommand.runnable(tag: "swift", text: "print(1)") == nil)
        #expect(ShellCommand.runnable(tag: nil, text: "ls") == nil)
        #expect(ShellCommand.runnable(tag: "bash", text: "  \n") == nil)
    }

    @Test func aConsoleRunsOnlyWhatWasTypedAtAPrompt() {
        let screen = "$ git status\nOn branch main\n% swift build\nBuild complete!"
        #expect(ShellCommand.runnable(tag: "console", text: screen) == "git status\nswift build")
        #expect(ShellCommand.runnable(tag: "console", text: "nothing typed") == nil)
    }

    @Test func eachLineIsTypedWithReturn() {
        #expect(ShellCommand.typed("cd Web\nnpm test") == Data("cd Web\rnpm test\r".utf8))
    }

    @Test func aKnownShellIsAskedForTheExitStatusOnTheLastLine() {
        let zsh = String(decoding: ShellCommand.typed("cd Web\nnpm test", program: "zsh"), as: UTF8.self)
        #expect(zsh == "cd Web\rnpm test; printf '\\033]1533;%s\\007' \"$?\"\r")
        let fish = String(decoding: ShellCommand.typed("make", program: "/opt/homebrew/bin/fish"), as: UTF8.self)
        #expect(fish == "make; printf '\\033]1533;%s\\007' \"$status\"\r")
    }

    @Test func noStatusIsAskedWhereItWouldChangeTheCommand() {
        for command in ["make # build", "cat <<EOF\nhi\nEOF", "sleep 9 &", "ls |", "a &&", "ls \\", "true;"] {
            #expect(!String(decoding: ShellCommand.typed(command, program: "bash"), as: UTF8.self).contains("1533"))
        }
        // An unknown shell, or an older host that does not say, is not asked.
        #expect(ShellCommand.typed("make", program: "nu") == Data("make\r".utf8))
        #expect(ShellCommand.typed("make", program: nil) == Data("make\r".utf8))
    }

    @Test func theStatusIsReadFromWhatTheShellPrinted() {
        #expect(ShellCommand.status(in: Data("ok\r\n\u{1B}]1533;0\u{07}% ".utf8)) == 0)
        #expect(ShellCommand.status(in: Data("\u{1B}]1533;0\u{07}\u{1B}]1533;127\u{07}".utf8)) == 127)
        // The echo of what was typed holds the request as text, not the escape.
        #expect(ShellCommand.status(in: Data("make; printf '\\033]1533;%s\\007' \"$?\"\r\n".utf8)) == nil)
        #expect(ShellCommand.status(in: Data("still running".utf8)) == nil)
        #expect(ShellCommand.tail(Data("done\r\n\u{1B}]1533;0\u{07}".utf8)) == "done")
    }

    @Test func theTailIsPlainTextAndBounded() {
        let printed = "\r\n\u{1B}]0;title\u{07}\u{1B}[1;31merror:\u{1B}[0m it broke\r\n"
            + "50%\r100%\r\n" + (1...50).map { "line \($0)" }.joined(separator: "\r\n") + "\r\n\r\n"
        let tail = ShellCommand.tail(Data(printed.utf8), lines: 3)
        #expect(tail == "line 48\nline 49\nline 50")
        let all = ShellCommand.tail(Data(printed.utf8), lines: 100)
        #expect(all.hasPrefix("error: it broke\n100%\nline 1\n"))
    }

    @Test func theReportHasTheCommandAndWhatItPrinted() {
        let report = ShellCommand.report(command: "make", printed: "error: no rule", status: 2)
        #expect(report.contains("```sh\nmake\n```"))
        #expect(report.contains("```\nerror: no rule\n```"))
        #expect(ShellCommand.report(command: "true", printed: "", status: 0).contains("(It printed nothing.)"))
    }

    /// #9029: a command that passed is not reported as failed.
    @Test func exitZeroSaysItWorked() {
        let report = ShellCommand.report(command: "swift test", printed: "All tests passed", status: 0)
        #expect(report.hasSuffix("It worked: the shell reported exit status 0."))
        #expect(!report.contains("did not work"))
        #expect(!report.contains("fix it"))
    }

    @Test func anotherStatusSaysItFailedAndNamesTheStatus() {
        let report = ShellCommand.report(command: "make", printed: "error: no rule", status: 2)
        #expect(report.hasSuffix("It did not work: the shell reported exit status 2. Find the cause and fix it."))
    }

    @Test func noStatusClaimsNeither() {
        let report = ShellCommand.report(command: "make", printed: "building", status: nil)
        #expect(report.hasSuffix("The shell has not reported an exit status, so I do not know if it worked."))
        #expect(!report.contains("did not work"))
    }

    @Test func sharedTellAgentActionBuildsTheReportFromRecentShellOutput() {
        let passed = ShellCommandActions.report("true", recent: Data("ok\r\n\u{1B}]1533;0\u{07}".utf8))
        #expect(passed == ShellCommand.report(command: "true", printed: "ok", status: 0))
        let failed = ShellCommandActions.report("make", recent: Data("error: no rule\r\n\u{1B}]1533;2\u{07}".utf8))
        #expect(failed == ShellCommand.report(command: "make", printed: "error: no rule", status: 2))
        let unknown = ShellCommandActions.report("make", recent: Data("error: no rule\n".utf8))
        #expect(unknown == ShellCommand.report(command: "make", printed: "error: no rule", status: nil))
        #expect(ShellCommandActions.report("true", recent: Data()).contains("(It printed nothing.)"))
        #expect(ShellCommandActions.unavailableMessage == "The session's shell did not start, so the command did not run.")
    }
}
