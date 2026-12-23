import Testing
import ClaudioCore

@Test func composeIncludesUserTextFirstThenHeaderSummaryAndPrompt() {
    let task = ClaudioTask(
        id: 113,
        app: "claudio",
        title: "Recently completed tab",
        prompt: "Move recently completed tasks to their own bottom tab.",
        status: "done",
        branch: "claudio/task-113",
        summary: "Added Completed tab with TaskDetailView."
    )

    let result = FollowUpContext.compose(userText: "Add a follow-up button at the bottom.", from: task)

    #expect(result.hasPrefix("Add a follow-up button at the bottom.\n\n"))
    #expect(result.contains("Follow-up to task #113 \"Recently completed tab\" (app claudio, branch claudio/task-113)"))
    #expect(result.contains("Previous task summary:\nAdded Completed tab with TaskDetailView."))
    #expect(result.contains("Original task prompt:\nMove recently completed tasks to their own bottom tab."))
}

@Test func composeOmitsSummaryAndBranchWhenMissing() {
    let task = ClaudioTask(
        id: 42,
        app: "yosubee",
        title: "",
        prompt: "Fix video thumbnails.",
        status: "done",
        branch: nil,
        summary: "   \n  "
    )

    let result = FollowUpContext.compose(userText: "Also cache them locally.", from: task)

    #expect(result.hasPrefix("Also cache them locally.\n\n"))
    #expect(result.contains("Follow-up to task #42 \"Task #42\" (app yosubee)"))
    #expect(!result.contains("branch"))
    #expect(!result.contains("Previous task summary:"))
    #expect(result.contains("Original task prompt:\nFix video thumbnails."))
}

@Test func composeTruncatesLongSummaryAndPromptWithMarker() {
    let longSummary = String(repeating: "s", count: FollowUpContext.maxSummaryCharacters + 500)
    let longPrompt = String(repeating: "p", count: FollowUpContext.maxPromptCharacters + 300)
    let task = ClaudioTask(
        id: 7,
        app: "claudio",
        title: "Big task",
        prompt: longPrompt,
        status: "done",
        branch: "claudio/task-7",
        summary: longSummary
    )

    let result = FollowUpContext.compose(userText: "Clean up the logs.", from: task)

    let expectedSummary = String(repeating: "s", count: FollowUpContext.maxSummaryCharacters) + FollowUpContext.truncationMarker
    let expectedPrompt = String(repeating: "p", count: FollowUpContext.maxPromptCharacters) + FollowUpContext.truncationMarker
    #expect(result.contains("Previous task summary:\n\(expectedSummary)"))
    #expect(result.contains("Original task prompt:\n\(expectedPrompt)"))
}

@Test func composeHandlesEmptyUserTextWithoutLeadingBlankLines() {
    let task = ClaudioTask(
        id: 9,
        app: "claudio",
        title: "Polish UI",
        prompt: "Polish the settings screen.",
        status: "done",
        summary: "Updated spacing."
    )

    let result = FollowUpContext.compose(userText: "   \n ", from: task)

    #expect(result.hasPrefix("Follow-up to task #9 \"Polish UI\" (app claudio)"))
    #expect(result.contains("Previous task summary:\nUpdated spacing."))
    #expect(result.contains("Original task prompt:\nPolish the settings screen."))
}

@Test func preselectedAppStartsInManualModeSoAutoPickDoesNotOverride() {
    var state = VoiceAppAutoPick.State(preselectedApp: "claudio")
    #expect(state.manual)
    #expect(!state.shouldAsk("fix the bug in the yosubee app"))

    // Choosing Automatic later re-enables auto-pick.
    state.choose(nil)
    #expect(!state.manual)
    #expect(state.shouldAsk("fix the bug in the yosubee app"))

    // Empty or nil preselection leaves auto-pick enabled.
    #expect(!VoiceAppAutoPick.State(preselectedApp: nil).manual)
    #expect(!VoiceAppAutoPick.State(preselectedApp: "  ").manual)
}

