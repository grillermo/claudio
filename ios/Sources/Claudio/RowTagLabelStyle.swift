import SwiftUI

/// The small icon labels on task rows (kind, project, approval, session…). Inside a List the
/// system label styles reserve a wide icon column, which leaves a big gap in a small tag, so
/// this one sets the icon right next to its text.
struct RowTagLabelStyle: LabelStyle {
    func makeBody(configuration: Configuration) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: 4) {
            configuration.icon
            configuration.title
        }
        // One element, as with the system styles, so an accessibilityLabel covers the whole tag.
        .accessibilityElement(children: .combine)
    }
}

extension LabelStyle where Self == RowTagLabelStyle {
    static var rowTag: RowTagLabelStyle { RowTagLabelStyle() }
}
