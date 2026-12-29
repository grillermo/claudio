import Foundation

/// Orders the Apps list (Apps tab on iOS, Apps section in the Mac sidebar): apps that have
/// anything shown in the Inbox or Queued lists come first, and each group stays in
/// case-insensitive alphabetical order so rows do not jump around as counts change.
public enum AppOrdering {
    /// Whether `summary` has pending work shown in the Inbox or Queued lists: a draft, queued,
    /// running (including waiting for an answer) or needs-review task, an open question, a
    /// completing task in `tasks`, or an open or revising document review in `reviews`.
    public static func isPinned(
        _ summary: AppSummary,
        reviews: [Review] = [],
        tasks: [ClaudioTask] = []
    ) -> Bool {
        if hasSummaryWork(summary) { return true }
        let key = normalizeApp(summary.app)
        guard !key.isEmpty else { return false }
        if ReviewGrouping.pending(reviews).contains(where: { normalizeApp($0.app) == key }) {
            return true
        }
        if NextCompletingTasks.select(from: tasks).contains(where: { normalizeApp($0.app) == key }) {
            return true
        }
        return false
    }

    /// Sorts `apps` with pinned apps first and the rest after, each group in case-insensitive
    /// alphabetical order.
    public static func sort(
        _ apps: [AppSummary],
        reviews: [Review] = [],
        tasks: [ClaudioTask] = []
    ) -> [AppSummary] {
        let extraPinnedApps = pinnedAppNames(reviews: reviews, tasks: tasks)
        return apps.sorted { lhs, rhs in
            let lPinned = hasSummaryWork(lhs) || extraPinnedApps.contains(normalizeApp(lhs.app))
            let rPinned = hasSummaryWork(rhs) || extraPinnedApps.contains(normalizeApp(rhs.app))
            if lPinned != rPinned { return lPinned }
            return lhs.app.localizedCaseInsensitiveCompare(rhs.app) == .orderedAscending
        }
    }

    private static func hasSummaryWork(_ summary: AppSummary) -> Bool {
        summary.draft > 0
            || summary.queued > 0
            || summary.running > 0
            || summary.waitingForAnswer > 0
            || summary.needsReview > 0
            || summary.openQuestions > 0
    }

    private static func pinnedAppNames(reviews: [Review], tasks: [ClaudioTask]) -> Set<String> {
        var names = Set<String>()
        for review in ReviewGrouping.pending(reviews) {
            let name = normalizeApp(review.app)
            if !name.isEmpty { names.insert(name) }
        }
        for task in NextCompletingTasks.select(from: tasks) {
            let name = normalizeApp(task.app)
            if !name.isEmpty { names.insert(name) }
        }
        return names
    }

    private static func normalizeApp(_ raw: String) -> String {
        raw.trimmingCharacters(in: .whitespacesAndNewlines)
    }
}
