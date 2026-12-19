import AgentsKitCore
import SwiftUI

/// Why the provider's form could not be read, in the app's words.
struct NewMachineRefusal: Error {
    var message: String
    init(_ message: String) { self.message = message }
}

/// What New Machine makes, as its sheet has it (#4634).
struct NewMachineDraft: Equatable, Sendable {
    var provider: ProviderID
    var name: String
    var values: [String: JSONValue]
    /// Stop when idle, in minutes (0 is never), for a sheet that asks (#5358); nil when it does not.
    var stopWhenIdleMinutes: Int?
    /// The project IDs the machine pulls after Your set-up.
    var projects: [String] = []
    /// Start from a warm pool (#5366): claim a ready machine of this provider and size.
    var fromPool = false
    var poolID: String?
    /// How it uses a tested image (#9620): nil where New Machine offers none.
    var imagePreference: DaemonAPI.ImagePreference?
    /// The tested image chosen, by its catalog ID.
    var imageID: String?
}

/// The projects to pull, and the Mac's warm pools and set-up scripts.
struct NewMachineChoices {
    var loadProjects: @MainActor () async -> Result<MachineProjectList, NewMachineRefusal>
    /// The person's warm pools (#5366), for Start from; none on a control plane before pools.
    var pools: @MainActor () async -> [DaemonAPI.WarmPool] = { [] }
    /// The person's set-up scripts for a provider (#7157): nil when this Mac does not send them.
    var scripts: @MainActor (ProviderID?) -> NewMachineScripts? = { _ in nil }
    /// The person's tested images for a provider (#9620): nil where New Machine offers none
    /// (the Remote, the flag off, an older control plane, a provider with no images).
    var images: @MainActor (ProviderID?) -> NewMachineImages? = { _ in nil }
}

/// A provider and region's tested images as read, and when (#9620, gate 2 of #9622).
struct NewMachineImageRead: Equatable {
    var images: DaemonAPI.MachineImages
    var at: Date
}

/// The tested images of one provider, by region (#9620): the cached list at once, then the
/// control plane's, and a refresh.
struct NewMachineImages {
    var cached: @MainActor (_ region: String) -> NewMachineImageRead?
    var read: @MainActor (_ region: String) async -> Result<NewMachineImageRead, NewMachineRefusal>
    var refresh: @MainActor (_ region: String, _ expectedVersion: Int?) async -> Result<NewMachineImageRead, NewMachineRefusal>
}

/// The person's set-up scripts on the machine that sends them (#7157, gate 2 boards *new machine
/// scripts* and *new machine none*): New Machine reads them when it opens and again on Make, and a
/// script that is new or changed since it was approved for new machines is shown with its diff
/// before the make, to approve with one press.
struct NewMachineScripts {
    /// The machine that has them: this Mac.
    var sender: String
    /// This device can sign an approval: with no lock, no script runs, and nothing asks.
    var canSign: Bool
    var read: @MainActor () async -> Result<[DaemonAPI.SetupScript], NewMachineRefusal>
    /// Signs an approval of each for new machines: nil once kept, else why not.
    var approve: @MainActor ([DaemonAPI.SetupScript]) async -> String?
}

/// The scripts New Machine asks to approve before it makes.
struct NewMachineReview: Identifiable {
    let id = UUID()
    var scripts: [DaemonAPI.SetupScript]
}

/// The New Machine sheet up (#4634): for a provider (nil for the default one), or opened
/// again on the choices of a make the provider refused, with its reason.
struct NewMachineAsk: Identifiable, Equatable {
    let id = UUID()
    var provider: ProviderID?
    var again: NewMachineDraft?
    var problem: String?
}

/// New Machine (#691 US5, #4634): a form drawn from the provider's `providers/options`, with
/// every field already on what New Machine would make (the options used last on the
/// provider, else its first choices) and the next `machine-N`. Make is the confirmation:
/// nothing is made until it is pressed (US5 AS3), and Cancel makes nothing. Drawn by the
/// window and the Remote, as the web page's NewMachineSheet.
struct NewMachineSheet: View {
    typealias Refusal = NewMachineRefusal

