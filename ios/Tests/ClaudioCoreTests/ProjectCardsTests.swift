import Foundation
import Testing
import ClaudioCore

@Suite struct ProjectCardsTests {
    // MARK: - Stage Metadata & Proposal C 5-Segment Track

    @Test func everyStageHasExpectedColorSymbolLabelPriorityAndProposalCTrack() {
        typealias Seg = ProjectTrackSegment.State
        let expected: [(
            stage: ProjectCardStage,
            label: String,
            color: ProjectCardColor,
            symbol: String,
            priority: Int,
            isActive: Bool,
            trackStep: ProjectTrackStep,
            segments: [Seg]
        )] = [
            (
                .needsReview, "Needs review", .red, "exclamationmark.triangle.fill", 1, false, .run,
                [.completed, .completed, .active(.red), .pending, .pending]
            ),
            (
                .question, "Question", .orange, "questionmark.circle.fill", 2, false, .run,
                [.completed, .completed, .active(.orange), .pending, .pending]
            ),
            (
                .review, "Review", .purple, "doc.text.fill", 3, false, .plan,
                [.completed, .active(.purple), .pending, .pending, .pending]
            ),
            (
                .draft, "Draft", .gray, "pencil", 4, false, .draft,
                [.active(.gray), .pending, .pending, .pending, .pending]
            ),
            (
                .placing, "Placing…", .gray, "sparkles", 5, true, .draft,
                [.active(.gray), .pending, .pending, .pending, .pending]
            ),
            (
                .deploying, "Deploying", .teal, "shippingbox.fill", 6, true, .deploy,
                [.completed, .completed, .completed, .active(.teal), .pending]
            ),
            (
                .planning, "Planning", .indigo, "doc.text", 7, true, .plan,
                [.completed, .active(.indigo), .pending, .pending, .pending]
            ),
            (
                .running, "Running", .indigo, "play.circle.fill", 7, true, .run,
                [.completed, .completed, .active(.indigo), .pending, .pending]
            ),
            (
                .merging, "Merging…", .teal, "play.circle.fill", 8, true, .run,
                [.completed, .completed, .active(.teal), .pending, .pending]
            ),
            (
                .queued, "Queued", .blue, "clock.fill", 9, true, .plan,
                [.completed, .active(.blue), .pending, .pending, .pending]
            ),
            (
                .done, "Done", .green, "checkmark.circle.fill", 10, false, .done,
                [.completed, .completed, .completed, .completed, .active(.green)]
            ),
        ]

        #expect(expected.count == ProjectCardStage.allCases.count)
        #expect(ProjectTrackStep.allCases.map(\.title) == ["Draft", "Plan", "Run", "Deploy", "Done"])

        for row in expected {
            #expect(row.stage.label == row.label)
            #expect(row.stage.color == row.color)
            #expect(row.stage.symbol == row.symbol)
            #expect(row.stage.priority == row.priority)
            #expect(row.stage.isActive == row.isActive)
            #expect(row.stage.trackStep == row.trackStep)
            #expect(row.stage.trackSegments.map(\.step) == ProjectTrackStep.allCases)
            #expect(row.stage.trackSegments.map(\.state) == row.segments)
        }
    }

    @Test func ctaPropertiesMatchProposalCButtons() {
        let retry = ProjectCardCTA.transition(taskID: 1, trigger: "retry_merge", title: "Retry merge", emphasis: .prominent(.red))
        #expect(retry.title == "Retry merge")
        #expect(retry.emphasis == .prominent(.red))
        #expect(!retry.isApprove)
        #expect(retry.transitionTrigger == "retry_merge")

        let approveStandalone = ProjectCardCTA.transition(taskID: 2, trigger: "approve", title: "Approve", emphasis: .prominent(.blue))
        #expect(approveStandalone.isApprove)
        #expect(approveStandalone.transitionTrigger == "approve")

        let approveProject = ProjectCardCTA.approveProject(projectID: 3, app: "claudio", taskIDs: [10, 11])
        #expect(approveProject.title == "Approve project")
        #expect(approveProject.emphasis == .prominent(.blue))
        #expect(approveProject.isApprove)
        #expect(approveProject.transitionTrigger == nil)

        let answer = ProjectCardCTA.answerTask(taskID: 4, questionIDs: [9])
        #expect(answer.title == "Answer")
        #expect(answer.emphasis == .prominent(.orange))

        let openReview = ProjectCardCTA.openReview(reviewID: 5)
        #expect(openReview.title == "Open review")
        #expect(openReview.emphasis == .prominent(.purple))

        let openTask = ProjectCardCTA.openTask(taskID: 6)
        #expect(openTask.title == "Open task")
        #expect(openTask.emphasis == .secondary)

        let followUp = ProjectCardCTA.followUp(taskID: 7)
        #expect(followUp.title == "Follow up")
        #expect(followUp.emphasis == .secondary)
    }

