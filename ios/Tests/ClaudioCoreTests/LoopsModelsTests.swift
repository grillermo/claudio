import Foundation
import Testing
import ClaudioCore

@Suite struct LoopsModelsTests {
    @Test func decodesScheduledLoopAndDetailWithTasksAndSkippedTasks() throws {
        let json = """
        {
          "id": 1,
          "slug": "app-updates",
          "name": "App updates",
          "enabled": true,
          "trigger": "schedule",
          "schedule": {"kind": "daily", "hour": 9, "minute": 0},
          "app": "server",
          "prompt": "Find apps that need updating",
          "placeholders": [],
          "model": "sonnet",
          "task_model": "sonnet",
          "next_run_at": "2027-01-02T09:00:00-06:00",
          "last_run": {
            "id": 12,
            "status": "started",
            "task_id": 450,
            "task_status": "done",
            "created_at": "2027-01-01T09:00:00-06:00"
          },
          "created_at": "2027-01-01T08:00:00-06:00",
          "updated_at": "2027-01-01T08:00:00-06:00",
          "runs": [
            {
              "id": 12,
              "loop_id": 1,
              "cause": "schedule",
              "scheduled_at": "2027-01-01T09:00:00-06:00",
              "status": "started",
              "task_id": 450,
              "task_status": "done",
              "task_summary": "31 apps checked, 2 tasks created\\nDetails below",
              "tasks": [
                {
                  "id": 3,
                  "task_id": 451,
                  "deploy_task_id": 452,
                  "app": "readitsoon",
                  "title": "Update readitsoon",
                  "subject": "readitsoon",
                  "fingerprint": "rails@8.1.2",
                  "task_status": "queued",
                  "deploy_status": "queued",
                  "created_at": "2027-01-01T09:03:00-06:00"
                }
              ],
              "skipped_tasks": [
                {
                  "id": 4,
                  "app": "mema",
                  "title": "Update mema",
                  "subject": "mema",
                  "fingerprint": "nokogiri@1.18.4",
                  "prior_task_id": 410,
                  "needs_approval": true,
                  "approval_reason": "Major version update",
                  "created_at": "2027-01-01T09:04:00-06:00"
                }
              ],
              "created_at": "2027-01-01T09:00:00-06:00",
              "started_at": "2027-01-01T09:00:00-06:00"
            }
          ]
        }
        """

        let detail = try JSON.decoder.decode(LoopDetail.self, from: Data(json.utf8))
        #expect(detail.loop.id == 1)
        #expect(detail.loop.slug == "app-updates")
        #expect(detail.loop.trigger == .schedule)
        #expect(detail.loop.schedule == LoopSchedule(kind: .daily, hour: 9, minute: 0))
        #expect(detail.loop.model == "sonnet")
        #expect(detail.loop.taskModel == "sonnet")
        #expect(detail.loop.lastRun?.taskId == 450)
        #expect(detail.loop.openRun == nil)
        #expect(detail.runs.count == 1)

        let run = detail.runs[0]
        #expect(run.id == 12)
        #expect(run.cause == "schedule")
        #expect(run.tasks.count == 1)
        #expect(run.tasks[0].taskId == 451)
        #expect(run.tasks[0].deployTaskId == 452)
        #expect(run.skippedTasks.count == 1)
        #expect(run.skippedTasks[0].id == 4)
        #expect(run.skippedTasks[0].priorTaskId == 410)
        #expect(run.skippedTasks[0].needsApproval)
        #expect(run.skippedTasks[0].approvalReason == "Major version update")
    }

