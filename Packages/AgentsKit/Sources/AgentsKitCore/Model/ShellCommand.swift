import Foundation

/// Run a shell command from a reply (#1533): which code blocks are commands, what is typed
/// into the session's shell for one, and what the shell printed after it, for Tell the Agent.
public enum ShellCommand {
    /// The fence tags of a shell's commands. `console` and `shell-session` are a shell's
    /// screen: the lines at a prompt are the commands, the rest is what they printed.
    private static let tags: Set<String> = ["sh", "bash", "zsh", "shell", "console", "shell-session"]
    private static let screens: Set<String> = ["console", "shell-session"]
    private static let prompts = ["$ ", "% ", "# "]

    /// The command a code block runs, or nil when the block is not a shell's or holds none.
    public static func runnable(tag: String?, text: String) -> String? {
        guard let tag = tag?.lowercased().split(separator: " ").first.map(String.init),
              tags.contains(tag) else { return nil }
        var lines = text.split(separator: "\n", omittingEmptySubsequences: false).map(String.init)
        if screens.contains(tag) {
            lines = lines.compactMap { line in
                prompts.first { line.hasPrefix($0) }.map { String(line.dropFirst($0.count)) }
            }
        }
        let command = lines.joined(separator: "\n").trimmingCharacters(in: .whitespacesAndNewlines)
        return command.isEmpty ? nil : command
    }

    /// What is typed into the shell for `command`: each line ends with Return. For a shell
    /// it knows (`program`, the host's word for it), its last line also asks the shell to
    /// print the exit status as an escape sequence the screen does not show (#9029), on the
    /// same line, so a command that reads what is typed does not read it.
    public static func typed(_ command: String, program: String? = nil) -> Data {
        var lines = command.components(separatedBy: "\n")
        // A heredoc's last line is its end word, which must stay alone on its line.
        if let ask = statusRequest(program), !command.contains("<<"), let last = lines.last, canEnd(last) {
            lines[lines.count - 1] = last + "; " + ask
        }
        return Data((lines.joined(separator: "\r") + "\r").utf8)
    }

    /// The OSC that carries an exit status: ESC ] 1533 ; <status> BEL. An own number, so no
    /// terminal acts on it; `tail` takes it out of what the agent is sent.
    private static let statusOSC = "\u{1B}]1533;"

    /// The command that prints the status, in the shell's words; nil for a shell this does
    /// not know, whose status the app then does not claim.
    private static func statusRequest(_ program: String?) -> String? {
        let name = program?.split(separator: "/").last.map { $0.lowercased() }
        let variable: String
        switch name {
        case "sh", "bash", "zsh", "dash", "ksh", "mksh", "yash": variable = "$?"
        case "fish", "csh", "tcsh": variable = "$status"
        default: return nil
        }
        return #"printf '\033]1533;%s\007' "\#(variable)""#
    }

    /// Whether `; …` can follow this line and still run after the whole command: not after
    /// a comment, a line that goes on, or one that already ends a list.
    private static func canEnd(_ line: String) -> Bool {
        let trimmed = line.trimmingCharacters(in: .whitespaces)
        guard let end = trimmed.last, !trimmed.contains("#") else { return false }
        return !"\\&|;({".contains(end)
    }

    /// The last exit status the shell reported after a command run from a reply, or nil
    /// when it has reported none (it is still running, or the shell is one this does not ask).
    public static func status(in data: Data) -> Int? {
        let text = String(decoding: data, as: UTF8.self)
        guard let start = text.range(of: statusOSC, options: .backwards),
              let end = text[start.upperBound...].firstIndex(of: "\u{07}") else { return nil }
        return Int(text[start.upperBound..<end])
    }

    /// The last `lines` lines a shell printed, as text: escape sequences out, a line
    /// written over after a carriage return as it ends up, trailing blank lines out.
    public static func tail(_ data: Data, lines: Int = 40) -> String {
        let text = String(decoding: data, as: UTF8.self)
        var out: [String] = []
        var line = ""
        var chars = Array(text.unicodeScalars)[...]
        while let c = chars.popFirst() {
            switch c {
            case "\u{1B}":
                // CSI: ESC [ … a final byte. OSC: ESC ] … BEL or ESC \. Others: one more.
                guard let kind = chars.popFirst() else { break }
                if kind == "[" {
                    while let next = chars.popFirst(), !(0x40...0x7E).contains(next.value) {}
                } else if kind == "]" {
                    while let next = chars.popFirst() {
                        if next == "\u{07}" { break }
                        if next == "\u{1B}" { _ = chars.popFirst(); break }
                    }
                }
            case "\n":
                out.append(line)
                line = ""
            case "\r":
                // A CR before a LF ends the line; alone, what follows writes over it.
                if chars.first != "\n" { line = "" }
            case "\t":
                line.unicodeScalars.append(c)
            default:
                if c.value >= 0x20, c.value != 0x7F { line.unicodeScalars.append(c) }
            }
        }
        out.append(line)
        while out.last?.trimmingCharacters(in: .whitespaces).isEmpty == true { out.removeLast() }
        var kept = Array(out.suffix(lines))
        while kept.first?.trimmingCharacters(in: .whitespaces).isEmpty == true { kept.removeFirst() }
        return kept.joined(separator: "\n")
    }

    /// What Tell the Agent sends: the command, the end of what it printed, and what its exit
    /// status says (#9029). It says the command failed only when the shell reported a
    /// status other than 0.
    public static func report(command: String, printed: String, status: Int?) -> String {
        let output = printed.isEmpty ? "(It printed nothing.)" : "```\n\(printed)\n```"
        return "I ran this command in this session's shell:\n\n```sh\n\(command)\n```\n\n"
            + "The end of what it printed:\n\n\(output)\n\n\(outcome(status))"
    }

    /// The last line of the report, from the exit status.
    static func outcome(_ status: Int?) -> String {
        switch status {
        case 0?: "It worked: the shell reported exit status 0."
        case let status?: "It did not work: the shell reported exit status \(status). Find the cause and fix it."
        case nil: "The shell has not reported an exit status, so I do not know if it worked."
        }
    }
}
