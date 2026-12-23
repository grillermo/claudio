import Foundation
import Testing
import ClaudioCore

private func done(_ id: Int64, at seconds: Double, title: String = "") -> ClaudioTask {
    ClaudioTask(id: id, app: "claudio", title: title.isEmpty ? "T\(id)" : title, prompt: "p", status: "done",
                completedAt: Date(timeIntervalSince1970: seconds))
}

private func answered(_ id: Int64, at seconds: Double?, status: String = "answered", text: String = "") -> Question {
    Question(id: id, sessionId: "s\(id)", machine: "pc", cwd: "/c/claudio", app: "claudio",
             question: text.isEmpty ? "Q\(id)?" : text, header: "H", options: [], multiSelect: false, summary: "",
             attention: "silent", status: status, stale: false, answer: nil,
             createdAt: Date(timeIntervalSince1970: 1), answeredAt: seconds.map { Date(timeIntervalSince1970: $0) })
}

private func review(_ id: Int64, at seconds: Double?, status: ReviewStatus = .decided, title: String = "") -> Review {
    var r = try! JSON.decoder.decode(Review.self, from: Data(ReviewModelTests.listJSON.utf8))
    r.id = id
    r.status = status
    r.title = title.isEmpty ? "Doc \(id)" : title
    r.createdAt = Date(timeIntervalSince1970: 2)
    r.decidedAt = seconds.map { Date(timeIntervalSince1970: $0) }
    return r
}

// MARK: stored value

@Test func completedFilterDecodesItsStoredValueAndFallsBackToAll() {
    #expect(CompletedFilter(stored: "tasks") == .tasks)
    #expect(CompletedFilter(stored: "questions") == .questions)
    #expect(CompletedFilter(stored: "documents") == .documents)
    #expect(CompletedFilter(stored: "all") == .all)
    #expect(CompletedFilter(stored: "reviews") == .all)
    #expect(CompletedFilter(stored: "") == .all)
    #expect(CompletedFilter(stored: nil) == .all)
    #expect(CompletedFilter.storageKey == "completedFilter")
    #expect(CompletedFilter.allCases.map(\.title) == ["All", "Tasks", "Questions", "Documents"])
}

// MARK: selection

@Test func eachFilterShowsOnlyItsKind() {
    let tasks = [done(1, at: 50)]
    let qs = [answered(2, at: 40), answered(3, at: nil, status: "open")]
    let rs = [review(4, at: 30), review(5, at: 20, status: .superseded), review(6, at: nil, status: .open), review(7, at: nil, status: .revising)]
    func ids(_ f: CompletedFilter) -> [String] {
        CompletedList.items(filter: f, tasks: tasks, tasksHaveMore: false, questions: qs, reviews: rs).map(\.id)
    }
    #expect(ids(.tasks) == ["task-1"])
    #expect(ids(.questions) == ["question-2"])
    #expect(ids(.documents) == ["review-4", "review-5"])
    #expect(ids(.all) == ["task-1", "question-2", "review-4", "review-5"])
}

// MARK: mixed ordering

@Test func allMixesKindsNewestFirstByFinishTime() {
    let items = CompletedList.items(
        filter: .all,
        tasks: [done(1, at: 100), done(2, at: 40)],
        tasksHaveMore: false,
        questions: [answered(3, at: 70), answered(4, at: 10)],
        reviews: [review(5, at: 90), review(6, at: nil)] // undecided superseded falls back to created_at (2)
    )
    #expect(items.map(\.id) == ["task-1", "review-5", "question-3", "task-2", "question-4", "review-6"])
}

@Test func allBreaksDateTiesTasksThenQuestionsThenReviews() {
    let items = CompletedList.items(
        filter: .all, tasks: [done(1, at: 50)], tasksHaveMore: false,
        questions: [answered(2, at: 50)], reviews: [review(3, at: 50)]
    )
    #expect(items.map(\.id) == ["task-1", "question-2", "review-3"])
}