    @Environment(\.dismiss) private var dismiss
    /// The providers New Machine can use: a picker when there are two or more.
    let providers: [DaemonAPI.ProviderSummary]
    /// The Mac's three choices (#5358): when set, the form shows only Size, Stop when idle and
    /// Projects to pull; name and every other field come from the provider's defaults.
    let choices: NewMachineChoices
    var showsMachineOptions = true
    private let defaultProject: String?
    /// The provider's form, with the values to start with; nil for the default provider.
    let load: @MainActor (ProviderID?) async -> Result<DaemonAPI.ProviderOptions, Refusal>
    /// Makes it: nil when the sheet may close, or the provider's reason, shown in the sheet.
    let make: @MainActor (NewMachineDraft) async -> String?

    @State private var provider: ProviderID?
    @State private var schema: [Field] = []
    @State private var loading = true
    @State private var name = ""
    @State private var values: [String: JSONValue] = [:]
    @State private var idleMinutes = WorkspaceLink.defaultIdleMinutes
    @State private var selectedProjects: Set<String> = []
    @State private var projectList: Result<MachineProjectList, NewMachineRefusal>?
    @State private var readingProjects = false
    @State private var work = OneAtATime()
    private var working: Bool { work.isOn }
    @State private var problem: String?
    /// The person's warm pools, and whether Start from is on a pool (#5366).
    @State private var pools: [DaemonAPI.WarmPool] = []
    @State private var fromPool = true
    /// The person's scripts as read last (#7157), why they could not be, and the review up.
    @State private var scripts: [DaemonAPI.SetupScript]?
    @State private var scriptsProblem: String?
    @State private var review: NewMachineReview?
    /// The scripts were approved: Make goes on once the review has gone.
    @State private var makeAfterReview = false
    /// A make that failed opens the sheet again on its choices and its reason.
    private let again: NewMachineDraft?
    /// Tested images (#9620): as read last, why not, and whether the person wants one.
    @State private var imageRead: NewMachineImageRead?
    @State private var imageScope: String?
    @State private var imagesProblem: String?
    @State private var useImage = true
    /// A refresh asked for and not answered yet, and why one could not start.
    @State private var refreshStarting = false
    @State private var refreshProblem: String?
    /// Bumped by a refresh, so the list is followed again while it builds.
    @State private var imageFollow = 0
    /// The chosen image went before the make: Continue with fresh setup is asked.
    @State private var imageGone = false

    init(providers: [DaemonAPI.ProviderSummary], provider: ProviderID? = nil, again: NewMachineDraft? = nil,
         problem: String? = nil, choices: NewMachineChoices, defaultProject: String? = nil,
         showsMachineOptions: Bool = true,
         load: @escaping @MainActor (ProviderID?) async -> Result<DaemonAPI.ProviderOptions, Refusal>,
         make: @escaping @MainActor (NewMachineDraft) async -> String?) {
        self.providers = providers
        self.defaultProject = defaultProject
        self.showsMachineOptions = showsMachineOptions
        self.choices = choices
        self.load = load
        self.make = make
        self.again = again
        _provider = State(initialValue: again?.provider ?? provider)
        _problem = State(initialValue: problem)
        _selectedProjects = State(initialValue: Set(again?.projects ?? []))
        _fromPool = State(initialValue: again?.fromPool ?? true)
        _useImage = State(initialValue: again?.imagePreference != .fresh)
        let gone = problem == MachineImageWords.unavailable
        _imageGone = State(initialValue: gone)
        if gone { _problem = State(initialValue: nil) }
    }

    /// One property of the schema: a string, integer, boolean or enum, with a title.
    struct Field: Identifiable {
        var id: String
        var title: String
        var kind: String
        var choices: [String]
        var costs: [String: String]
        /// Each choice as a person reads it (`x-titles`, #6073), such as San Francisco 3.
        var titles: [String: String] = [:]
        var placeholder: String?

