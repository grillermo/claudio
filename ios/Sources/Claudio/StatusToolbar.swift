import SwiftUI
import ClaudioCore

// The navigation bar's status items: the connection plug and, rightmost, the three-dot menu.
// InboxView marks its tab stacks with `tabStackScreens(...)`, every screen in them applies
// `statusToolbar()`, and a sheet that reuses such a screen applies `sheetScreens()`.

private struct ScreenPresentationKey: EnvironmentKey {
    static let defaultValue = ScreenPresentation.sheet
}

private struct ShowSettingsKey: EnvironmentKey {
    static let defaultValue: @MainActor @Sendable () -> Void = {}
}

private struct ShowStatisticsKey: EnvironmentKey {
    static let defaultValue: @MainActor @Sendable () -> Void = {}
}

private struct ShowChangeLogKey: EnvironmentKey {
    static let defaultValue: @MainActor @Sendable () -> Void = {}
}

private struct ShowNotificationsKey: EnvironmentKey {
    static let defaultValue: @MainActor @Sendable () -> Void = {}
}

private struct ShowQueueKey: EnvironmentKey {
    static let defaultValue: @MainActor @Sendable () -> Void = {}
}

extension EnvironmentValues {
    /// Also read by task details, whose install hint only makes sense in a sheet.
    var screenPresentation: ScreenPresentation {
        get { self[ScreenPresentationKey.self] }
        set { self[ScreenPresentationKey.self] = newValue }
    }
}

private extension EnvironmentValues {
    var showSettings: @MainActor @Sendable () -> Void {
        get { self[ShowSettingsKey.self] }
        set { self[ShowSettingsKey.self] = newValue }
    }

    var showStatistics: @MainActor @Sendable () -> Void {
        get { self[ShowStatisticsKey.self] }
        set { self[ShowStatisticsKey.self] = newValue }
    }

    var showChangeLog: @MainActor @Sendable () -> Void {
        get { self[ShowChangeLogKey.self] }
        set { self[ShowChangeLogKey.self] = newValue }
    }

    var showNotifications: @MainActor @Sendable () -> Void {
        get { self[ShowNotificationsKey.self] }
        set { self[ShowNotificationsKey.self] = newValue }
    }

    var showQueue: @MainActor @Sendable () -> Void {
        get { self[ShowQueueKey.self] }
        set { self[ShowQueueKey.self] = newValue }
    }
}

extension View {
    /// Marks every screen inside, pushed ones included, as part of a tab's stack, and gives
    /// their toolbar its Notifications, Settings, Change Log, Statistics and Orchestrator Queue actions.
    func tabStackScreens(
        showSettings: @escaping @MainActor @Sendable () -> Void,
        showStatistics: @escaping @MainActor @Sendable () -> Void,
        showChangeLog: @escaping @MainActor @Sendable () -> Void,
        showNotifications: @escaping @MainActor @Sendable () -> Void,
        showQueue: @escaping @MainActor @Sendable () -> Void
    ) -> some View {
        environment(\.screenPresentation, .tabStack)
            .environment(\.showSettings, showSettings)
            .environment(\.showStatistics, showStatistics)
            .environment(\.showChangeLog, showChangeLog)
            .environment(\.showNotifications, showNotifications)
            .environment(\.showQueue, showQueue)
    }

    /// Keeps the status items out of a sheet's screens. A sheet inherits the environment of
    /// the screen that presents it, so one that reuses a tab screen has to say this.
    func sheetScreens() -> some View {
        environment(\.screenPresentation, .sheet)
    }

    /// Adds the plug and the three-dot menu to this screen's navigation bar. Does nothing in a
    /// sheet, nor on the Mac, whose window has its own (MacSidebar, MacRootView).
    func statusToolbar() -> some View {
        statusToolbar { EmptyView() }
    }

    /// The same, with the screen's own trailing buttons, which go to the left of the plug. They
    /// are passed in rather than set with a second `.toolbar` so the order is always the same.
    func statusToolbar<Own: View>(@ViewBuilder own: () -> Own) -> some View {
        modifier(StatusToolbarModifier(own: own()))
    }
}

private struct StatusToolbarModifier<Own: View>: ViewModifier {
    var own: Own
    #if os(iOS)
    @Environment(InboxStore.self) private var store
    @Environment(\.screenPresentation) private var presentation
    @Environment(\.showSettings) private var showSettings
    @Environment(\.showStatistics) private var showStatistics
    @Environment(\.showChangeLog) private var showChangeLog
    @Environment(\.showNotifications) private var showNotifications
    @Environment(\.showQueue) private var showQueue
    #endif

    func body(content: Content) -> some View {
        #if os(iOS)
        content.toolbar {
            if presentation.showsStatusItems {
                ToolbarItemGroup(placement: .topBarTrailing) {
                    own
                    ConnectionBadge(connected: store.connected)
                    if store.bell.isVisible {
                        NotificationBellButton(unreadCount: store.bell.unreadCount, action: showNotifications)
                    }
                    MoreMenu(
                        onSettings: showSettings,
                        onChangeLog: showChangeLog,
                        onStatistics: showStatistics,
                        onQueue: showQueue
                    )
                }
            } else if Own.self != EmptyView.self {
                ToolbarItemGroup(placement: .topBarTrailing) { own }
            }
        }
        #else
        content
        #endif
    }
}
