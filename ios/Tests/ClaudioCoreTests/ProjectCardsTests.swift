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

    @Test func doneStageUsesArchivedCardOpacityAndOtherStagesStayOpaque() {
        for stage in ProjectCardStage.allCases {
            let page = ProjectCardPage(
                id: "stage:\(stage.rawValue)",
                stage: stage,
                title: "Task",
                cta: .openTask(taskID: 1),
                route: .taskDetail(1)
            )
            if stage == .done {
                #expect(stage.cardOpacity == 0.65)
                #expect(page.cardOpacity == 0.65)
            } else {
                #expect(stage.cardOpacity == 1.0)
                #expect(page.cardOpacity == 1.0)
            }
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

        let openInTerminal = ProjectCardCTA.openInTerminal(taskID: 8)
        #if os(macOS)
        #expect(openInTerminal.title == "Open in Herdr")
        #else
        #expect(openInTerminal.title == "Open in VVTerm")
        #endif
        #expect(openInTerminal.emphasis == .secondary)
        #expect(!openInTerminal.isApprove)
        #expect(openInTerminal.transitionTrigger == nil)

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
            from: [cardBefore],
            to: [cardAfter]
        )
        #expect(reconciled == ["project:1": "task:11"])
    }

    // MARK: - Pinned Ordering

    private func makeCard(
        _ id: String,
        at seconds: Double = 10,
        sortID: Int64 = 1,
        waiting: Double? = nil,
        active: Double? = nil,
        pages: [(stage: ProjectCardStage, cta: ProjectCardCTA)]
    ) -> ProjectCard {
        ProjectCard(
            id: id, appName: "claudio", app: "claudio",
            projectId: nil, projectTitle: nil,
            pages: pages.enumerated().map { index, page in
                ProjectCardPage(
                    id: "\(id)-page\(index)", stage: page.stage, title: "T",
                    cta: page.cta, route: .taskDetail(1)
                )
            },
            lastActivityAt: Date(timeIntervalSince1970: seconds), sortID: sortID,
            waitingSince: waiting.map { Date(timeIntervalSince1970: $0) },
            activeSince: active.map { Date(timeIntervalSince1970: $0) }
        )
    }

    @Test func needsMeAndActiveFollowSpecRules() {
        let open = ProjectCardCTA.openTask(taskID: 1)

        // Only the first page decides "needs me"; any page can make a card active.
        let both = makeCard("both", pages: [(.question, .answerTask(taskID: 1, questionIDs: [1])), (.running, open)])
        #expect(both.needsMe)
        #expect(both.isActive)

        for stage in [ProjectCardStage.needsReview, .question, .review] {
            let card = makeCard("waiting", pages: [(stage, open)])
            #expect(card.needsMe)
            #expect(!card.isActive)
        }

        let approvableDraft = makeCard("draft", pages: [(.draft, .approveProject(projectID: 2, app: "claudio", taskIDs: [3]))])
        #expect(approvableDraft.needsMe)
        #expect(!approvableDraft.isActive)

        // A draft without an Approve button (e.g. awaiting revision review) is in neither group.
        let unapprovableDraft = makeCard("draft", pages: [(.draft, open)])
        #expect(!unapprovableDraft.needsMe)
        #expect(!unapprovableDraft.isActive)

        for stage in [ProjectCardStage.placing, .queued, .planning, .running, .merging, .deploying] {
            let card = makeCard("working", pages: [(stage, open)])
            #expect(!card.needsMe)
            #expect(card.isActive)
        }

        let done = makeCard("done", pages: [(.done, .followUp(taskID: 6))])
        #expect(!done.needsMe)
        #expect(!done.isActive)

        let empty = makeCard("empty", pages: [])
        #expect(!empty.needsMe)
        #expect(!empty.isActive)
    }

    @Test func pinnedPutsNeedsMeThenActiveOldestFirstThenOthersNewestFirst() {
        let open = ProjectCardCTA.openTask(taskID: 1)
        let cards = [
            makeCard("done-old", at: 20, pages: [(.done, .followUp(taskID: 1))]),
            makeCard("running-new", at: 30, active: 8, pages: [(.running, open)]),
            makeCard("review", at: 70, waiting: 7, pages: [(.review, .openReview(reviewID: 1))]),
            makeCard("draft-blocked", at: 60, active: 1, pages: [(.draft, open)]),
            makeCard("tie-high", at: 50, sortID: 9, active: 5, pages: [(.placing, open)]),
            makeCard("tie-low", at: 40, sortID: 2, active: 5, pages: [(.queued, open)]),
            // Both needs the user and is active: appears once, in the first group.
            makeCard("question-and-running", at: 90, waiting: 6, active: 9, pages: [(.question, open), (.running, open)]),
            makeCard("deploying-old", at: 80, active: 3, pages: [(.deploying, open)]),
            makeCard("done-new", at: 90, pages: [(.done, .followUp(taskID: 1))]),
        ]
        let expected = [
            "question-and-running", "review",
            "deploying-old", "tie-low", "tie-high", "running-new",
            "done-new", "draft-blocked", "done-old",
        ]

        // The result does not depend on the input order.
        #expect(ProjectCard.pinned(cards).map(\.id) == expected)
        #expect(ProjectCard.pinned(cards.reversed()).map(\.id) == expected)
        #expect(ProjectCard.pinned([]).isEmpty)
    }

    @Test func buildPinsGroupsAndMovesACardWhenItsStateChangesKeepingItsSelectedPage() {
        func build(questions: [Question]) -> [ProjectCard] {
            ProjectCardBuilder.build(
                projects: [],
                tasks: [
                    makeTask(1, projectId: 1, status: "running", created: 10, started: 20),
                    makeTask(2, projectId: 1, status: "running", created: 10, started: 25),
                    makeTask(3, projectId: 2, status: "running", created: 10, started: 40),
                    makeTask(4, projectId: 3, kind: .deploy, status: "running", created: 10, started: 30),
                    makeTask(5, status: "done", created: 10, completed: 100),
                    makeTask(6, status: "done", created: 10, completed: 90),
                ],
                openQuestions: questions,
                reviews: []
            )
        }

        let before = build(questions: [])
        #expect(before.map(\.id) == ["project:1", "project:2", "project:3", "task:5", "task:6"])

        // A question on project 3 lifts it over the other active cards; the page the user
        // had swiped to stays selected.
        let lifted = build(questions: [makeQuestion(8, taskId: 4, created: 35)])
        #expect(lifted.map(\.id) == ["project:3", "project:1", "project:2", "task:5", "task:6"])

        let after = build(questions: [makeQuestion(7, taskId: 1, created: 35)])
        #expect(after.map(\.id) == ["project:1", "project:2", "project:3", "task:5", "task:6"])
        #expect(ProjectCard.reconcileSelections(["project:1": "task:2"], from: before, to: after) == ["project:1": "task:2"])
        #expect(after[0].resolvedPage(selected: "task:2")?.stage == .running)
    }

    // MARK: - Stuck Task Takeover

    private func buildCards(_ tasks: [ClaudioTask], questions: [Question] = [], reviews: [Review] = []) -> [ProjectCard] {
        ProjectCardBuilder.build(projects: [], tasks: tasks, openQuestions: questions, reviews: reviews)
    }

    @Test func newlyStuckTaskTakesOverTheCardFromTheSelectedPage() throws {
        let running = makeTask(1, projectId: 1, status: "running", created: 10)
        let queued = makeTask(3, projectId: 1, status: "queued", created: 10)
        let before = buildCards([running, makeTask(2, projectId: 1, status: "running", created: 20), queued])
        let retry = [TaskAction(trigger: "retry_merge")]
        let after = buildCards([running, makeTask(2, projectId: 1, status: "needs_review", created: 20, actions: retry), queued])

        // Another page, the page of the very task that got stuck, and no selection at all.
        for selections in [["project:1": "task:1"], ["project:1": "task:3"], ["project:1": "task:2"], [:]] {
            let next = ProjectCard.reconcileSelections(selections, from: before, to: after)
            #expect(next == ["project:1": "task:2"])
        }
        let cover = try #require(after[0].resolvedPage(selected: "task:2"))
        #expect(after[0].pages.first == cover)
        #expect(cover.stage == .needsReview)
        #expect(cover.cta.title == "Retry merge")
        #expect(after[0].pages.map(\.id) == ["task:2", "task:1", "task:3"])

        // Without retry_merge the cover's button opens the task.
        let lost = buildCards([running, makeTask(2, projectId: 1, status: "needs_review", created: 20), queued])
        #expect(lost[0].pages[0].cta == .openTask(taskID: 2))
    }

    @Test func swipingAwayFromAStuckTaskHoldsUntilAnotherTaskGetsStuck() {
        let running = makeTask(1, projectId: 1, status: "running", created: 10)
        let stuck = makeTask(3, projectId: 1, status: "needs_review", created: 30)
        let oneStuck = buildCards([running, makeTask(2, projectId: 1, status: "running", created: 40), stuck])
        let swiped = ["project:1": "task:1"]

        // A later refresh changes the card, but no task newly became stuck.
        let refreshed = buildCards(
            [running, makeTask(2, projectId: 1, status: "running", created: 40), stuck],
            questions: [makeQuestion(7, taskId: 2, created: 50)]
        )
        #expect(refreshed != oneStuck)
        #expect(ProjectCard.reconcileSelections(swiped, from: oneStuck, to: refreshed) == swiped)

        // A second stuck task takes over, even though the older stuck one is still page 1.
        let twoStuck = buildCards([running, makeTask(2, projectId: 1, status: "needs_review", created: 40), stuck])
        #expect(twoStuck[0].pages.map(\.id) == ["task:3", "task:2", "task:1"])
        #expect(ProjectCard.reconcileSelections(swiped, from: refreshed, to: twoStuck) == ["project:1": "task:2"])
    }

    @Test func clearedStuckTaskFallsBackAndCanTakeOverAgain() {
        let running = makeTask(1, projectId: 1, status: "running", created: 10)
        let stuck = buildCards([running, makeTask(2, projectId: 1, status: "needs_review", created: 20)])
        let selected = ["project:1": "task:2"]

        // Its page is gone: the card falls back to its first page.
        let done = buildCards([running, makeTask(2, projectId: 1, status: "done", created: 20)])
        #expect(ProjectCard.reconcileSelections(selected, from: stuck, to: done) == ["project:1": "task:1"])

        // Its page still exists (retrying the merge): the card stays on it.
        let merging = buildCards([running, makeTask(2, projectId: 1, status: "completing", created: 20)])
        #expect(ProjectCard.reconcileSelections(selected, from: stuck, to: merging) == selected)

        // Stuck again after the user moved on.
        #expect(ProjectCard.reconcileSelections(["project:1": "task:1"], from: merging, to: stuck) == selected)
    }

    @Test func stuckTaskWithAnOpenQuestionOrReviewCoversProjectAndStandaloneCards() {
        for projectId in [Int64?.some(1), nil] {
            let questions = [makeQuestion(7, taskId: 2, created: 30)]
            let reviews = [makeReview(9, taskId: 2, created: 40)]
            let before = buildCards([makeTask(2, projectId: projectId, status: "running")], questions: questions, reviews: reviews)
            let after = buildCards([makeTask(2, projectId: projectId, status: "needs_review")], questions: questions, reviews: reviews)
            let cardID = projectId == nil ? "task:2" : "project:1"

            #expect(before[0].pages.map(\.id) == ["question-task:2", "review:9"])
            #expect(after[0].pages.map(\.id) == ["task:2", "question-task:2", "review:9"])
            for selected in ["question-task:2", "review:9"] {
                #expect(ProjectCard.reconcileSelections([cardID: selected], from: before, to: after) == [cardID: "task:2"])
            }
        }
    }

    @Test func heldStuckTaskStillTakesOverByItsDisplayStatus() {
        let running = makeTask(1, projectId: 1, status: "running", created: 10)
        let before = buildCards([running, makeTask(2, projectId: 1, status: "queued", created: 20)])
        let held = buildCards([running, makeTask(2, projectId: 1, status: "on_hold", displayStatus: "needs_review", created: 20)])
        #expect(ProjectCard.reconcileSelections(["project:1": "task:1"], from: before, to: held) == ["project:1": "task:2"])

        // Holding or releasing an already stuck task is not a new takeover.
        let released = buildCards([running, makeTask(2, projectId: 1, status: "needs_review", created: 20)])
        #expect(ProjectCard.reconcileSelections(["project:1": "task:1"], from: held, to: released) == ["project:1": "task:1"])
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
        runnerMachine: String? = nil,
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
            runnerMachine: runnerMachine,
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

        // Planning / Running / Deploying: Open in VVTerm/Herdr while displayStatus == "running"
        // and the task has a runner machine and tmux session; fall back to Open task otherwise.
        let running = makeTask(9, status: "running", runnerMachine: "macmini", tmuxSession: "claudio-9", actions: [TaskAction(trigger: "complete")])
        #expect(ProjectCardBuilder.cta(for: running, stage: .running) == .openInTerminal(taskID: 9))

        let runningNoActions = makeTask(10, status: "running", runnerMachine: "macmini", tmuxSession: "claudio-10", actions: [])
        #expect(ProjectCardBuilder.cta(for: runningNoActions, stage: .running) == .openInTerminal(taskID: 10))

        let runningMissingSession = makeTask(16, status: "running", runnerMachine: "macmini", tmuxSession: nil, actions: [TaskAction(trigger: "complete")])
        #expect(ProjectCardBuilder.cta(for: runningMissingSession, stage: .running) == .openTask(taskID: 16))

        let runningMissingMachine = makeTask(17, status: "running", runnerMachine: nil, tmuxSession: "claudio-17", actions: [TaskAction(trigger: "complete")])
        #expect(ProjectCardBuilder.cta(for: runningMissingMachine, stage: .running) == .openTask(taskID: 17))

        let runningBlankSession = makeTask(18, status: "running", runnerMachine: "macmini", tmuxSession: "   ", actions: [TaskAction(trigger: "complete")])
        #expect(ProjectCardBuilder.cta(for: runningBlankSession, stage: .running) == .openTask(taskID: 18))

        let planRunning = makeTask(19, kind: .plan, status: "running", runnerMachine: "macmini", tmuxSession: "claudio-19")
        #expect(ProjectCardBuilder.cta(for: planRunning, stage: .planning) == .openInTerminal(taskID: 19))

        let planRunningNoSession = makeTask(20, kind: .plan, status: "running")
        #expect(ProjectCardBuilder.cta(for: planRunningNoSession, stage: .planning) == .openTask(taskID: 20))

        let planCompleting = makeTask(11, kind: .plan, status: "completing", runnerMachine: "macmini", tmuxSession: "claudio-11", actions: [TaskAction(trigger: "complete")])
        #expect(ProjectCardBuilder.cta(for: planCompleting, stage: .planning) == .openTask(taskID: 11))

        let deployRunning = makeTask(12, kind: .deploy, status: "running", runnerMachine: "macmini", tmuxSession: "claudio-12", actions: [TaskAction(trigger: "complete")])
        #expect(ProjectCardBuilder.cta(for: deployRunning, stage: .deploying) == .openInTerminal(taskID: 12))

        let deployRunningNoSession = makeTask(21, kind: .deploy, status: "running", actions: [TaskAction(trigger: "complete")])
        #expect(ProjectCardBuilder.cta(for: deployRunningNoSession, stage: .deploying) == .openTask(taskID: 21))

        let deployCompleting = makeTask(13, kind: .deploy, status: "completing", runnerMachine: "macmini", tmuxSession: "claudio-13", actions: [TaskAction(trigger: "complete")])
        #expect(ProjectCardBuilder.cta(for: deployCompleting, stage: .deploying) == .openTask(taskID: 13))

        let merging = makeTask(14, status: "completing", runnerMachine: "macmini", tmuxSession: "claudio-14", actions: [TaskAction(trigger: "complete")])
        #expect(ProjectCardBuilder.cta(for: merging, stage: .merging) == .openTask(taskID: 14))

        // Done: Follow up.
        let done = makeTask(15, status: "done")
        #expect(ProjectCardBuilder.cta(for: done, stage: .done) == .followUp(taskID: 15))
    }

    @Test func secondaryActionsFilterToContextMenuTriggersAndKeepConfirmation() {
        let completeRunning = TaskAction(trigger: "complete", style: "default", confirm: "Mark this running task complete?")
        let cancelRunning = TaskAction(trigger: "cancel", style: "destructive", confirm: "This stops the running agent.")
        let task = makeTask(
            1,
            status: "running",
            runnerMachine: "macmini",
            tmuxSession: "claudio-1",
            actions: [
                completeRunning,
                TaskAction(trigger: "move_to_draft"),
                TaskAction(trigger: "resolve"),
                cancelRunning,
            ]
        )
        let primary = ProjectCardBuilder.cta(for: task, stage: .running)
        #expect(primary == .openInTerminal(taskID: 1))
        let secondary = ProjectCardBuilder.secondaryActions(for: task, primaryCTA: primary)
        #expect(secondary.map(\.trigger) == ["complete", "move_to_draft", "resolve", "cancel"])
        #expect(secondary.first?.confirm == "Mark this running task complete?")
        #expect(secondary.first?.isDestructive == false)
        #expect(secondary.last?.confirm == "This stops the running agent.")
        #expect(secondary.last?.isDestructive == true)

        // When the server omits `complete`, the context menu does not offer it.
        let withoutComplete = makeTask(
            2,
            status: "running",
            runnerMachine: "macmini",
            tmuxSession: "claudio-2",
            actions: [cancelRunning]
        )
        let secondaryWithoutComplete = ProjectCardBuilder.secondaryActions(
            for: withoutComplete,
            primaryCTA: ProjectCardBuilder.cta(for: withoutComplete, stage: .running)
        )
        #expect(secondaryWithoutComplete.map(\.trigger) == ["cancel"])

        // End-to-end card build exposes Open in VVTerm/Herdr as CTA and Complete in secondaryActions.
        let cards = ProjectCardBuilder.build(projects: [], tasks: [task], openQuestions: [], reviews: [])
        #expect(cards.count == 1)
        #expect(cards[0].pages.count == 1)
        #expect(cards[0].pages[0].cta == .openInTerminal(taskID: 1))
        #expect(cards[0].pages[0].secondaryActions.map(\.trigger) == ["complete", "move_to_draft", "resolve", "cancel"])
        #expect(cards[0].pages[0].secondaryActions.first?.confirm == "Mark this running task complete?")
        #expect(cards[0].pages[0].secondaryActions.first?.isDestructive == false)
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

    private static let reviewTemplateJSON = """
    {"id":1,"version":1,"app":"claudio","title":"Spec","summary":"","attention":"silent",
     "status":"open","annotation_count":0,"url":"http://h/r/1","created_at":"2026-12-30T10:00:00Z"}
    """

    private func makeQuestion(
        _ id: Int64,
        sessionId: String? = nil,
        taskId: Int64? = nil,
        projectId: Int64? = nil,
        app: String = "claudio",
        text: String = "",
        status: String = "open",
        created: Double = 100
    ) -> Question {
        Question(
            id: id,
            sessionId: sessionId ?? "s\(id)",
            taskId: taskId,
            projectId: projectId,
            machine: "pc",
            cwd: "/c/\(app)",
            app: app,
            question: text.isEmpty ? "Question \(id)?" : text,
            header: "Header",
            options: [],
            multiSelect: false,
            summary: "",
            attention: "silent",
            status: status,
            stale: false,
            answer: nil,
            createdAt: Date(timeIntervalSince1970: created),
            answeredAt: nil
        )
    }

    private func makeReview(
        _ id: Int64,
        app: String = "claudio",
        taskId: Int64? = nil,
        revisionTaskId: Int64? = nil,
        title: String = "",
        status: ReviewStatus = .open,
        created: Double = 100
    ) -> Review {
        var review = try! JSON.decoder.decode(Review.self, from: Data(Self.reviewTemplateJSON.utf8))
        review.id = id
        review.app = app
        review.taskId = taskId
        review.revisionTaskId = revisionTaskId
        review.title = title.isEmpty ? "Review \(id)" : title
        review.status = status
        review.createdAt = Date(timeIntervalSince1970: created)
        return review
    }

    // MARK: - Grouping, Carousel Ordering & Sorting

    @Test func groupingMergesProjectTasksExcludesCancelledAndKeepsStandaloneItems() throws {
        let project = Project(id: 10, app: "claudio", title: "Cards View", status: "active", createdAt: Date(timeIntervalSince1970: 50))
        let emptyProject = Project(id: 11, app: "claudio", title: "Empty", status: "draft", createdAt: Date(timeIntervalSince1970: 60))
        let cancelledOnlyProject = Project(id: 12, app: "claudio", title: "All Cancelled", status: "draft", createdAt: Date(timeIntervalSince1970: 70))

        let tasks = [
            makeTask(1, projectId: 10, title: "API", status: "running", created: 100, started: 110),
            makeTask(2, projectId: 10, title: "Views", status: "queued", created: 105),
            makeTask(3, projectId: 10, title: "Dropped", status: "cancelled", created: 999),
            makeTask(4, projectId: 12, title: "Gone", status: "cancelled", created: 80),
            makeTask(5, projectId: nil, title: "Standalone fix", status: "draft", orchestratorNeeded: true, orchestratorError: "  boom  ", created: 200, beingPlaced: true),
        ]
        let questions = [
            makeQuestion(20, taskId: 1, created: 150),
            makeQuestion(21, taskId: nil, app: "mema", text: "Which model?", created: 300),
            makeQuestion(22, taskId: nil, app: "mema", text: "Already answered", status: "answered", created: 400),
        ]
        let reviews = [
            makeReview(30, app: "claudio", taskId: 1, title: "Design Spec", status: .open, created: 160),
            makeReview(31, app: "claudio", taskId: 1, title: "Revising Spec", status: .revising, created: 170),
            makeReview(32, app: "vvterm", taskId: nil, title: "Standalone RFC", status: .open, created: 250),
            makeReview(33, app: "vvterm", taskId: nil, title: "Decided RFC", status: .decided, created: 500),
        ]

        let cards = ProjectCardBuilder.build(
            projects: [project, emptyProject, cancelledOnlyProject],
            tasks: tasks,
            openQuestions: questions,
            reviews: reviews
        )

        // The placing task is newer than project 10, but project 10 waits on the user.
        #expect(cards.map(\.id) == ["project:10", "review:32", "question:21", "task:5"])

        // Standalone placing card checks.
        let placingCard = try #require(cards.first { $0.id == "task:5" })
        #expect(placingCard.isStandalone)
        #expect(placingCard.projectTitle == nil)
        #expect(placingCard.pages.count == 1)
        let placingPage = placingCard.pages[0]
        #expect(placingPage.stage == .placing)
        #expect(placingPage.stageLabel == "Being placed")
        #expect(placingPage.usesProgressSpinner)
        #expect(placingPage.isDashedBorder)
        #expect(placingPage.orchestratorError == "boom")
        #expect(placingPage.cta == .openTask(taskID: 5))

        // Project 10: task 1 has open question 20 (replaces its Running page), open review 30 attaches
        // (revising review 31 is ignored), queued task 2 gets a Queued page.
        let cluster = try #require(cards.first { $0.id == "project:10" })
        #expect(cluster.projectTitle == "Cards View")
        #expect(cluster.pages.map(\.id) == ["question-task:1", "review:30", "task:2"])
        #expect(cluster.pages.map(\.stage) == [.question, .review, .queued])
    }

    @Test func revisionReviewLinksToProjectCardAndHidesDraftApprove() {
        let project = Project(id: 50, app: "claudio", title: "Voice v2", status: "draft", createdAt: Date(timeIntervalSince1970: 10))
        let tasks = [
            makeTask(1, projectId: 50, title: "New scope", status: "draft", actions: [TaskAction(trigger: "approve")], revisionReviewId: 77),
            makeTask(2, projectId: 50, title: "Existing work", status: "running", created: 20, started: 25),
        ]
        let review = makeReview(77, app: "claudio", taskId: nil, title: "Changes to Voice v2", status: .open, created: 30)

        let cards = ProjectCardBuilder.build(projects: [project], tasks: tasks, openQuestions: [], reviews: [review])
        #expect(cards.count == 1)
        let card = cards[0]
        // Review 77 attaches via task 1's revisionReviewId; task 1 does NOT create an Approve Draft page.
        #expect(card.pages.map(\.id) == ["review:77", "task:2"])
        #expect(card.pages.map(\.stage) == [.review, .running])
        #expect(card.pages[0].cta == .openReview(reviewID: 77))

        // When a revision-blocked draft is the ONLY task and its review is revising (no open review),
        // the card falls back to a non-approvable Draft page so the card is never empty.
        let revising = makeReview(77, app: "claudio", taskId: nil, title: "Changes to Voice v2", status: .revising, created: 30)
        let soloCards = ProjectCardBuilder.build(projects: [project], tasks: [tasks[0]], openQuestions: [], reviews: [revising])
        #expect(soloCards.count == 1)
        #expect(soloCards[0].pages.map(\.stage) == [.draft])
        #expect(soloCards[0].pages[0].cta == .openTask(taskID: 1))
        #expect(!soloCards[0].pages[0].needsUserAttention)

        // When an older done task sits alongside a newer revision-blocked draft whose review is revising,
        // the fallback picks the draft task (never the done task) with draftCount == 1.
        let olderDone = makeTask(10, projectId: 50, title: "Done earlier", status: "done", created: 5, completed: 15)
        let newerDraft = makeTask(11, projectId: 50, title: "Blocked draft", status: "draft", created: 25, actions: [TaskAction(trigger: "approve")], revisionReviewId: 77)
        let mixedCards = ProjectCardBuilder.build(projects: [project], tasks: [olderDone, newerDraft], openQuestions: [], reviews: [revising])
        #expect(mixedCards.count == 1)
        #expect(mixedCards[0].pages.count == 1)
        let fallbackPage = mixedCards[0].pages[0]
        #expect(fallbackPage.stage == .draft)
        #expect(fallbackPage.task?.id == 11)
        #expect(fallbackPage.title == "Blocked draft")
        #expect(fallbackPage.draftCount == 1)
        #expect(fallbackPage.cta == .openTask(taskID: 11))
        #expect(!fallbackPage.needsUserAttention)
    }

    @Test func carouselOrdersAllTiersDeterministicallyAndCollapsesDraftsAndQueued() throws {
        let project = Project(id: 1, app: "claudio", title: "Mega", status: "active", createdAt: Date(timeIntervalSince1970: 1))
        let tasks = [
            // Needs review: oldest createdAt first (200 before 201)
            makeTask(201, projectId: 1, title: "NR late", status: "needs_review", created: 20, actions: [TaskAction(trigger: "retry_merge")]),
            makeTask(200, projectId: 1, title: "NR early", status: "needs_review", tmuxSession: "claudio-200", created: 10, actions: [TaskAction(trigger: "retry_merge")]),
            // Question tasks: oldest open question id first (task 211 has q 5, task 210 has q 8)
            makeTask(210, projectId: 1, title: "Q later", status: "running", waitingForAnswer: true, created: 30),
            makeTask(211, projectId: 1, title: "Q earlier", status: "running", waitingForAnswer: true, created: 40),
            // Drafts: collapse into one project-drafts:1 page with first draft title and all approvable IDs
            makeTask(221, projectId: 1, title: "Draft 2", status: "draft", created: 60, actions: [TaskAction(trigger: "approve")]),
            makeTask(220, projectId: 1, title: "Draft 1", status: "draft", created: 50, actions: [TaskAction(trigger: "approve")]),
            // Deploying (tier 6)
            makeTask(230, projectId: 1, kind: .deploy, title: "Integrate", status: "running", created: 70, started: 70, actions: [TaskAction(trigger: "complete")]),
            // Planning & Running (shared tier 7, oldest startedAt ?? createdAt first)
            makeTask(240, projectId: 1, kind: .task, title: "Run late", status: "running", tmuxSession: "claudio-240", created: 80, started: 95, actions: [TaskAction(trigger: "complete")]),
            makeTask(241, projectId: 1, kind: .plan, title: "Plan early", status: "running", created: 85, started: 88, actions: [TaskAction(trigger: "complete")]),
            // Merging (tier 8)
            makeTask(250, projectId: 1, kind: .execute, title: "Merge me", status: "completing", created: 90, started: 90),
            // Queued: collapse into ONE page for the first task in QueuedTasks order (forced wins over higher priority)
            makeTask(260, projectId: 1, title: "Q low", status: "queued", created: 100, actions: [TaskAction(trigger: "force_run")], priority: 10),
            makeTask(261, projectId: 1, title: "Q forced", status: "queued", created: 101, priority: 0, forced: true),
        ]
        let questions = [
            makeQuestion(8, taskId: 210, created: 35),
            makeQuestion(5, taskId: 211, created: 45),
            makeQuestion(9, taskId: 211, created: 46),
        ]
        let reviews = [
            // Reviews: newest createdAt desc, then id desc (301 before 300)
            makeReview(300, taskId: 240, title: "Older spec", status: .open, created: 10),
            makeReview(301, taskId: 240, title: "Newer spec", status: .open, created: 20),
        ]

        let cards = ProjectCardBuilder.build(projects: [project], tasks: tasks, openQuestions: questions, reviews: reviews)
        #expect(cards.count == 1)
        let pages = cards[0].pages

        #expect(pages.map(\.id) == [
            "task:200",
            "task:201",
            "question-task:211",
            "question-task:210",
            "review:301",
            "review:300",
            "project-drafts:1",
            "task:230",
            "task:241",
            "task:240",
            "task:250",
            "task:261",
        ])
        #expect(pages.map(\.stage) == [
            .needsReview, .needsReview,
            .question, .question,
            .review, .review,
            .draft,
            .deploying,
            .planning, .running,
            .merging,
            .queued,
        ])

        // Collapsed Draft page checks.
        let draftPage = try #require(pages.first { $0.id == "project-drafts:1" })
        #expect(draftPage.title == "Draft 1")
        #expect(draftPage.draftCount == 2)
        #expect(draftPage.cta == .approveProject(projectID: 1, app: "claudio", taskIDs: [220, 221]))

        // Collapsed Queued page checks (forced task 261 picked over priority-10 task 260).
        let queuedPage = try #require(pages.first { $0.id == "task:261" })
        #expect(queuedPage.isForced)
        #expect(queuedPage.cta == .openTask(taskID: 261))

        // Session exposed on running & needs_review pages.
        #expect(pages[0].tmuxSession == "claudio-200")
        #expect(pages.first { $0.id == "task:240" }?.tmuxSession == "claudio-240")
    }

    @Test func doneProjectShowsDeployTaskOrLatestCompletedAndNeverHidesActiveDeploy() {
        // Server sets project.status = "done" as soon as work tasks finish, even while deploy is still running!
        let deployingProject = Project(id: 1, app: "claudio", title: "Review Images", status: "done", createdAt: Date(timeIntervalSince1970: 10))
        let deployingTasks = [
            makeTask(1, projectId: 1, title: "Impl", status: "done", created: 10, completed: 20),
            makeTask(2, projectId: 1, kind: .deploy, title: "Integrate, deploy and notify", status: "running", created: 10, started: 25, actions: [TaskAction(trigger: "complete")]),
        ]
        let deployingCards = ProjectCardBuilder.build(projects: [deployingProject], tasks: deployingTasks, openQuestions: [], reviews: [])
        #expect(deployingCards.count == 1)
        #expect(deployingCards[0].pages.map(\.stage) == [.deploying])
        #expect(deployingCards[0].pages[0].title == "Deploy: Review Images")
        #expect(deployingCards[0].isActive)
        #expect(!deployingCards[0].needsMe)

        // Once deploy is done, card becomes a single Done page showing the deploy task with Follow up.
        let doneProject = Project(id: 2, app: "vvterm", title: "Mosh Keepalive", status: "done", createdAt: Date(timeIntervalSince1970: 10))
        let doneTasks = [
            makeTask(3, app: "vvterm", projectId: 2, title: "Impl", status: "done", created: 10, completed: 30),
            makeTask(4, app: "vvterm", projectId: 2, kind: .deploy, title: "Integrate, deploy and notify", status: "done", created: 10, completed: 40),
        ]
        let doneCards = ProjectCardBuilder.build(projects: [doneProject], tasks: doneTasks, openQuestions: [], reviews: [])
        #expect(doneCards.count == 1)
        #expect(doneCards[0].pages.count == 1)
        #expect(doneCards[0].pages[0].stage == .done)
        #expect(doneCards[0].pages[0].title == "Deploy: Mosh Keepalive")
        #expect(doneCards[0].pages[0].cta == .followUp(taskID: 4))
        #expect(!doneCards[0].isActive)
        #expect(!doneCards[0].needsMe)

        // Done project with no deploy task picks the latest completed task.
        let noDeployProject = Project(id: 3, app: "claudio", title: "Small Fix", status: "done", createdAt: Date(timeIntervalSince1970: 10))
        let noDeployTasks = [
            makeTask(5, projectId: 3, title: "Earlier", status: "done", created: 10, completed: 20),
            makeTask(6, projectId: 3, title: "Latest", status: "done", created: 10, completed: 50),
        ]
        let noDeployCards = ProjectCardBuilder.build(projects: [noDeployProject], tasks: noDeployTasks, openQuestions: [], reviews: [])
        #expect(noDeployCards[0].pages[0].id == "task:6")
        #expect(noDeployCards[0].pages[0].title == "Latest")
        #expect(noDeployCards[0].pages[0].cta == .followUp(taskID: 6))
    }

    @Test func unpinnedCardsSortNewestFirstByLastActivityAtWithHigherIDTieBreaker() {
        let cards = buildCards([
            makeTask(10, projectId: 1, status: "done", created: 100, completed: 150),
            makeTask(11, projectId: 2, status: "done", created: 90, completed: 200),
            makeTask(12, projectId: 5, status: "done", created: 80, completed: 200),
            makeTask(13, projectId: 3, status: "done", created: 50, completed: 500),
        ])

        #expect(cards.map(\.id) == ["project:3", "project:5", "project:2", "project:1"])
        #expect(cards.map(\.lastActivityAt.timeIntervalSince1970) == [500, 200, 200, 150])
    }

    // MARK: - Stable Pinned Order

    @Test func newerItemsNeverMoveTheCardsAlreadyWaitingOnTheUser() {
        let approve = [TaskAction(trigger: "approve")]
        let tasks = [
            makeTask(1, projectId: 1, status: "running", created: 5, started: 6),
            makeTask(2, status: "needs_review", created: 1, started: 120),
            makeTask(3, projectId: 3, status: "draft", created: 130, actions: approve),
            makeTask(4, status: "draft", created: 140, actions: approve),
            // An old project that only works for now.
            makeTask(5, projectId: 5, status: "running", created: 2, started: 3),
        ]
        let questions = [
            makeQuestion(10, taskId: 1, created: 100),
            makeQuestion(11, sessionId: "s", created: 110),
            makeQuestion(12, taskId: 999, created: 150),
        ]
        let reviews = [makeReview(20, created: 160)]
        let waiting = ["project:1", "question:11", "task:2", "project:3", "task:4", "question-task:999", "review:20"]
        #expect(buildCards(tasks, questions: questions, reviews: reviews).map(\.id) == waiting + ["project:5"])

        // More questions, reviews and tasks on the same cards, and the old project's first
        // question: nobody already waiting moves, and the newcomers go last.
        let after = buildCards(
            tasks + [
                makeTask(6, projectId: 1, status: "needs_review", created: 200, started: 210),
                makeTask(7, projectId: 3, status: "draft", created: 220, actions: approve),
            ],
            questions: questions + [
                makeQuestion(30, taskId: 1, created: 300),
                makeQuestion(31, sessionId: "s", created: 310),
                makeQuestion(32, taskId: 999, created: 320),
                makeQuestion(33, taskId: 5, created: 330),
                makeQuestion(34, created: 340),
            ],
            reviews: reviews + [makeReview(21, taskId: 4, created: 350)]
        )
        #expect(after.map(\.id) == waiting.map { $0 == "question:11" ? "question-session:s" : $0 } + ["project:5", "question:34"])
    }

    @Test func waitingTiesBreakByTheOldestQuestionID() {
        let two = [makeQuestion(1, sessionId: "a"), makeQuestion(2, sessionId: "b")]
        #expect(buildCards([], questions: two).map(\.id) == ["question:1", "question:2"])
        #expect(buildCards([], questions: two + [makeQuestion(3, sessionId: "a")]).map(\.id) == ["question-session:a", "question:2"])
    }

    @Test func activeCardsKeepTheirPlaceWhileTheirTasksStartFinishOrGrow() {
        let other = makeTask(20, projectId: 2, status: "running", created: 50, started: 51)
        let before = buildCards([
            makeTask(10, projectId: 1, status: "running", created: 10, started: 11),
            makeTask(11, projectId: 1, status: "queued", created: 60),
            other,
        ])
        #expect(before.map(\.id) == ["project:1", "project:2"])

        // Its oldest task finishes, the next one starts, a third is added and a new card appears.
        let after = buildCards([
            makeTask(10, projectId: 1, status: "done", created: 10, started: 11, completed: 100),
            makeTask(11, projectId: 1, status: "running", created: 60, started: 101),
            makeTask(12, projectId: 1, status: "queued", created: 110),
            other,
            makeTask(30, status: "queued", created: 120),
        ])
        #expect(after.map(\.id) == ["project:1", "project:2", "task:30"])
    }

    @Test func finishedProjectWithANewTaskJoinsTheActiveGroupLast() {
        let cards = buildCards([
            makeTask(1, projectId: 1, status: "done", created: 10, started: 11, completed: 20),
            makeTask(2, projectId: 1, status: "running", created: 90, started: 91),
            makeTask(3, projectId: 2, status: "running", created: 50, started: 51),
        ])
        #expect(cards.map(\.id) == ["project:2", "project:1"])
    }

    @Test func standaloneRunningTaskWithOpenReviewHasTwoPagesInPriorityOrder() {
        let task = makeTask(42, projectId: nil, title: "Write spec", status: "running", created: 100, started: 120, actions: [TaskAction(trigger: "complete")])
        let review = makeReview(88, taskId: 42, title: "Spec v1", status: .open, created: 130)

        let cards = ProjectCardBuilder.build(projects: [], tasks: [task], openQuestions: [], reviews: [review])
        #expect(cards.count == 1)
        #expect(cards[0].id == "task:42")
        #expect(cards[0].pages.map(\.id) == ["review:88", "task:42"])
        #expect(cards[0].pages.map(\.stage) == [.review, .running])
    }

    // MARK: - Search & App Filtering

    private func makeFilterFixture() -> [ProjectCard] {
        let projects = [
            Project(id: 1, app: "claudio", title: "Cards Search", status: "active", createdAt: Date(timeIntervalSince1970: 10)),
            Project(id: 2, app: "mema", title: "Audio Pipeline", status: "active", createdAt: Date(timeIntervalSince1970: 20)),
            Project(id: 3, app: "vvterm", title: "Mosh Keepalive", status: "done", createdAt: Date(timeIntervalSince1970: 30)),
        ]
        let tasks = [
            makeTask(10, app: "claudio", projectId: 1, title: "Add filter dropdown", prompt: "Implement app menu", status: "running", created: 100, started: 120),
            makeTask(11, app: "mema", projectId: 2, title: "Transcribe stream", prompt: "Use Whisper turbo model", status: "running", created: 110, started: 130),
            makeTask(12, app: "vvterm", projectId: 3, title: "Ship keepalive", prompt: "Deploy to TestFlight", status: "done", created: 120, completed: 140),
            makeTask(13, app: "claudio", projectId: nil, title: "Fix crash on launch", prompt: "Guard nil token", status: "done", created: 150, completed: 160),
        ]
        let questions = [
            makeQuestion(20, taskId: 10, app: "claudio", text: "Should the menu remember its selection?", created: 200),
            makeQuestion(21, taskId: nil, app: "patatatube", text: "Which bitrate for 4K exports?", created: 210),
        ]
        let reviews = [
            makeReview(30, app: "mema", taskId: 11, title: "Streaming RFC", status: .open, created: 220),
            makeReview(31, app: "vvterm", taskId: nil, title: "Terminal Resize Notes", status: .open, created: 230),
        ]
        return ProjectCardBuilder.build(
            projects: projects,
            tasks: tasks,
            openQuestions: questions,
            reviews: reviews
        )
    }

    @Test func filterSearchMatchesAppProjectTaskQuestionAndReviewCaseInsensitively() {
        let cards = makeFilterFixture()
        // Baseline order: needsMe oldest first (question:20 on project:1, question:21, review:30 on project:2,
        // review:31), then done newest first (task:13, project:3).
        #expect(cards.map(\.id) == ["project:1", "question:21", "project:2", "review:31", "task:13", "project:3"])

        // Blank or whitespace-only query returns all cards in original order.
        #expect(ProjectCard.filter(cards, query: "   \n ").map(\.id) == cards.map(\.id))

        // Match by app name (case-insensitive).
        #expect(ProjectCard.filter(cards, query: "CLAUDIO").map(\.id) == ["project:1", "task:13"])

        // Match by project title.
        #expect(ProjectCard.filter(cards, query: "keepalive").map(\.id) == ["project:3"])

        // Match by task title and task prompt text.
        #expect(ProjectCard.filter(cards, query: "crash on launch").map(\.id) == ["task:13"])
        #expect(ProjectCard.filter(cards, query: "whisper turbo").map(\.id) == ["project:2"])

        // Match by question text (both task-attached and taskless).
        #expect(ProjectCard.filter(cards, query: "remember its selection").map(\.id) == ["project:1"])
        #expect(ProjectCard.filter(cards, query: "bitrate").map(\.id) == ["question:21"])

        // Match by review title (both task-attached and taskless).
        #expect(ProjectCard.filter(cards, query: "streaming rfc").map(\.id) == ["project:2"])
        #expect(ProjectCard.filter(cards, query: "TERMINAL RESIZE").map(\.id) == ["review:31"])

        // Multi-word query spanning app name and page title.
        #expect(ProjectCard.filter(cards, query: "claudio dropdown").map(\.id) == ["project:1"])
    }

    @Test func filterByAppAloneKeepsTheDisplayOrder() {
        let cards = makeFilterFixture()

        #expect(ProjectCard.availableApps(in: cards) == ["claudio", "mema", "patatatube", "vvterm"])
        #expect(ProjectCard.filter(cards, app: nil).map(\.id) == cards.map(\.id))
        #expect(ProjectCard.filter(cards, app: "claudio").map(\.id) == ["project:1", "task:13"])
        #expect(ProjectCard.filter(cards, app: "vvterm").map(\.id) == ["review:31", "project:3"])
        #expect(ProjectCard.filter(cards, app: "patatatube").map(\.id) == ["question:21"])
    }

    @Test func filterCombinesSearchAndAppFilter() {
        let cards = makeFilterFixture()

        // "task" / "claudio" + query targeting only one claudio card.
        #expect(ProjectCard.filter(cards, query: "dropdown", app: "claudio").map(\.id) == ["project:1"])
        // Query matches a card in another app (vvterm), so combining with claudio yields nothing.
        #expect(ProjectCard.filter(cards, query: "keepalive", app: "claudio").isEmpty)
    }

    @Test func filterReturnsEmptyWhenNothingMatches() {
        let cards = makeFilterFixture()

        #expect(ProjectCard.filter(cards, query: "nonexistent-needle-xyz").isEmpty)
        #expect(ProjectCard.filter(cards, query: "nonexistent-needle-xyz", app: "claudio").isEmpty)
    }

    @Test func filterFallsBackToAllAppsWhenSelectedAppVanishes() {
        let cards = makeFilterFixture()

        // Selected app no longer has any card -> resolves to nil ("All apps").
        #expect(ProjectCard.resolvedAppFilter("deleted-app", in: cards) == nil)
        #expect(ProjectCard.resolvedAppFilter("claudio", in: cards) == "claudio")

        // Filtering with a vanished app returns all cards (or applies only the search query).
        #expect(ProjectCard.filter(cards, app: "deleted-app").map(\.id) == cards.map(\.id))
        #expect(ProjectCard.filter(cards, query: "keepalive", app: "deleted-app").map(\.id) == ["project:3"])
    }

    // MARK: - Project & Session Question Grouping

    @Test func projectQuestionsGroupIntoTheSingleProjectCard() throws {
        let project = Project(id: 70, app: "daisolar-crm", title: "Merged Thread", status: "active", createdAt: Date(timeIntervalSince1970: 10))
        let task = makeTask(1, app: "daisolar-crm", projectId: 70, title: "Merge threads", status: "running", created: 20, started: 30)
        let q1 = makeQuestion(101, sessionId: "orch-1", taskId: nil, projectId: 70, app: "daisolar-crm", text: "Show boundary between threads?", created: 40)
        let q2 = makeQuestion(102, sessionId: "orch-1", taskId: nil, projectId: 70, app: "daisolar-crm", text: "Move handed-off prospects?", created: 45)

        let cards = ProjectCardBuilder.build(
            projects: [project],
            tasks: [task],
            openQuestions: [q2, q1],
            reviews: []
        )

        #expect(cards.count == 1)
        let card = try #require(cards.first)
        #expect(card.id == "project:70")
        #expect(card.projectTitle == "Merged Thread")
        #expect(card.lastActivityAt == Date(timeIntervalSince1970: 45))
        #expect(card.pages.map(\.id) == ["question-project:70", "task:1"])

        let qPage = card.pages[0]
        #expect(qPage.stage == .question)
        #expect(qPage.stageLabel == "2 questions")
        #expect(qPage.title == "Show boundary between threads?")
        #expect(qPage.questions.map(\.id) == [101, 102])
        let expectedGroup = QuestionGroupRoute(scope: .project(70), title: "Merged Thread", questionIDs: [101, 102])
        #expect(qPage.cta == .answerQuestionGroup(expectedGroup))
        #expect(qPage.route == .questionGroup(expectedGroup))
        #expect(qPage.cta.title == "Answer")
        #expect(qPage.cta.emphasis == .prominent(.orange))

        // When only one project-level question remains, tapping goes straight to QuestionDetailView.
        let oneLeft = ProjectCardBuilder.build(
            projects: [project],
            tasks: [task],
            openQuestions: [q1],
            reviews: []
        )
        #expect(oneLeft.count == 1)
        let singlePage = oneLeft[0].pages[0]
        #expect(singlePage.id == "question-project:70")
        #expect(singlePage.stageLabel == "Question")
        #expect(singlePage.cta == .answerQuestion(q1))
        #expect(singlePage.route == .question(q1))
    }

    @Test func projectWithOnlyOpenQuestionsOrOrphanedTaskQuestionStillMakesOneProjectCard() throws {
        let project = Project(id: 71, app: "daisolar-crm", title: "Kapso Sync", status: "draft", createdAt: Date(timeIntervalSince1970: 10))
        // q1 has no task_id; q2 points to a task_id not in liveTasks, but carries project_id 71.
        let q1 = makeQuestion(201, sessionId: "orch-2", taskId: nil, projectId: 71, app: "daisolar-crm", text: "First question?", created: 50)
        let q2 = makeQuestion(202, sessionId: "orch-2", taskId: 999, projectId: 71, app: "daisolar-crm", text: "Second question?", created: 60)

        let cards = ProjectCardBuilder.build(
            projects: [project],
            tasks: [],
            openQuestions: [q1, q2],
            reviews: []
        )

        #expect(cards.count == 1)
        let card = try #require(cards.first)
        #expect(card.id == "project:71")
        #expect(card.projectTitle == "Kapso Sync")
        #expect(card.pages.count == 1)
        #expect(card.pages[0].id == "question-project:71")
        #expect(card.pages[0].questions.map(\.id) == [201, 202])
        #expect(card.pages[0].stageLabel == "2 questions")
    }

    @Test func tasklessProjectlessQuestionsShareOneCardPerSessionAndStaySeparateAcrossSessions() throws {
        let same1 = makeQuestion(301, sessionId: "sess-a", taskId: nil, projectId: nil, app: "daisolar-crm", text: "In the merged thread...", created: 100)
        let same2 = makeQuestion(302, sessionId: "sess-a", taskId: nil, projectId: nil, app: "daisolar-crm", text: "Handed-off prospects...", created: 110)
        let otherSession = makeQuestion(303, sessionId: "sess-b", taskId: nil, projectId: nil, app: "daisolar-crm", text: "Unrelated session?", created: 90)
        let empty1 = makeQuestion(304, sessionId: "", taskId: nil, projectId: nil, app: "daisolar-crm", text: "Empty session 1?", created: 80)
        let empty2 = makeQuestion(305, sessionId: "   ", taskId: nil, projectId: nil, app: "daisolar-crm", text: "Empty session 2?", created: 70)

        let cards = ProjectCardBuilder.build(
            projects: [],
            tasks: [],
            openQuestions: [same2, same1, otherSession, empty1, empty2],
            reviews: []
        )

        #expect(cards.map(\.id) == [
            "question:305",
            "question:304",
            "question:303",
            "question-session:sess-a",
        ])

        let grouped = try #require(cards.first { $0.id == "question-session:sess-a" })
        #expect(grouped.isStandalone)
        #expect(grouped.pages.count == 1)
        let page = grouped.pages[0]
        #expect(page.stage == .question)
        #expect(page.stageLabel == "2 questions")
        #expect(page.title == "In the merged thread...")
        #expect(page.questions.map(\.id) == [301, 302])
        let expectedGroup = QuestionGroupRoute(scope: .session("sess-a"), title: "daisolar-crm", questionIDs: [301, 302])
        #expect(page.cta == .answerQuestionGroup(expectedGroup))
        #expect(page.route == .questionGroup(expectedGroup))
        #expect(grouped.lastActivityAt == Date(timeIntervalSince1970: 110))
    }

    @Test func questionGroupRouteResolvesLiveOpenQuestionsForProjectAndSession() {
        let taskInProject = makeTask(10, projectId: 5, status: "running")
        let taskOtherProject = makeTask(11, projectId: 6, status: "running")

        let qDirect = makeQuestion(1, sessionId: "s1", taskId: nil, projectId: 5)
        let qViaTask = makeQuestion(2, sessionId: "s2", taskId: 10, projectId: nil)
        let qAnswered = makeQuestion(3, sessionId: "s1", taskId: nil, projectId: 5, status: "answered")
        let qOtherProject = makeQuestion(4, sessionId: "s3", taskId: 11, projectId: 6)
        let qSessA1 = makeQuestion(5, sessionId: "sess-x", taskId: nil, projectId: nil)
        let qSessA2 = makeQuestion(6, sessionId: "sess-x", taskId: nil, projectId: nil)
        let qSessB = makeQuestion(7, sessionId: "sess-y", taskId: nil, projectId: nil)

        let open = [qSessB, qSessA2, qViaTask, qDirect, qAnswered, qOtherProject, qSessA1]
        let tasks = [taskInProject, taskOtherProject]

        let projectRoute = QuestionGroupRoute(scope: .project(5), title: "P5")
        #expect(projectRoute.openQuestions(in: open, tasks: tasks).map(\.id) == [1, 2])

        let sessionRoute = QuestionGroupRoute(scope: .session("sess-x"), title: "App")
        #expect(sessionRoute.openQuestions(in: open, tasks: tasks).map(\.id) == [5, 6])
    }

    @Test func questionDecodesOptionalProjectIdForNewAndOlderServers() throws {
        let withProject = """
        {"id":1,"session_id":"s1","project_id":42,"machine":"pc","cwd":"/c/claudio","app":"claudio",
         "question":"Q?","header":"H","options":[],"multi_select":false,"summary":"","attention":"silent",
         "status":"open","stale":false,"created_at":"2026-12-30T10:00:00Z"}
        """
        let decodedNew = try JSON.decoder.decode(Question.self, from: Data(withProject.utf8))
        #expect(decodedNew.projectId == 42)

        let withoutProject = """
        {"id":2,"session_id":"s2","machine":"pc","cwd":"/c/claudio","app":"claudio",
         "question":"Q?","header":"H","options":[],"multi_select":false,"summary":"","attention":"silent",
         "status":"open","stale":false,"created_at":"2026-12-30T10:00:00Z"}
        """
        let decodedOld = try JSON.decoder.decode(Question.self, from: Data(withoutProject.utf8))
        #expect(decodedOld.projectId == nil)
    }

    @Test func quietFinishedLoopRunProjectIsLeftOutOfCards() {
        let t = Date(timeIntervalSince1970: 1_700_000_000)
        let quietProject = Project(
            id: 80, app: "server", title: "App updates", status: "done", approved: true, createdAt: t, loopId: 1
        )
        let quietRunTask = ClaudioTask(
            id: 450, app: "server", projectId: 80, projectTitle: "App updates",
            title: "App updates", prompt: "Check apps", status: "done",
            createdAt: t, completedAt: t.addingTimeInterval(60), loopId: 1, loopSlug: "app-updates"
        )
        // A normal project created by add_loop_task has no loopId and stays in Cards.
        let createdProject = Project(
            id: 81, app: "readitsoon", title: "Update readitsoon", status: "draft", approved: false, createdAt: t
        )
        let createdTask = ClaudioTask(
            id: 451, app: "readitsoon", projectId: 81, projectTitle: "Update readitsoon",
            title: "Update readitsoon", prompt: "Update rails", status: "draft",
            createdAt: t, actions: [TaskAction(trigger: "approve")]
        )

        let cards = ProjectCardBuilder.build(
            projects: [quietProject, createdProject],
            tasks: [quietRunTask, createdTask],
            openQuestions: [],
            reviews: []
        )
        #expect(cards.map(\.id) == ["project:81"])
    }

    @Test func activeNeedsReviewOrAttentionLoopRunProjectStaysInCards() {
        let t = Date(timeIntervalSince1970: 1_700_000_000)
        let runningProject = Project(
            id: 90, app: "server", title: "App updates", status: "active", approved: true, createdAt: t, loopId: 1
        )
        let runningTask = ClaudioTask(
            id: 460, app: "server", projectId: 90, title: "App updates", prompt: "Check",
            status: "running", createdAt: t, loopId: 1, loopSlug: "app-updates"
        )
        let reviewProject = Project(
            id: 91, app: "daisolar-chat", title: "Sentry", status: "done", approved: true, createdAt: t, loopId: 2
        )
        let doneWithReviewTask = ClaudioTask(
            id: 461, app: "daisolar-chat", projectId: 91, title: "Sentry", prompt: "Investigate",
            status: "done", createdAt: t, completedAt: t.addingTimeInterval(60), loopId: 2, loopSlug: "sentry"
        )
        let openReview = makeReview(7, app: "daisolar-chat", taskId: 461, title: "Investigation")

        let cards = ProjectCardBuilder.build(
            projects: [runningProject, reviewProject],
            tasks: [runningTask, doneWithReviewTask],
            openQuestions: [],
            reviews: [openReview]
        )
        #expect(Set(cards.map(\.id)) == Set(["project:90", "project:91"]))
    }

    @Test func synthesizedFallbackProjectPropagatesLoopIdAndHidesWhenQuietDone() {
        let t = Date(timeIntervalSince1970: 1_700_000_000)
        let quietRunTask = ClaudioTask(
            id: 470, app: "server", projectId: 95, projectTitle: "App updates",
            title: "App updates", prompt: "Check apps", status: "done",
            createdAt: t, completedAt: t.addingTimeInterval(30), loopId: 1, loopSlug: "app-updates"
        )
        // Older/fallback path where GET /api/projects is empty and projects are synthesized from tasks.
        let cards = ProjectCardBuilder.build(
            projects: [],
            tasks: [quietRunTask],
            openQuestions: [],
            reviews: []
        )
        #expect(cards.isEmpty)
    }
}
