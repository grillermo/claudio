import ClaudioCore
import SwiftUI
#if canImport(UIKit)
import UIKit
#elseif canImport(AppKit)
import AppKit
#endif

extension ProjectCardColor {
    /// Accent color for Proposal C's active track segment, prominent CTA button fill,
    /// and outer card tint/border, matching existing Inbox and Graph colors.
    var swiftUIColor: Color {
        switch self {
        case .red: .red
        case .orange: .orange
        case .purple: .purple
        case .gray: .gray
        case .blue: .blue
        case .indigo: .indigo
        case .teal: .teal
        case .green: .green
        }
    }

    /// High-contrast stage label color for small top-right text on the stage-tinted outer card
    /// in both Light and Dark mode (matching `InboxOutlineViews.swift` orange/purple contrast).
    var stageLabelColor: Color {
        switch self {
        case .red: ProjectCardPalette.adaptive(lightHex: 0xC62828, darkHex: 0xFF6961)
        case .orange: ProjectCardPalette.adaptive(lightHex: 0xB25E00, darkHex: 0xFFB340)
        case .purple: ProjectCardPalette.adaptive(lightHex: 0x7A3BB8, darkHex: 0xD09CFF)
        case .gray: .secondary
        case .blue: ProjectCardPalette.adaptive(lightHex: 0x0060DF, darkHex: 0x64B5FF)
        case .indigo: ProjectCardPalette.adaptive(lightHex: 0x4338CA, darkHex: 0x9FA8FF)
        case .teal: ProjectCardPalette.adaptive(lightHex: 0x0B7285, darkHex: 0x5EEAD4)
        case .green: ProjectCardPalette.adaptive(lightHex: 0x1E7E34, darkHex: 0x5CE17C)
        }
    }

    /// Soft outer card wash matching Proposal C's tinted shell.
    func outerFill(colorScheme: ColorScheme) -> Color {
        if self == .gray {
            return colorScheme == .dark ? Color.white.opacity(0.06) : Color.black.opacity(0.03)
        }
        return swiftUIColor.opacity(colorScheme == .dark ? 0.14 : 0.08)
    }

    /// Outer card stroke matching Proposal C's stage-colored hairline border.
    func outerBorder(colorScheme: ColorScheme) -> Color {
        if self == .gray {
            return Color.primary.opacity(colorScheme == .dark ? 0.20 : 0.16)
        }
        return swiftUIColor.opacity(colorScheme == .dark ? 0.42 : 0.28)
    }
}

/// Shared adaptive surfaces for Proposal C cards, inner slides, 5-segment track, and filter chips.
enum ProjectCardPalette {
    /// Elevated inner Task + Action slide background (crisp white in Light mode, elevated surface in Dark mode).
    static var innerSlideBackground: Color {
        #if canImport(UIKit)
        Color(uiColor: .systemBackground)
        #elseif canImport(AppKit)
        Color(nsColor: .controlBackgroundColor)
        #else
        Color.white
        #endif
    }

    static func innerSlideBorder(colorScheme: ColorScheme) -> Color {
        Color.primary.opacity(colorScheme == .dark ? 0.14 : 0.09)
    }

    /// Unfilled upcoming segment in the 5-segment Proposal C lifecycle track.
    static func pendingTrackFill(colorScheme: ColorScheme) -> Color {
        Color.primary.opacity(colorScheme == .dark ? 0.18 : 0.13)
    }

    /// Neutral secondary CTA button fill (Open task, Complete, Follow up).
    static func secondaryButtonFill(colorScheme: ColorScheme) -> Color {
        Color.primary.opacity(colorScheme == .dark ? 0.10 : 0.05)
    }

    static func secondaryButtonBorder(colorScheme: ColorScheme) -> Color {
        Color.primary.opacity(colorScheme == .dark ? 0.20 : 0.14)
    }

    /// Selected filter chip: high-contrast inverted capsule (matching `grid-overview.png`).
    static func selectedChipBackground(colorScheme: ColorScheme) -> Color {
        colorScheme == .dark ? .white : Color(red: 0.11, green: 0.11, blue: 0.12)
    }

    static func selectedChipForeground(colorScheme: ColorScheme) -> Color {
        colorScheme == .dark ? .black : .white
    }

    /// Unselected filter chip background.
    static func unselectedChipBackground(colorScheme: ColorScheme) -> Color {
        Color.primary.opacity(colorScheme == .dark ? 0.14 : 0.07)
    }

    /// Mac hover chevron circle backing.
    static func hoverChevronBackground(colorScheme: ColorScheme) -> Color {
        colorScheme == .dark ? Color.black.opacity(0.65) : Color.white.opacity(0.92)
    }

    static func adaptive(lightHex: UInt32, darkHex: UInt32) -> Color {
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
