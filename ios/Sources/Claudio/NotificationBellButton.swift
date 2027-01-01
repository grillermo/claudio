import ClaudioCore
import SwiftUI

/// Toolbar bell button with a live unread badge. Hidden on older servers by its callers
/// (`store.bell.isVisible`).
struct NotificationBellButton: View {
    var unreadCount: Int
    var action: () -> Void

    private var badgeText: String? {
        BellPaging.badgeText(unreadCount: unreadCount)
    }

    var body: some View {
        Button(action: action) {
            ZStack(alignment: .topTrailing) {
                Image(systemName: "bell")
                    .imageScale(.medium)
                if let badgeText {
                    Text(badgeText)
                        .font(.system(size: 10, weight: .bold))
                        .foregroundStyle(.white)
                        .padding(.horizontal, badgeText.count > 1 ? 4 : 0)
                        .frame(minWidth: 15, minHeight: 15)
                        .background(Capsule().fill(.red))
                        .offset(x: 6, y: -6)
                }
            }
            .padding(.trailing, badgeText == nil ? 0 : 4)
        }
        .accessibilityLabel(unreadCount > 0 ? "Notifications, \(unreadCount) unread" : "Notifications")
        #if os(macOS)
        .help(unreadCount > 0 ? "Notifications (\(unreadCount) unread)" : "Notifications")
        #endif
    }
}
