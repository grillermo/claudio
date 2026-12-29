import Foundation
import Testing
import ClaudioCore

@Suite struct InboxOutlineTests {
    private static let reviewJSON = """
    {"id":1,"version":1,"app":"claudio","title":"Spec","summary":"","attention":"silent",
     "status":"open","annotation_count":0,"url":"http://h/r/1","created_at":"2026-12-28T10:00:00Z"}
    """

    private func task(
        _ id: Int64,
        app: String = "claudio",
        status: String = "draft",
        project: Int64? = nil,
        projectTitle: String? = nil,
        title: String = "",
        created: Double,
        started: Double? = nil
    ) -> ClaudioTask {
        ClaudioTask(
            id: id, app: app, projectId: project, projectTitle: projectTitle,
            title: title.isEmpty ? "T\(id)" : title, prompt: "p", status: status,
            createdAt: Date(timeIntervalSince1970: created),
            startedAt: started.map { Date(timeIntervalSince1970: $0) }
        )
    }

    private func question(_ id: Int64, task: Int64? = nil, app: String = "claudio", stale: Bool = false) -> Question {
        Question(
            id: id, sessionId: "s\(id)", taskId: task, machine: "pc", cwd: "/c/\(app)",
            app: app, question: "Q\(id)?", header: "H", options: [], multiSelect: false,
            summary: "", attention: "silent", status: "open", stale: stale, answer: nil,
            createdAt: Date(timeIntervalSince1970: Double(id)), answeredAt: nil
        )
    }

    private func review(_ id: Int64, app: String = "claudio", status: ReviewStatus = .open, created: Double) -> Review {
        var r = try! JSON.decoder.decode(Review.self, from: Data(Self.reviewJSON.utf8))
        r.id = id
        r.app = app
        r.title = "R\(id)"
        r.status = status
        r.createdAt = Date(timeIntervalSince1970: created)
        return r
    }