        static func read(_ schema: JSONValue) -> [Field] {
            let required = Set(schema["required"]?.arrayValue?.compactMap(\.stringValue) ?? [])
            let properties = schema["properties"]?.objectValue ?? [:]
            return properties.keys.sorted { a, b in
                // The schema's own order is lost in an object: required first, then by name.
                required.contains(a) != required.contains(b) ? required.contains(a) : a < b
            }.compactMap { key in
                guard let property = properties[key] else { return nil }
                let choices = property["enum"]?.arrayValue?.compactMap { $0.stringValue ?? $0.intValue.map(String.init) } ?? []
                return Field(id: key, title: property["title"]?.stringValue ?? key.capitalized,
                             kind: choices.isEmpty ? (property["type"]?.stringValue ?? "string") : "enum",
                             choices: choices,
                             costs: (property["x-costs"]?.objectValue ?? [:]).compactMapValues(\.stringValue),
                             titles: (property["x-titles"]?.objectValue ?? [:]).compactMapValues(\.stringValue),
                             placeholder: property["description"]?.stringValue)
            }
        }
    }

    var body: some View {
        // One sheet on all three sizes (#9234): Cancel and Create machine at the Mac's foot, in
        // the bar on iPhone and iPad; a failure says Try Again; busy takes no second press (#9143).
        PaperSheet(title: title, note: .failure(ifAny: problem), busy: working, size: .form,
                   primary: PaperSheetPrimary(title: "Create machine", busyVerb: "Creating…",
                                              isEnabled: ready, action: press)) {
            machineForm
            #if os(macOS)
            notes
            if !cost.isEmpty {
                Text(cost).appText(.supporting).foregroundStyle(.secondary)
            }
            #endif
        }
        #if os(macOS)
        .frame(width: Paper.SheetWidth.regular)
        #endif
        .task { await reload(keeping: again) }
        // Read when the section first shows, which may be after the sheet opened (the flag
        // reaches the window), and again for another provider, which may have another sender.
        .task(id: "\(provider?.rawValue ?? "")·\(choices.scripts(provider) != nil)") {
            scripts = nil
            scriptsProblem = nil
            await readScripts()
        }
        .sheet(item: $review, onDismiss: {
            guard makeAfterReview else { return }
            makeAfterReview = false
            makeNow()
        }) { review in
            if let setup = choices.scripts(provider) {
                SetupScriptReviewSheet(scripts: review.scripts, sender: setup.sender, action: "Approve and Make",
                                       approve: setup.approve) {
                    makeAfterReview = true
                    self.review = nil
                }
                .paperSheet()
            }
        }
        .task {
            readingProjects = true
            let result = await choices.loadProjects()
            guard !Task.isCancelled else { return }
            readingProjects = false
            projectList = result
            if again == nil, let defaultProject, eligibleProjects.contains(defaultProject) {
                selectedProjects.insert(defaultProject)
            }
        }
        .task {
            guard showsMachineOptions, again == nil || again?.fromPool == true else { return }
            pools = await choices.pools()
        }
        // The tested images of this provider and region, followed while one builds (#9620).
        .task(id: "\(provider?.rawValue ?? "")·\(chosenRegion ?? "")·\(choices.images(provider) != nil)·\(imageFollow)") {
            await followImages()
        }
    }

    private var machineForm: some View {
        Form {
            if providers.count > 1 {
                Picker("Provider", selection: Binding(get: { provider ?? providers[0].id },
                                                      set: { chosen in
                                                          guard chosen != provider else { return }
                                                          provider = chosen
                                                          Task { await reload() }
                                                      })) {
                    ForEach(providers) { Text($0.name).tag($0.id) }
                }
                .disabled(working)
            }
            if !showsMachineOptions {
                labeled("Name") {
                    TextField("Name", text: $name, prompt: Text("machine-1"))
                        .autocorrectionDisabled()
                        #if os(iOS)
                        .textInputAutocapitalization(.never)
                        #endif
                }
            }
            if showsMachineOptions, !loading, let pool = matchingPool {
                startFrom(pool)
            }
            if loading {
                ProgressView().controlSize(.small)
            } else {
                ForEach(shownFields) { field in fieldView(field) }
                if showsMachineOptions, pools.contains(where: { $0.provider == provider }) {
                    Text("A pool has one size: choosing another size starts a new machine.")
                        .appText(.fine).foregroundStyle(.secondary)
                }
            }
            if showsMachineOptions {
                Picker("Stop when idle", selection: $idleMinutes) {
                    ForEach(MachineProviderWords.idleChoices, id: \.minutes) { Text($0.label).tag($0.minutes) }
                }
            }
            if !loading, !claimsFromPool, let images = choices.images(provider), let region = chosenRegion {
                imageSection(images, region: region)
            }
            MachineProjectsSection(
                list: projectList, selection: $selectedProjects, reading: readingProjects,
                pool: claimsFromPool ? matchingPool : nil,
                restoredSelection: Set(again?.projects ?? []),
                note: "The machine pulls the selected projects after Your set-up. Git uses the settings from setup.sh.",
                allowsSearch: true
            )
            if let setup = choices.scripts(provider) {
                scriptsSection(setup)
            }
            #if os(iOS)
            // The notes under the form, as a footer, where iOS puts a form's words.
            Section { } footer: { notes }
            #endif
        }
        .formStyle(.grouped)
        .disabled(working)
    }

