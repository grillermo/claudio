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

    /// GET: every task that is not cancelled.
    public static func tasks(_ base: URL) -> URL {
        base.appending(path: "api/tasks")
    }

    /// POST: approve every draft task of a project (draft -> queued).
    public static func approveProject(_ base: URL, id: Int64) -> URL {
        base.appending(path: "api/projects").appending(component: String(id)).appending(path: "approve")
    }

    /// GET: the orchestrator queue across every app, with the agent load (OrchestrateQueue).
    public static func orchestrateJobs(_ base: URL) -> URL {
        base.appending(path: "api/orchestrate/jobs")
    }

    /// POST: put a failed job back in the queue.
    public static func retryOrchestrateJob(_ base: URL, id: Int64) -> URL {
        orchestrateJobs(base).appending(component: String(id)).appending(path: "retry")
    }
}
