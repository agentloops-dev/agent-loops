import AgentsKitCore
import SwiftUI
import UIKit

/// Settings (#846, #9235): the Mac's groups (`SettingsScope`: You · This app · Agents · Machines ·
/// Control plane) as Paper inset groups (`PaperSettingsSection`) in a large-detent sheet, 640 on
/// iPad, each row opening its page ("iPhone and iPad (Approved, #9120)", gate #9126). Control
/// plane, machine, user and agent configuration settings are Mac + web (#2796, #2798): the
/// Remote has only Agents ▸ Policy (#2957), the daily summary's control (#3351), a machine's
/// page and Image Hosts (#7140). Machines lists only the project in view (#8952).
struct RemoteSettings: View {
    @Environment(\.dismiss) private var dismiss
    @Environment(RemoteModel.self) private var model
    @State private var path: [RemoteSettingsDestination] = []

    var body: some View {
        NavigationStack(path: $path) {
            ScrollView {
                VStack(alignment: .leading, spacing: Paper.Space.xl) {
                    you
                    agents
                    machines
                    thisApp
                    controlPlane
                    forget
                }
                .padding(.horizontal, Paper.Space.page)
                .padding(.vertical, Paper.Space.l)
            }
            .background(Paper.ground)
            // A sheet over the page's banner, so it says it too (#5147).
            .staleBanner()
            .navigationTitle("Settings")
            .navigationBarTitleDisplayMode(.inline)
            .navigationDestination(for: RemoteSettingsDestination.self) { destination in
                destination.page { path.append($0) }
            }
            .task(id: model.settingsDestination) {
                // Asked for from outside (#10260): open on that page.
                guard let asked = model.settingsDestination else { return }
                path = [asked]
                model.settingsDestination = nil
            }
            .toolbar {
                ToolbarItem(placement: .confirmationAction) {
                    Button("Done") { dismiss() }.keyboardShortcut(.cancelAction)
                }
            }
        }
        .paperSheet(.wide)
    }

    private func link(_ destination: RemoteSettingsDestination) -> some View {
        PaperSettingsLink(destination.title, icon: destination.icon) {
            destination.page { path.append($0) }
        }
    }

    /// The person's own: how this device tells them, and the voice (#9126's board).
    private var you: some View {
        PaperSettingsSection(SettingsScope.you.title) {
            // The notice limits are rules of Agents ▸ Policy now (#2957, FR-023).
            PaperSettingsLink("Notifications", icon: "bell") {
                SettingsPage("Notifications") { LiveActivitySettingsSection() }
            }
            PaperSettingsLink("Voice", icon: "waveform") {
                SettingsPage("Voice") { VoiceSettingsSection() }
            }
            // Moved from Status (#10260), as on the Mac (#10018).
            link(.secrets)
            link(.accounts)
            link(.environment)
        }
    }

    private var thisApp: some View {
        PaperSettingsSection(SettingsScope.thisApp.title) {
            // Kept on the Mac's host, the same on every client (#1033, #2079). The archive
            // switch is a rule of Agents ▸ Policy now (FR-023).
            PaperSettingsLink("Sidebar", icon: "sidebar.left") {
                SettingsPage("Sidebar") { SidebarSettingsSection() }
            }
            #if DEBUG
            // Each standard component in each state, light and dark (#8629). Debug builds only.
            PaperSettingsLink(ComponentGallery.title, icon: "square.grid.2x2") {
                ComponentGalleryView().navigationBarTitleDisplayMode(.inline)
            }
            #endif
            // The docs site (#1327), as the Mac's Help ▸ Agents Help: a one-line row (#10372).
            Link(destination: HelpSite.url) {
                HStack(spacing: Paper.Space.m) {
                    Image(icon: "bubble.left")
                        .foregroundStyle(Paper.secondary)
                        .accessibilityHidden(true)
                    Text("Help").appText(.supporting).foregroundStyle(Paper.ink)
                    Spacer(minLength: 0)
                    Image(icon: "arrow.up.right")
                        .appText(.fine)
                        .foregroundStyle(Paper.tertiary)
                        .accessibilityHidden(true)
                }
                .padding(.horizontal, Paper.Space.m)
                .padding(.vertical, Paper.Space.s)
                .frame(minHeight: Paper.SettingsRow.height)
                .contentShape(Rectangle())
            }
            .accessibilityLabel("Help, opens the docs in the browser")
        }
    }

