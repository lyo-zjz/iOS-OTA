import AVFAudio
import Network
import SwiftUI

@main
struct ControlFixture: App {
    @State private var position = 50.0
    @State private var peak = 50.0
    @State private var tracking = false
    @State private var swapped = false
    @State private var selection = "Ready"
    @State private var draft = ""
    @State private var messages: [String] = []
    @State private var password = ""
    @State private var route = "Checking"
    @State private var tone = Tone()
    @State private var count = 0

    var body: some Scene {
        WindowGroup {
            Form {
                Section("Control Fixture") {
                    Text(route).accessibilityIdentifier("route")
                    Button(tone.title) { tone.play() }
                        .accessibilityIdentifier("tone")
                    Text(selection).accessibilityIdentifier("result")
                    Button("Reorder") { swapped.toggle() }
                        .accessibilityIdentifier("reorder")
                    ForEach(swapped ? ["Second", "First"] : ["First", "Second"], id: \.self) { title in
                        Button("Choose") {
                            count += 1
                            selection = "\(title) \(count)"
                        }
                        .accessibilityIdentifier(title.lowercased())
                    }
                }
                Section {
                    Slider(value: $position, in: 0...100, step: 1) { editing in
                        tracking = editing
                        if editing { peak = position }
                    }
                    .onChange(of: position) { _, value in peak = max(peak, value) }
                    .accessibilityLabel("Position")
                    .accessibilityIdentifier("position")
                    Text("\(tracking ? "Tracking" : "Released") \(Int(position)) Peak \(Int(peak))")
                        .monospacedDigit()
                        .accessibilityIdentifier("progress")
                }
                Section("Local Chat") {
                    ForEach(messages.enumerated(), id: \.offset) { index, message in
                        Text(message)
                            .accessibilityIdentifier("message-\(index + 1)")
                    }
                    HStack {
                        TextField("Draft", text: $draft)
                            .autocorrectionDisabled()
                            .textInputAutocapitalization(.never)
                            .accessibilityIdentifier("draft")
                        Button("Send", systemImage: "arrow.up.circle.fill") {
                            messages.append(draft)
                            draft = ""
                        }
                        .labelStyle(.iconOnly)
                        .buttonStyle(.borderless)
                        .font(.title2)
                        .accessibilityIdentifier("send")
                        .disabled(draft.isEmpty)
                    }
                    Text(draft.isEmpty ? "Empty" : draft)
                        .accessibilityIdentifier("echo")
                    Text("Sent \(messages.count)")
                        .accessibilityIdentifier("sent-count")
                }
                Section {
                    SecureField("Protected", text: $password)
                        .accessibilityIdentifier("protected")
                }
            }
            .scrollIndicators(.hidden)
            .statusBarHidden(true)
            .task {
                let monitor = NWPathMonitor()
                defer { monitor.cancel() }
                for await path in monitor {
                    let wifi = path.usesInterfaceType(.wifi)
                    let cell = path.usesInterfaceType(.cellular)
                    switch (path.status, wifi, cell) {
                    case (.satisfied, true, true): route = "Mixed"
                    case (.satisfied, true, false): route = "Wi-Fi"
                    case (.satisfied, false, true): route = "Cellular"
                    case (.satisfied, false, false): route = "Other"
                    default: route = "Offline"
                    }
                }
            }
        }
    }
}

// One short signal generated in memory. No media, microphone or network access.
@MainActor
@Observable
private final class Tone {
    private(set) var title = "Tone"
    private var plays = 0
    @ObservationIgnored private lazy var engine: AVAudioEngine? = {
        let audio = AVAudioEngine()
        audio.attach(player)
        do {
            try audio.connectNode(player, to: audio.mainMixerNode, format: AVAudioFormat(standardFormatWithSampleRate: 48000, channels: 1))
        } catch { return nil }
        return audio
    }()
    private let player = AVAudioPlayerNode()

    func play() {
        guard let engine, !engine.isRunning,
              let buffer = AVAudioPCMBuffer(pcmFormat: player.outputFormat(forBus: 0), frameCapacity: 19200),
              let samples = buffer.floatChannelData?[0] else { return }
        buffer.frameLength = buffer.frameCapacity
        for i in 0..<Int(buffer.frameLength) {
            let fade = min(1.0, Double(min(i, Int(buffer.frameLength) - i)) / 1200.0)
            samples[i] = Float(0.07 * fade * sin(Double(i) * 2.0 * .pi * 660.0 / 48000.0))
        }
        let session = AVAudioSession.sharedInstance()
        do {
            try session.setCategory(.playback, options: .mixWithOthers)
            try session.setActive(true)
            try engine.start()
            title = "Playing"
        } catch {
            title = "Playback failed"
            try? session.setActive(false)
            return
        }
        player.scheduleBuffer(buffer, completionCallbackType: .dataPlayedBack) { [weak self] _ in
            Task { @MainActor in
                guard let self, self.title == "Playing" else { return }
                self.player.stop()
                self.engine?.stop()
                try? AVAudioSession.sharedInstance().setActive(false)
                self.plays += 1
                self.title = "Played \(self.plays)"
            }
        }
        do {
            try player.playAudio()
        } catch {
            player.stop()
            engine.stop()
            try? session.setActive(false)
            title = "Playback failed"
        }
    }
}