    /// The pool Start from offers (#5366, board 1): one of this provider and size, with a
    /// ready machine if any has one. Nil when there is none, and Start from is not drawn.
    private var matchingPool: DaemonAPI.WarmPool? {
        let matches = WarmPoolWords.matching(pools, provider: provider, size: chosenSize)
        if let previous = again?.poolID, let pool = matches.first(where: { $0.id == previous }) { return pool }
        return matches.first
    }

    /// The size the form has chosen, as a pool names it.
    private var chosenSize: String? {
        shownFields.first.flatMap { chosen[$0.id]?.stringValue }
    }

    /// Whether Make claims from the pool: it is chosen, and has a ready machine.
    private var claimsFromPool: Bool {
        guard fromPool, let pool = matchingPool else { return false }
        return (pool.ready ?? 0) > 0
    }

    /// Start from (#5366, board 1, note 1): the pool, with how many are ready and how soon,
    /// or a new machine.
    @ViewBuilder
    private func startFrom(_ pool: DaemonAPI.WarmPool) -> some View {
        let ready = (pool.ready ?? 0) > 0
        Picker("Start from", selection: Binding(get: { ready && fromPool }, set: { fromPool = $0 })) {
            Text("Warm pool “\(pool.name)” · \(WarmPoolWords.startFromLine(pool))").tag(true)
                .selectionDisabled(!ready)
            Text("A new machine · \(WarmPoolWords.newMachineLine)").tag(false)
        }
        #if os(macOS)
        .pickerStyle(.radioGroup)
        #else
        .pickerStyle(.inline)
        #endif
    }

    /// The region the form has chosen, for the tested images.
    private var chosenRegion: String? {
        chosen["region"]?.stringValue.flatMap { $0.isEmpty ? nil : $0 }
    }

    /// The tested images of the chosen provider and region, when New Machine offers them.
    private var imageChoice: MachineImageChoice? {
        guard choices.images(provider) != nil, chosenRegion != nil, let imageRead else { return nil }
        return MachineImageChoice(imageRead.images)
    }

    /// Make starts from the tested image: one is there, it is chosen, and no pool is claimed.
    private var usesImage: Bool {
        useImage && !claimsFromPool && imageChoice?.image != nil
    }

