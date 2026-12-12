#if canImport(AVFoundation)
@preconcurrency import AVFoundation
import Synchronization

/// One stream's audio (#7584), from the realtime thread that gives it to the stream's
/// transcriber and its diarizer, each in its own format. The feed hands off owned audio to each consumer.
///
/// The fed clock is the seconds of audio handed on since the stream opened. The transcriber
/// is given each buffer's start on it, and the diarizer each chunk's, so both put the same
/// words at the same time; `MeetingAudioClock` makes it the meeting's time.
///
/// A converter and the consumers' closures are not things Swift lets a realtime closure hold,
/// and using them on that thread is what they are for, so the promise is made here, once.
public final class MeetingFeed: Sendable {
    /// What the diarizer takes: 16 kHz mono, as LS-EEND wants.
    public static let diarizerFormat = AVAudioFormat(commonFormat: .pcmFormatFloat32, sampleRate: 16_000,
                                                     channels: 1, interleaved: false)!

    public typealias ToTranscriber = @Sendable (_ buffer: AVAudioPCMBuffer, _ fedStart: TimeInterval) -> Void
    public typealias ToDiarizer = @Sendable (_ samples: [Float], _ fedStart: TimeInterval) -> Void

    private struct State {
        var transcriberFormat: AVAudioFormat?
        var toTranscriber: ToTranscriber?
        var toDiarizer: ToDiarizer?
        var transcriberConverter: AVAudioConverter?
        var diarizerConverter: AVAudioConverter?
        var fed: TimeInterval = 0
        var level: Float = 0
        var isOpen = true
    }
    private let state = Mutex(State())

    public init() {}

    /// The transcriber the audio goes to, in its format; nil for none.
    public func transcriber(_ format: AVAudioFormat?, _ to: ToTranscriber?) {
        state.withLock { state in
            state.transcriberFormat = format
            state.toTranscriber = to
            state.transcriberConverter = nil
        }
    }

    /// The diarizer the audio goes to; nil for none.
    public func diarizer(_ to: ToDiarizer?) {
        state.withLock { state in
            state.toDiarizer = to
            state.diarizerConverter = nil
        }
    }

    /// The seconds of audio handed on so far.
    public var fedSeconds: TimeInterval { state.withLock { $0.fed } }

    /// The loudest sample since the last read, 0 to 1, and back to 0: for the capsule's level.
    public func takeLevel() -> Float {
        state.withLock { state in
            defer { state.level = 0 }
            return state.level
        }
    }

    /// Nothing more is handed on; a buffer still on its way is let go.
    public func close() {
        state.withLock { state in
            state.isOpen = false
            state.toTranscriber = nil
            state.toDiarizer = nil
        }
    }

    /// A buffer from the stream, in any format. Called on the realtime thread.
    public func append(_ buffer: AVAudioPCMBuffer) {
        state.withLock { state in
            guard state.isOpen, buffer.frameLength > 0, buffer.format.sampleRate > 0 else { return }
            let start = state.fed
            state.fed += Double(buffer.frameLength) / buffer.format.sampleRate
            state.level = max(state.level, Self.peak(of: buffer))
            if let toTranscriber = state.toTranscriber, let transcriberFormat = state.transcriberFormat {
                if buffer.format == transcriberFormat {
                    if let copy = HeldAudio.copy(buffer) { toTranscriber(copy, start) }
                } else {
                    if state.transcriberConverter?.inputFormat != buffer.format {
                        state.transcriberConverter = DictationAudio.converter(from: buffer.format, to: transcriberFormat)
                    }
                    if let transcriberConverter = state.transcriberConverter, let converted = DictationAudio.convert(buffer, with: transcriberConverter) {
                        toTranscriber(converted, start)
                    }
                }
            }
            if let toDiarizer = state.toDiarizer {
                if state.diarizerConverter?.inputFormat != buffer.format {
                    state.diarizerConverter = DictationAudio.converter(from: buffer.format, to: Self.diarizerFormat)
                    state.diarizerConverter?.primeMethod = .none
                }
                if let diarizerConverter = state.diarizerConverter, let converted = DictationAudio.convert(buffer, with: diarizerConverter),
                   let channel = converted.floatChannelData {
                    toDiarizer(Array(UnsafeBufferPointer(start: channel[0], count: Int(converted.frameLength))), start)
                }
            }
        }
    }

    private static func peak(of buffer: AVAudioPCMBuffer) -> Float {
        guard let channel = buffer.floatChannelData else { return 0 }
        var peak: Float = 0
        for index in 0..<Int(buffer.frameLength) { peak = max(peak, abs(channel[0][index])) }
        return min(peak, 1)
    }
}
#endif
