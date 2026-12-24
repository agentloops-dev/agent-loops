import AgentsKitCore
import Foundation

extension SidebarFolds {
    /// This window's folds, in `WindowDefaults`: a scratch window's folds are not the real
    /// window's.
    convenience init() {
        self.init(defaults: WindowDefaults.store, scope: "")
    }
}

extension SessionGroupingStore {
    /// The main window's Group by choice and folded groups (#10374), shared by the sidebar and
    /// View ▸ Group By, so a pick in one shows in the other.
    static let window = SessionGroupingStore(defaults: WindowDefaults.store, scope: ".allProjectsWindow")
}
