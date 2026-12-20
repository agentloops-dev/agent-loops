import AgentsKitCore
import SwiftUI

/// The persona pill in the Mac and Remote start forms. The prompt can still select a persona
/// until a person picks one by hand.
struct PersonaPicker: View {
    static let noPersona = "No persona"

    let usable: [Persona]
    let picked: String?
    let choose: (Persona?) -> Void

    init(_ usable: [Persona], picked: String?, choose: @escaping (Persona?) -> Void) {
        self.usable = usable
        self.picked = picked
        self.choose = choose
    }

    var body: some View {
        let shown = usable.first { $0.id == picked }?.name ?? Self.noPersona
        SelectCapsule(name: "Persona", title: shown, fitsWidth: true) { dismiss in
            SelectChoice(title: Self.noPersona, description: nil, isChosen: picked == nil) {
                dismiss()
                choose(nil)
            }
            ForEach(usable) { persona in
                SelectChoice(title: persona.name, description: nil, isChosen: picked == persona.id) {
                    dismiss()
                    choose(persona)
                }
            }
        }
        .accessibilityLabel("Persona")
        .accessibilityValue(shown)
    }
}
