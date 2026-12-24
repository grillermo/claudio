import SwiftUI

/// The recording bar every voice surface shares: cancel, a pulsing red dot, the timer, a live
/// waveform, Pause (when the surface supports it), and Send. Cmd+Return is left to the host
/// sheet, which sends from every phase.
struct RecordingBar: View {
    var recorder: VoiceRecorder
    var onCancel: () -> Void
    /// Shows the Pause button: stop listening and keep the text for typing.
    var onPause: (() -> Void)? = nil
    /// Shows Paste and Send: the clipboard goes at the end of the prompt, which is sent.
    var onPasteSend: (() -> Void)? = nil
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
                    // Scoped to the opacity: `.animation(_:value:)` also catches the dot's
                    // position when the layout settles as it appears, and repeats that forever.
                    .animation(.easeInOut(duration: 0.7).repeatForever()) { dot in
                        dot.opacity(pulse ? 0.3 : 1)
                    }
                    .onAppear { pulse = true }
                Text(Self.timer(recorder.elapsed))
                    .font(.callout.monospacedDigit())
                Waveform(levels: recorder.levels)
                    .frame(height: 28)
            }
            .padding(.horizontal, 14)
            .frame(height: 44)
            .background(.red.opacity(0.1), in: .capsule)

            if let onPause {
                Button(action: onPause) {
                    Image(systemName: "pause.fill")
                        .font(.title3)
                        .frame(width: 44, height: 44)
                        .background(.quaternary, in: .circle)
                }
                .buttonStyle(.plain)
                .accessibilityLabel("Pause Listening")
            }

            if let onPasteSend {
                PasteSendButton(action: onPasteSend)
            }

            Button(action: onSend) {
                Image(systemName: "paperplane.fill")
                    .font(.title3)
                    .foregroundStyle(.white)
                    .frame(width: 44, height: 44)
                    .background(.tint, in: .circle)
            }
            .buttonStyle(.plain)
            .accessibilityLabel("Send")
        }
    }

    static func timer(_ t: TimeInterval) -> String {
        let s = Int(t)
        return "\(s / 60):" + String(format: "%02d", s % 60)
    }
}

/// RecordingBar's stand-in while listening is paused: cancel, a "Paused" label, Resume, and
/// Send, which sends the field as it is. Cmd+Return is the host sheet's shortcut, not the bar's.
struct PausedBar: View {
    var canSend: Bool
    var onCancel: () -> Void
    var onResume: () -> Void
    var onPasteSend: (() -> Void)? = nil
    var onSend: () -> Void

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

            Label("Paused, type away", systemImage: "pause.circle.fill")
                .font(.callout)
                .foregroundStyle(.secondary)
                .lineLimit(1)
                .padding(.horizontal, 14)
                .frame(maxWidth: .infinity, minHeight: 44)
                .background(.quaternary.opacity(0.6), in: .capsule)

            Button(action: onResume) {
                Image(systemName: "mic.fill")
                    .font(.title3)
                    .foregroundStyle(.red)
                    .frame(width: 44, height: 44)
                    .background(.red.opacity(0.12), in: .circle)
            }
            .buttonStyle(.plain)
            .accessibilityLabel("Resume Listening")

            if let onPasteSend {
                PasteSendButton(action: onPasteSend)
            }

            Button(action: onSend) {
                Image(systemName: "paperplane.fill")
                    .font(.title3)
                    .foregroundStyle(.white)
                    .frame(width: 44, height: 44)
                    .background(.tint, in: .circle)
            }
            .buttonStyle(.plain)
            .disabled(!canSend)
            .opacity(canSend ? 1 : 0.4)
            .accessibilityLabel("Send")
        }
    }
}

/// Paste and Send: the Send paper plane with a small clipboard on its lower corner, outlined
/// in the tint so it reads apart from plain Send beside it.
private struct PasteSendButton: View {
    var action: () -> Void

    var body: some View {
        Button(action: action) {
            Image(systemName: "paperplane.fill")
                .font(.title3)
                .foregroundStyle(.tint)
                .frame(width: 44, height: 44)
                .background(.tint.opacity(0.15), in: .circle)
                .overlay(alignment: .bottomTrailing) {
                    Image(systemName: "doc.on.clipboard.fill")
                        .font(.system(size: 11, weight: .bold))
                        .foregroundStyle(.white)
                        .padding(3)
                        .background(.tint, in: .circle)
                        .offset(x: 2, y: 2)
                }
        }
        .buttonStyle(.plain)
        .accessibilityLabel("Paste and Send")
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
