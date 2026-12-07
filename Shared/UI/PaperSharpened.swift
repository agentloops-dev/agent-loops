import AgentsKitCore
import SwiftUI

extension EnvironmentValues {
    /// Draws the sharpened Paper look whatever the flag says, or the look of today when false:
    /// the component gallery's switch (#8724). Nil follows the flag.
    @Entry var paperSharpenedShown: Bool? = nil
}

/// Whether a component draws the redesign's sharpened Paper look (flag `paper-sharpened`, epic
/// #8718): the look of existing components that the redesign changes. New components need no
/// flag. The last child of the epic (#8727) takes the flag away, with the old looks.
///
///     @PaperSharpened private var sharpened
@propertyWrapper
struct PaperSharpened: DynamicProperty {
    @AppStorage(FeatureFlag.paperSharpened.key, store: WindowDefaults.store) private var flag = false
    @Environment(\.paperSharpenedShown) private var shown

    init() {}

    var wrappedValue: Bool { shown ?? flag }
}
