import Foundation

/// When Settings reads the control plane again (#9172): a read that is still fresh, or that
/// would only tell the pane what it knows already, is not made.
public enum SettingsReads {
    /// How long a `providers/refresh` of every provider stays fresh (finding 22 of #8750).
    public static let providersFreshFor: TimeInterval = 30

    /// Whether opening Providers asks every provider for its machines again: not when the
    /// last ask is newer than ``providersFreshFor``.
    public static func providersRefreshDue(last: Date?, now: Date) -> Bool {
        guard let last else { return true }
        return now.timeIntervalSince(last) >= providersFreshFor || now < last
    }

    /// Whether a pool names a project that has no known name yet, so `projects/list` is read
    /// again (finding 7 of #8750). The names already read are kept.
    public static func poolProjectNamesNeeded(_ pools: [DaemonAPI.WarmPool], known: [String: String]) -> Bool {
        pools.contains { pool in (pool.projects ?? []).contains { known[$0] == nil } }
    }

    /// A part of what Settings ▸ Control plane reads in its `refresh()` (finding 24 of #8750).
    public enum ControlPart: CaseIterable, Hashable, Sendable {
        /// `control/status`: the control plane, the person, its web page, this Mac's host.
        case status
        /// `machines/list`.
        case hosts
        /// `clients/list` and `clients/connections`.
        case clients
        /// `providers/list`.
        case providers
        /// `groups/list`.
        case groups
    }

    /// What a `control/*` notice reads again while Settings is open: only the part it names,
    /// not the seven calls of `refresh()` (finding 24 of #8750). Empty for a notice about what
    /// the page does not show; every part for a notice it does not know.
    /// `control/webChanged`, which the Swift side names nowhere else.
    static let controlWebChanged = "control/webChanged"

    public static func controlParts(for method: String) -> Set<ControlPart> {
        typealias Note = DaemonAPI.Notification
        switch method {
        case Note.controlHostChanged, Note.controlLockChanged: return [.hosts]
        // This Mac's host and the tunnels not joined yet are in the status too.
        case Note.controlThisMacHostChanged, Note.controlTunnelChanged: return [.status, .hosts]
        case Note.controlClientChanged: return [.clients]
        case Note.controlProvidersChanged: return [.providers]
        case Note.controlGroupsChanged: return [.groups]
        // The person (admin or not), the web page, a move of the control plane.
        case controlWebChanged, Note.controlPeopleChanged, Note.controlPolicyChanged,
             Note.controlMoveChanged: return [.status]
        // What the page does not show (#2055): approvals, links, sign-ins, caps, user settings,
        // kept work, projects, lineage, routes and capacity.
        case Note.controlJoinRequested, Note.controlJoinDecided,
             Note.controlLinkRequested, Note.controlLinkDecided, Note.controlLinksChanged,
             Note.controlSignInRequested, Note.controlSignInDecided, Note.controlSignInWaiting,
             Note.controlCapReached, Note.controlUserSettingsChanged, Note.controlSecretsLeft,
             Note.controlKeptChanged, Note.controlKeptDelivered,
             Note.controlProjectsChanged, Note.controlLineageChanged, Note.controlOrgRoutesChanged,
             Note.controlCapacityChanged:
            return []
        default: return Set(ControlPart.allCases)
        }
    }
}
