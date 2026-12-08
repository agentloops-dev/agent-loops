import Foundation

/// The organisation's cost centres (#5520), as `reports/costCentres` gives them: what the
/// Mac's Charge to pill names when nothing more exact is chosen (#8970). Only the fields
/// it reads; the rest of the object is the web's Settings ▸ Cost Centres.
public extension DaemonAPI {
    struct CostCentres: Codable, Sendable, Hashable {
        public var centres: [CostCentre]
        public var rules: [CostCentreRule]

        public init(centres: [CostCentre] = [], rules: [CostCentreRule] = []) {
            self.centres = centres
            self.rules = rules
        }
    }

    struct CostCentre: Codable, Sendable, Hashable {
        public var id: String
        public var name: String

        public init(id: String, name: String) {
            self.id = id
            self.name = name
        }
    }

    /// From the UTC day `from` on, the work whose feature, project or person is `value` goes
    /// to `centre`; an empty centre ends the rule before it.
    struct CostCentreRule: Codable, Sendable, Hashable {
        public var from: String
        /// `feature`, `project` or `person`.
        public var match: String
        public var value: String
        public var centre: String

        public init(from: String, match: String, value: String, centre: String) {
            self.from = from
            self.match = match
            self.value = value
            self.centre = centre
        }
    }
}

public extension DaemonAPI.CostCentres {
    /// The centre of work on `day` (a UTC day, 2006-01-02) with this feature label, project
    /// id and person id: the rule of that day for its feature, else its project, else its
    /// person, as the control plane's `spendreport.Resolver.Centre` does. Nil is no centre.
    func centre(on day: String, feature: String?, project: String?, person: String? = nil) -> DaemonAPI.CostCentre? {
        for (match, value) in [("feature", feature), ("project", project), ("person", person)] {
            guard let value, !value.isEmpty else { continue }
            // The last rule from on or before the day; of two on one day, the later in the list.
            let id = rules.enumerated()
                .filter { $0.element.match == match && $0.element.value == value && $0.element.from <= day }
                .max { ($0.element.from, $0.offset) < ($1.element.from, $1.offset) }?
                .element.centre ?? ""
            if !id.isEmpty {
                return centres.first { $0.id == id } ?? DaemonAPI.CostCentre(id: id, name: id)
            }
        }
        return nil
    }

    /// The name of the centre a new session in `project` with `labels` is charged to on
    /// `date` (#8970): its feature label's rule, else its project's. The person's rule is left
    /// out: a client does not know its person's control plane id. Nil is none.
    func chargeName(project: String?, labels: [String], at date: Date = Date()) -> String? {
        centre(on: Self.day(of: date), feature: labels.first { $0.hasPrefix("feature:") }, project: project)?.name
    }

    /// Today's UTC day, as the rules write it.
    static func day(of date: Date) -> String {
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = TimeZone(identifier: "UTC")!
        let parts = calendar.dateComponents([.year, .month, .day], from: date)
        return String(format: "%04d-%02d-%02d", parts.year ?? 0, parts.month ?? 0, parts.day ?? 0)
    }
}
