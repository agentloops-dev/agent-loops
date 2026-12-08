import AgentsKitCore
@preconcurrency import AVFoundation
import CoreMedia
import Foundation
import Speech

/// One stream of a meeting (#7584): its input, a `SpeechTranscriber` for its words, and a
/// diarizer of its own for its voices (#7580). Both get the same audio from the feed,
/// and `clock` maps their results to the meeting's time.
@MainActor
final class MeetingStream {
    let source: String
    let input: any MeetingInput
    let feed = MeetingFeed()
    private(set) var clock = MeetingAudioClock()
    /// The stream has a diarizer that loaded.
    private(set) var isDiarized = false
    /// The live line: the words being heard, not final yet.
    private(set) var volatile = ""

    var onAudioOverload: ((String) -> Void)?
    var onWords: ((HeardWords) -> Void)?
    var onDiarizer: ((DiarizerNews) -> Void)?
    var onVolatile: ((String) -> Void)?

    private var inputEnded = false
    private var analyzer: SpeechAnalyzer?
    private var analyzerInput: MeetingAudioQueue<AnalyzerInput>?
    private var results: Task<Void, Never>?
    private var diarizer: (any SpeakerDiarizing)?
    private let makeDiarizer: () -> any SpeakerDiarizing

    init(source: String, input: any MeetingInput, diarizer: @escaping () -> any SpeakerDiarizing = { FluidSpeakerDiarizer() }) {
        self.source = source
        self.input = input
        self.makeDiarizer = diarizer
    }

    /// The transcriber and the diarizer ready, before the input opens. Throws when the
    /// words cannot be had; a diarizer that will not load leaves only the speakers out.
    func prepare() async throws {
        try await startTranscriber()
        await startDiarizer()
    }

    /// The input open: the first run starts at `meetingTime` seconds from the meeting's start.
    func open(at meetingTime: TimeInterval) throws {
        clock.startRun(fed: feed.fedSeconds, meeting: meetingTime)
        try input.open(into: feed)
        note("meeting: \(source) listening, \(input.route), diarized \(isDiarized)")
    }

    /// Paused: the input closes and the transcriber finishes the words it has. The
    /// diarizer stays, with the voices it knows; `open` is the next run.
    func pause() async {
        input.close()
        try? await analyzer?.finalize(through: nil)
    }


    /// Close every input before waiting for the first processor.
    func endInput() {
        guard !inputEnded else { return }
        inputEnded = true
        input.close()
        feed.close()
        analyzerInput?.finish()
    }

    /// Keep the results from the audio accepted before capture stopped.
    func stop() async {
        endInput()
        if analyzerInput?.hasAudio == true {
            if let analyzer { try? await analyzer.finalizeAndFinishThroughEndOfInput() }
            await results?.value
        } else {
            // Speech analysis can wait for input even after the input sequence ends.
            results?.cancel()
            await analyzer?.cancelAndFinishNow()
        }
        await diarizer?.finish()
        analyzerInput = nil
        analyzer = nil
        results = nil
        diarizer = nil
    }

    // MARK: -

    private func startTranscriber() async throws {
        guard SpeechTranscriber.isAvailable,
              let locale = await SpeechTranscriber.supportedLocale(equivalentTo: Locale.current) else {
            throw MeetingStreamError.noTranscriber(Locale.current.identifier)
        }
        let transcriber = SpeechTranscriber(locale: locale, transcriptionOptions: [],
                                            reportingOptions: [.volatileResults], attributeOptions: [])
        // The model for this language, the first time: shared with every app on the Mac.
        if let install = try await AssetInventory.assetInstallationRequest(supporting: [transcriber]) {
            try await install.downloadAndInstall()
        }
        guard let format = await SpeechAnalyzer.bestAvailableAudioFormat(compatibleWith: [transcriber]) else {
            throw MeetingStreamError.noTranscriber(locale.identifier)
        }
        let analyzer = SpeechAnalyzer(modules: [transcriber])
        let input = MeetingAudioQueue<AnalyzerInput>()
        try await analyzer.start(inputSequence: input.stream)
        self.analyzer = analyzer
        analyzerInput = input
        feed.transcriber(format) { [weak self] buffer, _ in
            // Resampling rounds to whole frames. Let Speech place each buffer after the
            // previous converted buffer so a rounded duration cannot cause an overlap.
            let seconds = Double(buffer.frameLength) / buffer.format.sampleRate
            if !input.append(seconds: seconds, { AnalyzerInput(buffer: buffer, bufferStartTime: nil) }) {
                Task { @MainActor in self?.onAudioOverload?("transcription") }
            }
        }
        results = Task { [weak self] in
            do {
                for try await result in transcriber.results {
                    let text = String(result.text.characters)
                    let start = result.range.start.seconds
                    let end = result.range.end.seconds
                    let final = result.isFinal
                    guard let self else { return }
                    self.heard(text, from: start.isFinite ? start : 0, to: end.isFinite ? end : 0, final: final)
                }
            } catch {
                note("meeting: \(self?.source ?? "") transcriber ended: \(error)")
            }
        }
    }

    /// A diarizer that will not load leaves the stream with no speakers, not unheard.
    private func startDiarizer() async {
        let diarizer = makeDiarizer()
        do {
            try await diarizer.start { [weak self] news in
                Task { @MainActor in self?.diarized(news) }
            }
        } catch {
            note("meeting: \(source) has no diarizer: \(error)")
            return
        }
        self.diarizer = diarizer
        isDiarized = true
        feed.diarizer { [weak self] samples, fedStart in
            if !diarizer.append(samples, fedStart: fedStart) {
                Task { @MainActor in self?.onAudioOverload?("speaker identification") }
            }
        }
    }

    private func heard(_ text: String, from start: Double, to end: Double, final: Bool) {
        guard final else {
            volatile = text
            onVolatile?(text)
            return
        }
        volatile = ""
        onVolatile?("")
        onWords?(HeardWords(source: source, start: clock.meetingTime(start), end: clock.meetingTime(end), text: text))
    }

    private func diarized(_ news: DiarizerNews) {
        switch news {
        case .turn(let turn):
            onDiarizer?(.turn(SpeakerTurn(speakerIndex: turn.speakerIndex, start: clock.meetingTime(turn.start),
                                          end: clock.meetingTime(turn.end))))
        case .through(let time):
            onDiarizer?(.through(clock.meetingTime(time)))
        }
    }
}

enum MeetingStreamError: LocalizedError {
    case noTranscriber(String)

    var errorDescription: String? {
        switch self {
        case .noTranscriber(let locale): "This Mac cannot transcribe \(locale) yet."
        }
    }
}
