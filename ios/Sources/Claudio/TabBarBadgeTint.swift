#if canImport(UIKit)
import SwiftUI
import UIKit

/// Colours the tab bar's badges (the Tasks tab's count, wherever that tab sits) blue instead of the system red.
///
/// SwiftUI's `.badge` has no colour, and the appearance proxy
/// (`UITabBarItem.appearance().badgeColor`, tried in 0.40.0) left the badge red: SwiftUI's
/// iOS 18+ `TabView` builds its bar from `UITab`s and the Liquid Glass bar draws badges from
/// the bar's `UITabBarAppearance`, not from the item proxy. So this finds the live
/// `UITabBarController` the `TabView` runs on and sets `badgeBackgroundColor` and
/// `badgeTextAttributes` on every layout (stacked, inline, compact inline) and state of its
/// `standardAppearance` and `scrollEdgeAppearance`, plus `badgeColor` on its current items.
/// It copies the bar's own appearance and changes only the badge, so the glass background and
/// icon colours stay the system's. Re-applied when `count` changes, since SwiftUI may rebuild
/// the items.
struct TabBarBadgeTint: UIViewRepresentable {
    var count: Int
    var color: UIColor = .systemBlue

    func makeUIView(context: Context) -> ProbeView {
        let view = ProbeView()
        view.color = color
        view.isUserInteractionEnabled = false
        view.isHidden = true
        return view
    }

    func updateUIView(_ view: ProbeView, context: Context) {
        view.color = color
        view.applySoon()
    }

    final class ProbeView: UIView {
        var color: UIColor = .systemBlue

        override func didMoveToWindow() {
            super.didMoveToWindow()
            applySoon()
        }

        /// Next run loop turn: the tab bar controller and its items may not exist yet when
        /// SwiftUI adds or updates this view.
        func applySoon() {
            DispatchQueue.main.async { [weak self] in self?.apply() }
        }

        private func apply() {
            guard let window, let root = window.rootViewController,
                  let tabBarController = Self.findTabBarController(from: root) else { return }
            Self.tint(tabBarController.tabBar, with: color)
        }

        private static func findTabBarController(from vc: UIViewController) -> UITabBarController? {
            if let tbc = vc as? UITabBarController { return tbc }
            for child in vc.children {
                if let found = findTabBarController(from: child) { return found }
            }
            if let presented = vc.presentedViewController, presented.presentingViewController === vc {
                return findTabBarController(from: presented)
            }
            return nil
        }

        static func tint(_ tabBar: UITabBar, with color: UIColor) {
            let standard = badgeTinted(tabBar.standardAppearance, color)
            tabBar.standardAppearance = standard
            tabBar.scrollEdgeAppearance = badgeTinted(tabBar.scrollEdgeAppearance ?? standard, color)
            for item in tabBar.items ?? [] { item.badgeColor = color }
        }

        private static func badgeTinted(_ base: UITabBarAppearance, _ color: UIColor) -> UITabBarAppearance {
            let appearance = base.copy()
            let text: [NSAttributedString.Key: Any] = [.foregroundColor: UIColor.white]
            for layout in [appearance.stackedLayoutAppearance, appearance.inlineLayoutAppearance,
                           appearance.compactInlineLayoutAppearance] {
                for state in [layout.normal, layout.selected, layout.focused, layout.disabled] {
                    state.badgeBackgroundColor = color
                    state.badgeTextAttributes = text
                }
            }
            return appearance
        }
    }
}
#endif
