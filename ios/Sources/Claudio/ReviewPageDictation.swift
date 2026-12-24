import ClaudioCore
import Foundation
import SwiftUI
import WebKit

/// The review page's footer mic (internal/api/reviewui/web/mic.js), recorded here: the page can't
/// record speech, so it posts `mic.*` messages (ReviewMicMessage) and this runs the same
/// LiveDictation as every other mic in the app, then writes the words back into the page
/// (ReviewMicScript, window.RVMic). The page decides the gestures (tap, tap, hold to discard).
///
/// The page's field is mirrored in `mirror`: LiveDictation merges speech into it (at its END,
/// LiveDictationAppender), and every change goes to the page as (base, next) so the page can
/// splice it onto typing the app has not heard about yet. The page reports typing (`mic.text`).
@MainActor
final class ReviewPageDictation {
    weak var webView: WKWebView?
    var vocabulary: @MainActor () async -> [String] = { [] }

    private let dictation = LiveDictation()
    /// The page's recording being served; nil when none.
    private var session: Int?
    private var mirror = ""
    /// start, stop and cancel run one after another (a stop can come while a start still waits
    /// for the microphone permission).
    private var queue: Task<Void, Never>?

    func handle(_ message: ReviewMicMessage) {
        if case .text(let s, let text) = message {
            if s == session { mirror = text }
            return
        }
        let previous = queue
        queue = Task { [weak self] in
            await previous?.value
            await self?.run(message)
        }
    }

    /// The review screen is going away: stop recording and write what was said while the page
    /// is still there to take it (its input event keeps the note's draft).
    func close() {
        guard session != nil else {
            dictation.cancel()
            return
        }
        if let session { handle(.stop(session: session)) }
    }

    private func run(_ message: ReviewMicMessage) async {
        switch message {
        case .start(let s, let text):
            if session != nil { dictation.cancel() }
            session = s
            mirror = text
            do {
                try await dictation.start(into: field(for: s), vocabulary: vocabulary)
                guard session == s else { return } // cancelled meanwhile
                evaluate(ReviewMicScript.started(session: s))
            } catch {
                dictation.cancel()
                if session == s { session = nil }
                evaluate(ReviewMicScript.failed(session: s, message: error.localizedDescription))
            }
        case .stop(let s):
            guard session == s else {
                evaluate(ReviewMicScript.finished(session: s)) // nothing recording: let the page end it
                return
            }
            do {
                _ = try await dictation.finish()
                evaluate(ReviewMicScript.finished(session: s))
            } catch {
                evaluate(ReviewMicScript.failed(session: s, message: error.localizedDescription))
            }
            if session == s { session = nil }
        case .cancel(let s):
            guard session == s else { return }
            session = nil
            dictation.cancel() // the page already put the field back
        case .text:
            break
        }
    }

    /// The page's field for recording `s`: reads the mirror, writes go to the page.
    private func field(for s: Int) -> Binding<String> {
        Binding(
            get: { [weak self] in self?.mirror ?? "" },
            set: { [weak self] next in
                guard let self, self.session == s else { return }
                let base = self.mirror
                self.mirror = next
                self.evaluate(ReviewMicScript.apply(session: s, base: base, next: next))
            }
        )
    }

    private func evaluate(_ script: String) {
        webView?.evaluateJavaScript(script, completionHandler: nil)
    }
}
