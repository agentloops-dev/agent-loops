import AgentsKitCore
import Observation
import SwiftUI

/// The models of the Remote's scenes (#9521): each iPad scene holds its own project.
///
/// The device has one model (`device`) that also does what is the device's: banners, the
/// badge, the widget, the Live Activity, the local copy and the last pick kept. The scene
/// opened with no project (the one at launch) draws it. A scene opened with a project, by
/// Open in New Window in the project title menu (#9241), draws a model of its own with that
/// project picked: a client of its own, as a web tab is, with its own connections, so the
/// project on its calls and in its `presence/report` is the scene's (#8961), and a project
/// picked in one scene does not change another. `ProjectScenes` has the rule, with tests.
/// An iPhone has one scene, and so only the device's model.
@MainActor @Observable
final class RemoteScenes {
    /// The main scene's `WindowGroup`, which takes the project a scene is opened with.
    static let sceneID = "project"

    /// The device's model. A new one on a new link once the device pairs, or forgets itself.
    private(set) var device = RemoteModel(link: RemoteApp.link())
    /// One more each time the models a scene may draw change: a new pairing, or a scene
    /// with its own model closed.
    private(set) var generation = 0
    @ObservationIgnored private var own: [UUID: RemoteModel] = [:]
    @ObservationIgnored private var rule = ProjectScenes<UUID>()
    @ObservationIgnored private var deviceAsked = false

    /// The model `scene` draws, opened with `project`: now, and again after a new pairing.
    func open(_ scene: UUID, with project: ProjectWindowKey?) -> RemoteModel {
        if rule.open(scene, named: project != nil) { return device }
        if let model = own[scene] { return model }
        let first = ProjectScenes<UUID>.firstProject(opened: project,
                                                     deviceShows: device.shownProject ?? device.pickedProject)
        let model = RemoteModel(link: RemoteApp.link(), scene: .init(project: first))
        own[scene] = model
        return model
    }

    /// The scene closed: its own model's connections end with it. The device's model stays,
    /// for a push and the widget.
    func close(_ scene: UUID) {
        guard rule.close(scene), let model = own.removeValue(forKey: scene) else { return }
        generation += 1
        Task { await model.stop() }
    }

    /// Starts the device's model's link when no scene of its own does: with only scenes of
    /// their own open, a push and the widget still need it. Once for each pairing; a model
    /// that is connected, or looking, is left alone.
    func connectDevice() async {
        guard !deviceAsked, !device.isConnected else { return }
        deviceAsked = true
        await device.connect()
    }

    /// The person touched this scene: what is opened next from a scene is opened from it.
    func becameFront(_ scene: UUID) { rule.becameFront(scene) }

    /// The model of the scene the person touched last, for a scene opened from it: a
    /// session, a folder, a Work page or a take-over in a scene of its own. The device's
    /// with none, as for a scene restored at launch.
    var front: RemoteModel { rule.front.flatMap { own[$0] } ?? device }

    /// Whether a scene may still draw `model`: false once its pairing was replaced, or the
    /// scene whose own it was closed.
    func isLive(_ model: RemoteModel) -> Bool {
        model === device || own.values.contains { $0 === model }
    }

    /// `model` paired with a control plane, or forgot itself (#344): every scene gets a new
    /// model on a new link, and the old pairing's connections end rather than dial on (#175).
    func renew(after model: RemoteModel, forgot: Bool) {
        guard isLive(model) else { return }
        // Forgotten from a scene with its own model: what the device's model kept goes too.
        if forgot, model !== device { device.forgetKept() }
        let old = [device] + Array(own.values)
        device = RemoteModel(link: RemoteApp.link())
        own = [:]
        deviceAsked = false
        generation += 1
        Task { for model in old { await model.stop() } }
    }
}

extension EnvironmentValues {
    /// The project this scene was opened with (#9521): nil in the scene that shows the last pick.
    @Entry var openedProject: ProjectWindowKey?
}

/// A scene opened from a main scene (a session, a folder, a Work page, a take-over) with the
/// model of the scene the person touched last (#9521), so it shows that scene's project.
struct FromFrontScene<Content: View>: View {
    let scenes: RemoteScenes
    @ViewBuilder let content: () -> Content
    @State private var held: RemoteModel?

    var body: some View {
        let model = held ?? scenes.front
        content()
            .environment(model)
            .id(ObjectIdentifier(model))
            .onAppear { if held == nil { held = model } }
            // Its pairing was replaced, or the scene it came from closed: the device's model.
            .onChange(of: scenes.generation) {
                if let held, !scenes.isLive(held) { self.held = scenes.device }
            }
    }
}
