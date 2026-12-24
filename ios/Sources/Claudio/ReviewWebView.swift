import ClaudioCore
import SwiftUI
import WebKit
#if canImport(UIKit)
import UIKit
#elseif canImport(AppKit)
import AppKit
#endif

/// The review page (/r/{id}?client=ios) in a WKWebView. All review UI lives in that page;
/// this view only hosts it, forwards its "claudio" messages, records for its footer mic
/// (`mic.*` messages, ReviewPageDictation) and sends other links to the browser. It is a UIViewRepresentable on iOS (below) and an NSViewRepresentable on macOS
/// (Mac/ReviewWebView+Mac.swift); both call makeWebView, update and dismantle.
struct ReviewWebView {
    var reviewID: Int64
    var serverURL: URL
    /// The page posted a message ReviewBridgeMessage understands, e.g. {type: "decided"}.
    var onMessage: (ReviewBridgeMessage) -> Void = { _ in }
    /// App names for the footer mic's dictation, so mema expects them.
    var vocabulary: @MainActor () async -> [String] = { [] }

    @MainActor func makeCoordinator() -> Coordinator { Coordinator(serverURL: serverURL, onMessage: onMessage) }

    @MainActor func makeWebView(_ coordinator: Coordinator) -> WKWebView {
        let config = WKWebViewConfiguration()
        config.userContentController.add(coordinator, name: Coordinator.handlerName)
        #if os(iOS)
        config.userContentController.addUserScript(ReviewPageActivity.countWritesScript)
        #endif
        let view = WKWebView(frame: .zero, configuration: config)
        view.navigationDelegate = coordinator
        view.uiDelegate = coordinator
        view.allowsBackForwardNavigationGestures = false
        coordinator.dictation.webView = view
        coordinator.dictation.vocabulary = vocabulary
        #if os(iOS)
        AppActivity.shared.add(reviewPage: view)
        #endif
        view.load(URLRequest(url: APIRoutes.reviewPage(serverURL, id: reviewID)))
        return view
    }

    @MainActor func update(_ coordinator: Coordinator) {
        coordinator.serverURL = serverURL
        coordinator.onMessage = onMessage
        coordinator.dictation.vocabulary = vocabulary
    }

    @MainActor static func dismantle(_ view: WKWebView, coordinator: Coordinator) {
        coordinator.dictation.close()
        #if os(iOS)
        AppActivity.shared.remove(reviewPage: view)
        #endif
        view.configuration.userContentController.removeScriptMessageHandler(forName: Coordinator.handlerName)
    }

    @MainActor
    final class Coordinator: NSObject, WKScriptMessageHandler, WKNavigationDelegate, WKUIDelegate {
        static let handlerName = "claudio"
        var serverURL: URL
        var onMessage: (ReviewBridgeMessage) -> Void
        let dictation = ReviewPageDictation()

        init(serverURL: URL, onMessage: @escaping (ReviewBridgeMessage) -> Void) {
            self.serverURL = serverURL
            self.onMessage = onMessage
        }

        func userContentController(_ controller: WKUserContentController, didReceive message: WKScriptMessage) {
            guard let parsed = ReviewBridgeMessage(body: message.body) else { return }
            if case .mic(let mic) = parsed {
                dictation.handle(mic)
            } else {
                onMessage(parsed)
            }
        }

        func webView(
            _ webView: WKWebView,
            decidePolicyFor action: WKNavigationAction,
            decisionHandler: @escaping @MainActor @Sendable (WKNavigationActionPolicy) -> Void
        ) {
            guard let url = action.request.url, action.navigationType == .linkActivated else {
                decisionHandler(.allow)
                return
            }
            if url.host() == serverURL.host(), url.port == serverURL.port {
                decisionHandler(.allow)
            } else {
                openExternally(url)
                decisionHandler(.cancel)
            }
        }

        /// target="_blank" and window.open: never a second web view, always the browser.
        func webView(
            _ webView: WKWebView,
            createWebViewWith configuration: WKWebViewConfiguration,
            for action: WKNavigationAction,
            windowFeatures: WKWindowFeatures
        ) -> WKWebView? {
            if let url = action.request.url { openExternally(url) }
            return nil
        }
    }
}

#if canImport(UIKit)
extension ReviewWebView: UIViewRepresentable {
    func makeUIView(context: Context) -> WKWebView { makeWebView(context.coordinator) }
    func updateUIView(_ view: WKWebView, context: Context) { update(context.coordinator) }
    static func dismantleUIView(_ view: WKWebView, coordinator: Coordinator) { dismantle(view, coordinator: coordinator) }
}
#endif

/// Opens a link outside the app: Safari (or its app) on iOS, the default browser on macOS.
@MainActor private func openExternally(_ url: URL) {
    #if canImport(UIKit)
    UIApplication.shared.open(url)
    #elseif canImport(AppKit)
    NSWorkspace.shared.open(url)
    #endif
}

/// A pushed review screen: the web view under a title taken from the store when known.
/// After the page reports a decision it refreshes the store, then closes: through `onClose`
/// (the owner pops it off its navigation path) or, without one, the environment's dismiss.
struct ReviewScreen: View {
    @Environment(InboxStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    var reviewID: Int64
    var onClose: (() -> Void)? = nil
    @State private var closeGate = ReviewCloseGate()

    var body: some View {
        ReviewWebView(reviewID: reviewID, serverURL: store.serverURL, onMessage: { message in
            guard closeGate.shouldClose(for: message) else { return }
            Task {
                try? await store.refresh()
                if let onClose { onClose() } else { dismiss() }
            }
        }, vocabulary: { await store.appFolders() })
        .ignoresSafeArea(edges: .bottom)
        .navigationTitle(store.review(id: reviewID)?.title ?? "Review")
        #if os(iOS)
        .navigationBarTitleDisplayMode(.inline)
        #endif
        .statusToolbar()
    }
}
