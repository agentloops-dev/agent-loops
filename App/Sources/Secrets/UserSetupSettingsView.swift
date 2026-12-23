import AgentsKitCore
import SwiftUI

/// Settings ▸ You ▸ Secrets (#5257), Accounts (#5258) and Environment (#5260), which were Status pages
/// (#10025): every secret, account or variable of the person's on one pane, with the selected one's detail
/// beside the list (`SecretsPageView`, `AccountsPageView`, `EnvironmentPageView`). A link to another of them
/// asks Settings for its pane. The Remote and the web page draw the same as Status pages. Here a pane shows what can be
/// set: no "Last update" line and no time one was last used (#10018, Alex 2026-12-19).
struct UserSetupSettingsView: View {
    let kind: StatusSecretsKind
    @Environment(AppModel.self) private var model
    /// Reveal and Copy (#5115, #5116), opened with this window's own key.
    @State private var show = SecretShowState { ControlConfig.sealing() }

    var body: some View {
        page.environment(\.showsAccessTimes, false)
    }

    @ViewBuilder private var page: some View {
        @Bindable var model = model
        let names = SecretInfoWords.names(model.controlPlaneHosts ?? [], thisMac: model.thisMacHostID)
        if kind == .environment {
            // Environment (#5260): Yours through the control plane, each repo's through its machine's host.
            EnvironmentPageView(control: model.controlRequests, state: model.userScope, source: model,
                                selection: $model.environmentSelection,
                                openSecret: { model.showSecrets(item: "yours/\($0)") })
                .navigationTitle(EnvironmentPage.title)
        } else if kind == .secrets {
            // Through the window's own connection, which hears when they change (#1760).
            SecretsPageView(control: model.controlRequests, state: model.userScope, source: model,
                            machineNames: names, show: show, selection: $model.secretsSelection,
                            agentTitle: { id in model.work.agent(id)?.title },
                            openAccount: { model.showAccounts(item: $0.id) },
                            projectName: { model.projectNames.name(of: $0) }, projectNames: model.projectNames.names)
                .navigationTitle(SecretsPage.title)
        } else {
            AccountsPageView(control: model.controlRequests, state: model.userScope, machineNames: names,
                             show: ControlConfig.client == nil ? nil : show, selection: $model.accountsSelection,
                             openSecret: { model.showSecrets(item: "yours/\($0)") })
                .navigationTitle(AccountsPage.title)
        }
    }
}