    /// Forget This iPhone… in a group of its own at the end (#10372).
    @ViewBuilder private var forget: some View {
        if UIDevice.current.userInterfaceIdiom == .phone, !model.needsPairing {
            PaperSettingsSection("This \(UIDevice.current.model)") {
                ForgetThisDeviceRow(inSettings: true)
            }
        }
    }

    /// Agents ▸ Policy is Core (#2957, FR-027): every rule and where it comes from, changed here
    /// as on the Mac (#3344). Locked when the organisation sets it: it still opens, to read.
    private var agents: some View {
        let lock = RemoteSettingsWords.policyLock(model.policyState)
        return PaperSettingsSection(SettingsScope.agents.title) {
            PaperSettingsLink(PolicyLayersWords.title, icon: PolicyLayersWords.symbol,
                              state: lock.map { .locked(by: $0) } ?? .ready) {
                PolicyPane(host: model.policyHost, revision: model.policyRevision)
                    .staleBanner()
                    .navigationTitle(PolicyLayersWords.title)
                    .navigationBarTitleDisplayMode(.inline)
            }
            // Moved from Activity (#10260), as on the Mac's Machines ▸ Runtimes (#10018).
            link(.runtimes)
        }
    }

    /// Image hosts (#7140), as in Settings on the Mac.
    @ViewBuilder private var machines: some View {
        if !model.imageHostMachines.isEmpty {
            PaperSettingsSection(SettingsScope.machines.title) {
                PaperSettingsLink(ImageHostsWords.title, icon: ImageHostsWords.symbol) {
                    RemoteImageHostsPage()
                        .staleBanner()
                        .navigationTitle(ImageHostsWords.title)
                        .navigationBarTitleDisplayMode(.inline)
                }
            }
        }
    }

    /// Where this device reaches the control plane: when it last answered, or the failed state
    /// with Try Again. Its own settings are Mac + web (#2796).
    private var controlPlane: some View {
        LastUpdateTimeline(read: model.lastReadAt ?? .distantPast) { now in
            let row = RemoteSettingsWords.controlPlane(reach: model.controlPlaneReach, connected: model.isConnected,
                                                       needsPairing: model.needsPairing, read: model.lastReadAt, now: now)
            PaperSettingsSection("Connection") {
                // The failed state as the row's (a field note under it), but Try Again stays
                // pressable: the row's own failed state turns its control off.
                VStack(alignment: .leading, spacing: 0) {
                    PaperSettingsRow(row.title, help: row.help) {
                        if row.failure != nil {
                            Button("Try Again") { model.tryAgainNow() }
                                .buttonStyle(.paper)
                                .controlSize(.small)
                        }
                    }
                    if let failure = row.failure {
                        FieldNote(tone: .failure, text: failure)
                            .padding(.horizontal, Paper.Space.m)
                            .padding(.bottom, Paper.Space.s)
                    }
                }
            }
        }
    }
}

/// Forget This iPhone… (#344, 071 FR-015): the control plane forgets this device, and only
/// it, asked first as the window asks before forgetting a client. Gone, the app asks for a
/// code again.
struct ForgetThisDeviceRow: View {
    @Environment(RemoteModel.self) private var model
    @State private var confirming = false
    var inSettings = false

    private var device: String { UIDevice.current.model }

    var body: some View {
        Button {
            confirming = true
        } label: {
            Text("Forget This \(device)…")
                .appText(.supporting)
                .frame(maxWidth: inSettings ? .infinity : nil, alignment: .leading)
                .frame(minHeight: inSettings ? Paper.SettingsRow.height : nil)
                .padding(.horizontal, inSettings ? Paper.Space.m : 0)
                .contentShape(Rectangle())
        }
        .paperRowButton()
        .heldAlert("Forget this \(device)?", isPresented: $confirming) {
            // Not forgotten: the scene's failure toast (#4737).
            Button("Forget", role: .destructive) {
                Task { if let why = await model.forgetThisDevice() { model.report(why) } }
            }
            Button("Cancel", role: .cancel) {}
        } message: {
            Text("This \(device) is cut off at once, at home and away, until it is paired again.")
        }
    }
}

