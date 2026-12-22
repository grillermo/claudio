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

@Test func offersFollowUpOnlyForDoneTasks() {
    for status in ["draft", "queued", "running", "waiting", "needs_review", "cancelled", "failed"] {
        let task = ClaudioTask(id: 1, app: "claudio", title: "", prompt: "p", status: status)
        #expect(!FollowUpContext.offersFollowUp(for: task), "status \(status)")
    }
    let done = ClaudioTask(id: 2, app: "claudio", title: "", prompt: "p", status: "done")
    #expect(FollowUpContext.offersFollowUp(for: done))
}
