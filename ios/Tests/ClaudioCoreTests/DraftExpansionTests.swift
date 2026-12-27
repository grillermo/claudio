import Foundation
import Testing
import ClaudioCore

private func draft(_ id: Int64, project: Int64? = nil) -> ClaudioTask {
    ClaudioTask(
        id: id, app: "claudio", projectId: project, title: "T\(id)", prompt: "p", status: "draft",
        createdAt: Date(timeIntervalSince1970: Double(id))
    )
}

private func sections(_ tasks: [ClaudioTask]) -> [DraftSection] {
    DraftGrouping.sections(tasks) { _ in nil }
}

/// Projects 5 (tasks 1, 2) and 6 (tasks 3, 4), then plain draft 9.
private let listed = sections([
    draft(1, project: 5), draft(2, project: 5), draft(3, project: 6), draft(4, project: 6), draft(9),
])

private func visible(_ e: DraftExpansion, _ s: [DraftSection] = listed) -> [[Int64]] {
    s.map { e.visibleTasks(in: $0).map(\.id) }
}

@Test func projectSectionsStartCollapsedAndPlainDraftsShow() {
    #expect(visible(DraftExpansion()) == [[], [], [9]])
}

@Test func togglingOpensAndClosesOneProject() {
    var e = DraftExpansion()
    e.toggle(projectID: 5)
    #expect(visible(e) == [[1, 2], [], [9]])
    e.toggle(projectID: 5)
    #expect(visible(e) == [[], [], [9]])
}

@Test func anExpandedProjectStaysOpenWhenItsDraftsChange() {
    var e = DraftExpansion()
    e.toggle(projectID: 5)
    #expect(visible(e, sections([draft(2, project: 5), draft(7, project: 5)])) == [[2, 7]])
}

@Test func selectingADraftRevealsItUntilTheUserCollapsesIt() {
    var e = DraftExpansion()
    let selected = DraftExpansion.draft(for: .taskDetail(3), in: listed)
    #expect(selected == .init(taskID: 3, projectID: 6))
    e.reveal(selected)
    #expect(visible(e) == [[], [3, 4], [9]])
    e.toggle(projectID: 6)
    e.reveal(selected)
    #expect(!e.isExpanded(projectID: 6))
    // Selected again after something else: revealed again.
    e.reveal(nil)
    e.reveal(selected)
    #expect(e.isExpanded(projectID: 6))
}

@Test func onlyDraftsInProjectSectionsAreRevealed() {
    #expect(DraftExpansion.draft(for: .task(1), in: listed)?.projectID == 5)
    #expect(DraftExpansion.draft(for: .taskDetail(9), in: listed) == nil)
    #expect(DraftExpansion.draft(for: .taskDetail(77), in: listed) == nil)
    #expect(DraftExpansion.draft(for: .review(1), in: listed) == nil)
    #expect(DraftExpansion.draft(for: nil, in: listed) == nil)
}

@Test func collapsingAroundTheSelectedDraftKeepsTheSelection() {
    var e = DraftExpansion()
    #expect(e.selection(from: .taskDetail(1), to: nil, in: listed) == .taskDetail(1))
    #expect(e.selection(from: .taskDetail(1), to: .taskDetail(9), in: listed) == .taskDetail(9))
    #expect(e.selection(from: .taskDetail(9), to: nil, in: listed) == nil)
    e.toggle(projectID: 5)
    #expect(e.selection(from: .taskDetail(1), to: nil, in: listed) == nil)
}
