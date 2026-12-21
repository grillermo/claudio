import Foundation

/// claudio-server routes that name an app (internal/api/api.go). They live here, not in
/// APIClient, so the Linux test run (CLAUDIO_CORE_ONLY=1) checks them.
public enum APIRoutes {
    /// GET: one AppSummary per app.
    public static func apps(_ base: URL) -> URL {
        base.appending(path: "api/apps")
    }

    /// GET: the app's AppGraph.
    public static func appGraph(_ base: URL, app: String) -> URL {
        apps(base).appending(component: app).appending(path: "graph")
    }

    /// POST: queue an orchestrator run for the app.
    public static func orchestrate(_ base: URL, app: String) -> URL {
        apps(base).appending(component: app).appending(path: "orchestrate")
    }
}
