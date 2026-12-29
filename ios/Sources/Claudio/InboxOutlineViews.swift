import ClaudioCore
import SwiftUI
#if canImport(UIKit)
import UIKit
#elseif canImport(AppKit)
import AppKit
#endif

/// Shared horizontal alignment constants so the status square, vertical status rail, app chevron,
/// item text, and per-app hairline separator all line up cleanly on iPhone and Mac (down to 300pt).
enum InboxOutlineMetrics {
    static let leadingMargin: CGFloat = 16
    static let trailingMargin: CGFloat = 16
    /// Width of the status square and the leading rail column that centers the 2pt vertical line.
    static let railWidth: CGFloat = 14
    static let railLineWidth: CGFloat = 2
    /// Total leading space reserved for the rail overlay (`leadingMargin + railWidth`).
    static let railColumnWidth: CGFloat = leadingMargin + railWidth
    /// Gap from the square/rail to the status title and app chevron.
    static let railToChevron: CGFloat = 10
    static let chevronWidth: CGFloat = 12
    static let chevronToAppName: CGFloat = 6
    /// Leading inset from the rail's trailing edge to item text and item separators, matching
    /// the app name's leading edge (`railToChevron + chevronWidth + chevronToAppName`).
    static let railToItemText: CGFloat = railToChevron + chevronWidth + chevronToAppName
}

extension InboxStatus {
    /// Status square and vertical rail color for each Inbox status group.
    var outlineColor: Color {
        switch self {
        case .needsReview: .red
        case .reviews: .purple
        case .waitingForAnswer, .otherQuestions: .orange
        case .running: .indigo
        case .completing: .teal
        case .drafts: .gray
        }
    }
}

extension InboxTag.Tone {
    /// Tag foreground color. Orange and purple have at least 4.5:1 contrast in both light and dark
    /// mode; gray is the system secondary style.
    /// Light orange matches the spec mockup (`#B25E00`, 4.67:1 on white); dark orange is `#FFB340`.
    /// Light purple is `#7A3BB8` (6.66:1 on white); dark purple is `#D09CFF`.
    var outlineColor: Color {
        switch self {
        case .gray: .secondary
        case .orange: Self.orangeText
        case .purple: Self.purpleText
        }
    }

    private static let orangeText = adaptiveColor(lightHex: 0xB25E00, darkHex: 0xFFB340)
    private static let purpleText = adaptiveColor(lightHex: 0x7A3BB8, darkHex: 0xD09CFF)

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

/// The continuous vertical line drawn in `.overlay(alignment: .leading)` inside every app row and
/// item row of a status group. Drawing it in the row's content (never `.listRowBackground`) lets
/// macOS draw its selection highlight behind it and keeps it stationary when an iOS draft slides.
struct InboxOutlineRail: View {
    var color: Color

    var body: some View {
        Rectangle()
            .fill(color)
            .frame(width: InboxOutlineMetrics.railLineWidth)
            // On macOS, a 1pt vertical bleed bridges any 1px intercell seam in plain List.
            #if os(macOS)
            .padding(.vertical, -1)
            #endif
            .frame(width: InboxOutlineMetrics.railWidth)
            .padding(.leading, InboxOutlineMetrics.leadingMargin)
            .accessibilityHidden(true)
            .allowsHitTesting(false)
    }
}

/// Status group heading row: colored rounded square, bold title, and total row count (including
/// rows inside collapsed apps). Rendered as a plain row rather than a `Section` header so it
/// scrolls away with the list and does not pin at the top.
struct InboxStatusHeadingRow: View {
    var status: InboxStatus
    var title: String
    var count: Int
    var isFirstGroup: Bool

    var body: some View {
        HStack(alignment: .center, spacing: InboxOutlineMetrics.railToChevron) {
            RoundedRectangle(cornerRadius: 4, style: .continuous)
                .fill(status.outlineColor)
                .frame(width: InboxOutlineMetrics.railWidth, height: InboxOutlineMetrics.railWidth)
                .accessibilityHidden(true)
            Text(title)
                .font(.title3.weight(.bold))
                .foregroundStyle(.primary)
                .multilineTextAlignment(.leading)
                .fixedSize(horizontal: false, vertical: true)
            Spacer(minLength: 8)
            Text("\(count)")
                .font(.body)
                .foregroundStyle(.secondary)
                .monospacedDigit()
        }
        .padding(.leading, InboxOutlineMetrics.leadingMargin)
        .padding(.trailing, InboxOutlineMetrics.trailingMargin)
        .padding(.top, isFirstGroup ? 8 : 18)
        .padding(.bottom, 6)
        .accessibilityElement(children: .combine)
        .accessibilityLabel("\(title), \(count)")
        .accessibilityAddTraits(.isHeader)
    }
}

/// Collapsible app row inside a status group: stationary vertical status rail, disclosure chevron,
/// app name, and item count. Tapping anywhere on the row toggles disclosure.
struct InboxAppGroupRow: View {
    var statusColor: Color
    var name: String
    var count: Int
    var isExpanded: Bool
    var onToggle: () -> Void

