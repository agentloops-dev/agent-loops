import AgentsKitCore
import SwiftUI

struct CycleTimeView: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        ScrollView {
            CycleTimeChartsSection(load: { await model.cycleTimeHistory() }, refresh: model.work.multiplier)
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(24)
        }
        .navigationTitle("Cycle time")
    }
}
