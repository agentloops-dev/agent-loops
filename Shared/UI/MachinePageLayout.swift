/// The machine page order for Mac and Remote. Keep it in step with
/// design/machine-page-layout.json, which the web also checks.
enum MachinePageLayout {
    enum GroupID: String {
        case now, capacity, software, identityLinks, controlPlane
    }

    enum SectionID: String {
        case setup, summary, disks, processes
        case agents, runtimes
        case labels, providerLink, yourSetup, controlFigures, controlMove
    }

    struct Group: Identifiable {
        let id: GroupID
        let sections: [SectionID]
    }

    static let groups: [Group] = [
        Group(id: .now, sections: [.setup, .summary]),
        Group(id: .capacity, sections: [.disks, .processes]),
        Group(id: .software, sections: [.agents, .runtimes]),
        Group(id: .identityLinks, sections: [.labels, .providerLink, .yourSetup]),
        Group(id: .controlPlane, sections: [.controlFigures, .controlMove]),
    ]
}