    @Test func pageSelectionKeepsExistingPageAndFallsBackToFirstWhenRemoved() {
        let p1 = ProjectCardPage(
            id: "question-task:10", stage: .question, title: "Q",
            cta: .answerTask(taskID: 10, questionIDs: [1]), route: .task(10)
        )
        let p2 = ProjectCardPage(
            id: "task:11", stage: .running, title: "Run",
            cta: .openTask(taskID: 11), route: .taskDetail(11)
        )
        let cardBefore = ProjectCard(
            id: "project:1", appName: "claudio", app: "claudio",
            projectId: 1, projectTitle: "Alpha",
            pages: [p1, p2], lastActivityAt: Date(timeIntervalSince1970: 100), sortID: 1
        )

        #expect(cardBefore.resolvedPageID(selected: nil) == "question-task:10")
        #expect(cardBefore.resolvedPageID(selected: "task:11") == "task:11")
        #expect(cardBefore.resolvedPage(selected: "task:11")?.id == "task:11")
        #expect(cardBefore.resolvedPageIndex(selected: "task:11") == 1)

        // When page 1 (question) is answered and removed, page 2 stays pinned if selected;
        // if page 1 was selected and disappears, selection falls back to the new page 1.
        let cardAfter = ProjectCard(
            id: "project:1", appName: "claudio", app: "claudio",
            projectId: 1, projectTitle: "Alpha",
            pages: [p2], lastActivityAt: Date(timeIntervalSince1970: 200), sortID: 1
        )
        #expect(cardAfter.resolvedPageID(selected: "task:11") == "task:11")
        #expect(cardAfter.resolvedPageIndex(selected: "task:11") == 0)
        #expect(cardAfter.resolvedPageID(selected: "question-task:10") == "task:11")
        #expect(cardAfter.resolvedPageIndex(selected: "question-task:10") == 0)

        let reconciled = ProjectCard.reconcileSelections(
            ["project:1": "question-task:10", "project:999": "task:999"],
            for: [cardAfter]
        )
        #expect(reconciled == ["project:1": "task:11"])
    }

