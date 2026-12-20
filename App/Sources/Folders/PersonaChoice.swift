import AgentsKitCore
import SwiftUI

/// The persona pill, its description, and problems with persona files in both start forms.
struct PersonaChoice: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        let usable = model.draftPersonas.filter { $0.problem == nil }
        let broken = model.draftPersonas.filter { $0.problem != nil }
        let picked = usable.first { $0.id == model.draftPersona }
        VStack(spacing: 4) {
            if !model.draftPersonas.isEmpty {
                if !usable.isEmpty {
                    PersonaPicker(usable, picked: model.draftPersona) { model.choosePersona($0) }
                    .disabled(model.isStarting)
                    .help("Start a kind of session: a persona sets what it names")
                    // What the live pick picked and the word, so the person sees what to change (#4559).
                    if model.draftPersonaAuto {
                        Text(Persona.autoLine(model.draftAutoPick))
                            .appText(.fine)
                            .foregroundStyle(.secondary)
                    }
                }
                if let description = picked?.description {
                    Text(description)
                        .appText(.fine)
                        .foregroundStyle(.secondary)
                }
                ForEach(broken) { persona in
                    Text("\(persona.id).md: \(persona.problem ?? "")")
                        .appText(.fine)
                        .foregroundStyle(.secondary)
                }
            }
        }
    }
}