    var body: some View {
        Button(action: onToggle) {
            HStack(alignment: .firstTextBaseline, spacing: InboxOutlineMetrics.chevronToAppName) {
                Image(systemName: "chevron.right")
                    .font(.caption.weight(.semibold))
                    .foregroundStyle(.secondary)
                    .rotationEffect(.degrees(isExpanded ? 90 : 0))
                    .dynamicTypeSize(...DynamicTypeSize.accessibility1)
                    .frame(width: InboxOutlineMetrics.chevronWidth, alignment: .center)
                    .accessibilityHidden(true)
                Text(name)
                    .font(.headline)
                    .foregroundStyle(.primary)
                    .multilineTextAlignment(.leading)
                    .fixedSize(horizontal: false, vertical: true)
                Spacer(minLength: 8)
                Text("\(count)")
                    .font(.subheadline)
                    .foregroundStyle(.secondary)
                    .monospacedDigit()
            }
            .padding(.leading, InboxOutlineMetrics.railColumnWidth + InboxOutlineMetrics.railToChevron)
            .padding(.trailing, InboxOutlineMetrics.trailingMargin)
            .padding(.vertical, 10)
            .frame(maxWidth: .infinity, alignment: .leading)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .overlay(alignment: .leading) {
            InboxOutlineRail(color: statusColor)
        }
        .accessibilityLabel("\(name), \(count)")
        .accessibilityValue(isExpanded ? "Expanded" : "Collapsed")
        .accessibilityHint(isExpanded ? "Collapses app group" : "Expands app group")
    }
}

/// One outlined tag box (thin gray border, no fill) holding an icon or mini spinner and wrapping
/// text. Never truncates: a tag wider than the row wraps inside itself.
struct InboxOutlineTagView: View {
    var tag: InboxTag

    /// `.increased` on a selected Mac row, where the tone colors would not read on the highlight.
    @Environment(\.backgroundProminence) private var backgroundProminence

    var body: some View {
        HStack(alignment: tag.icon == .spinner ? .center : .firstTextBaseline, spacing: 4) {
            iconView
                .accessibilityHidden(true)
            Text(tag.text)
                .font(.caption)
                .multilineTextAlignment(.leading)
                .fixedSize(horizontal: false, vertical: true)
        }
        .foregroundStyle(backgroundProminence == .increased
            ? AnyShapeStyle(.primary)
            : AnyShapeStyle(tag.tone.outlineColor))
        .padding(.horizontal, 7)
        .padding(.vertical, 3)
        .overlay {
            RoundedRectangle(cornerRadius: 5, style: .continuous)
                .strokeBorder(Color.secondary.opacity(0.35), lineWidth: 1)
        }
        .accessibilityElement(children: .combine)
        .accessibilityLabel(tag.text)
    }

    @ViewBuilder private var iconView: some View {
        switch tag.icon {
        case .symbol(let name):
            Image(systemName: name)
                .font(.caption)
        case .spinner:
            ProgressView()
                .controlSize(.mini)
        }
    }
}

/// The content column of an Inbox outline item (task, document, or taskless question):
/// one wrapping first line (`Project: Title` or `Title`), followed by outlined tags wrapped via
/// `PillFlowLayout`. Applied to the right of `InboxOutlineRail`, so iOS `.approveSwipe` slides
/// only this content while the status line and hairline separator stay still.
struct InboxOutlineItemContent: View {
    var item: InboxOutlineItem

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            headingView
                .multilineTextAlignment(.leading)
                .fixedSize(horizontal: false, vertical: true)
            let tags = item.tags
            if !tags.isEmpty {
                PillFlowLayout(spacing: 6) {
                    ForEach(tags) { tag in
                        InboxOutlineTagView(tag: tag)
                    }
                }
            }
        }
        .padding(.leading, InboxOutlineMetrics.railToItemText)
        .padding(.trailing, InboxOutlineMetrics.trailingMargin)
        .padding(.vertical, 10)
        .frame(maxWidth: .infinity, alignment: .leading)
        .contentShape(Rectangle())
        .accessibilityElement(children: .combine)
    }

    @ViewBuilder private var headingView: some View {
        if let project = item.heading.project {
            Text("\(Text("\(project): ").font(.body).foregroundStyle(.secondary))\(Text(item.heading.title).font(.body.weight(.semibold)).foregroundStyle(.primary))")
        } else {
            Text(item.heading.title)
                .font(.body.weight(.semibold))
                .foregroundStyle(.primary)
        }
    }
}
