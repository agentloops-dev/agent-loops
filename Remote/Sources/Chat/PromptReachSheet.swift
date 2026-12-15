import AgentsKitCore
import SwiftUI

/// A session's folders and connectors. A draft can change the folders before it starts.
struct PromptReachSheet: View {
    @Environment(\.dismiss) private var dismiss
    let folder: URL
    let folders: [URL]
    var connectors: [String] = []
    var host: MachineRef = .mac
    var projectFolders: [URL] = []
    var draft: Binding<[FolderKey]>?

    @State private var edited: [FolderKey] = []
    @State private var path = ""
    @State private var problem: String?

    private var reached: [URL] {
        draft == nil ? folders : edited.filter { $0.host == host }.map(\.folder)
    }

    var body: some View {
        PaperSheet(title: "Reach", size: .question,
                   primary: PaperSheetPrimary(title: "Done", busyVerb: "Saving") {
            draft?.wrappedValue = edited
            dismiss()
        }) {
            Form {
                Section {
                    LabeledContent("This folder", value: folder.lastPathComponent)
                    let offered = ReachWords.offered(project: projectFolders, cwd: folder, reached: [])
                    ForEach(offered, id: \.self) { url in
                        Toggle(url.lastPathComponent, isOn: Binding(
                            get: { reached.contains(url) }, set: { setReach(url, enabled: $0) }))
                    }
                    ForEach(ReachWords.offered(project: reached, cwd: folder, reached: offered), id: \.self) { url in
                        if draft == nil {
                            Text(url.path)
                        } else {
                            LabeledContent {
                                Button("Remove") { setReach(url, enabled: false) }
                            } label: {
                                Text(url.path)
                            }
                        }
                    }
                    if draft != nil {
                        TextField("Folder path", text: $path)
                            .textInputAutocapitalization(.never)
                            .autocorrectionDisabled()
                            .onSubmit(addFolder)
                        Button(ReachWords.addFolder, action: addFolder)
                            .disabled(path.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                    }
                } header: {
                    Text(ReachWords.folders)
                } footer: {
                    Text(ReachWords.subtitle)
                }
                .paperListRow()
                if !connectors.isEmpty {
                    Section(ReachWords.connectors) {
                        ForEach(Array(Set(connectors)).sorted(), id: \.self) { Text($0) }
                    }
                    .paperListRow()
                }
                if let problem { SheetNote(text: problem, reservesSpace: false) }
            }
            .paperForm()
        }
        .onAppear { edited = draft?.wrappedValue ?? [] }
    }

    private func setReach(_ url: URL, enabled: Bool) {
        let key = FolderKey(host: host, folder: url)
        if enabled {
            problem = StartFolders.add(key, to: &edited)
        } else {
            edited.removeAll { $0 == key }
            problem = nil
        }
    }

    private func addFolder() {
        let value = path.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !value.isEmpty else { return }
        let url = URL(fileURLWithPath: (value as NSString).expandingTildeInPath)
        guard !ReachWords.offered(project: [url], cwd: folder, reached: reached).isEmpty else {
            path = ""
            return
        }
        setReach(url, enabled: true)
        if problem == nil { path = "" }
    }
}
