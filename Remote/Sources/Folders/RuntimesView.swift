import AgentsKitCore
import SwiftUI

/// Each runtime on the Mac and where its allowance stands (065, US4): out, since when,
/// when it is next checked, and what is left of its plan. The Mac's Agent Runtimes
/// words, as a list. Mark available is a swipe action.
/// An account added to a runtime (#840) is its own row; Add Account is in the toolbar and
/// Remove is a swipe. Signing one in is done on the Mac, in Status (#2255, #3631). An org account (#999) is a row too,
/// which only the organisation removes, and a runtime with accounts has **Reaches the Model
/// By** under its own row.
struct RuntimesView: View {
    @Environment(RemoteModel.self) private var model

    @State private var reading = false
    @State private var read = false
    @State private var allowancesFailed = false
    @State private var byProject: [DaemonAPI.SpendTotal] = []

    var body: some View {
        List {
            if let daily = DailyLimitWords(model.costState, byProject: byProject, projectName: { model.projectNames.name(of: $0) }) {
                VStack(alignment: .leading, spacing: Paper.Space.s) {
                    AllowanceMeter(daily.meter, width: nil)
                    Text(daily.line).appText(.supporting).monospacedDigit()
                }
                .accessibilityElement(children: .combine)
            }
            if model.isConnected, !read, model.runtimes.isEmpty, model.runtimeAllowances == nil {
                PageFirstLoad(.rows, reading: "Reading runtimes and allowances…")
            } else if reading {
                PageUpdating()
            } else if model.isConnected, model.runtimesFailure[.mac] != nil || allowancesFailed {
                PaneBanner(tone: .failure, "Could not read all runtimes and allowances.") {
                    Button("Try Again") { Task { await reload() } }.buttonStyle(.paper)
                }
            } else if read, model.runtimeAllowances?.rows.isEmpty != false, model.runtimes.isEmpty {
                PageEmpty("No runtimes yet", icon: "cpu", line: "Available runtimes show here.")
            }
            if model.runtimeAllowances?.rows.isEmpty != false {
                ForEach(model.runtimes) { runtime in
                    PaperRow(runtime.runtime.name, detail: runtime.unavailableReason, icon: "cpu", time: nil)
                }
            }
            if let allowances = model.runtimeAllowances {
                // The line at the top, when StaleBanner does not say it (#5145).
                if !model.isStale, let read = readAt(allowances) {
                    LastUpdateText(read: read).listRowBackground(Color.clear)
                }
                ForEach(allowances.rows) { row in
                    VStack(alignment: .leading, spacing: 6) {
                        RuntimeAllowanceRow(row: row, at: allowances.at, setBy: setBy(of: row))
                        if row.state.isOut {
                            Button("Mark Available") {
                                Task { await model.markRuntimeAvailable(row.credentialKey) }
                            }
                            .buttonStyle(.paper)
                        }
                        if row.accountID == nil, let choices = choices(of: row), choices.shows {
                            ReachesTheModelByMenu(choices: choices)
                        }
                    }
                        .swipeActions {
                            if row.state.isOut {
                                Button("Mark available") { Task { await model.markRuntimeAvailable(row.credentialKey) } }
                                    .tint(Paper.edge)
                            }
                            if let account = account(of: row) {
                                Button("Remove", role: .destructive) { removing = account }
                            }
                        }
                }
            }
            // The person's own pass-through names on the Mac, a name the policy refuses dimmed (#998).
            if !model.passThrough.names.isEmpty {
                Section("Variables passed to runtimes") {
                    ForEach(model.passThrough.names) { name in
                        VStack(alignment: .leading, spacing: 2) {
                            PassThroughRows(names: [name])
                            if let runtime = name.runtime {
                                Text(OrgPolicyWords.runtimeName(runtime)).appText(.fine).foregroundStyle(Paper.secondary)
                            }
                        }
                    }
                }
            }
            if model.accountProfiles.contains(where: { !$0.isOrganisation }) {
                Section {} footer: {
                    Text("Sign in to an added account on the Mac, in Status.")
                }
            }
        }
        .toolbar {
            if !accountRuntimes.isEmpty {
                Menu {
                    ForEach(accountRuntimes) { status in
                        Button(status.runtime.name) {
                            newName = ""
                            addingTo = status.runtime
                        }
                    }
                } label: {
                    Label("Add Account", icon: "person.badge.plus")
                }
            }
        }
        .heldAlert({ "Add a \($0.name) account" }, item: { addingTo },
                   dismiss: { if addingTo == $0 { addingTo = nil } }) { runtime in
            TextField("Name, such as Work", text: $newName)
            Button("Add") {
                // Not added: the scene's failure toast (#4737).
                Task { if let why = await model.addAccount(runtimeID: runtime.id, name: newName) { model.report(why) } }
            }
            Button("Cancel", role: .cancel) {}
        } message: { _ in
            Text("You choose it when you start a session. \(AccountWords.signInOnTheMac)")
        }
        .removeAccountAlert($removing, stopping: { model.agentsHolding(account: $0).count }, from: "the Mac") { account in
            Task { await model.removeAccount(account) }
        }
        .phoneList()
        .navigationTitle(StatusSection.runtimes)
        .navigationBarTitleDisplayMode(.inline)
        .markedStale(model.isStale)
        .task(id: model.isConnected) { await reload() }
        .refreshable { await reload() }
    }

