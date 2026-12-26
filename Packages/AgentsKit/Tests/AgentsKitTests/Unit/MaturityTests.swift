import AgentsKitCore
import Testing

struct MaturityTests {
    @Test func gaShowsNoBadgeAndTheOthersSayTheirs() {
        #expect(Maturity.ga.badge == nil && Maturity.ga.help == nil)
        for level in [Maturity.pilot, .alpha, .beta] {
            #expect(level.badge != nil)
            #expect(level.help?.hasPrefix((level.badge ?? "-") + ": ") == true, "the help line starts with its badge")
        }
        #expect(Maturity.pilot < .alpha && .alpha < .beta && .beta < .ga)
    }
}
