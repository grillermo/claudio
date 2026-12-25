import Foundation
import Testing
import ClaudioCore

private func draft(
    _ id: Int64, app: String = "claudio", project: Int64? = nil, title: String? = nil, created: Double, canApprove: Bool = true
) -> ClaudioTask {
    ClaudioTask(
        id: id, app: app, projectId: project, projectTitle: title, title: "T\(id)", prompt: "p",
        status: "draft",
        createdAt: Date(timeIntervalSince1970: created),
        actions: canApprove ? [TaskAction(trigger: TaskDisplay.approveTrigger)] : []
    )
}

private func sections(_ tasks: [ClaudioTask]) -> [DraftSection] {
    DraftGrouping.sections(tasks) { $0.projectTitle }
}

@Test func noDraftsMakeNoSections() {
    #expect(sections([]).isEmpty)
}

@Test func draftsWithoutAProjectShareOnePlainSection() {
    let s = sections([draft(2, created: 2), draft(1, created: 1)])
    #expect(s.map { $0.tasks.map(\.id) } == [[1, 2]])
    #expect(s.first?.project == nil)
    #expect(s.first?.canApproveProject == false)
    #expect(s.first?.showsAppOnRows == true)
}

@Test func aSingleDraftOfAProjectStaysPlain() {
    let s = sections([draft(1, project: 5, created: 1), draft(2, project: 6, created: 2), draft(3, created: 3)])
    #expect(s.map { $0.tasks.map(\.id) } == [[1, 2, 3]])
    #expect(s.allSatisfy { $0.project == nil })
}

@Test func eachProjectWithSeveralDraftsGetsItsOwnSectionOldestFirst() {
    let s = sections([
        draft(4, app: "vvterm", project: 6, title: "Beta", created: 4),
        draft(3, app: "disk-space-differ", project: 5, title: "Alpha", created: 3),
        draft(2, app: "vvterm", project: 6, title: "Beta", created: 2),
        draft(1, app: "disk-space-differ", project: 5, title: "Alpha", created: 1),
    ])
    #expect(s.map { $0.tasks.map(\.id) } == [[1, 3], [2, 4]])
    #expect(s.map { $0.project?.id } == [5, 6])
    #expect(s.map { $0.project?.title } == ["Alpha", "Beta"])
    #expect(s.map { $0.project?.app } == ["disk-space-differ", "vvterm"])
    #expect(s.map { $0.project?.headerTitle } == ["disk-space-differ · Alpha", "vvterm · Beta"])
    #expect(s.map(\.showsAppOnRows) == [false, false])
}

@Test func blankAppInDraftGroupOmitsPrefixAndKeepsAppOnRows() {
    let s = sections([
        draft(1, app: "  ", project: 5, title: "Alpha", created: 1),
        draft(2, app: "", project: 5, title: "Alpha", created: 2),
    ])
    #expect(s.first?.project?.headerTitle == "Alpha")
    #expect(s.first?.showsAppOnRows == true)
}

@Test func groupsAndPlainRowsAreOrderedByTheirOldestDraft() {
    let s = sections([
        draft(1, created: 1),
        draft(2, project: 5, created: 2),
        draft(3, project: 9, created: 3),
        draft(4, created: 4),
        draft(5, project: 5, created: 5),
        draft(6, created: 6),
        draft(7, project: 6, created: 7),
        draft(8, project: 6, created: 7),
        draft(9, created: 9),
    ])
    #expect(s.map { $0.tasks.map(\.id) } == [[1], [2, 5], [3, 4, 6], [7, 8], [9]])
    #expect(s.map { $0.project?.id } == [nil, 5, nil, 6, nil])
    #expect(Set(s.map(\.id)).count == s.count)
}

@Test func aGroupIsNamedByTheFirstNameFoundElseByItsProjectNumber() {
    let named = sections([draft(1, project: 5, created: 1), draft(2, project: 5, title: "Alpha", created: 2)])
    #expect(named.first?.project?.title == "Alpha")
    let unnamed = sections([draft(1, project: 5, created: 1), draft(2, project: 5, created: 2)])
    #expect(unnamed.first?.project?.title == "Project #5")
}

@Test func aGroupIsApprovableWhenAnyOfItsDraftsIs() {
    let one = sections([
        draft(1, project: 5, created: 1, canApprove: false), draft(2, project: 5, created: 2),
    ])
    #expect(one.first?.canApproveProject == true)
    let none = sections([
        draft(1, project: 5, created: 1, canApprove: false),
        draft(2, project: 5, created: 2, canApprove: false),
    ])
    #expect(none.first?.project?.id == 5)
    #expect(none.first?.canApproveProject == false)
}
