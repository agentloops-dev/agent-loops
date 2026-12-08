import Foundation

/// Every sentence the pool shows, in one place, so the Mac and the phone say the same
/// thing about the same allowance (052).
public enum PoolWords {
    public static func runtimeName(_ runtimeID: String) -> String {
        RuntimeCatalog.runtime(id: runtimeID)?.name ?? runtimeID
    }

    /// "07:00" today, "Tue 07:00" within the week, a date after that. In the person's
    /// own time zone.
    public static func time(_ date: Date, now: Date, calendar: Calendar = .current) -> String {
        // The person's own clock: 24-hour or with AM/PM, as the Mac is set.
        let clock = date.formatted(date: .omitted, time: .shortened)
        if calendar.isDate(date, inSameDayAs: now) { return clock }
        if date.timeIntervalSince(now) < 6 * 86400 {
            return "\(date.formatted(.dateTime.weekday(.abbreviated))) \(clock)"
        }
        return date.formatted(.dateTime.day().month(.abbreviated))
    }

    /// How long, in the largest whole unit: "under a minute", "1 minute", "3 hours", "2 days".
    /// The web's `span` in Web/src/model/runtimes.ts says the same (#7959).
    public static func span(_ seconds: TimeInterval) -> String {
        let s = max(0, seconds)
        let (count, unit): (Int, String) = s >= 86400 ? (Int(s / 86400), "day")
            : s >= 3600 ? (Int(s / 3600), "hour")
            : s >= 60 ? (Int(s / 60), "minute")
            : (0, "")
        guard count > 0 else { return "under a minute" }
        return "\(count) \(unit)\(count == 1 ? "" : "s")"
    }

    /// "for 2 days", after "Out": how long since it went out, so a day ago never reads as today (#7959).
    public static func outFor(_ since: Date, now: Date) -> String {
        "for \(span(now.timeIntervalSince(since)))"
    }

    /// "checking again in 3 hours", or "check was due 2 hours ago" once that time has passed (#7959).
    public static func checking(_ retry: Date, now: Date) -> String {
        retry > now ? "checking again in \(span(retry.timeIntervalSince(now)))"
            : "check was due \(span(now.timeIntervalSince(retry))) ago"
    }

    /// The state line on the Pool page (US3).
    public static func state(_ state: AllowanceState, now: Date) -> String {
        switch state.current(now: now) {
        case .available:
            return "Available"
        case .rateLimited(let until):
            return "Rate limited · trying again at \(time(until, now: now))"
        case .out(let until?, let retry?, let why):
            return "Out · reset \(time(until, now: now)) · \(checking(retry, now: now))"
                + whyPhrase(why)
        case .out(let until?, nil, let why):
            return "Out · reset \(time(until, now: now))" + whyPhrase(why)
        case .out(nil, let retry?, .creditUsedUp):
            return "Credit used up · \(checking(retry, now: now))"
        case .out(nil, let retry?, let why):
            return "Out \(outFor(state.since, now: now)) · \(checking(retry, now: now))"
                + whyPhrase(why)
        case .out(nil, nil, .creditExpired):
            return "Free credit expired"
        case .out(nil, nil, .creditUsedUp):
            return "Credit used up"
        case .out(nil, nil, let why):
            return "Out \(outFor(state.since, now: now))" + whyPhrase(why)
        }
    }

    /// Why an allowance is out, after the times. The words are the event catalogue's.
    /// A line that already says "Credit used up" or "Free credit expired" does not add them again.
    private static func whyPhrase(_ why: AllowanceState.OutReason) -> String {
        switch why {
        case .allowanceSpent: " · allowance spent"
        case .overage: " · paid extra usage began"
        case .creditUsedUp: " · credit used up"
        case .creditExpired: " · free credit expired"
        case .rateLimitPersisted: " · still rate limited"
        case .runtimeFailed: " · runtime failed"
        }
    }

    /// The models a provider failed on, while the runtime works (#140): "Model
    /// ling-3.0-flash out for 2 hours · checking again in 4 hours". Nil when none is out.
    public static func modelsOut(_ state: AllowanceState, now: Date) -> String? {
        let marks = state.modelsOut(now: now)
        guard !marks.isEmpty else { return nil }
        return marks.map {
            "Model \($0.name ?? $0.model) out \(outFor($0.since, now: now)) · \(checking($0.retryAfter, now: now))"
        }.joined(separator: " · ")
    }

    /// The state line with any models out after it: the Pool page's line for a runtime.
    public static func stateWithModels(_ state: AllowanceState, now: Date) -> String {
        [Self.state(state, now: now), modelsOut(state, now: now)].compactMap { $0 }.joined(separator: " · ")
    }

