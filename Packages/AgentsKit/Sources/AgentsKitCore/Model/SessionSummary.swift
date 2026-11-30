import Foundation

/// The working agent's last saved recap and its update time.
public struct SessionSummary: Codable, Hashable, Sendable {
    /// Two to four sentences, at most 600 characters; empty until the first is written.
    public var text: String
    /// When the text was written: the view's "Last update".
    public var at: Date?
    /// The turn that supplied the recap.
    public var throughTurn: UUID?
    public var state: State
    /// The model that wrote the text.
    public var model: String?

    public enum State: String, Codable, Hashable, Sendable {
        case writing, written, failed
    }

    public init(text: String, at: Date? = nil, throughTurn: UUID? = nil, state: State, model: String? = nil) {
        self.text = text
        self.at = at
        self.throughTurn = throughTurn
        self.state = state
        self.model = model
    }
}
