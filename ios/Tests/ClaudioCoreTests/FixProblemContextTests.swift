import Testing
import ClaudioCore

private func task(
    status: String = "needs_review",
    title: String = "Execute plan 6",
    branch: String? = "claudio/task-153",
    worktree: String? = "/repo/.worktrees/task-153",
    summary: String? = nil,
    error: String? = nil
) -> ClaudioTask {
    ClaudioTask(
        id: 153, app: "claudio", title: title, prompt: "Do the plan.", status: status,
        worktreePath: worktree, branch: branch, summary: summary, error: error
    )
}

@Test func offersFixForNeedsReviewOrAnyError() {
    #expect(FixProblemContext.offersFix(for: task(status: "needs_review")))
    #expect(FixProblemContext.offersFix(for: task(status: "failed", error: "boom")))
    #expect(FixProblemContext.offersFix(for: task(status: "done", error: "merge conflict")))
    #expect(FixProblemContext.offersFix(for: task(status: "cancelled", error: "stuck")))
}

@Test func doesNotOfferFixWithoutAProblem() {
    #expect(!FixProblemContext.offersFix(for: task(status: "done")))
    #expect(!FixProblemContext.offersFix(for: task(status: "cancelled", error: "  \n")))
    #expect(!FixProblemContext.offersFix(for: task(status: "running")))
    #expect(!FixProblemContext.offersFix(for: task(status: "queued", error: "")))
}

@Test func composePutsUserTextFirstThenFullContext() {
    let t = task(summary: "Built the push.", error: "CONFLICT (submodule): Merge conflict in bot")
    let result = FixProblemContext.compose(userText: "  Solve the merge conflict. ", from: t)

    #expect(result.hasPrefix("Solve the merge conflict.\n\n"))
    #expect(result.contains("Fix a problem in task #153 \"Execute plan 6\" (app claudio, branch claudio/task-153, worktree /repo/.worktrees/task-153)"))
    #expect(result.contains("Status: needs_review"))
    #expect(result.contains("Error:\nCONFLICT (submodule): Merge conflict in bot"))
    #expect(result.contains("Task summary:\nBuilt the push."))
    #expect(result.contains("Inspect the branch claudio/task-153 and its worktree /repo/.worktrees/task-153"))
    #expect(result.contains("merge conflicts"))
    #expect(result.contains("Run the app's checks"))
    #expect(result.contains("commit"))
    #expect(result.contains("complete_task for task #153"))
}

@Test func composeOmitsMissingErrorSummaryBranchAndWorktree() {
    let t = task(title: " ", branch: nil, worktree: "  ", summary: "\n")
    let result = FixProblemContext.compose(userText: "Fix it", from: t)

    #expect(result.contains("Fix a problem in task #153 \"Task #153\" (app claudio)"))
    #expect(!result.contains("branch claudio"))
    #expect(!result.contains("worktree /"))
    #expect(!result.contains("Error:"))
    #expect(!result.contains("Task summary:"))
    #expect(result.contains("Inspect the task's work in the claudio app"))
}

@Test func composeWithEmptyUserTextStartsWithDefaultLine() {
    let result = FixProblemContext.compose(userText: " \n ", from: task(error: "boom"))
    #expect(result.hasPrefix("Fix the problem in task #153.\n\nFix a problem in task #153"))
}

@Test func composeTruncatesLongErrorAndSummary() {
    let error = String(repeating: "e", count: FixProblemContext.maxErrorCharacters + 50)
    let summary = String(repeating: "s", count: FixProblemContext.maxSummaryCharacters + 50)
    let result = FixProblemContext.compose(userText: "x", from: task(summary: summary, error: error))

    let cutError = String(repeating: "e", count: FixProblemContext.maxErrorCharacters) + FollowUpContext.truncationMarker
    let cutSummary = String(repeating: "s", count: FixProblemContext.maxSummaryCharacters) + FollowUpContext.truncationMarker
    #expect(result.contains("Error:\n\(cutError)\n\n"))
    #expect(result.contains("Task summary:\n\(cutSummary)\n\n"))
    #expect(!result.contains(String(repeating: "e", count: FixProblemContext.maxErrorCharacters + 1)))
}

@Test func followUpOriginPreselectsTheTaskAppAndComposes() {
    let t = task(status: "done", summary: "Done.")
    let followUp = NewTaskOrigin.followUp(t)

    #expect(followUp.preselectedApp == "claudio")
    #expect(followUp.sheetTitle == "Follow-up Task")
    #expect(followUp.compose(userText: "Go") == FollowUpContext.compose(userText: "Go", from: t))
}

@Test func fixSheetRequestWithEmptyInstructionsUsesDefaultLineAndTaskApp() {
    let t = task(error: "boom")
    let request = FixProblemSheetModel.request(instructions: "  \n ", for: t)

    #expect(request?.app == "claudio")
    #expect(request?.title == nil)
    #expect(request?.prompt == FixProblemContext.compose(userText: "", from: t))
    #expect(request?.prompt.hasPrefix("Fix the problem in task #153.\n\nFix a problem in task #153") == true)
}

@Test func fixSheetRequestPutsTrimmedInstructionsFirst() {
    let t = task(error: "boom")
    let request = FixProblemSheetModel.request(instructions: "\n Merge main first. \n", for: t)

    #expect(request?.prompt.hasPrefix("Merge main first.\n\nFix a problem in task #153") == true)
    #expect(request?.prompt.contains("Error:\nboom") == true)
}

@Test func fixSheetRequestNeedsAnApp() {
    let t = ClaudioTask(id: 9, app: "  ", title: "x", prompt: "p", status: "needs_review")
    #expect(FixProblemSheetModel.request(instructions: "", for: t) == nil)
}

@Test func fixSheetTrimsInstructions() {
    #expect(FixProblemSheetModel.trimmedInstructions("  \n ") == "")
    #expect(FixProblemSheetModel.trimmedInstructions(" Do it.\n") == "Do it.")
}

@Test func fixSheetShowsTitleAndShortErrorPreview() {
    #expect(FixProblemSheetModel.displayTitle(for: task(title: " ")) == "Task #153")
    #expect(FixProblemSheetModel.displayTitle(for: task()) == "Execute plan 6")
    #expect(FixProblemSheetModel.errorPreview(for: task(error: " \n")) == nil)
    #expect(FixProblemSheetModel.errorPreview(for: task(error: " boom \n")) == "boom")

    let long = String(repeating: "e", count: FixProblemSheetModel.maxErrorPreviewCharacters + 10)
    let preview = FixProblemSheetModel.errorPreview(for: task(error: long))
    #expect(preview == String(repeating: "e", count: FixProblemSheetModel.maxErrorPreviewCharacters) + FollowUpContext.truncationMarker)
}
