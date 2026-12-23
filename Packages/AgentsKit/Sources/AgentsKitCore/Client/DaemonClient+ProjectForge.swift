import Foundation

public extension DaemonClient {
    /// Legacy Work calls are available only when the control plane has no project route.
    func projectForge<R: Decodable & Sendable>(_ method: String, _ params: some Encodable & Sendable,
                                                project: String?, returning: R.Type) async throws -> R? {
        guard let project, case .object(var fields) = try JSONValue.encoding(params) else { return nil }
        let routed: String
        switch method {
        case "forge/projectList":
            routed = method
        case DaemonAPI.Method.forgeReleases:
            routed = "forge/projectReleases"
        case DaemonAPI.Method.forgeRelease:
            guard let reference = fields["node"]?["ref"]?.stringValue,
                  reference.hasPrefix("gitlab:") || reference.hasPrefix("forgejo:") else { return nil }
            routed = "forge/projectRelease"
        case DaemonAPI.Method.forgeIssue, DaemonAPI.Method.forgePull, DaemonAPI.Method.forgeComment,
             DaemonAPI.Method.forgeLabels, DaemonAPI.Method.forgeLabel, DaemonAPI.Method.forgeClose,
             DaemonAPI.Method.forgeApprove, DaemonAPI.Method.forgeRequestChanges, DaemonAPI.Method.forgeAssign,
             DaemonAPI.Method.forgeDiff, DaemonAPI.Method.forgeLog, DaemonAPI.Method.forgeMerge, DaemonAPI.Method.forgeRerun,
             DaemonAPI.Method.forgeCancelAutoMerge, DaemonAPI.Method.forgeReady:
            guard let reference = fields["node"]?["ref"]?.stringValue,
                  let provider = reference.split(separator: ":", maxSplits: 1).first,
                  ["github", "gitlab", "forgejo", "bitbucket", "azuredevops", "azureboards", "linear", "jira"].contains(String(provider)) else { return nil }
            let configuredOnly = [DaemonAPI.Method.forgeLabels, DaemonAPI.Method.forgeLabel, DaemonAPI.Method.forgeClose,
                                  DaemonAPI.Method.forgeApprove, DaemonAPI.Method.forgeRequestChanges, DaemonAPI.Method.forgeAssign,
                                  DaemonAPI.Method.forgeDiff, DaemonAPI.Method.forgeLog, DaemonAPI.Method.forgeMerge, DaemonAPI.Method.forgeRerun,
                                  DaemonAPI.Method.forgeCancelAutoMerge, DaemonAPI.Method.forgeReady]
            if provider == "github", configuredOnly.contains(method) { return nil }
            switch method {
            case DaemonAPI.Method.forgeRequestChanges: routed = "forge/projectRequestChanges"
            case DaemonAPI.Method.forgeCancelAutoMerge: routed = "forge/projectCancelAutoMerge"
            default: routed = "forge/project" + method.dropFirst("forge/".count).capitalized
            }
        case DaemonAPI.Method.forgeChecks:
            guard fields["source"]?.stringValue?.hasPrefix("github:") == true else { return nil }
            routed = "forge/projectChecks"
        default:
            return nil
        }
        fields["project"] = .string(project)
        do {
            return try await call(routed, JSONValue.object(fields), returning: R.self)
        } catch let error as JSONRPCError where error.isMethodNotFound {
            return nil
        }
    }
}