    @Test func filterPredicatesAndCountsFollowSpecRules() {
        func makeCard(_ id: String, pages: [ProjectCardPage]) -> ProjectCard {
            ProjectCard(
                id: id, appName: "claudio", app: "claudio",
                projectId: nil, projectTitle: nil,
                pages: pages, lastActivityAt: Date(timeIntervalSince1970: 10), sortID: 1
            )
        }

        // Needs me AND Active (Question page 1 + Running page 2).
        let multi = makeCard("project:1", pages: [
            ProjectCardPage(id: "question-task:1", stage: .question, title: "Q", cta: .answerTask(taskID: 1, questionIDs: [1]), route: .task(1)),
            ProjectCardPage(id: "task:2", stage: .running, title: "R", cta: .openTask(taskID: 2), route: .taskDetail(2)),
        ])
        // Needs me only (approvable Draft).
        let approvableDraft = makeCard("project:2", pages: [
            ProjectCardPage(id: "project-drafts:2", stage: .draft, title: "D", cta: .approveProject(projectID: 2, app: "claudio", taskIDs: [3]), route: .taskDetail(3)),
        ])
        // Draft WITHOUT Approve button (e.g. awaiting revision review): in All only, NOT Needs me.
        let unapprovableDraft = makeCard("project:3", pages: [
            ProjectCardPage(id: "project-drafts:3", stage: .draft, title: "D", cta: .openTask(taskID: 4), route: .taskDetail(4)),
        ])
        // Active only (Placing).
        let placing = makeCard("task:5", pages: [
            ProjectCardPage(id: "task:5", stage: .placing, title: "P", cta: .openTask(taskID: 5), route: .taskDetail(5)),
        ])
        // Done only.
        let done = makeCard("project:4", pages: [
            ProjectCardPage(id: "task:6", stage: .done, title: "Done", cta: .followUp(taskID: 6), route: .taskDetail(6)),
        ])

        let all = [multi, approvableDraft, unapprovableDraft, placing, done]
        #expect(ProjectCardFilter.all.filter(all).map(\.id) == ["project:1", "project:2", "project:3", "task:5", "project:4"])
        #expect(ProjectCardFilter.needsMe.filter(all).map(\.id) == ["project:1", "project:2"])
        #expect(ProjectCardFilter.active.filter(all).map(\.id) == ["project:1", "task:5"])
        #expect(ProjectCardFilter.done.filter(all).map(\.id) == ["project:4"])

        let counts = ProjectCardFilter.counts(for: all)
        #expect(counts == [.all: 5, .needsMe: 2, .active: 2, .done: 1])
    }

    // MARK: - Helpers

    private func makeTask(
        _ id: Int64,
        app: String = "claudio",
        projectId: Int64? = nil,
        projectTitle: String? = nil,
        kind: TaskKind = .task,
        title: String = "",
        prompt: String = "do work",
        status: String = "draft",
        displayStatus: String? = nil,
        waitingForAnswer: Bool = false,
        orchestratorNeeded: Bool = false,
        orchestratorError: String? = nil,
        tmuxSession: String? = nil,
        created: Double = 100,
        started: Double? = nil,
        completed: Double? = nil,
        needsApproval: Bool = false,
        actions: [TaskAction] = [],
        priority: Int = 0,
        forced: Bool = false,
        beingPlaced: Bool = false,
        revisionReviewId: Int64? = nil
    ) -> ClaudioTask {
        ClaudioTask(
            id: id,
            app: app,
            projectId: projectId,
            projectTitle: projectTitle,
            kind: kind.rawValue,
            title: title.isEmpty ? "Task \(id)" : title,
            prompt: prompt,
            status: status,
            waitingForAnswer: waitingForAnswer,
            orchestratorNeeded: orchestratorNeeded,
            orchestratorError: orchestratorError,
            tmuxSession: tmuxSession,
            createdAt: Date(timeIntervalSince1970: created),
            startedAt: started.map { Date(timeIntervalSince1970: $0) },
            completedAt: completed.map { Date(timeIntervalSince1970: $0) },
            needsApproval: needsApproval,
            displayStatus: displayStatus ?? status,
            actions: actions,
            priority: priority,
            forced: forced,
            beingPlaced: beingPlaced,
            revisionReviewId: revisionReviewId
        )
    }

    // MARK: - Stage Derivation, Server-Driven CTAs & 404 Fallback

