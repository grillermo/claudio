import SwiftUI

/// The recording bar every voice surface shares: cancel, a pulsing red dot, the timer, a live
/// waveform, and Send.
struct RecordingBar: View {
    var recorder: VoiceRecorder
    var onCancel: () -> Void
    var onSend: () -> Void

    @State private var pulse = false

    var body: some View {
        HStack(spacing: 12) {
            Button(action: onCancel) {
                Image(systemName: "xmark")
                    .font(.title3.weight(.semibold))
                    .frame(width: 44, height: 44)
                    .background(.quaternary, in: .circle)
            }
            .buttonStyle(.plain)
            .accessibilityLabel("Cancel")

            HStack(spacing: 8) {
                Circle()
                    .fill(.red)
                    .frame(width: 10, height: 10)
                    .opacity(pulse ? 0.3 : 1)
                    .animation(.easeInOut(duration: 0.7).repeatForever(), value: pulse)
                    .onAppear { pulse = true }
                Text(Self.timer(recorder.elapsed))
                    .font(.callout.monospacedDigit())
                Waveform(levels: recorder.levels)
                    .frame(height: 28)
            }
            .padding(.horizontal, 14)
            .frame(height: 44)
            .background(.red.opacity(0.1), in: .capsule)

            Button(action: onSend) {
                Image(systemName: "paperplane.fill")
                    .font(.title3)
                    .foregroundStyle(.white)
                    .frame(width: 44, height: 44)
                    .background(.tint, in: .circle)
            }
            .buttonStyle(.plain)
            .keyboardShortcut(.return, modifiers: .command)
            .accessibilityLabel("Send")
        }
    }

    static func timer(_ t: TimeInterval) -> String {
        let s = Int(t)
        return "\(s / 60):" + String(format: "%02d", s % 60)
    }
}

private struct Waveform: View {
    var levels: [Float]

    var body: some View {
        GeometryReader { geo in
            HStack(alignment: .center, spacing: 2) {
                ForEach(levels.indices, id: \.self) { i in
                    Capsule()
                        .fill(.red)
                        .frame(height: max(3, geo.size.height * CGFloat(levels[i])))
                }
            }
            .frame(maxHeight: .infinity)
        }
        .animation(.linear(duration: 0.08), value: levels)
    }
}
