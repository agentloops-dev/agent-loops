import AgentsKitCore
import SwiftUI

/// Update an added skill (059, US3): fetch its source at the current commit, show what that
/// changes in the copy there, and replace it only when the person says so.
struct UpdateSkillSheet: View {
    @Environment(AppModel.self) private var model
    @Environment(\.dismiss) private var dismiss

    let name: String
    let destination: DaemonAPI.SkillDestination
    let runtimes: [DaemonAPI.RuntimeName]
    var onUpdated: () -> Void = {}

    @State private var answer: DaemonAPI.SkillUpdatePreviewAnswer?
    @State private var error: DaemonAPI.CatalogError?

    var body: some View {
        Group {
            if let answer {
                SkillPreviewView(preview: answer.preview, addTo: destination, folderName: nil, runtimes: runtimes,
                                 back: { dismiss() },
                                 added: { _ in
                                     onUpdated()
                                     dismiss()
                                 },
                                 update: answer)
            } else {
                CatalogUpdateStatusSheet(name: name, error: error) { await load() }
            }
        }
        .frame(width: AddSkillSheet.size.width, height: AddSkillSheet.size.height)
        .background(Paper.ground)
        .task {
            await load()
        }
    }

    private func load() async {
        error = nil
        switch await model.skillUpdatePreview(name, at: destination) {
        case .success(let fresh): answer = fresh
        case .failure(let failure): error = failure
        }
    }
}

/// The progress and error states while the catalogue reads an update.
struct CatalogUpdateStatusSheet: View {
    let name: String
    let error: DaemonAPI.CatalogError?
    let retry: () async -> Void

    @Environment(\.dismiss) private var dismiss

    var body: some View {
        PaperSheet(title: "Update \(name)") {
            if let error {
                CatalogProblemView(error: error, retry: { Task { await retry() } })
            } else {
                ProgressView("Fetching…").frame(maxWidth: .infinity, maxHeight: .infinity)
            }
        } actions: {
            Button(error == nil ? "Cancel" : "Close") { dismiss() }
                .keyboardShortcut(.cancelAction)
        }
    }
}
