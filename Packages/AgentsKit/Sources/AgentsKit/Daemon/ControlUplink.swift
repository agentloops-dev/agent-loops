import AgentsKitCore
import Foundation
import Synchronization

/// A host's one connection out to its control plane (058, R3; FR-010, FR-011).
///
/// The control plane opens a channel on it for each client, and each channel becomes a
/// virtual connection to this daemon's `DaemonServer`, with everything a socket
/// connection has. Channel 0 is the host's own conversation with the control plane:
/// `machine/hello` on every connect.
///
/// Losing the uplink closes every channel and nothing else: agents carry on, and it
/// dials again, waiting a second, then twice as long each time up to half a minute, each
/// wait spread by jitter (#172).
public final class ControlUplink: Sendable {
    public typealias Dial = @Sendable () async throws -> any LineTransport

    private let server: DaemonServer
    private let hello: DaemonAPI.MachineHello
    private let dial: Dial
    private struct State {
        var channels: [Int: Channel] = [:]
        var uplink: (any LineTransport)?
        var task: Task<Void, Never>?
        var nextHello = 1
        var waitingAnswers: [Int: CheckedContinuation<Result<JSONValue, JSONRPCError>, Never>] = [:]
        var fanQueue: (ObjectIdentifier, DispatchQueue)?
    }
    private let state = Mutex(State())
    private let stopped = AtomicFlag()
    /// Said each time the uplink comes up or goes, for the log and for tests.
    private let onChange: @Sendable (Bool) -> Void

    public static let firstWait: Duration = .seconds(1)
    public static let longestWait: Duration = .seconds(30)
    /// The wait between dials, which `goBackNow()` cuts short (#82).
    private let backoff: Backoff

    public init(server: DaemonServer, hello: DaemonAPI.MachineHello,
                onChange: @escaping @Sendable (Bool) -> Void = { _ in },
                backoff: Backoff = Backoff(first: ControlUplink.firstWait, longest: ControlUplink.longestWait),
                dial: @escaping Dial) {
        self.server = server
        self.backoff = backoff
        self.hello = hello
        self.dial = dial
        self.onChange = onChange
    }

    public func start() {
        state.withLock { state in
            guard state.task == nil else { return }
            state.task = Task.detached { [weak self] in await self?.run() }
        }
    }

    public func stop() {
        guard stopped.set() else { return }
        state.withLock { $0.task }?.cancel()
        let (old, open) = state.withLock { state -> ((any LineTransport)?, [Channel]) in
            defer { state.uplink = nil; state.channels = [:] }
            return (state.uplink, Array(state.channels.values))
        }
        old?.close()
        for channel in open { channel.end(tellingTheControlPlane: false) }
    }

    /// The network changed or the machine woke (#82): a wait between dials ends now, and
    /// the next is a second again. A dial in flight is left to finish.
    @discardableResult
    public func goBackNow() -> Backoff.Nudged {
        backoff.nudge()
    }

    /// The channels open now, for tests.
    public var openChannels: [Int] { state.withLock { $0.channels.keys.sorted() } }

    private func run() async {
        while !stopped.isSet && !Task.isCancelled {
            backoff.trying()
            do {
                let transport = try await dial()
                // An uplink the control plane drops at once is not a reason to come back
                // in a second: only one that lasted resets the wait (#172).
                backoff.connected()
                state.withLock { $0.uplink = transport }
                try? sayHello(on: transport)
                DaemonLog.shared.write("uplink: connected to the control plane")
                onChange(true)
                do {
                    for try await line in transport.lines() { receive(line, from: transport) }
                } catch {}
                transport.close()
                let open = state.withLock { state -> [Channel] in
                    defer { state.uplink = nil; state.channels = [:] }
                    return Array(state.channels.values)
                }
                for channel in open { channel.end(tellingTheControlPlane: false) }
                let waiting = state.withLock { state -> [CheckedContinuation<Result<JSONValue, JSONRPCError>, Never>] in
                    defer { state.waitingAnswers = [:] }
                    return Array(state.waitingAnswers.values)
                }
                for one in waiting {
                    one.resume(returning: .failure(JSONRPCError(code: DaemonAPI.Failure.hostOffline,
                                                                message: "The control plane went before it answered.")))
                }
                DaemonLog.shared.write("uplink: the control plane went; \(open.count) channels closed")
                onChange(false)
            } catch {
                DaemonLog.shared.write("uplink: could not reach the control plane: \(error)")
            }
            guard !stopped.isSet else { return }
            await backoff.wait()
        }
    }