@Test func allHoldsBackItemsOlderThanTheLoadedTasksWhileMorePagesRemain() {
    let tasks = [done(1, at: 100), done(2, at: 50)]
    let qs = [answered(3, at: 70), answered(4, at: 10)]
    let rs = [review(5, at: 50), review(6, at: 5)]
    let paging = CompletedList.items(filter: .all, tasks: tasks, tasksHaveMore: true, questions: qs, reviews: rs)
    #expect(paging.map(\.id) == ["task-1", "question-3", "task-2", "review-5"])
    let all = CompletedList.items(filter: .all, tasks: tasks, tasksHaveMore: false, questions: qs, reviews: rs)
    #expect(all.map(\.id) == ["task-1", "question-3", "task-2", "review-5", "question-4", "review-6"])
    // Only All waits on task pages.
    let onlyQuestions = CompletedList.items(filter: .questions, tasks: tasks, tasksHaveMore: true, questions: qs, reviews: rs)
    #expect(onlyQuestions.map(\.id) == ["question-3", "question-4"])
}

@Test func allShowsEverythingElseBeforeTheFirstTaskPage() {
    let items = CompletedList.items(
        filter: .all, tasks: [], tasksHaveMore: true,
        questions: [answered(3, at: 70)], reviews: [review(5, at: 90)]
    )
    #expect(items.map(\.id) == ["review-5", "question-3"])
}

@Test func tasksKeepTheFeedOrder() {
    let items = CompletedList.items(filter: .tasks, tasks: [done(2, at: 10), done(1, at: 90)], tasksHaveMore: true,
                                    questions: [answered(3, at: 50)], reviews: [])
    #expect(items.map(\.id) == ["task-2", "task-1"])
}

// MARK: empty cases

@Test func emptyInputsGiveEmptyLists() {
    for f in CompletedFilter.allCases {
        #expect(CompletedList.items(filter: f, tasks: [], tasksHaveMore: false, questions: [], reviews: []).isEmpty)
    }
    // Only open items: nothing to show.
    #expect(CompletedList.items(filter: .all, tasks: [], tasksHaveMore: false,
                                questions: [answered(1, at: nil, status: "open")],
                                reviews: [review(2, at: nil, status: .open)]).isEmpty)
    #expect(CompletedFilter.questions.emptyTitle(searching: false) == "No answered questions")
    #expect(CompletedFilter.documents.emptyTitle(searching: false) == "No reviewed documents")
    #expect(CompletedFilter.tasks.emptyTitle(searching: false) == "No completed tasks")
    #expect(CompletedFilter.all.emptyTitle(searching: false) == "Nothing completed yet")
    #expect(CompletedFilter.all.emptyTitle(searching: true) == "No matches")
}

// MARK: search

@Test func searchMatchesQuestionsAndReviewsLocallyAndKeepsTaskRanking() {
    let tasks = [done(1, at: 10, title: "Deploy fix"), done(2, at: 90, title: "Deploy api")]
    let qs = [answered(3, at: 70, text: "Should the déploy wait?"), answered(4, at: 80, text: "Other")]
    let rs = [review(5, at: 60, title: "Deploy spec"), review(6, at: 95, title: "Unrelated")]
    let all = CompletedList.items(filter: .all, tasks: tasks, tasksHaveMore: true, questions: qs, reviews: rs, query: "  DEPLOY ")
    #expect(all.map(\.id) == ["question-3", "review-5", "task-1", "task-2"])
    let q = CompletedList.items(filter: .questions, tasks: tasks, tasksHaveMore: true, questions: qs, reviews: rs, query: "deploy")
    #expect(q.map(\.id) == ["question-3"])
    let d = CompletedList.items(filter: .documents, tasks: tasks, tasksHaveMore: true, questions: qs, reviews: rs, query: "#6")
    #expect(d.map(\.id) == ["review-6"])
    let none = CompletedList.items(filter: .documents, tasks: tasks, tasksHaveMore: false, questions: qs, reviews: rs, query: "zzz")
    #expect(none.isEmpty)
}

@Test func matchersNeedEveryWord() {
    #expect(CompletedList.matches(answered(1, at: 1, text: "Merge the branch?"), query: "merge branch"))
    #expect(!CompletedList.matches(answered(1, at: 1, text: "Merge the branch?"), query: "merge tag"))
    #expect(!CompletedList.matches(answered(1, at: 1), query: "   "))
    #expect(CompletedList.matches(review(2, at: 1, title: "Async review"), query: "async"))
}
