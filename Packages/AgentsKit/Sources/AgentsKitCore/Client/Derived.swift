import Foundation
import Observation

/// A value worked out from observed state once for each change, for every view that shows
/// it (#8946): a view reads `value`, which is set only when the answer changes. A question
/// such as "is there a lead on this machine" reads every session; asked in each window's
/// body, each window did that work again for each line any session wrote.
@MainActor
@Observable
public final class Derived<Value: Equatable> {
    public private(set) var value: Value
    @ObservationIgnored private let compute: @MainActor () -> Value

    public init(_ compute: @escaping @MainActor () -> Value) {
        self.compute = compute
        value = compute()
        track()
    }

    /// Works the value out again, and once more after the next change in what it read.
    private func track() {
        let now = withObservationTracking {
            compute()
        } onChange: { [weak self] in
            // Called before the change is made: worked out once it is, on the main actor.
            Task { @MainActor [weak self] in self?.track() }
        }
        if now != value { value = now }
    }
}