    /// `attention/need` and anything else a host says on channel 0. Dropped when the
    /// uplink is down; the next decision says it again.
    public func tell(_ method: String, _ params: JSONValue) {
        let (transport, id) = state.withLock { state -> ((any LineTransport)?, Int) in
            let id = state.nextHello
            state.nextHello += 1
            return (state.uplink, id)
        }
        guard let transport,
              let line = try? JSONRPCCodec.encode(.request(id: .number(id), method: method, params: params))
        else { return }
        try? transport.write(line: ControlWire.channel(0, message: line))
    }

    /// A request of the control plane on channel 0, and its answer (#691 US6). Fails at once
    /// while the uplink is down, and with the control plane's words when it says no.
    public func ask(_ method: String, _ params: JSONValue, timeout: Duration = .seconds(660)) async throws -> JSONValue {
        let (transport, id) = state.withLock { state -> ((any LineTransport)?, Int) in
            let id = state.nextHello
            state.nextHello += 1
            return (state.uplink, id)
        }
        guard let transport, let line = try? JSONRPCCodec.encode(.request(id: .number(id), method: method, params: params)) else {
            throw JSONRPCError(code: DaemonAPI.Failure.hostOffline, message: "This host can’t reach its control plane now.")
        }
        let timer = Task { [weak self] in
            try? await Task.sleep(for: timeout)
            self?.answered(id, .failure(JSONRPCError(code: DaemonAPI.Failure.hostOffline,
                                                     message: "The control plane didn’t answer in time.")))
        }
        defer { timer.cancel() }
        let result = await withCheckedContinuation { continuation in
            state.withLock { $0.waitingAnswers[id] = continuation }
            if (try? transport.write(line: ControlWire.channel(0, message: line))) == nil {
                answered(id, .failure(JSONRPCError(code: DaemonAPI.Failure.hostOffline,
                                                   message: "This host can’t reach its control plane now.")))
            }
        }
        return try result.get()
    }

    /// This host answers none of the control plane's own requests (#1122).
    private func answerControl(_ id: JSONRPCID, _ method: String, on transport: any LineTransport) {
        let reply = JSONRPCMessage.failure(id: id, error: JSONRPCError.methodNotFound(method))
        if let line = try? JSONRPCCodec.encode(reply) { try? transport.write(line: ControlWire.channel(0, message: line)) }
    }

    private func answered(_ id: Int, _ result: Result<JSONValue, JSONRPCError>) {
        state.withLock { $0.waitingAnswers.removeValue(forKey: id) }?.resume(returning: result)
    }

    private func sayHello(on transport: any LineTransport) throws {
        let id = state.withLock { state -> Int in defer { state.nextHello += 1 }; return state.nextHello }
        let line = try JSONRPCCodec.encode(.request(id: .number(id), method: DaemonAPI.Method.hostHello,
                                                    params: try JSONValue.encoding(hello)))
        try transport.write(line: ControlWire.channel(0, message: line))
    }

