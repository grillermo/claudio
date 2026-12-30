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
}
