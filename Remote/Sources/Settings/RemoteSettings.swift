import AgentsKitCore
import SwiftUI

/// Settings (#846, #9235): the Mac's groups (`SettingsScope`: You · This app · Agents · Machines ·
/// Control plane) as Paper inset groups (`PaperSettingsSection`) in a large-detent sheet, 640 on
/// iPad, each row opening its page ("iPhone and iPad (Approved, #9120)", gate #9126). Control
/// plane, machine, user and agent configuration settings are Mac + web (#2796, #2798): the
/// Remote has only Agents ▸ Policy (#2957), the daily summary's control (#3351), a machine's
/// page and Image Hosts (#7140). Machines lists only the project in view (#8952).
struct RemoteSettings: View {
    @Environment(\.dismiss) private var dismiss
    @Environment(RemoteModel.self) private var model

    var body: some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: Paper.Space.xl) {
                    you
                    thisApp
                    agents
                    machines
                    controlPlane
                }
                .padding(.horizontal, Paper.Space.page)
                .padding(.vertical, Paper.Space.l)
            }
            .background(Paper.ground)
            // A sheet over the page's banner, so it says it too (#5147).
            .staleBanner()
            .navigationTitle("Settings")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .confirmationAction) {
                    Button("Done") { dismiss() }.keyboardShortcut(.cancelAction)
                }
            }
        }
        .paperSheet(.wide)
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
        }
    }

    private var thisApp: some View {
        PaperSettingsSection(SettingsScope.thisApp.title) {
            // Kept on the Mac's host, the same on every client (#1033, #2079). The archive
            // switch is a rule of Agents ▸ Policy now (FR-023).
            PaperSettingsLink("Sidebar", icon: "sidebar.left") {
                SettingsPage("Sidebar") { SidebarSettingsSection() }
            }
            // The feature flags in work, then the features that are not GA, a switch each, on every
            // client (#6052, #6604, Core).
            PaperSettingsLink(EarlyFeaturesSection.title, icon: "sparkles") {
                SettingsPage(EarlyFeaturesSection.title) { EarlyFeaturesSection(said: model.partsMaturity) }
            }
            #if DEBUG
            // Each standard component in each state, light and dark (#8629). Debug builds only.
            PaperSettingsLink(ComponentGallery.title, icon: "square.grid.2x2") {
                ComponentGalleryView().navigationBarTitleDisplayMode(.inline)
            }
            #endif
            // The docs site (#1327), as the Mac's Help ▸ Agents Help.
            PaperSettingsRow("Help", help: "The docs, in the browser.") {
                Link(destination: HelpSite.url) {
                    Image(icon: "arrow.up.right.square")
                        .frame(minWidth: Paper.Size.hit, minHeight: Paper.Size.hit)
                        .contentShape(Rectangle())
                }
                .accessibilityLabel("Open Help")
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
        }
    }

    /// The project's machines, each opening its page; offline in words (#9236). Then a
    /// machine's image hosts (#7140), as the Mac's Settings ▸ Machines ▸ Image Hosts.
    @ViewBuilder private var machines: some View {
        let shown = RemoteSettingsWords.projectMachines(model.folders, project: model.shownProject)
        if !shown.isEmpty || !model.imageHostMachines.isEmpty {
            PaperSettingsSection(SettingsScope.machines.title) {
                ForEach(shown, id: \.host) { machine in
                    let offline = model.machineOffline(machine.host)
                    PaperSettingsLink(model.machineName(machine.host),
                                      icon: offline ? OfflineRowWords.icon : "server.rack",
                                      help: RemoteSettingsWords.machineHelp(offline: offline, folders: machine.folders)) {
                        RemoteMachinePage(host: machine.host).staleBanner().paperGround()
                    }
                }
                if !model.imageHostMachines.isEmpty {
                    PaperSettingsLink(ImageHostsWords.title, icon: ImageHostsWords.symbol) {
                        RemoteImageHostsPage()
                            .staleBanner()
                            .navigationTitle(ImageHostsWords.title)
                            .navigationBarTitleDisplayMode(.inline)
                    }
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
            PaperSettingsSection(SettingsScope.controlPlane.title) {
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

/// Status ▸ Secrets (#5257) and Status ▸ Accounts (#5258), as the window's: a page each, with no Reveal or Copy
/// (tier Mac + web, #5112).
struct RemoteStatusSecretsPage: View {
    let kind: StatusSecretsKind
    @Environment(RemoteModel.self) private var model

    var body: some View {
        @Bindable var model = model
        let names = SecretInfoWords.names(model.controlHosts)
        if kind == .secrets {
            SecretsPageView(control: model.controlPlane, state: model.userScope, source: model,
                            machineNames: names, hostName: "the Mac",
                            selection: $model.secretsSelection, agentTitle: { model.work.agent($0)?.title },
                            openAccount: { account in
                                model.openStatusPage(.accountsStatus, from: \.secretsSelection, select: \.accountsSelection, account.id)
                            },
                            projectName: { model.projectNames.name(of: $0) })
                .navigationTitle(SecretsPage.title)
                .navigationBarTitleDisplayMode(.inline)
        } else {
            AccountsPageView(control: model.controlPlane, state: model.userScope, machineNames: names,
                             selection: $model.accountsSelection,
                             openSecret: { name in
                                 model.openStatusPage(.secretsStatus, from: \.accountsSelection, select: \.secretsSelection, "yours/\(name)")
                             })
                .navigationTitle(AccountsPage.title)
                .navigationBarTitleDisplayMode(.inline)
        }
    }
}

extension RemoteModel {
    /// From one Status page's pushed detail to an item on the other (#5258): the detail goes back first, and the other
    /// page opens a moment later with its item selected. On iPhone, a page changed under a pushed detail drops back to
    /// the sidebar.
    func openStatusPage(_ page: SidebarItem, from: ReferenceWritableKeyPath<RemoteModel, String?>,
                        select: ReferenceWritableKeyPath<RemoteModel, String?>, _ id: String) {
        self[keyPath: from] = nil
        Task { @MainActor in
            try? await Task.sleep(for: .milliseconds(400))
            self[keyPath: select] = id
            sidebarItem = page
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
