import Foundation

/// A new goal or lane from Work ▸ Goals or Work ▸ Lanes (#9101): the new-session form in the
/// project's folder, filled in with what an agent needs to write the document.
public enum WorkPlanningStart {
    /// The new control's words: "New goal" or "New lane".
    public static func title(_ kind: WorkList.Kind) -> String {
        kind == .lanes ? "New lane" : "New goal"
    }

    /// The empty page's title (#9472): "No goals" or "No lanes".
    public static func emptyTitle(_ kind: WorkList.Kind) -> String {
        kind == .lanes ? "No lanes" : "No goals"
    }

    /// The empty page's line (#9472): what the page shows, and that the action starts an agent
    /// that writes the first one.
    public static func emptyLine(_ kind: WorkList.Kind) -> String {
        kind == .lanes
            ? "A lane puts this project’s issues in an order of their own. Start an agent to write the first one."
            : "A goal says what this project’s work is for. Start an agent to write the first one."
    }

    /// The prompt the new-session form opens with. It carries the document's format, so a
    /// project with no goal or lane yet can still make its first one. The agent asks the person
    /// for what the prompt does not say.
    public static func prompt(_ kind: WorkList.Kind) -> String {
        kind == .lanes ? lanePrompt : goalPrompt
    }

    /// The folder a new goal or lane is written in: the first machine in `hosts` order that has
    /// one of the project's folders, and that machine's first path. Nil when none is here.
    public static func folder(in project: WorkList.Project, hosts: [MachineRef]) -> FolderKey? {
        for host in hosts {
            let prefix = host.rawValue + "|"
            let path = project.folders
                .filter { $0.hasPrefix(prefix) }
                .map { String($0.dropFirst(prefix.count)) }
                .sorted()
                .first
            if let path, let key = FolderKey(stored: prefix + path) { return key }
        }
        return nil
    }

    static let goalPrompt = """
        Create a new goal for this project.

        Ask me for the title, the intended outcome and the success criteria, if I have not said them. Read the other goals in docs/goals/ first, and use their format.

        Write docs/goals/<ref>.md:

        ---
        type: goal
        ref: <lowercase-slug>
        ---

        # <title>

        ## Intended outcome

        <what the goal makes true>

        ## Success criteria

        - <a result a person can see>

        The ref is a lowercase slug, and it is also the file name. Open a pull request for the new goal.
        """

    static let lanePrompt = """
        Create a new lane for this project.

        Ask me for the title, the rationale and the forge query, if I have not said them. Read the other lanes in docs/lanes/ first, and use their format.

        Write docs/lanes/<ref>.md:

        ---
        type: lane
        ref: <lowercase-slug>
        forge: github
        query: '<repo:OWNER/REPO is:issue is:open ...>'
        order: forge-next
        ---

        # <title>

        ## Rationale

        <why this work gets its own lane>

        The query must contain repo:OWNER/REPO and is:issue. A lane that takes issues by a label uses label:"lane:<ref>". The order is forge-next, updated-asc or updated-desc. The ref is a lowercase slug, and it is also the file name. Link the goal it serves, when one does, as [Goal](../goals/<goal>.md). Open a pull request for the new lane.
        """
}