    @Test func statusGroupsAppearInSpecOrderAndEmptyGroupsAreOmitted() {
        let tasks = [
            task(1, status: "needs_review", created: 1),
            task(2, status: "running", created: 2, started: 2),
            task(3, status: "running", created: 3, started: 3),
            task(4, status: "completing", created: 4, started: 4),
            task(5, status: "draft", created: 5),
        ]
        let open = [
            question(10, task: 2),
            question(11, task: 2),
            question(12, task: nil),
        ]
        let reviews = [
            review(20, status: .open, created: 10),
            review(21, status: .decided, created: 20), // ignored
        ]
        let sections = InboxSections.group(open: open, tasks: tasks)
        let outline = InboxOutline(sections: sections, pendingReviews: reviews, projectName: { $0.projectTitle })

        #expect(outline.groups.map(\.status) == [
            .needsReview, .reviews, .waitingForAnswer, .otherQuestions, .running, .completing, .drafts,
        ])
        #expect(outline.groups.map(\.title) == [
            "Needs review", "Documents to review", "Waiting for your answer",
            "Other questions", "Running", "Completing", "Drafts",
        ])
        // Waiting for your answer counts tasks (1), not questions (2).
        #expect(outline.group(for: .waitingForAnswer)?.count == 1)
        #expect(!outline.isEmpty)

        // Empty inputs produce an empty outline.
        let empty = InboxOutline(
            sections: InboxSections.group(open: [], tasks: []),
            pendingReviews: [review(21, status: .decided, created: 20)],
            projectName: { _ in nil }
        )
        #expect(empty.isEmpty)
        #expect(empty.groups.isEmpty)
    }

    @Test func otherQuestionsIsTitledQuestionsWhenWaitingForAnswerIsEmpty() {
        let sections = InboxSections.group(open: [question(1, task: nil)], tasks: [])
        let outline = InboxOutline(sections: sections, pendingReviews: [], projectName: { _ in nil })
        #expect(outline.groups.map(\.status) == [.otherQuestions])
        #expect(outline.groups.first?.title == "Questions")
    }

    @Test func appsOrderByOldestItemAndDocumentsOrderNewestFirstInsideEachApp() {
        // Running & Completing: oldest startedAt first.
        let tasks = [
            task(1, app: "claudio", status: "running", created: 1, started: 50),
            task(2, app: "media-server", status: "running", created: 100, started: 10),
            task(3, app: "media-server", status: "running", created: 100, started: 30),
            task(4, app: "zeta", status: "completing", created: 1, started: 40),
            task(5, app: "alpha", status: "completing", created: 10, started: 20),
            // Waiting for your answer: oldest open question id first.
            task(6, app: "late-q", status: "running", created: 1),
            task(7, app: "early-q", status: "running", created: 99),
        ]
        let open = [
            question(20, task: 6, app: "late-q"),
            question(5, task: 7, app: "early-q"),
            question(30, task: nil, app: "q-late"),
            question(10, task: nil, app: "q-early"),
            question(40, task: nil, app: "q-early"),
        ]
        // Documents: "beta" has oldest doc (10) AND newest doc (30); "alpha" has (20).
        // Apps must order ["beta", "alpha"] by oldest doc, while items inside "beta" are newest first [30, 10].
        let reviews = [
            review(101, app: "alpha", status: .open, created: 20),
            review(102, app: "beta", status: .open, created: 10),
            review(103, app: "beta", status: .revising, created: 30),
        ]
        let sections = InboxSections.group(open: open, tasks: tasks)
        let outline = InboxOutline(sections: sections, pendingReviews: reviews, projectName: { _ in nil })

        let running = outline.group(for: .running)
        #expect(running?.apps.map(\.name) == ["media-server", "claudio"])
        #expect(running?.apps.first?.items.map(\.id) == ["task-2", "task-3"])
        #expect(running?.count == 3)

        let completing = outline.group(for: .completing)
        #expect(completing?.apps.map(\.name) == ["alpha", "zeta"])

        let waiting = outline.group(for: .waitingForAnswer)
        #expect(waiting?.apps.map(\.name) == ["early-q", "late-q"])

        let other = outline.group(for: .otherQuestions)
        #expect(other?.apps.map(\.name) == ["q-early", "q-late"])
        #expect(other?.apps.first?.items.map(\.id) == ["question-10", "question-40"])

        let docs = outline.group(for: .reviews)
        #expect(docs?.apps.map(\.name) == ["beta", "alpha"])
        #expect(docs?.apps.first?.items.map(\.id) == ["review-103", "review-102"])
    }

    @Test func draftsOfOneProjectStayTogetherAtTheirOldestDraftInsideEachApp() {
        let drafts = [
            task(1, app: "claudio", status: "draft", project: nil, created: 1),
            task(2, app: "claudio", status: "draft", project: 5, projectTitle: "Stats", created: 2),
            task(3, app: "claudio", status: "draft", project: 9, created: 3),
            task(4, app: "claudio", status: "draft", project: nil, created: 4),
            task(5, app: "claudio", status: "draft", project: 5, projectTitle: "Stats", created: 5),
            task(6, app: "claudio", status: "draft", project: 6, created: 6),
            task(7, app: "claudio", status: "draft", project: 6, created: 7),
            task(8, app: "vvterm", status: "draft", project: nil, created: 10),
        ]
        let sections = InboxSections.group(open: [], tasks: drafts)
        let outline = InboxOutline(sections: sections, pendingReviews: [], projectName: { $0.projectTitle })

        let group = outline.group(for: .drafts)
        #expect(group?.apps.map(\.name) == ["claudio", "vvterm"])
        #expect(group?.apps.first?.items.map(\.id) == [
            "task-1", "task-2", "task-5", "task-3", "task-4", "task-6", "task-7",
        ])
        #expect(group?.count == 8)
    }

    @Test func blankAppNamesGoIntoNoAppGroup() {
        let tasks = [
            task(1, app: "", status: "draft", created: 1),
            task(2, app: "   ", status: "draft", created: 2),
        ]
        let sections = InboxSections.group(open: [question(3, task: nil, app: " ")], tasks: tasks)
        let outline = InboxOutline(
            sections: sections,
            pendingReviews: [review(4, app: "", status: .open, created: 1)],
            projectName: { _ in nil }
        )

        let draftApp = outline.group(for: .drafts)?.apps.first
        #expect(draftApp?.name == InboxOutline.noAppName)
        #expect(draftApp?.key == InboxAppKey(status: .drafts, app: ""))
        #expect(draftApp?.count == 2)
        #expect(outline.group(for: .otherQuestions)?.apps.first?.name == "No app")
        #expect(outline.group(for: .reviews)?.apps.first?.name == "No app")
    }

    @Test func locateMatchesByTaskQuestionOrReviewIdAcrossRouteVariants() {
        let tasks = [
            task(10, app: "claudio", status: "running", created: 1),
            task(20, app: "media-server", status: "completing", created: 2),
        ]
        let qTask = question(1, task: 10, app: "claudio")
        let qLoose = question(2, task: nil, app: "vvterm", stale: false)
        let qLooseStale = question(2, task: nil, app: "vvterm", stale: true)
        let doc = review(42, app: "claudio", status: .open, created: 5)

        let sections = InboxSections.group(open: [qTask, qLooseStale], tasks: tasks)
        let outline = InboxOutline(sections: sections, pendingReviews: [doc], projectName: { _ in nil })

        // Task 10 is in Waiting for your answer (.task(10)), matched by both .task(10) and .taskDetail(10).
        let expectedWaiting = InboxOutline.Location(
            itemID: "task-10",
            appKey: InboxAppKey(status: .waitingForAnswer, app: "claudio"),
            rowRoute: .task(10)
        )
        #expect(outline.locate(.task(10)) == expectedWaiting)
        #expect(outline.locate(.taskDetail(10)) == expectedWaiting)

        // Task 20 is in Completing (.taskDetail(20)), matched by both .taskDetail(20) and .task(20).
        let expectedCompleting = InboxOutline.Location(
            itemID: "task-20",
            appKey: InboxAppKey(status: .completing, app: "media-server"),
            rowRoute: .taskDetail(20)
        )
        #expect(outline.locate(.taskDetail(20)) == expectedCompleting)
        #expect(outline.locate(.task(20)) == expectedCompleting)

        // Taskless question matches by id even when its stale flag changed.
        #expect(outline.locate(.question(qLoose)) == InboxOutline.Location(
            itemID: "question-2",
            appKey: InboxAppKey(status: .otherQuestions, app: "vvterm"),
            rowRoute: .question(qLooseStale)
        ))

        // Document matches by review id.
        #expect(outline.locate(.review(42)) == InboxOutline.Location(
            itemID: "review-42",
            appKey: InboxAppKey(status: .reviews, app: "claudio"),
            rowRoute: .review(42)
        ))

        #expect(outline.lists(.taskDetail(10)))
        #expect(outline.lists(.review(42)))
        #expect(outline.locate(.taskDetail(999)) == nil)
        #expect(outline.locate(.review(999)) == nil)
        #expect(outline.locate(nil) == nil)
    }

    @Test func outlineItemExposesHeadingAndTagsUsingProjectLookup() {
        let deploy = ClaudioTask(
            id: 7, app: "media-server", projectId: 3, kind: "deploy",
            title: "Integrate, deploy and notify", prompt: "Ship it.",
            status: "completing", forced: true
        )
        let sections = InboxSections.group(open: [], tasks: [deploy])
        let outline = InboxOutline(sections: sections, pendingReviews: []) { task in
            task.projectId == 3 ? "Tele playback" : nil
        }

        let item = outline.group(for: .completing)?.apps.first?.items.first
        #expect(item?.heading == TaskDisplay.InboxHeading(project: "Tele playback", title: "Deploy"))
        #expect(item?.tags == [
            InboxTag(kind: .forced, text: "Forced", tone: .orange, icon: .symbol("bolt.fill")),
        ])
    }

    @Test func statusDefaultExpansionAndForItemAcrossPayloads() {
        #expect(InboxOutline().isEmpty)
        #expect(InboxStatus.needsReview.defaultExpansion == .allOpen)
        #expect(InboxStatus.reviews.defaultExpansion == .allOpen)
        #expect(InboxStatus.waitingForAnswer.defaultExpansion == .allOpen)
        #expect(InboxStatus.otherQuestions.defaultExpansion == .allOpen)
        #expect(InboxStatus.running.defaultExpansion == .allClosed)
        #expect(InboxStatus.completing.defaultExpansion == .firstOpen)
        #expect(InboxStatus.drafts.defaultExpansion == .firstOpen)

        let runningTask = ClaudioTask(
            id: 1, app: "claudio", title: "Work", prompt: "p", status: "running", forced: true
        )
        let qForTask = question(10, task: 1)
        let taskGroup = InboxTaskGroup(taskId: 1, task: runningTask, questions: [qForTask])
        let looseQuestion = question(11, task: nil, stale: true)
        let doc = review(20, status: .open, created: 1)

        let taskItem = InboxOutlineItem(status: .running, payload: .task(runningTask, projectTitle: "Core"))
        let groupItem = InboxOutlineItem(status: .waitingForAnswer, payload: .taskGroup(taskGroup, projectTitle: "Core"))
        let questionItem = InboxOutlineItem(status: .otherQuestions, payload: .question(looseQuestion))
        let reviewItem = InboxOutlineItem(status: .reviews, payload: .review(doc))

        #expect(taskItem.heading == TaskDisplay.InboxHeading(project: "Core", title: "Work"))
        #expect(groupItem.heading == TaskDisplay.InboxHeading(project: "Core", title: "Work"))
        #expect(questionItem.heading == TaskDisplay.InboxHeading(project: nil, title: "Q11?"))
        #expect(reviewItem.heading == TaskDisplay.InboxHeading(project: nil, title: "R20"))

        #expect(InboxTags.forItem(taskItem) == InboxTags.forTask(runningTask))
        #expect(InboxTags.forItem(groupItem) == InboxTags.forTaskGroup(taskGroup))
        #expect(InboxTags.forItem(questionItem) == InboxTags.forQuestion(looseQuestion))
        #expect(InboxTags.forItem(reviewItem) == InboxTags.forReview(doc))
        #expect(groupItem.tags == InboxTags.forItem(groupItem))
    }

    @Test func waitingForAnswerFallsBackToQuestionAppWhenTaskAppIsBlank() {
        let blankAppTask = task(1, app: "   ", status: "running", created: 1)
        let q = question(10, task: 1, app: "vvterm")
        let sections = InboxSections.group(open: [q], tasks: [blankAppTask])
        let outline = InboxOutline(sections: sections, pendingReviews: [], projectName: { _ in nil })

        let waitingApp = outline.group(for: .waitingForAnswer)?.apps.first
        #expect(waitingApp?.name == "vvterm")
        #expect(waitingApp?.key == InboxAppKey(status: .waitingForAnswer, app: "vvterm"))
    }
}
