import AgentsKitCore
import SwiftUI

/// The lock fingerprint, on both sides of a user connector (#10336, specs/10129-connector-levels,
/// "Recipient and call authorisation"). The owner reads the root fingerprint of their lock and tells a
/// member out of band; the member pins it for the owner, sees the owners pinned, and removes one. A call to
/// an owner's connector from a member's session is refused until the member pins that owner.
struct OwnerLockPinsSection: View {
    let client: DaemonClient

    @State private var mine: DaemonAPI.LockFingerprint?
    @State private var mineNote: String?
    @State private var pins: [DaemonAPI.LockFingerprint] = []
    @State private var refusals: [DaemonAPI.OwnerLockPinRefusal] = []
    @State private var people: [DaemonAPI.TeamPerson] = []
    @State private var owner = ""
    @State private var root = ""
    @State private var failure: String?
    @State private var busy = false
    @State private var copied = false

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            Text(ConnectorToolWords.lockFingerprintTitle).appText(.fine).fontWeight(.semibold)
            if let mine {
                HStack {
                    Text(ConnectorToolWords.fingerprintGroups(mine.root)).appText(.code).textSelection(.enabled)
                    Spacer()
                    Button(copied ? "Copied" : "Copy") {
                        NSPasteboard.general.clearContents()
                        NSPasteboard.general.setString(mine.root, forType: .string)
                        copied = true
                    }
                }
                Text(ConnectorToolWords.lockFingerprintHint).appText(.fine).foregroundStyle(.secondary)
            } else if let mineNote {
                Text(mineNote).appText(.fine).foregroundStyle(.secondary)
            }
            Text(ConnectorToolWords.lockPinsTitle).appText(.fine).fontWeight(.semibold)
            if pins.isEmpty {
                Text(ConnectorToolWords.lockPinsNone).appText(.fine).foregroundStyle(.secondary)
            }
            ForEach(pins) { pin in
                HStack(alignment: .top) {
                    VStack(alignment: .leading, spacing: 3) {
                        Text(name(of: pin.person)).fontWeight(.semibold)
                        Text(ConnectorToolWords.fingerprintGroups(pin.root)).appText(.code).textSelection(.enabled)
                    }
                    Spacer()
                    Button(ConnectorToolWords.lockUnpinAction) { unpin(pin.person) }.disabled(busy)
                }
            }
            HStack {
                Picker(ConnectorToolWords.lockPinOwnerLabel, selection: $owner) {
                    Text(ConnectorToolWords.lockPinNoOwner).tag("")
                    ForEach(people) { person in Text(person.name).tag(person.id) }
                }
                TextField(ConnectorToolWords.lockPinRootLabel, text: $root).textFieldStyle(.roundedBorder)
                Button(ConnectorToolWords.lockPinAction) { pin() }
                    .disabled(busy || owner.isEmpty || ConnectorToolWords.lockRootInput(root) == nil)
            }
            Text(ConnectorToolWords.lockPinsHint).appText(.fine).foregroundStyle(.secondary)
            if !refusals.isEmpty {
                Text(ConnectorToolWords.lockPinRefusalsTitle).appText(.fine).fontWeight(.semibold)
                ForEach(refusals.prefix(10)) { refusal in
                    Text(ConnectorToolWords.lockPinRefusalLine(refusal, owner: name(of: refusal.person)))
                        .appText(.fine).foregroundStyle(.secondary)
                }
            }
            if let failure { SheetNote(text: failure, reservesSpace: false) }
        }
        .task { await read() }
    }

    private func name(of person: String) -> String {
        people.first { $0.id == person }?.name ?? person
    }

    private func read() async {
        do {
            mine = try await client.call("daemon/lockFingerprint", DaemonAPI.Empty(), returning: DaemonAPI.LockFingerprint.self)
            mineNote = nil
        } catch {
            mine = nil
            mineNote = ConnectorToolWords.lockFingerprintNone
        }
        if let list = try? await client.call("people/forViews", DaemonAPI.Empty(), returning: DaemonAPI.PeopleForViews.self) {
            people = list.people.filter { $0.kind == .person && $0.you != true }
        }
        await readPins()
    }

    private func readPins() async {
        do {
            let answer = try await client.call("daemon/ownerLockPins", DaemonAPI.Empty(), returning: DaemonAPI.OwnerLockPins.self)
            pins = answer.pins
            refusals = answer.refusals ?? []
        } catch {
            failure = ReportValueWords.sentence(error)
        }
    }

    private func pin() {
        guard let digits = ConnectorToolWords.lockRootInput(root) else { return }
        let person = owner
        busy = true
        failure = nil
        Task {
            defer { busy = false }
            do {
                _ = try await client.call("daemon/ownerLockPin", DaemonAPI.LockFingerprint(person: person, root: digits),
                                          returning: DaemonAPI.Empty.self)
                root = ""
                owner = ""
            } catch {
                failure = ReportValueWords.sentence(error)
            }
            await readPins()
        }
    }

    private func unpin(_ person: String) {
        busy = true
        failure = nil
        Task {
            defer { busy = false }
            do {
                _ = try await client.call("daemon/ownerLockUnpin", DaemonAPI.OwnerLockUnpin(person: person), returning: DaemonAPI.Empty.self)
            } catch {
                failure = ReportValueWords.sentence(error)
            }
            await readPins()
        }
    }
}