    /// What the runtime last said is left of its plan window: "28% left this week ·
    /// resets Sun 20:39 · as of 14:02". Nil when there is no reading, or its window has
    /// reset since, when it would say nothing true about the new one.
    public static func reading(_ reading: AllowanceReading?, now: Date) -> String? {
        guard let reading, reading.isCurrent(now: now) else { return nil }
        let first = amount(reading, now: now)
            ?? windowName(reading.window).map { $0.prefix(1).uppercased() + $0.dropFirst() }
        var parts = first.map { [$0] } ?? []
        if let resetsAt = reading.resetsAt { parts.append("resets \(time(resetsAt, now: now))") }
        guard !parts.isEmpty else { return nil }
        parts.append("as of \(time(reading.at, now: now))")
        return parts.joined(separator: " · ")
    }

    /// How much is left, with no times: "28% left this week". Nil when the reading has no
    /// amount. The short row on Status ▸ Runtimes (#3744) says this after its state; the times are
    /// under its Details.
    public static func amount(_ reading: AllowanceReading?, now: Date) -> String? {
        guard let reading, reading.isCurrent(now: now) else { return nil }
        let amount: String
        if let left = reading.left {
            amount = left <= 0 ? "None left" : "\(Int((left * 100).rounded()))% left"
        } else if reading.nearlySpent {
            amount = "Nearly used up"
        } else {
            return nil
        }
        return windowName(reading.window).map { "\(amount) \($0)" } ?? amount
    }

    /// "this week", "of the 5-hour window": a window's name as it follows an amount.
    private static func windowName(_ window: String?) -> String? {
        switch window {
        case nil: nil
        case "five_hour": "of the 5-hour window"
        case "seven_day", "weekly": "this week"
        case "seven_day_opus": "of the weekly Opus limit"
        case "seven_day_sonnet": "of the weekly Sonnet limit"
        case "monthly": "this month"
        case let other?: "of the \(other.replacingOccurrences(of: "_", with: " ")) window"
        }
    }

    /// The capsule beside an entry's name (FR-001a).
    public static func payment(_ payment: Payment, spent: AllowanceState.Spent? = nil) -> String {
        switch payment {
        case .allowance(let label?): return "Allowance · \(label)"
        case .allowance(nil): return "Allowance"
        case .freeTier(.dailyAt): return "Free tier · resets daily"
        case .freeTier: return "Free tier"
        case .freeCredit(let amount, _): return "Free credit" + used(spent, of: amount)
        case .prepaid(let amount, _): return "Prepaid credit" + used(spent, of: amount)
        }
    }

    private static func used(_ spent: AllowanceState.Spent?, of amount: Cost?) -> String {
        switch spent {
        case .unknown?: return " · spending not known"
        case .known(let cost?)?:
            let figure = cost.amount.formatted(.currency(code: cost.currency))
            guard let amount else { return " · ≈ \(figure) used" }
            return " · ≈ \(figure) of \(amount.amount.formatted(.currency(code: amount.currency))) used"
        default:
            return amount.map { " · \($0.amount.formatted(.currency(code: $0.currency)))" } ?? ""
        }
    }

    /// The chat's note when an allowance ran out and the chat stayed (slice 2) or moved.
    public static func ranOut(_ runtimeID: String, returnsAt: Date?, now: Date) -> String {
        let name = runtimeName(runtimeID)
        guard let returnsAt else { return "\(name)’s allowance ran out." }
        return "\(name)’s allowance ran out. Its provider says it resets at \(time(returnsAt, now: now)); the app checks before using it again."
    }

    /// The same, from its state: "until" only for a time the provider gave, and the
    /// app's own retry said as what it is.
    public static func ranOut(_ runtimeID: String, state: AllowanceState, now: Date) -> String {
        if let back = state.knownReturn { return ranOut(runtimeID, returnsAt: back, now: now) }
        if case .out(nil, let retry?, _) = state.status {
            return "\(runtimeName(runtimeID))’s allowance ran out. It is tried again after \(time(retry, now: now))."
        }
        return ranOut(runtimeID, returnsAt: nil, now: now)
    }

    public static func creditGone(_ runtimeID: String) -> String {
        "\(runtimeName(runtimeID))’s credit is used up."
    }

    /// Above a new chat's prompt, when its runtime is out (US3).
    public static func startingOnOut(_ runtimeID: String, state: AllowanceState, now: Date) -> String {
        let name = runtimeName(runtimeID)
        switch state.current(now: now) {
        case .out(let until?, _, _):
            return "\(name) is out. Its provider says it resets at \(time(until, now: now)); the app checks before using it again."
        case .out(nil, let retry?, _):
            // Not a time the provider gave: only when the app checks it again. Sending is
            // still the person's to do (065): a turn that works brings it back.
            return "\(name) is out. The app checks it again at \(time(retry, now: now))."
        default:
            return "\(name) is out."
        }
    }
}