    private func receive(_ line: String, from transport: any LineTransport) {
        guard let frame = try? ControlWire.readHost(line) else { return }
        switch frame {
        case .open(let number, let open):
            guard number > 0 else { return }
            if open.client.hasPrefix("tunnel:") {
                try? transport.write(line: ControlWire.close(number))
                return
            }
            let channel = Channel(number: number, uplink: transport)
            let replaced = state.withLock { $0.channels.updateValue(channel, forKey: number) }
            replaced?.end(tellingTheControlPlane: false)
            // A control plane that copies a broadcast to each channel named hears it once
            // for them all (#167).
            let route = open.fanOut == true ? fanOutRoute(number, on: transport) : nil
            server.acceptVirtual(channel, device: open.device, fanOut: route) { [weak self] in
                self?.ended(channel)
            }
        case .close(let number):
            let channel = state.withLock { $0.channels.removeValue(forKey: number) }
            channel?.end(tellingTheControlPlane: false)
        case .message(0, let message):
            // Replies to `machine/hello` and `control/ping`, which nothing waits on.
            let decoded = try? JSONRPCCodec.decode(line: message)
            // The control plane's own request (#1122), answered on channel 0.
            if case .request(let id, let method, _)? = decoded {
                answerControl(id, method, on: transport)
                return
            }
            // An answer `ask` is waiting on (#691 US6).
            switch decoded {
            case .success(.number(let id), let result)?: answered(Int(id), .success(result))
            case .failure(.number(let id)?, let error)?: answered(Int(id), .failure(error))
            default: break
            }
            return
        case .message(let number, let message):
            state.withLock { $0.channels[number] }?.yield(message)
        case .fanOut:
            // Only the host fans out; one from the control plane means nothing here.
            return
        }
    }

    /// The fan-out route for channels on `transport`: one queue per uplink, so its frames
    /// go up in the order the daemon said them.
    private func fanOutRoute(_ number: Int, on transport: any LineTransport) -> DaemonServer.FanOutRoute {
        let key = ObjectIdentifier(transport as AnyObject)
        let queue = state.withLock { state -> DispatchQueue in
            if let (owner, queue) = state.fanQueue, owner == key { return queue }
            let queue = DispatchQueue(label: "com.alexecollins.agents.uplink.fanout")
            state.fanQueue = (key, queue)
            return queue
        }
        return DaemonServer.FanOutRoute(uplink: key, channel: number, queue: queue) { channels, line in
            try transport.write(line: ControlWire.fanOut(channels, message: line))
        }
    }

    private func ended(_ channel: Channel) {
        let wasOpen = state.withLock { state -> Bool in
            guard state.channels[channel.number] === channel else { return false }
            state.channels[channel.number] = nil
            return true
        }
        if wasOpen { channel.end(tellingTheControlPlane: true) }
    }

    /// One client's connection to this daemon, carried on the uplink.
    final class Channel: LineTransport, @unchecked Sendable {
        let number: Int
        private let uplink: any LineTransport
        /// What the client sent and this daemon hasn't read yet. The uplink can't stop
        /// reading for one channel without stopping them all, so a client this far ahead of
        /// the daemon loses its connection instead (#167).
        private var inbound: BoundedLines!
        private let closed = AtomicFlag()

        static let inboundLimit = 8 << 20

        init(number: Int, uplink: any LineTransport) {
            self.number = number
            self.uplink = uplink
            inbound = BoundedLines(high: Self.inboundLimit, low: 0, onHigh: { [weak self] in
                DaemonLog.shared.write("uplink: closing channel \(number), \(Self.inboundLimit >> 20) MB unread")
                self?.end(tellingTheControlPlane: true)
            })
        }

        func yield(_ line: String) {
            guard !closed.isSet else { return }
            inbound.yield(line)
        }

        func write(line: String) throws {
            guard !closed.isSet else { throw JSONRPCTransportError.closed }
            try uplink.write(line: ControlWire.channel(number, message: line))
        }

        func lines() -> AsyncThrowingStream<String, any Error> { inbound.lines }

        func close() { end(tellingTheControlPlane: true) }

        func end(tellingTheControlPlane: Bool) {
            guard closed.set() else { return }
            inbound.finish()
            if tellingTheControlPlane { try? uplink.write(line: ControlWire.close(number)) }
        }
    }
}
