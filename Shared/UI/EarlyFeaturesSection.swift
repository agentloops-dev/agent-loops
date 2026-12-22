import AgentsKitCore
import SwiftUI

/// A feature's maturity badge (#6052): **Pilot**, **Alpha** or **Beta** in a pill, with its help
/// line; nothing at GA. It goes where a person goes into the feature (its sidebar row, menu
/// item, Settings section title, page or sheet title). The web page's is `MaturityBadge` in
/// `Web/src/views/MaturityBadge.tsx`.
struct MaturityBadge: View {
    let level: Maturity

    /// The badge of a capability, by the list this client was built with, or as the part it runs
    /// on says it (`said`, that host's `maturity`, #6579), when it says one.
    init(capability: String, said: [String: String]? = nil) {
        level = EarlyFeatures.level(of: capability, said: said)
    }

    init(level: Maturity) { self.level = level }

    var body: some View {
        if let badge = level.badge, let help = level.help {
            Text(badge)
                .appText(.fine)
                .fontWeight(.semibold)
                .foregroundStyle(Paper.secondary)
                .padding(.horizontal, 6)
                .background(Paper.raised, in: RoundedRectangle(cornerRadius: Paper.Radius.pill))
                .overlay(RoundedRectangle(cornerRadius: Paper.Radius.pill).strokeBorder(Paper.rule))
                .help(help)
        }
    }
}
