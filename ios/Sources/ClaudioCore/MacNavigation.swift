import Foundation

/// A row in the Mac window's sidebar. Inbox, Completed and the Orchestrator Queue are fixed rows
/// (⌘1–⌘3); every app from GET /api/apps follows, opening its graph.
public enum SidebarItem: Hashable, Sendable, Identifiable {
    case inbox, completed, queue
    case app(String)

    public var id: String {
        switch self {
        case .inbox: "inbox"
        case .completed: "completed"
        case .queue: "queue"
        case .app(let name): "app:\(name)"
        }
    }

    public static let fixed: [SidebarItem] = [.inbox, .completed, .queue]

    public static func rows(apps: [String]) -> [SidebarItem] {
        fixed + apps.map(SidebarItem.app)
    }

    /// ⌘1, ⌘2, ⌘3.
    public static func forShortcut(_ digit: Int) -> SidebarItem? {
        (1...fixed.count).contains(digit) ? fixed[digit - 1] : nil
    }

    /// Inbox and Completed show sidebar · list · detail; the queue and an app graph take the
    /// list and detail columns together.
    public var hasListColumn: Bool {
        switch self {
        case .inbox, .completed: true
        case .queue, .app: false
        }
    }
}
