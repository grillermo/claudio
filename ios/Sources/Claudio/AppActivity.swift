import ClaudioCore
import Foundation
import os
import SwiftUI
#if os(iOS)
import UIKit
import WebKit
#endif

/// Requests that change something on the server and have not been answered yet (APIClient).
final class PendingWrites: Sendable {
    static let shared = PendingWrites()
    private let count = OSAllocatedUnfairLock(initialState: 0)

    var isEmpty: Bool { count.withLock { $0 == 0 } }

    func track<T>(_ request: () async throws -> T) async rethrows -> T {
        count.withLock { $0 += 1 }
        defer { count.withLock { $0 -= 1 } }
        return try await request()
    }
}

extension View {
    /// Marks this screen as holding input that was not sent or saved, so the app neither prompts
    /// for an update nor quits to install one. It lasts while the screen exists, also covered by
    /// another screen or in another tab, where its state is kept. No effect on the Mac.
    func unsentInput(_ isUnsent: Bool) -> some View {
        #if os(iOS)
        modifier(UnsentInputModifier(isUnsent: isUnsent))
        #else
        self
        #endif
    }
}

#if os(iOS)
/// What the user is in the middle of, for the update prompt and exit (UpdateAutoPrompt,
/// UpdateInstallFlow). It is asked, not observed: most of it is UIKit state with no
/// notification, and it is only needed while an update waits.
@MainActor
final class AppActivity {
    static let shared = AppActivity()

    /// A screen's unsent input. The screen's state owns it, so it goes when the screen does.
    final class UnsentInput {
        var isUnsent = false
    }

    private let inputs = NSHashTable<UnsentInput>.weakObjects()
    private let dictations = NSHashTable<LiveDictation>.weakObjects()
    private let reviewPages = NSHashTable<WKWebView>.weakObjects()

    func add(_ input: UnsentInput) { inputs.add(input) }
    func add(_ dictation: LiveDictation) { dictations.add(dictation) }
    func add(reviewPage: WKWebView) { reviewPages.add(reviewPage) }
    func remove(reviewPage: WKWebView) { reviewPages.remove(reviewPage) }

    func blockers() async -> UpdateBlockers {
        var pageIsBusy = false
        for page in reviewPages.allObjects where !pageIsBusy {
            pageIsBusy = await ReviewPageActivity.isBusy(page)
        }
        // Read after the pages answered, so it is current when the caller acts on it.
        var blockers = nativeBlockers()
        if pageIsBusy { blockers.insert(.unsentInput) }
        return blockers
    }

    private func nativeBlockers() -> UpdateBlockers {
        var blockers: UpdateBlockers = []
        if dictations.allObjects.contains(where: { $0.isStarting || $0.isRecording }) { blockers.insert(.dictating) }
        if inputs.allObjects.contains(where: \.isUnsent) { blockers.insert(.unsentInput) }
        if !PendingWrites.shared.isEmpty { blockers.insert(.sending) }
        let windows = UIApplication.shared.connectedScenes
            .compactMap { $0 as? UIWindowScene }
            .flatMap(\.windows)
        if windows.contains(where: Self.isEditing) { blockers.insert(.typing) }
        if windows.contains(where: { $0.rootViewController.map(Self.presentsModal) ?? false }) {
            blockers.insert(.modal)
        }
        return blockers
    }

    /// An editable text field in `view` has the keyboard. A selection in read-only text doesn't count.
    private static func isEditing(_ view: UIView) -> Bool {
        if view.isFirstResponder {
            if view is UITextField { return true }
            if let text = view as? UITextView, text.isEditable { return true }
        }
        return view.subviews.contains(where: isEditing)
    }

    /// `controller` or one inside it presents a sheet, alert or popover. An open search bar is
    /// presented too, but it is not something to finish: only typing in it blocks.
    private static func presentsModal(_ controller: UIViewController) -> Bool {
        if let presented = controller.presentedViewController,
           !(presented is UISearchController) || presentsModal(presented) {
            return true
        }
        return controller.children.contains(where: presentsModal)
    }
}

/// Asks a review page whether it holds a note, an open comment or an unanswered request.
@MainActor
enum ReviewPageActivity {
    /// Counts the page's writes, which only its own fetch calls know about.
    static let countWritesScript = WKUserScript(source: """
        (function () {
          var original = window.fetch, pending = 0;
          window.claudioPendingWrites = function () { return pending; };
          window.fetch = function (input, init) {
            var method = ((init && init.method) || (input && input.method) || 'GET').toUpperCase();
            var response = original.apply(this, arguments);
            if (method === 'GET') return response;
            pending += 1;
            var done = function () { pending -= 1; };
            response.then(done, done);
            return response;
          };
        })();
        """, injectionTime: .atDocumentStart, forMainFrameOnly: true)

    private static let isBusyScript = """
        (function () {
          if (window.claudioPendingWrites && window.claudioPendingWrites() > 0) return true;
          var active = document.activeElement;
          if (active && (/^(TEXTAREA|INPUT)$/.test(active.tagName) || active.isContentEditable)) return true;
          if (!window.RV || !window.RV.isOpen()) return false;
          var composer = document.getElementById('composer');
          if (composer && !composer.hidden) return true;
          return Array.from(document.querySelectorAll('textarea')).some(function (t) { return t.value.trim() !== ''; });
        })()
        """

    /// A page that fails or takes over a second (it is suspended in the background) counts as busy.
    static func isBusy(_ page: WKWebView) async -> Bool {
        await withCheckedContinuation { continuation in
            let answer = Answer(continuation)
            page.evaluateJavaScript(isBusyScript) { result, _ in
                answer.give(result as? Bool ?? true)
            }
            Task {
                try? await Task.sleep(for: .seconds(1))
                answer.give(true)
            }
        }
    }

    /// Resumes with the first answer only.
    @MainActor
    private final class Answer {
        private var continuation: CheckedContinuation<Bool, Never>?
        init(_ continuation: CheckedContinuation<Bool, Never>) { self.continuation = continuation }

        func give(_ busy: Bool) {
            continuation?.resume(returning: busy)
            continuation = nil
        }
    }
}

private struct UnsentInputModifier: ViewModifier {
    var isUnsent: Bool
    @State private var input = AppActivity.UnsentInput()

    func body(content: Content) -> some View {
        content.onChange(of: isUnsent, initial: true) {
            input.isUnsent = isUnsent
            AppActivity.shared.add(input)
        }
    }
}
#endif
