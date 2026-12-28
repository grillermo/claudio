import Foundation
import Testing
@testable import ClaudioCore

private func draft(
    _ id: Int64, order: Int64? = nil, placing: Bool = false, status: String = "draft",
    needed: Bool = true, project: Int64? = nil
) -> ClaudioTask {
    ClaudioTask(id: id, app: id.isMultiple(of: 2) ? "even" : "odd", projectId: project, prompt: "p", status: status,
                orchestratorNeeded: needed, prevStatus: status == "on_hold" ? "draft" : nil,
                displayStatus: status == "on_hold" ? "draft" : status, placementOrder: order, beingPlaced: placing)
}

@Test func placementFieldsDecodeAndDefaultForAnOlderServer() throws {
    let with = #"{"id":1,"app":"a","prompt":"p","status":"draft","created_at":"2026-12-27T10:00:00Z","placement_order":7,"being_placed":true}"#
    let without = with.replacingOccurrences(of: #","placement_order":7,"being_placed":true"#, with: "")
    let new = try JSON.decoder.decode(ClaudioTask.self, from: Data(with.utf8))
    #expect(new.placementOrder == 7 && new.beingPlaced)
    let old = try JSON.decoder.decode(ClaudioTask.self, from: Data(without.utf8))
    #expect(old.placementOrder == nil && !old.beingPlaced)
}

@Test func placementQueueListsOnlyDraftsThatWaitForAPass() {
    let tasks = [
        draft(1, order: 3), draft(2, order: 1), draft(3, order: 2),
        draft(4, status: "on_hold"),
        draft(5, needed: false),  // the orchestrator gave up on it
        draft(6, project: 9),
        draft(7, status: "queued"),
        draft(1, order: 3),
    ]
    #expect(PlacementQueue.select(from: tasks).map(\.id) == [2, 3, 1])
    #expect(PlacementQueue.select(from: []).isEmpty)
    // None of them is a queued task.
    #expect(QueuedTasks.select(from: tasks).map(\.id) == [7])
}

@Test func theDraftBeingPlacedStaysOnTop() {
    let tasks = [draft(1, order: 1), draft(2, order: 2), draft(3, order: 3, placing: true)]
    #expect(PlacementQueue.select(from: tasks).map(\.id) == [3, 1, 2])
    #expect(PlacementQueue.select(from: tasks, order: [2, 1]).map(\.id) == [3, 2, 1])
}

@Test func aDraggedPlacementOrderShowsAtOnceWithNewDraftsAfterIt() {
    let tasks = [draft(1, order: 1), draft(2, order: 2), draft(3, order: 3), draft(4, order: 4)]
    #expect(PlacementQueue.select(from: tasks, order: [9, 3, 1, 2]).map(\.id) == [3, 1, 2, 4])
}

@Test func movingDraftsGivesTheNewPlacementOrder() {
    let tasks = [draft(1, order: 1), draft(2, order: 2), draft(3, order: 3)]
    #expect(PlacementQueue.order(of: tasks, moving: [2], to: 0) == [3, 1, 2])
    #expect(PlacementQueue.order(of: tasks, moving: [1], to: 2) == nil)
    #expect(PlacementQueue.order(of: tasks, moving: [3], to: 0) == nil)

    // The one being placed is not sent, and dropping a row above it only puts that row first.
    let placing = [draft(1, order: 1, placing: true), draft(2, order: 2), draft(3, order: 3)]
    #expect(PlacementQueue.order(of: placing, moving: [2], to: 0) == [3, 2])
    #expect(PlacementQueue.order(of: placing, moving: [2], to: 1) == [3, 2])
    #expect(PlacementQueue.order(of: placing, moving: [1], to: 0) == nil)
}

@Test func placementCanBeReorderedOnlyWhereTheServerKeepsAnOrder() {
    #expect(PlacementQueue.canReorder([draft(1, order: 1), draft(2, order: 2)]))
    #expect(!PlacementQueue.canReorder([draft(1, order: 1)]))
    #expect(!PlacementQueue.canReorder([draft(1, order: 1, placing: true), draft(2, order: 2)]))
    // An older server: still listed, the oldest first.
    let old = [draft(2), draft(1)]
    #expect(!PlacementQueue.canReorder(old))
    #expect(PlacementQueue.select(from: old).map(\.id) == [1, 2])
}

@Test func openingAWaitingDraftKeepsItSelectedWhileItsRowIsGone() {
    let tasks = [draft(1, order: 1), draft(2, status: "on_hold"), draft(3, project: 9)]
    let held = InboxRoute.taskDetail(2)
    #expect(PlacementQueue.selection(from: held, to: nil, in: tasks) == held)
    #expect(PlacementQueue.selection(from: held, to: .taskDetail(1), in: tasks) == .taskDetail(1))
    // Listed, placed, or gone: the list's own report stands.
    #expect(PlacementQueue.selection(from: .taskDetail(1), to: nil, in: tasks) == nil)
    #expect(PlacementQueue.selection(from: .taskDetail(3), to: nil, in: tasks) == nil)
    #expect(PlacementQueue.selection(from: .taskDetail(8), to: nil, in: tasks) == nil)
}