    /// *Start from a tested image* (gate 2 of #9622): the image or why there is none, Set up
    /// from scratch, a refresh that runs or failed, and when the list was read.
    @ViewBuilder
    private func imageSection(_ source: NewMachineImages, region: String) -> some View {
        Section(MachineImageWords.title) {
            if let imageRead {
                let choice = MachineImageChoice(imageRead.images)
                Picker(MachineImageWords.title, selection: Binding(get: { useImage && choice.image != nil },
                                                                   set: { useImage = $0; imageGone = false })) {
                    Text(choice.image.map { MachineImageWords.imageLine($0) } ?? MachineImageWords.noImage).tag(true)
                        .selectionDisabled(choice.image == nil)
                    Text(MachineImageWords.fresh).tag(false)
                }
                .labelsHidden()
                #if os(macOS)
                .pickerStyle(.radioGroup)
                #else
                .pickerStyle(.inline)
                #endif
                if choice.image != nil {
                    Text(MachineImageWords.privacy).appText(.fine).foregroundStyle(.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
                if choice.belowSecurityFloor, choice.image == nil {
                    Text(MachineImageWords.belowSecurityFloor).appText(.supporting).foregroundStyle(.secondary)
                }
                if let line = MachineImageWords.refreshingLine(choice) {
                    HStack(spacing: 6) {
                        ProgressView().controlSize(.small)
                        Text(line).appText(.supporting).foregroundStyle(.secondary)
                    }
                }
                if let code = choice.failureCode {
                    VStack(alignment: .leading, spacing: 2) {
                        Text(MachineImageWords.refreshFailed).appText(.supporting)
                            .foregroundStyle(StateTint.failure.style(or: .secondary))
                        Text(MachineImageWords.failureLine(code)).appText(.fine).foregroundStyle(.secondary)
                    }
                }
                if imageGone {
                    HStack(spacing: 10) {
                        Text(MachineImageWords.unavailable).appText(.supporting)
                            .foregroundStyle(StateTint.failure.style(or: .secondary))
                            .fixedSize(horizontal: false, vertical: true)
                        Spacer(minLength: 0)
                        Button(MachineImageWords.continueFresh) { continueFresh() }.buttonStyle(.paper)
                    }
                }
                HStack(spacing: 10) {
                    Text(MachineImageWords.lastUpdate(imageRead.at)).appText(.fine).foregroundStyle(.secondary)
                    Spacer(minLength: 0)
                    Button(MachineImageWords.refreshTitle(choice)) { refreshImages(source, region: region) }
                        .buttonStyle(.paper)
                        .disabled(choice.refreshing || refreshStarting)
                }
                if let refreshProblem {
                    Text("\(MachineImageWords.refreshCouldNotStart) \(refreshProblem)").appText(.fine)
                        .foregroundStyle(StateTint.failure.style(or: .secondary))
                        .fixedSize(horizontal: false, vertical: true)
                }
            } else if let imagesProblem {
                Text(imagesProblem).appText(.supporting).foregroundStyle(.secondary)
                Text(MachineImageWords.fresh).appText(.supporting)
            } else {
                HStack(spacing: 6) {
                    ProgressView().controlSize(.small)
                    Text(MachineImageWords.fresh).appText(.supporting).foregroundStyle(.secondary)
                }
            }
        }
    }

    /// Shows the cached list at once, then reads it, and again every 10 seconds while a refresh
    /// runs or waits. A late answer never undoes a newer one (the policy's version).
    private func followImages() async {
        imagesProblem = nil
        guard let source = choices.images(provider), let region = chosenRegion else {
            imageRead = nil
            return
        }
        let scope = "\(provider?.rawValue ?? "")·\(region)"
        if imageScope != scope {
            imageScope = scope
            imageRead = source.cached(region)
        }
        while !Task.isCancelled {
            switch await source.read(region) {
            case .success(let read):
                guard !Task.isCancelled else { return }
                if read.images.policy.version >= (imageRead?.images.policy.version ?? 0) {
                    imageRead = read
                }
            case .failure(let refusal):
                if imageRead == nil { imagesProblem = refusal.message }
            }
            guard let imageRead, MachineImageChoice(imageRead.images).refreshing else { return }
            try? await Task.sleep(for: .seconds(10))
        }
    }

    /// Refresh, Create a tested image or Retry: shows the refresh as asked at once, and puts the
    /// status back with the reason when it could not start.
    private func refreshImages(_ source: NewMachineImages, region: String) {
        guard !refreshStarting, let before = imageRead else { return }
        refreshStarting = true
        refreshProblem = nil
        var asked = before
        asked.images.policy.refreshQueued = true
        imageRead = asked
        Task {
            let result = await source.refresh(region, before.images.policy.version)
            refreshStarting = false
            switch result {
            case .success(let read):
                imageRead = read
                imageFollow += 1
            case .failure(let refusal):
                imageRead = before
                refreshProblem = refusal.message
            }
        }
    }

    /// Continue with fresh setup, after the chosen image went (gate 2: a deliberate choice,
    /// never another image that was not checked).
    private func continueFresh() {
        useImage = false
        imageGone = false
        imageFollow += 1
        makeNow()
    }

    /// What happens once it is made, and on iOS what it costs. The provider's refusal is the
    /// sheet's note at its foot (#8755, #9234).
    @ViewBuilder
    private var notes: some View {
        VStack(alignment: .leading, spacing: 8) {
            Text("It joins as a machine by itself once it has started. The provider charges for it from when it is made.")
                .appText(.supporting).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
            #if os(iOS)
            if !cost.isEmpty {
                Text(cost).appText(.supporting).foregroundStyle(.secondary)
            }
            #endif
        }
    }

    /// A text field with its title beside it: iOS's form shows only a field's prompt.
    @ViewBuilder
    private func labeled(_ title: String, @ViewBuilder field: () -> some View) -> some View {
        #if os(iOS)
        LabeledContent(title) { field().multilineTextAlignment(.trailing) }
        #else
        field()
        #endif
    }

    /// The form's fields: all of the provider's, or with the Mac's choices only its size.
    private var shownFields: [Field] {
        guard showsMachineOptions else { return schema }
        let size = schema.first { $0.id.lowercased() == "size" || $0.title.lowercased() == "size" }
            ?? schema.first { $0.kind == "enum" }
        return size.map { [$0] } ?? []
    }

    private var title: String {
        guard let provider, let named = providers.first(where: { $0.id == provider }) else { return "Create a machine" }
        return providers.count > 1 ? "Create a machine" : "Create a machine on \(named.name)"
    }

    @ViewBuilder
    private func fieldView(_ field: Field) -> some View {
        switch field.kind {
        case "enum":
            Picker(field.title, selection: binding(field, default: field.choices.first ?? "")) {
                ForEach(field.choices, id: \.self) { choice in
                    // A size's title has its price already (#6577).
                    Text(field.titles[choice] ?? field.costs[choice].map { "\(choice) — \($0)" } ?? choice).tag(choice)
                }
            }
        case "boolean":
            Toggle(field.title, isOn: Binding(get: { values[field.id]?.boolValue ?? false },
                                              set: { values[field.id] = .bool($0) }))
                #if os(macOS)
                .toggleStyle(.switch)
                .accessibilityLabel(field.title)
                #endif
        case "integer", "number":
            labeled(field.title) {
                TextField(field.title, text: Binding(get: { values[field.id].map { $0.intValue.map(String.init) ?? "" } ?? "" },
                                                     set: { values[field.id] = Int($0).map(JSONValue.int) }),
                          prompt: field.placeholder.map(Text.init))
                    #if os(iOS)
                    .keyboardType(.numberPad)
                    #endif
            }
        default:
            labeled(field.title) {
                TextField(field.title, text: binding(field, default: ""), prompt: field.placeholder.map(Text.init))
            }
        }
    }

    private func binding(_ field: Field, default value: String) -> Binding<String> {
        Binding(get: { values[field.id]?.stringValue ?? value },
                set: { values[field.id] = $0.isEmpty ? nil : .string($0) })
    }

    private var trimmedName: String { name.trimmingCharacters(in: .whitespacesAndNewlines) }
    private var ready: Bool {
        !loading && !working && provider != nil && AddMachine.validName(trimmedName) && rootProblem == nil
            && !readingProjects && !eligibleProjects.isDisjoint(with: projectsToPull)
    }

    private var eligibleProjects: Set<String> {
        guard case .success(let list) = projectList else { return [] }
        return Set(list.projects.compactMap { project in
            project.repository.flatMap { GitRemote($0.url) }.map { _ in project.id }
        })
    }

    private var projectsToPull: Set<String> {
        if claimsFromPool { return Set(matchingPool?.projects ?? []) }
        return selectedProjects
    }

    /// A root.sh that is there and can't be used (over its limit, unreadable): a make would stop.
    private var rootProblem: String? {
        guard choices.scripts(provider)?.canSign == true else { return nil }
        return scripts?.first { $0.name == "root" && $0.present }?.problem
    }

    /// *Your scripts, from ‹sender›* (#7157): each script there, its size and whether it is
    /// approved; none, and where they go; or why they can't be read.
    @ViewBuilder
    private func scriptsSection(_ setup: NewMachineScripts) -> some View {
        Section("Your scripts, from \(setup.sender)") {
            if let scripts {
                let there = scripts.filter(\.present)
                if there.isEmpty {
                    Text("None. Put root.sh or setup.sh in ~/.agents/machine-setup/ on \(setup.sender).")
                        .foregroundStyle(.secondary)
                }
                ForEach(there) { script in
                    LabeledContent(script.file) {
                        Text(MachineScriptWords.makeRow(script))
                            .foregroundStyle(script.problem != nil && script.name == "root"
                                             ? StateTint.failure.style(or: .secondary) : AnyShapeStyle(.secondary))
                    }
                }
                if !setup.canSign, !there.isEmpty {
                    Text("Scripts need your machine lock: a device of your lock signs each one. This machine is made without them.")
                        .appText(.fine).foregroundStyle(.secondary)
                }
            } else if let scriptsProblem {
                Text(scriptsProblem).foregroundStyle(.secondary)
            } else {
                ProgressView().controlSize(.small)
            }
        }
    }

    /// Reads the scripts live: an approval must show the text that is there now.
    private func readScripts() async {
        guard let setup = choices.scripts(provider) else {
            scripts = nil
            return
        }
        switch await setup.read() {
        case .success(let read):
            scripts = read
            scriptsProblem = nil
        case .failure(let refusal):
            scriptsProblem = refusal.message
        }
    }

    /// What the chosen options cost, when the provider names it (`x-costs`).
    private var cost: String {
        schema.compactMap { field in chosen[field.id]?.stringValue.flatMap { field.costs[$0] } }.joined(separator: " · ")
    }

    /// The choices with each enum's first value where none was picked, as the form shows it.
    private var chosen: [String: JSONValue] {
        var all = values
        for field in schema where field.kind == "enum" && all[field.id] == nil {
            if let first = field.choices.first { all[field.id] = .string(first) }
        }
        return all
    }

    /// Reads the provider's form, and puts every field on what New Machine would make, or on
    /// the choices a make that failed had.
    private func reload(keeping kept: NewMachineDraft? = nil) async {
        loading = true
        defer { loading = false }
        switch await load(provider) {
        case .success(let options):
            provider = options.id ?? provider ?? providers.first?.id
            schema = Field.read(options.schema)
            if let kept {
                name = kept.name
                values = kept.values
                idleMinutes = kept.stopWhenIdleMinutes ?? idleMinutes
            } else {
                // A name typed already stays when the provider changes.
                if name.isEmpty || name.hasPrefix("machine-") { name = options.name ?? name }
                values = options.values?.objectValue ?? [:]
            }
        case .failure(let refusal):
            problem = refusal.message
        }
    }

    /// Make: first the scripts, read again; one that is new or changed since it was approved for
    /// new machines is reviewed before the make (#7157). Nothing changed shows nothing.
    private func press() {
        guard let setup = choices.scripts(provider), setup.canSign else { return makeNow() }
        // One make at a time: a second Return or click while it works does nothing (#9143).
        guard work.begin() else { return }
        Task {
            await readScripts()
            work.end()
            let asks = (scripts ?? []).filter(\.needsApprovalForMade)
            if rootProblem != nil { return }
            if asks.isEmpty { makeNow() } else { review = NewMachineReview(scripts: asks) }
        }
    }

    private func makeNow() {
        guard ready, let provider, work.begin() else { return }
        problem = nil
        let draft = NewMachineDraft(provider: provider, name: trimmedName, values: chosen,
                                    stopWhenIdleMinutes: showsMachineOptions ? idleMinutes : nil,
                                    projects: claimsFromPool ? [] : selectedProjects.intersection(eligibleProjects).sorted(),
                                    fromPool: claimsFromPool, poolID: claimsFromPool ? matchingPool?.id : nil,
                                    imagePreference: claimsFromPool || imageChoice == nil ? nil : (usesImage ? .tested : .fresh),
                                    imageID: usesImage ? imageChoice?.image?.id : nil)
        Task {
            let refused = await make(draft)
            work.end()
            if refused == MachineImageWords.unavailable {
                imageGone = true
                imageFollow += 1
            } else if let refused {
                problem = refused
            } else {
                dismiss()
            }
        }
    }
}

/// A piece of work a sheet does one at a time (#9143): `begin` starts it only when none is
/// working, so a second Return or click while a machine is made makes no second machine, which
/// a provider can charge for.
struct OneAtATime: Equatable, Sendable {
    private(set) var isOn = false

    /// Starts the work and says true, or says false when one is working already.
    mutating func begin() -> Bool {
        guard !isOn else { return false }
        isOn = true
        return true
    }

    mutating func end() { isOn = false }
}
