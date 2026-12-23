#if canImport(UIKit)
import ClaudioCore
import SwiftUI
import UIKit
import WebKit

/// The review page (/r/{id}?client=ios) in a WKWebView. All review UI lives in that page;
/// this view only hosts it, forwards its "claudio" messages and sends other links to Safari.
struct ReviewWebView: UIViewRepresentable {
    var reviewID: Int64
    var serverURL: URL
    /// The page posted a message ReviewBridgeMessage understands, e.g. {type: "decided"}.
    var onMessage: (ReviewBridgeMessage) -> Void = { _ in }

    func makeCoordinator() -> Coordinator { Coordinator(serverURL: serverURL, onMessage: onMessage) }

    func makeUIView(context: Context) -> WKWebView {
        let config = WKWebViewConfiguration()
        config.userContentController.add(context.coordinator, name: Coordinator.handlerName)
        let view = WKWebView(frame: .zero, configuration: config)
        view.navigationDelegate = context.coordinator
        view.uiDelegate = context.coordinator
        view.allowsBackForwardNavigationGestures = false
        view.load(URLRequest(url: APIRoutes.reviewPage(serverURL, id: reviewID)))
        return view
    }

    func updateUIView(_ view: WKWebView, context: Context) {
        context.coordinator.serverURL = serverURL
        context.coordinator.onMessage = onMessage
    }

    static func dismantleUIView(_ view: WKWebView, coordinator: Coordinator) {
        view.configuration.userContentController.removeScriptMessageHandler(forName: Coordinator.handlerName)
    }

    @MainActor
    final class Coordinator: NSObject, WKScriptMessageHandler, WKNavigationDelegate, WKUIDelegate {
        static let handlerName = "claudio"
        var serverURL: URL
        var onMessage: (ReviewBridgeMessage) -> Void

        init(serverURL: URL, onMessage: @escaping (ReviewBridgeMessage) -> Void) {
            self.serverURL = serverURL
            self.onMessage = onMessage
        }

        func userContentController(_ controller: WKUserContentController, didReceive message: WKScriptMessage) {
            guard let parsed = ReviewBridgeMessage(body: message.body) else { return }
            onMessage(parsed)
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
                UIApplication.shared.open(url)
                decisionHandler(.cancel)
            }
        }

        /// target="_blank" and window.open: never a second web view, always Safari.
        func webView(
            _ webView: WKWebView,
            createWebViewWith configuration: WKWebViewConfiguration,
            for action: WKNavigationAction,
            windowFeatures: WKWindowFeatures
        ) -> WKWebView? {
            if let url = action.request.url { UIApplication.shared.open(url) }
            return nil
        }
    }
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
        ReviewWebView(reviewID: reviewID, serverURL: store.serverURL) { message in
            guard closeGate.shouldClose(for: message) else { return }
            Task {
                try? await store.refresh()
                if let onClose { onClose() } else { dismiss() }
            }
        }
        .ignoresSafeArea(edges: .bottom)
        .navigationTitle(store.review(id: reviewID)?.title ?? "Review")
        .navigationBarTitleDisplayMode(.inline)
    }
}
#endif
