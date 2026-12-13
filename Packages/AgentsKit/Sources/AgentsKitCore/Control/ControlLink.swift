import Foundation
import Synchronization

/// A client's one connection to the control plane, carrying a `DaemonClient` per host
/// (058, R3).
///
/// The window and the Remote keep one `DaemonClient` per host, as the window already
/// did for servers. What changes is where each gets its lines: every host's link here
/// wraps what its client writes with the host's id, and hands it back only what came
/// from that host. The control plane's own client is one more link, with no host.
///
/// A host's link ends when the control plane says the host went offline, so its
/// client runs the reconnect it runs today; and every link ends when the connection
/// itself does, the next `transport()` dialling again.
public final class ControlLink: Sendable {
    public typealias Dial = @Sendable () async throws -> any LineTransport

    private let dial: Dial
    private struct State {
        var physical: (any LineTransport)?
        var generation = 0
        var dialling: Task<any LineTransport, any Error>?
        /// Keyed by host; nil is the control plane itself.
        var routes: [MachineRef?: Virtual] = [:]
        var unreadableFrames = 0
    }
    private let state = Mutex(State())

    /// Frames from the control plane that could not be read, each also logged (#93).
    public var unreadableFrameCount: Int { state.withLock { $0.unreadableFrames } }

    public init(dial: @escaping Dial) {
        self.dial = dial
    }

    /// The link a host's `DaemonClient` is made with.
    public func link(for host: MachineRef) -> some DaemonLink { Route(owner: self, host: host) }

    /// The link the control plane's own `DaemonClient` is made with.
    public var controlLink: some DaemonLink { Route(owner: self, host: nil) }

    /// Ends every route and the connection. The next `transport()` dials again.
    public func disconnect() {
        let (old, ended) = state.withLock { state in
            let old = state.physical
            state.physical = nil
            state.generation += 1
            let ended = state.routes
            state.routes = [:]
            return (old, ended)
        }
        old?.close()
        for (_, virtual) in ended { virtual.finish() }
    }

    struct Route: DaemonLink {
        let owner: ControlLink
        let host: MachineRef?
        func transport() async throws -> any LineTransport {
            try await owner.open(host)
        }
    }

    // MARK: Routes

    private func open(_ host: MachineRef?) async throws -> any LineTransport {
        let physical = try await connected()
        let virtual = Virtual(host: host, physical: physical)
        let replaced = state.withLock { $0.routes.updateValue(virtual, forKey: host) }
        replaced?.finish()
        return virtual
    }

    private func connected() async throws -> any LineTransport {
        let task: Task<any LineTransport, any Error> = state.withLock { state in
            if let physical = state.physical { return Task { physical } }
            if let dialling = state.dialling { return dialling }
            let dial = self.dial
            let task = Task { try await dial() }
            state.dialling = task
            return task
        }
        do {
            let transport = try await task.value
            return state.withLock { state in
                if state.dialling == task {
                    state.dialling = nil
                    state.physical = transport
                    state.generation += 1
                    pump(transport, generation: state.generation)
                }
                return state.physical ?? transport
            }
        } catch {
            state.withLock { if $0.dialling == task { $0.dialling = nil } }
            // `DaemonClient` keeps only "could not connect" (#2235): the window asks what
            // was said. The address itself refused (suspended, over a plan's limit) is not
            // one to dial again soon.
            if let refusal = error as? ControlRefusal { ControlLink.hostedRefusal.set(refusal) }
            throw error
        }
    }

    /// The last line the address itself answered with, refusing the connection outright
    /// (suspended, over a plan's limit, #2235), taken once.
    public static let hostedRefusal = HostedRefusal()

    public final class HostedRefusal: Sendable {
        private let refusal = Mutex<ControlRefusal?>(nil)
        func set(_ value: ControlRefusal) { refusal.withLock { $0 = value } }
        public func take() -> ControlRefusal? { refusal.withLock { state in defer { state = nil }; return state } }
    }

    private func pump(_ transport: any LineTransport, generation: Int) {
        Task.detached { [weak self] in
            do {
                for try await line in transport.lines() { self?.deliver(line) }
            } catch {}
            self?.ended(generation: generation)
        }
    }

    private func deliver(_ line: String) {
        let frame: ControlWire.ClientFrame
        do {
            frame = try ControlWire.readClient(line)
        } catch {
            // Which route it was for cannot be told, so nobody can be answered; said,
            // at least, rather than vanishing (#93).
            state.withLock { $0.unreadableFrames += 1 }
            WireLog.write("control link: unreadable frame from the control plane (\(error)): \(WireLog.excerpt(line))")
            return
        }
        switch frame {
        case .toHost(let host, let message):
            route(host)?.yield(message)
        case .toControl(let message):
            route(nil)?.yield(message)
            // A host gone offline ends its route, so its client notices at once
            // rather than when a ping times out.
            if message.contains(DaemonAPI.Notification.controlHostChanged),
               case .notification(_, let params)? = try? JSONRPCCodec.decode(line: message),
               let host = params?["host"]?.stringValue, let state = params?["state"]?.stringValue,
               !DaemonAPI.ControlMachine.answers(state), state != "connecting" {
                let id = MachineRef(rawValue: host)
                let gone = self.state.withLock { $0.routes.removeValue(forKey: id) }
                gone?.finish()
            }
        case .bare:
            // A control plane always wraps what it sends a client that wraps.
            return
        }
    }

    private func route(_ host: MachineRef?) -> Virtual? {
        state.withLock { $0.routes[host] }
    }

    private func ended(generation ended: Int) {
        let gone = state.withLock { state -> [MachineRef?: Virtual] in
            guard ended == state.generation else { return [:] }
            state.physical = nil
            let gone = state.routes
            state.routes = [:]
            return gone
        }
        for (_, virtual) in gone { virtual.finish() }
    }

    /// One host's view of the connection: writes are wrapped with its id, reads are
    /// what the control plane passed on from it.
    final class Virtual: LineTransport, @unchecked Sendable {
        let host: MachineRef?
        private let physical: any LineTransport
        private let stream: AsyncThrowingStream<String, any Error>
        private let continuation: AsyncThrowingStream<String, any Error>.Continuation
        private let closed = AtomicFlag()

        init(host: MachineRef?, physical: any LineTransport) {
            self.host = host
            self.physical = physical
            var c: AsyncThrowingStream<String, any Error>.Continuation!
            self.stream = AsyncThrowingStream(bufferingPolicy: .unbounded) { c = $0 }
            self.continuation = c
        }

        func yield(_ line: String) { continuation.yield(line) }

        func finish() {
            closed.set()
            continuation.finish()
        }

        func write(line: String) throws {
            guard !closed.isSet else { throw JSONRPCTransportError.closed }
            try physical.write(line: ControlWire.wrap(host: host, message: line))
        }

        func lines() -> AsyncThrowingStream<String, any Error> { stream }

        /// Closing a host's route does not close the connection: the other hosts are
        /// still on it.
        func close() { finish() }
    }
}
