#if os(macOS)
import SwiftUI
import WebKit

/// The review page in a WKWebView on the Mac. The web view, its coordinator and the link
/// handling are shared with iOS (ReviewWebView.swift); only the representable differs.
extension ReviewWebView: NSViewRepresentable {
    func makeNSView(context: Context) -> WKWebView { makeWebView(context.coordinator) }
    func updateNSView(_ view: WKWebView, context: Context) { update(context.coordinator) }
    static func dismantleNSView(_ view: WKWebView, coordinator: Coordinator) { dismantle(view, coordinator: coordinator) }
}
#endif