/// A page that Settings opens: the shared section's rows on Paper's ground, under the banner.
struct SettingsPage<Content: View>: View {
    let title: String
    @ViewBuilder let content: () -> Content

    init(_ title: String, @ViewBuilder content: @escaping () -> Content) {
        self.title = title
        self.content = content
    }

    var body: some View {
        Form { content() }
            .scrollContentBackground(.hidden)
            .background(Paper.ground)
            .staleBanner()
            .navigationTitle(title)
            .navigationBarTitleDisplayMode(.inline)
    }
}

/// A page of Settings that was a Status or Activity page (#10260): Secrets (#5257), Accounts (#5258),
/// Environment (#5260) and Runtimes, as the Mac's Settings has them (#10018).
enum RemoteSettingsDestination: Hashable {
    case secrets, accounts, environment, runtimes

    var title: String {
        switch self {
        case .secrets: StatusSecretsKind.secrets.title
        case .accounts: StatusSecretsKind.accounts.title
        case .environment: StatusSecretsKind.environment.title
        case .runtimes: StatusSection.runtimes
        }
    }

    var icon: String {
        switch self {
        case .secrets: StatusSecretsKind.secrets.systemImage
        case .accounts: StatusSecretsKind.accounts.systemImage
        case .environment: StatusSecretsKind.environment.systemImage
        case .runtimes: "cpu"
        }
    }

    /// The page; `open` pushes another page of Settings (a secret's account, an account's secret).
    @MainActor @ViewBuilder
    func page(open: @escaping (RemoteSettingsDestination) -> Void) -> some View {
        switch self {
        case .secrets: RemoteStatusSecretsPage(kind: .secrets, open: open).staleBanner().paperGround()
        case .accounts: RemoteStatusSecretsPage(kind: .accounts, open: open).staleBanner().paperGround()
        case .environment: RemoteEnvironmentPage(open: open).staleBanner().paperGround()
        case .runtimes: RuntimesView().shows([.runtimes, .allowances]).paperGround()
        }
    }
}

/// Settings ▸ Secrets (#5257) and Settings ▸ Accounts (#5258), as the window's: a page each, with no Reveal or Copy
/// (tier Mac + web, #5112).
struct RemoteStatusSecretsPage: View {
    let kind: StatusSecretsKind
    let open: (RemoteSettingsDestination) -> Void
    @Environment(RemoteModel.self) private var model

    var body: some View {
        @Bindable var model = model
        let names = SecretInfoWords.names(model.controlHosts)
        if kind == .secrets {
            SecretsPageView(control: model.controlPlane, state: model.userScope, source: model,
                            machineNames: names, hostName: "the Mac",
                            selection: $model.secretsSelection, agentTitle: { model.work.agent($0)?.title },
                            openAccount: { account in
                                model.accountsSelection = account.id
                                open(.accounts)
                            },
                            projectName: { model.projectNames.name(of: $0) })
                .navigationTitle(SecretsPage.title)
                .navigationBarTitleDisplayMode(.inline)
        } else {
            AccountsPageView(control: model.controlPlane, state: model.userScope, machineNames: names,
                             selection: $model.accountsSelection,
                             openSecret: { name in
                                 model.secretsSelection = "yours/\(name)"
                                 open(.secrets)
                             })
                .navigationTitle(AccountsPage.title)
                .navigationBarTitleDisplayMode(.inline)
        }
    }
}

/// Settings ▸ Image Hosts on the Remote (#7140): the shared pane, with a menu of the machines that keep the list.
struct RemoteImageHostsPage: View {
    @Environment(RemoteModel.self) private var model

    var body: some View {
        let machines = model.imageHostMachines
        ImageHostsPane(model: model, machines: machines) { machine, choose in
            Picker("Machine", selection: Binding(get: { machine.id }, set: { choose($0) })) {
                ForEach(machines, id: \.id) { Text(verbatim: $0.name).tag($0.id) }
            }
            .labelsHidden()
            .pickerStyle(.menu)
            .disabled(machines.count < 2)
        }
    }
}
