import SwiftUI
import ClaudioCore
#if canImport(UIKit)
import UIKit
#elseif canImport(AppKit)
import AppKit
#endif

extension CompletedRowWash {
    /// Adaptive mint-green row wash color for completed deploy tasks, or `nil` when no wash
    /// applies (so `.listRowBackground(nil)` keeps the default row fill and macOS selection highlight).
    var backgroundColor: Color? {
        switch self {
        case .none: nil
        case .full: Self.fullWashColor
        case .opened: Self.openedWashColor
        }
    }

    // Spec palette (docs/superpowers/specs/2026-12-25-deploy-row-tint-design.md):
    // - full (.unseen, .unopened): Light #EDF7F2, Dark #15251D
    // - opened (.opened):          Light #F5FBF8, Dark #18211D
    private static let fullWashColor = adaptiveColor(lightHex: 0xEDF7F2, darkHex: 0x15251D)
    private static let openedWashColor = adaptiveColor(lightHex: 0xF5FBF8, darkHex: 0x18211D)

    private static func adaptiveColor(lightHex: UInt32, darkHex: UInt32) -> Color {
        let lr = CGFloat((lightHex >> 16) & 0xFF) / 255
        let lg = CGFloat((lightHex >> 8) & 0xFF) / 255
        let lb = CGFloat(lightHex & 0xFF) / 255
        let dr = CGFloat((darkHex >> 16) & 0xFF) / 255
        let dg = CGFloat((darkHex >> 8) & 0xFF) / 255
        let db = CGFloat(darkHex & 0xFF) / 255
        #if canImport(UIKit)
        return Color(uiColor: UIColor { traits in
            traits.userInterfaceStyle == .dark
                ? UIColor(red: dr, green: dg, blue: db, alpha: 1)
                : UIColor(red: lr, green: lg, blue: lb, alpha: 1)
        })
        #elseif canImport(AppKit)
        return Color(nsColor: NSColor(name: nil) { appearance in
            appearance.bestMatch(from: [.darkAqua, .aqua]) == .darkAqua
                ? NSColor(srgbRed: dr, green: dg, blue: db, alpha: 1)
                : NSColor(srgbRed: lr, green: lg, blue: lb, alpha: 1)
        })
        #else
        return Color(red: Double(lr), green: Double(lg), blue: Double(lb))
        #endif
    }
}
