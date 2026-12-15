import SwiftUI

extension EnvironmentValues {
    /// The window is under 860 pt (the design system's break point, #8586): a page lays its rows
    /// out for a narrow window, as Work ▸ Next puts a row's state under its detail line (#8763).
    @Entry var narrowWindow = false
}
