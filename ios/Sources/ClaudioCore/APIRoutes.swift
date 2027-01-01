import Foundation

/// claudio-server routes that name an app (internal/api/api.go). They live here, not in
/// APIClient, so the Linux test run (CLAUDIO_CORE_ONLY=1) checks them.
public enum APIRoutes {
    /// GET: [Review] newest first, without content or blocks. `status` is open, revising or
    /// decided; nil lists every status.
    public static func reviews(_ base: URL, status: String? = nil, limit: Int? = nil) -> URL {
        let url = base.appending(path: "api/reviews")
        var items: [URLQueryItem] = []
        if let status { items.append(URLQueryItem(name: "status", value: status)) }
        if let limit { items.append(URLQueryItem(name: "limit", value: String(limit))) }
        guard !items.isEmpty, var components = URLComponents(url: url, resolvingAgainstBaseURL: false) else { return url }
        components.queryItems = items
        return components.url ?? url
    }

    /// GET: one Review with content, blocks and annotations. DELETE: remove a decided or
    /// superseded review (409 while open or revising).
    public static func review(_ base: URL, id: Int64) -> URL {
        base.appending(path: "api/reviews").appending(component: String(id))
    }

    /// The embedded review page the app's web view loads; ?client=ios hides the page's own
    /// back/index chrome and makes it send "decided" to the app.
    public static func reviewPage(_ base: URL, id: Int64) -> URL {
        let url = base.appending(path: "r").appending(component: String(id))
        var components = URLComponents(url: url, resolvingAgainstBaseURL: false)!
        components.queryItems = [URLQueryItem(name: "client", value: "ios")]
        return components.url!
    }

    /// PUT: stores a task's image, the file as the body. The same store as document reviews use.
    public static func taskImage(_ base: URL, sha256: String) -> URL {
        base.appending(path: "api/review-images/\(sha256)")
    }

    /// GET: one AppSummary per app.
    public static func apps(_ base: URL) -> URL {
        base.appending(path: "api/apps")
    }

    /// GET: every app folder on the server's machine (AppFolders), for voice vocabulary and
    /// for choosing an app when none was picked.
    public static func appFolders(_ base: URL) -> URL {
        base.appending(path: "api/app-folders")
    }

    /// GET: the user's skills (SkillList), for `/skill` autocomplete in New Task. With `app`,
    /// also that app's local skills and commands; an older server ignores it.
    public static func skills(_ base: URL, app: String? = nil) -> URL {
        let url = base.appending(path: "api/skills")
        guard let app, var components = URLComponents(url: url, resolvingAgainstBaseURL: false) else { return url }
        components.queryItems = [URLQueryItem(name: "app", value: app)]
        // URLComponents leaves "+" alone, which a Go server reads as a space.
        components.percentEncodedQuery = components.percentEncodedQuery?.replacingOccurrences(of: "+", with: "%2B")
        return components.url ?? url
    }

    /// POST {"text"}: the app a spoken request is about (PickAppResult).
    public static func pickApp(_ base: URL) -> URL {
        base.appending(path: "api/pick-app")
    }

    /// GET: the app's AppGraph.
    public static func appGraph(_ base: URL, app: String) -> URL {
        apps(base).appending(component: app).appending(path: "graph")
    }

    /// GET: the app's projects ([Project]), for naming a project's deploy task in task rows.
    public static func projects(_ base: URL, app: String) -> URL {
        apps(base).appending(component: app).appending(path: "projects")
    }

    /// GET: every project across all apps ([Project]), newest first, for the Cards view.
    public static func allProjects(_ base: URL) -> URL {
        base.appending(path: "api/projects")
    }

    /// GET: every task that is not cancelled.
    public static func tasks(_ base: URL) -> URL {
        base.appending(path: "api/tasks")
    }

    /// PUT a TaskOrderRequest: the queued tasks run in that order. Answers the ones still queued.
    public static func taskOrder(_ base: URL) -> URL {
        tasks(base).appending(path: "order")
    }

    /// PUT a TaskOrderRequest: the orchestrator places the drafts in that order. Answers the ones
    /// that still wait.
    public static func placementOrder(_ base: URL) -> URL {
        tasks(base).appending(path: "placement-order")
    }

    /// GET: [TaskNotification] of one task, oldest first.
    public static func taskNotifications(_ base: URL, id: Int64) -> URL {
        tasks(base).appending(component: String(id)).appending(path: "notifications")
    }

    /// GET: [TaskCheck] of one task, by kind and command; empty until it merges.
    public static func taskChecks(_ base: URL, id: Int64) -> URL {
        tasks(base).appending(component: String(id)).appending(path: "checks")
    }

    /// POST {"actor":"user"}: fires a trigger on a task (the server's state machine decides).
    /// 200 answers the task; 409 answers a TransitionRefusal.
    public static func transition(_ base: URL, id: Int64, trigger: String) -> URL {
        tasks(base).appending(component: String(id)).appending(path: "transitions").appending(component: trigger)
    }

