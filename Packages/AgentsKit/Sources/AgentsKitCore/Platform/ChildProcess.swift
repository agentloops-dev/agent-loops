#if os(macOS) || os(Linux)
import Foundation
import Subprocess
#if canImport(System)
import System
#else
import SystemPackage
#endif

/// Runs a short command, retaining bounded output from both pipes.
public enum ChildProcess {
    public struct Outcome: Sendable, Equatable {
        public var status: Int32
        public var output: Data
        public var errors: Data
        public var timedOut = false
        public var failure: String?
        public var truncated = false
        public var pid: pid_t?

        public var text: String { String(decoding: output, as: UTF8.self) }
        public var errorText: String { String(decoding: errors, as: UTF8.self) }
    }

    public static let errorLimit = 256 * 1024

    public static func run(_ executable: URL, _ arguments: [String],
                           environment: [String: String]? = nil,
                           in folder: URL? = nil,
                           input: Data? = nil,
                           deadline: Duration = .seconds(30),
                           outputLimit: Int? = nil) async -> Outcome {
        let state = Run(outputLimit: max(0, outputLimit ?? .max))
        return await withCheckedContinuation { continuation in
            state.finished = { continuation.resume(returning: $0) }
            let worker = Task {
                do {
                    var options = PlatformOptions()
                    options.teardownSequence = [.gracefulShutDown(allowedDurationToNextStep: .seconds(2))]
                    // The sequence API drains both pipes concurrently. The collected-output
                    // API throws at its limit; callers require the prefix instead.
                    let result = try await Subprocess.run(
                        .path(FilePath(executable.path)), arguments: Arguments(arguments),
                        environment: environment.map { values in
                            .custom(Dictionary(uniqueKeysWithValues: values.map {
                                (Environment.Key(stringLiteral: $0.key), $0.value)
                            }))
                        } ?? .inherit,
                        workingDirectory: folder.map { FilePath($0.path) },
                        platformOptions: options, input: .data(input ?? Data()),
                        output: .sequence, error: .sequence
                    ) { execution in
                        state.setPID(execution.processIdentifier.value)
                        async let stdout: Void = read(execution.standardOutput, into: state, isOutput: true)
                        async let stderr: Void = read(execution.standardError, into: state, isOutput: false)
                        try await stdout
                        try await stderr
                    }
                    let status: Int32
                    switch result.terminationStatus {
                    case .exited(let code): status = code
                    case .signaled(let signal): status = signal
                    }
                    state.complete(status: status)
                } catch {
                    state.complete(failure: error.localizedDescription)
                }
            }
            Task {
                try? await Task.sleep(for: deadline)
                if state.timeout() { worker.cancel() }
            }
        }
    }

    public static func runBlocking(_ executable: URL, _ arguments: [String],
                                   environment: [String: String]? = nil,
                                   in folder: URL? = nil,
                                   deadline: Duration = .seconds(30),
                                   outputLimit: Int? = nil) -> Outcome {
        let done = DispatchSemaphore(value: 0)
        let box = OutcomeBox()
        Task.detached {
            box.value = await run(executable, arguments, environment: environment,
                                  in: folder, deadline: deadline, outputLimit: outputLimit)
            done.signal()
        }
        done.wait()
        return box.value!
    }

    /// Accept a configured Foundation process for existing callers.
    public static func run(_ process: Process, input: Data? = nil,
                           deadline: Duration = .seconds(30),
                           outputLimit: Int? = nil) async -> Outcome {
        guard let executable = process.executableURL else {
            return Outcome(status: -1, output: Data(), errors: Data(),
                           failure: "Process has no executable URL")
        }
        return await run(executable, process.arguments ?? [], environment: process.environment,
                         in: process.currentDirectoryURL, input: input,
                         deadline: deadline, outputLimit: outputLimit)
    }

    private static func read(_ stream: SubprocessOutputSequence, into state: Run,
                             isOutput: Bool) async throws {
        for try await buffer in stream {
            state.append(Data(buffer: buffer), isOutput: isOutput)
        }
    }

    private final class OutcomeBox: @unchecked Sendable {
        var value: Outcome?
    }

    private final class Run: @unchecked Sendable {
        private let lock = NSLock()
        private let outputLimit: Int
        var finished: (@Sendable (Outcome) -> Void)?
        private var output = Data()
        private var errors = Data()
        private var truncated = false
        private var pid: pid_t?

        init(outputLimit: Int) { self.outputLimit = outputLimit }

        func setPID(_ value: pid_t) {
            lock.lock()
            pid = value
            lock.unlock()
        }

        func append(_ data: Data, isOutput: Bool) {
            lock.lock()
            let limit = isOutput ? outputLimit : ChildProcess.errorLimit
            let held = isOutput ? output.count : errors.count
            let room = max(0, limit - held)
            if isOutput && data.count > room { truncated = true }
            if room > 0 {
                if isOutput { output.append(data.prefix(room)) }
                else { errors.append(data.prefix(room)) }
            }
            lock.unlock()
        }

        func complete(status: Int32 = -1, failure: String? = nil) {
            deliver(status: status, failure: failure, timedOut: false)
        }

        func timeout() -> Bool { deliver(status: -1, failure: nil, timedOut: true) }

        @discardableResult
        private func deliver(status: Int32, failure: String?, timedOut: Bool) -> Bool {
            lock.lock()
            guard let finished else { lock.unlock(); return false }
            self.finished = nil
            let outcome = Outcome(status: status, output: output, errors: errors,
                                  timedOut: timedOut, failure: failure,
                                  truncated: truncated, pid: pid)
            lock.unlock()
            finished(outcome)
            return true
        }
    }
}
#endif
