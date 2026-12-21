import Foundation

/// What wrote an agent reply (#10035): the runtime, the model and the effort, as the daemon
/// recorded them with the reply. A reply recorded before has none, and shows nothing.
public struct ReplyWriter: Codable, Hashable, Sendable {
    public var runtimeID: String?
    public var model: String?
    public var effort: String?

    public init(runtimeID: String? = nil, model: String? = nil, effort: String? = nil) {
        self.runtimeID = runtimeID
        self.model = Self.clean(model)
        self.effort = Self.clean(effort)
        self.runtimeID = Self.clean(runtimeID)
    }

    private static func clean(_ value: String?) -> String? {
        guard let value = value?.trimmingCharacters(in: .whitespacesAndNewlines), !value.isEmpty else { return nil }
        return value
    }

    /// Nothing is known, so nothing is drawn.
    public var isEmpty: Bool { model == nil && effort == nil }

    /// The reply's quiet line: "Opus 5.5 · high", or what part of it is known.
    public var label: String { [model, effort].compactMap { $0 }.joined(separator: " · ") }

    /// The help tag: the full names.
    public var help: String {
        var parts: [String] = []
        if let model { parts.append("Model: \(model)") }
        if let effort { parts.append("Effort: \(effort)") }
        if let runtimeID { parts.append("Runtime: \(runtimeID)") }
        return parts.joined(separator: "\n")
    }

    /// The divider's words when this writer follows `previous`, or nil when the model and the
    /// effort are the same (a change of runtime alone, with the same model, says nothing).
    public func changeWords(from previous: ReplyWriter) -> String? {
        guard !isEmpty, !previous.isEmpty, model != previous.model || effort != previous.effort else { return nil }
        switch (model, effort) {
        case let (model?, effort?): return "Model changed to \(model), effort \(effort)"
        case let (model?, nil): return "Model changed to \(model)"
        case let (nil, effort?): return "Effort changed to \(effort)"
        case (nil, nil): return nil
        }
    }

    /// Whether a note is the divider `changeWords` makes.
    public static func isChangeWords(_ text: String) -> Bool {
        text.hasPrefix("Model changed to ") || text.hasPrefix("Effort changed to ")
    }

    /// The writer in the wire's `agentMessage` payload.
    static func read(_ payload: JSONValue) -> ReplyWriter? {
        let writer = ReplyWriter(runtimeID: payload["runtimeID"]?.stringValue,
                                 model: payload["model"]?.stringValue,
                                 effort: payload["effort"]?.stringValue)
        return writer.model == nil && writer.effort == nil && writer.runtimeID == nil ? nil : writer
    }
}
