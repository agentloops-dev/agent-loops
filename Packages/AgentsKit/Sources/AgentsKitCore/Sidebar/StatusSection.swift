import Foundation

/// Status (#8774, epic #8769): a project's window has the project's group (Connectors,
/// Events); Welcome has the App-wide group (Runtimes and allowances, Secrets,
/// Accounts, Environment, Your connectors). The Status dot is on Welcome: a runtime that does
/// not work or a low allowance, with its reason on a row in words.
public enum StatusSection {
    /// The project group's rows, in order.
    public static let connectors = "Connectors"
    public static let events = "Events"
    public static let projectPages = [connectors, events]

    /// The App-wide group's first row and its page's title.
    public static let runtimes = "Runtimes and allowances"

    /// The Connectors row's grey line: "3 connectors, 1 not answering", or "No connectors yet".
    public static func connectorWords(_ tally: String?) -> String { tally ?? "No connectors yet" }
}