    @Test func decodesEventLoopServerEventsConflictAndCreateAnywayResponse() throws {
        let updatedJSON = """
        {
          "type": "loop.updated",
          "loop": {
            "id": 2,
            "slug": "sentry-investigations",
            "name": "Sentry investigations",
            "enabled": true,
            "trigger": "event",
            "app": "daisolar-chat",
            "prompt": "Investigate {{issue_id}}",
            "placeholders": ["issue_id"],
            "created_at": "2027-01-01T08:00:00Z",
            "updated_at": "2027-01-01T08:00:00Z"
          }
        }
        """
        let updated = try JSON.decoder.decode(ServerEvent.self, from: Data(updatedJSON.utf8))
        #expect(updated.type == "loop.updated")
        #expect(updated.loop?.slug == "sentry-investigations")
        #expect(updated.loop?.placeholders == ["issue_id"])
        #expect(updated.loop?.model == "")
        #expect(updated.loop?.isDeleted == false)

        let deletedJSON = """
        {
          "type": "loop.deleted",
          "loop": {
            "id": 2,
            "slug": "sentry-investigations",
            "name": "Sentry investigations",
            "enabled": true,
            "trigger": "event",
            "app": "daisolar-chat",
            "prompt": "Investigate {{issue_id}}",
            "placeholders": ["issue_id"],
            "created_at": "2027-01-01T08:00:00Z",
            "updated_at": "2027-01-01T08:00:00Z",
            "deleted_at": "2027-01-01T10:00:00Z"
          }
        }
        """
        let deleted = try JSON.decoder.decode(ServerEvent.self, from: Data(deletedJSON.utf8))
        #expect(deleted.type == "loop.deleted")
        #expect(deleted.loop?.isDeleted == true)

        let conflictJSON = #"{"error":"a run is already open","open_run_id":14,"open_task_id":460}"#
        let conflict = try JSON.decoder.decode(LoopOpenConflict.self, from: Data(conflictJSON.utf8))
        #expect(conflict.openRunId == 14)
        #expect(conflict.openTaskId == 460)

        let anywayJSON = #"{"result":"created","task_id":500,"deploy_task_id":501,"project_id":99,"message":"Created task #500."}"#
        let anyway = try JSON.decoder.decode(AddLoopTaskResponse.self, from: Data(anywayJSON.utf8))
        #expect(anyway.result == "created")
        #expect(anyway.taskId == 500)
        #expect(anyway.deployTaskId == 501)
    }

    @Test func decodesLoopFieldsOnTaskAndProjectAndLeavesOlderPayloadsWorking() throws {
        let taskJSON = """
        {
          "id": 450,
          "app": "server",
          "project_id": 80,
          "title": "App updates",
          "prompt": "Check apps",
          "status": "done",
          "model": "sonnet",
          "effort": "medium",
          "loop_id": 1,
          "loop_slug": "app-updates",
          "created_at": "2027-01-01T09:00:00Z"
        }
        """
        let task = try JSON.decoder.decode(ClaudioTask.self, from: Data(taskJSON.utf8))
        #expect(task.model == "sonnet")
        #expect(task.effort == "medium")
        #expect(task.loopId == 1)
        #expect(task.loopSlug == "app-updates")
        #expect(task.isLoopRun)

        let plainTaskJSON = """
        {
          "id": 451,
          "app": "readitsoon",
          "title": "Regular task",
          "prompt": "Do work",
          "status": "queued",
          "created_at": "2027-01-01T09:00:00Z"
        }
        """
        let plainTask = try JSON.decoder.decode(ClaudioTask.self, from: Data(plainTaskJSON.utf8))
        #expect(plainTask.loopId == nil)
        #expect(plainTask.loopSlug == nil)
        #expect(!plainTask.isLoopRun)

        let projectJSON = """
        {
          "id": 80,
          "app": "server",
          "title": "App updates",
          "status": "done",
          "approved": true,
          "loop_id": 1,
          "created_at": "2027-01-01T09:00:00Z"
        }
        """
        let project = try JSON.decoder.decode(Project.self, from: Data(projectJSON.utf8))
        #expect(project.loopId == 1)
    }

    /// `vars` keys are placeholder names, so the snake_case key strategies must leave them alone.
    @Test func varNamesSurviveTheSnakeCaseKeyStrategies() throws {
        let json = #"{"id":14,"loop_id":2,"cause":"event","vars":{"issue_id":"42","issueURL":"u"},"status":"started","tasks":[],"created_at":"2027-01-01T09:00:00Z"}"#
        let run = try JSON.decoder.decode(LoopRun.self, from: Data(json.utf8))
        #expect(run.vars == ["issue_id": "42", "issueURL": "u"])

        let body = try JSON.encoder.encode(RunLoopRequest(vars: run.vars))
        let sent = try #require(try JSONSerialization.jsonObject(with: body) as? [String: Any])
        #expect(sent["vars"] as? [String: String] == ["issue_id": "42", "issueURL": "u"])
    }

    @Test func loopRoutesBuildExpectedURLs() {
        let base = URL(string: "http://claudio.local:8844")!
        #expect(APIRoutes.loops(base).absoluteString == "http://claudio.local:8844/api/loops")
        #expect(APIRoutes.loop(base, slug: "app-updates").absoluteString == "http://claudio.local:8844/api/loops/app-updates")
        #expect(APIRoutes.loop(base, slug: "app-updates", limit: 25).absoluteString == "http://claudio.local:8844/api/loops/app-updates?limit=25")
        #expect(APIRoutes.runLoop(base, slug: "sentry-investigations").absoluteString == "http://claudio.local:8844/api/loops/sentry-investigations/run")
        #expect(APIRoutes.createLoopTaskAnyway(base, slug: "app-updates", id: 4).absoluteString == "http://claudio.local:8844/api/loops/app-updates/tasks/4/create-anyway")
    }
}
