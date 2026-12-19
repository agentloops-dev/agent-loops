import Foundation

/// Each iPad scene of the Remote holds its own project (#9521): Open in New Window in the
/// project title menu (#9241) opens a scene of the whole project, at its four columns, and a
/// project picked in one scene does not change another.
///
/// A scene is a client of its own, as a web tab is: it has its own connections, and its own
/// project goes on its calls and in its `presence/report` (#8961). The device has one model
/// that also does what is the device's and not a scene's (banners, the badge, the widget, the
/// Live Activity, the local copy, the last pick kept). A scene opened with no project (the
/// one at launch) draws that one and shows the last pick, as before; a scene opened with a
/// project, and a second scene opened with none, each draw a model of their own. This type
/// says which scene draws which, with no model in it, so the rule has tests.
public struct ProjectScenes<Scene: Hashable & Sendable>: Sendable {
    /// The scene that draws the device's model. Nil before a scene with no project opens, and
    /// after that scene closes: the next scene opened with no project takes it.
    public private(set) var deviceScene: Scene?
    /// The scenes that draw a model of their own.
    public private(set) var ownScenes: Set<Scene> = []
    /// The scene the person touched last. A scene opened from it (a session, a folder, a
    /// Work page, a take-over) draws its model.
    public private(set) var front: Scene?

    public init() {}

    /// A scene opens, or asks again after a new pairing. True when it draws the device's
    /// model: the first scene opened with no project (`named` false), and the first such to
    /// open after that one closed. A scene opened with a project always draws its own, so
    /// the last pick kept is never a project that only a second window showed.
    public mutating func open(_ scene: Scene, named: Bool) -> Bool {
        if deviceScene == scene { return true }
        if ownScenes.contains(scene) { return false }
        guard named || deviceScene != nil else {
            deviceScene = scene
            return true
        }
        ownScenes.insert(scene)
        return false
    }

    /// A scene closed. True when it had a model of its own, which stops with it. The
    /// device's model stays: a push and the widget need it with no scene open.
    @discardableResult
    public mutating func close(_ scene: Scene) -> Bool {
        if front == scene { front = nil }
        if deviceScene == scene {
            deviceScene = nil
            return false
        }
        return ownScenes.remove(scene) != nil
    }

    /// The person touched a scene: it is the key window.
    public mutating func becameFront(_ scene: Scene) {
        guard deviceScene == scene || ownScenes.contains(scene) else { return }
        front = scene
    }

    /// Whether the front scene draws a model of its own. False with no front scene: a scene
    /// restored at launch draws the device's model.
    public var frontIsOwn: Bool { front.map(ownScenes.contains) ?? false }
}

extension ProjectScenes {
    /// The project a scene with a model of its own starts at: the one it was opened with,
    /// else (a new window from the Dock) the one the device's model shows.
    public static func firstProject(opened: ProjectWindowKey?, deviceShows: ProjectWindowKey?) -> ProjectWindowKey? {
        opened ?? deviceShows
    }

    /// The value of a scene after a project is picked in it. A scene opened with a project
    /// names the project it shows, so Open in New Window for that project brings it to the
    /// front. A scene opened with none stays so: it shows the last pick, as before.
    public static func value(opened: ProjectWindowKey?, picked: ProjectWindowKey?) -> ProjectWindowKey? {
        guard opened != nil else { return nil }
        return picked ?? opened
    }

    /// Whether a scene's title menu has Open in New Window. A scene that names the project
    /// it shows has none: the item would bring only that scene to the front.
    public static func offersNewWindow(opened: ProjectWindowKey?, shown: ProjectWindowKey?) -> Bool {
        guard let shown else { return false }
        return opened != shown
    }
}
