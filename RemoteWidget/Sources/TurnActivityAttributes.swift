import ActivityKit
import AgentsKitCore
import Foundation

/// The turns sent from this phone or iPad, as one Live Activity (#1657, #2991).
///
/// Compiled into the Remote, which starts, updates and ends it, and into the widget
/// extension, which draws it: ActivityKit matches the two by this type. The project stays fixed for the life of the activity.
/// The session and its state can change. Older activities decode with no project.
struct TurnActivityAttributes: ActivityAttributes {
    typealias ContentState = TurnActivityContent
    var project: ProjectWindowKey?
}