    @Test func taskStageDerivationCoversEverySpecRow() {
        // Needs review
        #expect(ProjectCardBuilder.stage(for: makeTask(1, status: "needs_review")) == .needsReview)
        // Draft (placed or non-orchestrator)
        #expect(ProjectCardBuilder.stage(for: makeTask(2, status: "draft")) == .draft)
        // Held draft still displays as draft
        #expect(ProjectCardBuilder.stage(for: makeTask(3, status: "on_hold", displayStatus: "draft")) == .draft)
        // Placing (unplaced draft awaiting orchestrator)
        #expect(ProjectCardBuilder.stage(for: makeTask(4, status: "draft", orchestratorNeeded: true)) == .placing)
        // Queued (including held queued)
        #expect(ProjectCardBuilder.stage(for: makeTask(5, status: "queued")) == .queued)
        #expect(ProjectCardBuilder.stage(for: makeTask(6, status: "on_hold", displayStatus: "queued")) == .queued)
        // Planning (running & completing)
        #expect(ProjectCardBuilder.stage(for: makeTask(7, kind: .plan, status: "running")) == .planning)
        #expect(ProjectCardBuilder.stage(for: makeTask(8, kind: .plan, status: "completing")) == .planning)
        // Running (.task, .execute, .explainer)
        #expect(ProjectCardBuilder.stage(for: makeTask(9, kind: .task, status: "running")) == .running)
        #expect(ProjectCardBuilder.stage(for: makeTask(10, kind: .execute, status: "running")) == .running)
        #expect(ProjectCardBuilder.stage(for: makeTask(11, kind: .explainer, status: "running")) == .running)
        // Merging (.task, .execute, .explainer while completing)
        #expect(ProjectCardBuilder.stage(for: makeTask(12, kind: .task, status: "completing")) == .merging)
        #expect(ProjectCardBuilder.stage(for: makeTask(13, kind: .execute, status: "completing")) == .merging)
        #expect(ProjectCardBuilder.stage(for: makeTask(14, kind: .explainer, status: "completing")) == .merging)
        // Deploying (running & completing)
        #expect(ProjectCardBuilder.stage(for: makeTask(15, kind: .deploy, status: "running")) == .deploying)
        #expect(ProjectCardBuilder.stage(for: makeTask(16, kind: .deploy, status: "completing")) == .deploying)
        // Done
        #expect(ProjectCardBuilder.stage(for: makeTask(17, status: "done")) == .done)
    }

    @Test func ctasStrictlyFollowServerActionsAndGuardrails() {
        // Needs review: Retry merge only when server permits retry_merge; never Resolve/Cancel as primary.
        let mergeFailed = makeTask(1, status: "needs_review", actions: [
            TaskAction(trigger: "retry_merge"),
            TaskAction(trigger: "resolve"),
            TaskAction(trigger: "cancel", style: "destructive"),
        ])
        #expect(ProjectCardBuilder.cta(for: mergeFailed, stage: .needsReview)
            == .transition(taskID: 1, trigger: "retry_merge", title: "Retry merge", emphasis: .prominent(.red)))

        let sessionLost = makeTask(2, status: "needs_review", actions: [
            TaskAction(trigger: "resolve"),
            TaskAction(trigger: "cancel", style: "destructive"),
        ])
        #expect(ProjectCardBuilder.cta(for: sessionLost, stage: .needsReview) == .openTask(taskID: 2))