    /// The list, the allowances and the names passed through. Pull to refresh does the same.
    private func reload() async {
        guard model.isConnected, !reading else { return }
        reading = true
        defer { reading = false }
        await DaemonClient.$patience.withValue(.seconds(8)) {
            async let runtimes: Void = model.refreshRuntimes()
            async let allowances = model.refreshRuntimeAllowances()
            async let passThrough: Void = model.refreshPassThrough()
            async let cost: Void = model.refreshCostState()
            async let spend = model.usageSpend(.day)
            let (_, gotAllowances, _, _, totals) = await (runtimes, allowances, passThrough, cost, spend)
            guard !Task.isCancelled else { return }
            allowancesFailed = !gotAllowances
            if !totals.isEmpty { byProject = totals.flatMap(\.byProject) }
            read = true
        }
    }

    @State private var addingTo: Runtime?
    @State private var newName = ""
    @State private var removing: AccountProfile?

    /// The Mac's runtimes that keep their sign-in in a folder, so take more than one account,
    /// and are on the Mac.
    private var accountRuntimes: [RuntimeStatus] {
        model.runtimes.filter { $0.runtime.accountFolderVariable != nil && !$0.availability.isMissing }
    }

    /// The organisation's mark when its policy does not allow the row's runtime (#998).
    /// The oldest read on the page: the allowances' and the runtimes' last runtimes/list.
    private func readAt(_ allowances: RuntimeAllowances) -> Date? {
        (model.runtimes.map(\.checkedAt) + [allowances.at]).min()
    }

    private func setBy(of row: RuntimeAllowances.Row) -> DaemonAPI.PolicySetBy? {
        let runtimeID = row.credentialKey.split(separator: ":").first.map(String.init)
        return model.runtimes.first { $0.id == runtimeID }?.setBy
    }

    /// The account a row is for, when the person may remove it: not an org account.
    private func account(of row: RuntimeAllowances.Row) -> AccountProfile? {
        row.accountID.flatMap { id in model.accountProfiles.first { $0.id == id && !$0.isOrganisation } }
    }

    /// The accounts of the row's runtime, for **Reaches the Model By** (#999).
    private func choices(of row: RuntimeAllowances.Row) -> AccountChoices? {
        guard !row.credentialKey.contains(":account:") else { return nil }
        return AccountChoices(runtimeID: row.runtimeID, profiles: model.accountProfiles, policy: model.policyState?.policy)
    }
}

/// The runtime's account for new sessions (#999, spec FR-024), as the Mac's sign-in sheet
/// has it: a choice the organisation's policy refuses is shown, not chosen.
private struct ReachesTheModelByMenu: View {
    @Environment(RemoteModel.self) private var model
    let choices: AccountChoices

    var body: some View {
        let current = choices.defaultAccount
        Menu {
            if let mark = choices.ownSetBy {
                OrgPolicyMenuItem(name: AccountProfile.defaultName, mark: mark)
            } else {
                Button { set(nil) } label: { label(AccountProfile.defaultName, chosen: current == nil) }
            }
            ForEach(choices.accounts) { account in
                if let mark = account.setBy {
                    OrgPolicyMenuItem(name: account.name, mark: mark)
                } else {
                    Button { set(account.id) } label: {
                        label(account.name, chosen: current?.id == account.id)
                        if account.isOrganisation { Text(account.state) }
                    }
                }
            }
        } label: {
            LabeledContent(OrgAccountWords.reachesTheModelBy) {
                Text(current?.name ?? AccountProfile.defaultName).foregroundStyle(Paper.secondary)
            }
            .appText(.fine)
        }
        .accessibilityLabel("\(OrgAccountWords.reachesTheModelBy), \(current?.name ?? AccountProfile.defaultName)")
    }

    @ViewBuilder private func label(_ title: String, chosen: Bool) -> some View {
        if chosen { Label(title, icon: "checkmark") } else { Text(title) }
    }

    private func set(_ accountID: String?) {
        // Not changed: the scene's failure toast (#4737).
        Task { if let why = await model.setDefaultAccount(runtimeID: choices.runtimeID, accountID: accountID) { model.report(why) } }
    }
}

private struct RuntimeAllowanceRow: View {
    let row: RuntimeAllowances.Row
    let at: Date
    var setBy: DaemonAPI.PolicySetBy?

    var body: some View {
        VStack(alignment: .leading, spacing: 3) {
            Text(row.title).fontWeight(.semibold)
                .foregroundStyle(setBy == nil ? AnyShapeStyle(.primary) : AnyShapeStyle(Paper.secondary))
            if let setBy { OrgPolicyLine(mark: setBy) }
            // An org account says where it is from (spec FR-023), never a key or an address.
            if row.isOrganisation {
                Text(OrgAccountWords.fromOrganisation).appText(.fine).foregroundStyle(Paper.secondary)
            }
            Text(row.unusable.map { "Not usable: \($0)" } ?? row.memberLine(now: at))
                .appText(.fine)
                .foregroundStyle(row.state.isOut ? StateTint.failure.style(or: .primary) : AnyShapeStyle(Paper.secondary))
            if row.unusable == nil, let reading = PoolWords.reading(row.state.reading, now: at) {
                Text(reading).appText(.fine).foregroundStyle(Paper.secondary)
                if let current = row.state.reading { AllowanceBar(reading: current) }
            }
            if let note = row.setupNote {
                Text(LocalizedStringKey(note)).appText(.fine).foregroundStyle(Paper.secondary)
            }
        }
        .accessibilityElement(children: .combine)
    }
}
