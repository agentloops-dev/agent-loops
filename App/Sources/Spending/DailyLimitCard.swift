import AgentsKitCore
import SwiftUI

/// The daily limit for all projects (#8774): its meter, then "$34 of $40 · shop $14 · ops $20".
/// It is the person's, across every project: Settings ▸ Runtimes has it first, and the main
/// window's Reports ▸ Cost at its top, with All projects and with one project (#10016).
struct DailyLimitCard: View {
    let daily: DailyLimitWords

    var body: some View {
        VStack(alignment: .leading, spacing: Paper.Space.s) {
            AllowanceMeter(daily.meter, width: nil)
            Text(daily.line)
                .appText(.supporting).monospacedDigit()
                .foregroundStyle(Paper.secondary)
        }
        .padding(14)
        .frame(maxWidth: .infinity, alignment: .leading)
        .paperRaised(in: RoundedRectangle(cornerRadius: Paper.Radius.card))
        .accessibilityElement(children: .combine)
    }
}