        // Draft standalone: Approve only when server includes approve AND revisionReviewId == nil.
        let draftOK = makeTask(3, status: "draft", actions: [TaskAction(trigger: "approve")])
        #expect(ProjectCardBuilder.cta(for: draftOK, stage: .draft)
            == .transition(taskID: 3, trigger: "approve", title: "Approve", emphasis: .prominent(.blue)))

        let draftNoAction = makeTask(4, status: "draft", actions: [])
        #expect(ProjectCardBuilder.cta(for: draftNoAction, stage: .draft) == .openTask(taskID: 4))

        let draftRevision = makeTask(5, status: "draft", actions: [TaskAction(trigger: "approve")], revisionReviewId: 99)
        #expect(ProjectCardBuilder.cta(for: draftRevision, stage: .draft) == .openTask(taskID: 5))

        // Placing: NEVER Approve, even if server actions include approve.
        let placing = makeTask(6, status: "draft", orchestratorNeeded: true, actions: [TaskAction(trigger: "approve")])
        #expect(ProjectCardBuilder.cta(for: placing, stage: .placing) == .openTask(taskID: 6))

        // Queued: Force run only when server includes force_run.
        let queuedForceable = makeTask(7, status: "queued", actions: [TaskAction(trigger: "force_run")])
        #expect(ProjectCardBuilder.cta(for: queuedForceable, stage: .queued)
            == .transition(taskID: 7, trigger: "force_run", title: "Force run", emphasis: .prominent(.blue)))

        let queuedAlreadyForced = makeTask(8, status: "queued", actions: [], forced: true)
        #expect(ProjectCardBuilder.cta(for: queuedAlreadyForced, stage: .queued) == .openTask(taskID: 8))

        // Planning / Running / Deploying: Complete only while displayStatus == "running" and server permits complete.
        let running = makeTask(9, status: "running", actions: [TaskAction(trigger: "complete")])
        #expect(ProjectCardBuilder.cta(for: running, stage: .running)
            == .transition(taskID: 9, trigger: "complete", title: "Complete", emphasis: .secondary))

        let runningNoAction = makeTask(10, status: "running", actions: [])
        #expect(ProjectCardBuilder.cta(for: runningNoAction, stage: .running) == .openTask(taskID: 10))

        let planCompleting = makeTask(11, kind: .plan, status: "completing", actions: [TaskAction(trigger: "complete")])
        #expect(ProjectCardBuilder.cta(for: planCompleting, stage: .planning) == .openTask(taskID: 11))

        let deployRunning = makeTask(12, kind: .deploy, status: "running", actions: [TaskAction(trigger: "complete")])
        #expect(ProjectCardBuilder.cta(for: deployRunning, stage: .deploying)
            == .transition(taskID: 12, trigger: "complete", title: "Complete", emphasis: .secondary))

        let deployCompleting = makeTask(13, kind: .deploy, status: "completing", actions: [TaskAction(trigger: "complete")])
        #expect(ProjectCardBuilder.cta(for: deployCompleting, stage: .deploying) == .openTask(taskID: 13))

        let merging = makeTask(14, status: "completing", actions: [TaskAction(trigger: "complete")])
        #expect(ProjectCardBuilder.cta(for: merging, stage: .merging) == .openTask(taskID: 14))

        // Done: Follow up.
        let done = makeTask(15, status: "done")
        #expect(ProjectCardBuilder.cta(for: done, stage: .done) == .followUp(taskID: 15))
    }

    @Test func secondaryActionsFilterToContextMenuTriggersAndKeepConfirmation() {
        let cancelRunning = TaskAction(trigger: "cancel", style: "destructive", confirm: "This stops the running agent.")
        let task = makeTask(1, status: "running", actions: [
            TaskAction(trigger: "complete"),
            TaskAction(trigger: "move_to_draft"),
            TaskAction(trigger: "resolve"),
            cancelRunning,
        ])
        let primary = ProjectCardBuilder.cta(for: task, stage: .running)
        let secondary = ProjectCardBuilder.secondaryActions(for: task, primaryCTA: primary)
        #expect(secondary.map(\.trigger) == ["move_to_draft", "resolve", "cancel"])
        #expect(secondary.last?.confirm == "This stops the running agent.")
        #expect(secondary.last?.isDestructive == true)
    }

    @Test func fallbackProjectsSynthesizeMetadataFromTasksOn404() {
        let tasks = [
            makeTask(1, app: "claudio", projectId: 10, projectTitle: "Cards", status: "draft", created: 200),
            makeTask(2, app: "claudio", projectId: 10, projectTitle: "Cards", status: "draft", created: 100),
            makeTask(3, app: "mema", projectId: 20, projectTitle: nil, status: "running", created: 300),
            makeTask(4, app: "vvterm", projectId: 30, projectTitle: nil, kind: .deploy,
                     prompt: #"Final task of the project "Mosh Keepalive". Ship it."#, status: "done", created: 400),
            makeTask(5, app: "claudio", projectId: 40, projectTitle: "Cancelled", status: "cancelled", created: 500),
            makeTask(6, app: "claudio", projectId: nil, status: "running", created: 600),
        ]

        let projects = ProjectCardBuilder.fallbackProjects(from: tasks, titles: [20: "Audio Cache"])
        #expect(projects.map(\.id) == [30, 20, 10])

        #expect(projects[0].app == "vvterm")
        #expect(projects[0].title == "Mosh Keepalive")
        #expect(projects[0].status == "done")

        #expect(projects[1].app == "mema")
        #expect(projects[1].title == "Audio Cache")
        #expect(projects[1].status == "active")

        #expect(projects[2].app == "claudio")
        #expect(projects[2].title == "Cards")
        #expect(projects[2].status == "draft")
        #expect(projects[2].createdAt == Date(timeIntervalSince1970: 100))
    }
}
