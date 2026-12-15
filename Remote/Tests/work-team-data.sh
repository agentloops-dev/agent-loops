#!/bin/bash
# Run with build and simulator leases after building Remote for the simulator.
# Usage: work-team-data.sh <booted simulator UDID> <simulator build products directory>
set -euo pipefail

device="${1:?Expected a booted simulator UDID}"
products="${2:?Expected the simulator build products directory}"
source_dir="$(dirname "$0")/../Sources/Work"
scratch="$(mktemp -d)"
trap 'rm -rf "$scratch"' EXIT

cat > "$scratch/Check.swift" <<'SWIFT'
import AgentsKitCore
import Foundation

@main
enum Check {
    static func main() {
        let online = MachineRef(rawValue: "online")
        let offline = MachineRef(rawValue: "offline")
        let first = Date(timeIntervalSince1970: 1_700_000_000)
        let second = first.addingTimeInterval(120)
        let third = second.addingTimeInterval(120)
        let away = DaemonAPI.UnreachedMachine(machine: offline, machineName: "Build box")
        let oldDoc = DaemonAPI.Doc(ref: "offline/doc", title: "Runbook", source: "repo", updated: first)
        let liveDoc = DaemonAPI.Doc(ref: "online/doc", title: "Architecture", source: "repo", updated: first)
        let oldRow = DaemonAPI.MachineDoc(machine: offline, machineName: "Build box", doc: oldDoc)
        let liveRow = DaemonAPI.MachineDoc(machine: online, machineName: "Studio", doc: liveDoc)
        let before = WorkTeamPage(docs: .init(docs: [oldRow, liveRow])).keepingOfflineRows(from: nil, started: first)
        let partial = WorkTeamPage(docs: .init(docs: [liveRow], unreached: [away]))
            .keepingOfflineRows(from: before, started: second)
        precondition(partial.entries.count == 2)
        precondition(partial.entries.first { $0.machine == offline }?.readAt == first)
        precondition(partial.entries.first { $0.machine == online }?.readAt == second)
        precondition(partial.sections.flatMap(\.entries).contains { $0.detail.contains("Build box is offline · List from") })
        let recovered = WorkTeamPage(docs: .init(docs: [liveRow])).keepingOfflineRows(from: partial, started: third)
        precondition(recovered.entries.map(\.title) == ["Architecture"])
        precondition(recovered.problems.isEmpty)
        let thread = DaemonAPI.MessagingConversation(source: "slack", id: "dev", title: "Dev",
                                                       kind: .channel, unread: 2)
        let conversation = DaemonAPI.MessagesConversation(server: "chat", folder: "/work", conversation: thread)
        let firstCopy = DaemonAPI.MachineConversation(machine: offline, machineName: "Build box", conversation: conversation)
        let secondCopy = DaemonAPI.MachineConversation(machine: online, machineName: "Studio", conversation: conversation)
        let messages = WorkTeamPage(messages: .init(conversations: [firstCopy, secondCopy]))
            .keepingOfflineRows(from: nil, started: first)
        let refreshed = WorkTeamPage(messages: .init(conversations: [secondCopy], unreached: [away]))
            .keepingOfflineRows(from: messages, started: second)
        precondition(refreshed.unread == 2)
        precondition(refreshed.sections.flatMap(\.entries).map(\.machine) == [online])
        let empty = WorkTeamPage(messages: .init()).keepingOfflineRows(from: nil, started: third)
        precondition(empty.entries.isEmpty && empty.unread == 0)
        print("Work Team data checks passed")
    }
}
SWIFT

sdk="$(xcrun --sdk iphonesimulator --show-sdk-path)"
xcrun --sdk iphonesimulator swiftc -target arm64-apple-ios27.0-simulator -sdk "$sdk" \
    -I "$products" "$products/AgentsKitCore.o" "$source_dir/RemoteWorkTeamData.swift" \
    "$scratch/Check.swift" -o "$scratch/check"
xcrun simctl spawn "$device" "$scratch/check"