    /// GET: one TaskPage of done tasks, newest first, older than `before` (a TaskPage's
    /// next_cursor) when given. A server from before paging ignores limit and before and
    /// answers the plain list of done tasks.
    ///
    /// A non-blank `query` (trimmed) makes it a fuzzy search, best match first, whose
    /// next_cursor is a search cursor; a blank or nil one is the plain newest-first page.
    public static func doneTasksPage(_ base: URL, limit: Int, before: String?, query: String? = nil) -> URL {
        var items = [URLQueryItem(name: "status", value: "done"), URLQueryItem(name: "limit", value: String(limit))]
        if let q = query.flatMap(CompletedSearch.normalizedQuery) {
            items.append(URLQueryItem(name: "q", value: q))
        }
        if let before {
            items.append(URLQueryItem(name: "before", value: before))
        }
        var components = URLComponents(url: tasks(base), resolvingAgainstBaseURL: false)!
        components.queryItems = items
        // URLComponents leaves "+" alone, which a Go server reads as a space.
        components.percentEncodedQuery = components.percentEncodedQuery?.replacingOccurrences(of: "+", with: "%2B")
        return components.url!
    }

    /// DELETE: remove an answered question (409 while it is still open).
    public static func question(_ base: URL, id: Int64) -> URL {
        base.appending(path: "api/questions").appending(component: String(id))
    }

    /// DELETE: the task, refused with 409 when it is no longer at `expectedRevision`.
    public static func deleteTask(_ base: URL, id: Int64, expectedRevision: Int64?) -> URL {
        let url = base.appending(path: "api/tasks").appending(component: String(id))
        guard let expectedRevision else { return url }
        return url.appending(queryItems: [URLQueryItem(name: "expected_revision", value: String(expectedRevision))])
    }

    /// POST: approve every draft task of a project (draft -> queued).
    public static func approveProject(_ base: URL, id: Int64) -> URL {
        base.appending(path: "api/projects").appending(component: String(id)).appending(path: "approve")
    }

    /// POST: queue an orchestrator pass with the user's feedback on the whole project.
    public static func projectFeedback(_ base: URL, id: Int64) -> URL {
        base.appending(path: "api/projects").appending(component: String(id)).appending(path: "feedback")
    }

    /// GET: the orchestrator queue across every app, with the agent load (OrchestrateQueue).
    public static func orchestrateJobs(_ base: URL) -> URL {
        base.appending(path: "api/orchestrate/jobs")
    }

    /// POST: put a failed job back in the queue.
    public static func retryOrchestrateJob(_ base: URL, id: Int64) -> URL {
        orchestrateJobs(base).appending(component: String(id)).appending(path: "retry")
    }

    /// GET: the ModelSettings tasks launch with. PUT a ModelSettingsUpdate: saves the keys
    /// it sets and answers the full ModelSettings.
    public static func modelSettings(_ base: URL) -> URL {
        base.appending(path: "api/settings/models")
    }

    /// GET: the AvailableModels the runner discovered from the agent CLIs, plus any
    /// discontinued-model warning.
    public static func availableModels(_ base: URL) -> URL {
        modelSettings(base).appending(path: "available")
    }

    /// GET: the AgentSettings (saved max_agents, effective cap and its source). PUT an
    /// AgentSettingsUpdate (0 clears it) and the server answers the new AgentSettings.
    public static func agentSettings(_ base: URL) -> URL {
        base.appending(path: "api/settings/agents")
    }

    /// GET: the ExplainerSettings (the user's profile for explainer tasks). PUT the same shape
    /// to replace it; the server answers what it saved.
    public static func explainerSettings(_ base: URL) -> URL {
        base.appending(path: "api/settings/explainer")
    }

    /// GET: one BellNotificationPage, newest first, older than `before` when given.
    public static func bellNotifications(_ base: URL, limit: Int, before: String? = nil) -> URL {
        var items = [URLQueryItem(name: "limit", value: String(limit))]
        if let before, !before.isEmpty {
            items.append(URLQueryItem(name: "before", value: before))
        }
        var components = URLComponents(url: base.appending(path: "api/notifications"), resolvingAgainstBaseURL: false)!
        components.queryItems = items
        components.percentEncodedQuery = components.percentEncodedQuery?.replacingOccurrences(of: "+", with: "%2B")
        return components.url!
    }

    /// POST: mark one bell notification read (idempotent); answers BellNotificationReadResponse.
    public static func readBellNotification(_ base: URL, id: Int64) -> URL {
        base.appending(path: "api/notifications").appending(component: String(id)).appending(path: "read")
    }

    /// POST: mark every unread bell notification read; answers BellNotificationsReadAllResponse.
    public static func readAllBellNotifications(_ base: URL) -> URL {
        base.appending(path: "api/notifications/read-all")
    }

    /// GET: active loops ([ClaudioLoop]), oldest first. POST: create a loop.
    public static func loops(_ base: URL) -> URL {
        base.appending(path: "api/loops")
    }

    /// GET: LoopDetail (with recent runs). PATCH: update. DELETE: soft delete.
    public static func loop(_ base: URL, slug: String, limit: Int? = nil) -> URL {
        let url = loops(base).appending(component: slug)
        guard let limit, var components = URLComponents(url: url, resolvingAgainstBaseURL: false) else {
            return url
        }
        components.queryItems = [URLQueryItem(name: "limit", value: String(limit))]
        return components.url ?? url
    }

    /// POST: run a loop now (optional RunLoopRequest body); 409 LoopOpenConflict when open.
    public static func runLoop(_ base: URL, slug: String) -> URL {
        loops(base).appending(component: slug).appending(path: "run")
    }

    /// POST: force-create a previously skipped (`already_tried`) loop task by its `loop_tasks.id`.
    public static func createLoopTaskAnyway(_ base: URL, slug: String, id: Int64) -> URL {
        loops(base)
            .appending(component: slug)
            .appending(path: "tasks")
            .appending(component: String(id))
            .appending(path: "create-anyway")
    }
}