@Test func offersFollowUpForEveryStatusButCancelled() {
    for status in ["draft", "queued", "on_hold", "running", "completing", "needs_review", "done"] {
        let task = ClaudioTask(id: 1, app: "claudio", title: "", prompt: "p", status: status)
        #expect(FollowUpContext.offersFollowUp(status: status), "status \(status)")
        #expect(FollowUpContext.offersFollowUp(for: task), "status \(status)")
    }
    #expect(!FollowUpContext.offersFollowUp(status: "cancelled"))
    let cancelled = ClaudioTask(id: 2, app: "claudio", title: "", prompt: "p", status: "cancelled")
    #expect(!FollowUpContext.offersFollowUp(for: cancelled))
}

@Test func dependencyEdgeIsNeededForEveryStatusOfferingAFollowUp() {
    for status in ["draft", "queued", "on_hold", "running", "completing", "needs_review", "done"] {
        #expect(FollowUpContext.needsDependencyEdge(originalStatus: status), "status \(status)")
    }
    #expect(!FollowUpContext.needsDependencyEdge(originalStatus: "cancelled"))
}

@Test func dependencyEdgeWaitsOnTheOriginalWithAReason() {
    #expect(FollowUpContext.dependencyReason(originalID: 57) == "Follow-up to task #57")
    let running = ClaudioTask(id: 57, app: "claudio", title: "t", prompt: "p", status: "running")
    #expect(FollowUpContext.dependencyEdge(for: running)
        == FollowUpEdge(depKind: "task", depId: 57, reason: "Follow-up to task #57"))
    let done = ClaudioTask(id: 58, app: "claudio", title: "t", prompt: "p", status: "done")
    #expect(FollowUpContext.dependencyEdge(for: done)
        == FollowUpEdge(depKind: "task", depId: 58, reason: "Follow-up to task #58"))
    let cancelled = ClaudioTask(id: 59, app: "claudio", title: "t", prompt: "p", status: "cancelled")
    #expect(FollowUpContext.dependencyEdge(for: cancelled) == nil)
    #expect(FollowUpContext.edgeFailedNotice(originalID: 57)
        == "Follow-up created, but it could not be linked to task #57.")
}

@Test func followUpEdgeIsRecognisedByItsReason() {
    let mine = GraphEdge(fromKind: "task", fromId: 7, toKind: "task", toId: 9, source: "user",
                         reason: "Follow-up to task #7")
    #expect(FollowUpContext.isFollowUpEdge(mine))
    var other = mine
    other.reason = "Follow-up to task #8"
    #expect(!FollowUpContext.isFollowUpEdge(other))
    other.reason = nil
    #expect(!FollowUpContext.isFollowUpEdge(other))
}

@Test func composeForANotDoneTaskShowsStatusAndSummaryNotAvailable() {
    let task = ClaudioTask(
        id: 120,
        app: "claudio",
        title: "Graph zoom",
        prompt: "Add pinch zoom to the graph.",
        status: "running",
        branch: "claudio/task-120",
        summary: nil
    )

    let result = FollowUpContext.compose(userText: "Then add a reset button.", from: task)

    #expect(result == """
    Then add a reset button.

    Follow-up to task #120 "Graph zoom" (app claudio, branch claudio/task-120, status running)

    Previous task summary:
    summary not available yet

    Original task prompt:
    Add pinch zoom to the graph.
    """)
}

@Test func composeForANotDoneTaskKeepsAnExistingSummary() {
    let task = ClaudioTask(id: 5, app: "yosubee", title: "Review", prompt: "p", status: "needs_review", summary: "Merge conflict.")
    let result = FollowUpContext.compose(userText: "", from: task)
    #expect(result.hasPrefix("Follow-up to task #5 \"Review\" (app yosubee, status needs_review)"))
    #expect(result.contains("Previous task summary:\nMerge conflict."))
    #expect(!result.contains(FollowUpContext.summaryNotAvailable))
}

@Test func composeForADoneTaskHasNoStatus() {
    let task = ClaudioTask(id: 6, app: "claudio", title: "Done one", prompt: "p", status: "done", branch: "b")
    let result = FollowUpContext.compose(userText: "x", from: task)
    #expect(result.contains("Follow-up to task #6 \"Done one\" (app claudio, branch b)\n"))
    #expect(!result.contains("status"))
    #expect(!result.contains(FollowUpContext.summaryNotAvailable))
}
