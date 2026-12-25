import Foundation
import Testing
import ClaudioCore

private let runJSON = #"""
{"id":7,"task_id":521,"attempt":1,"agent":"claude","source":"claude-cost-state","source_ref":"abc",
 "model_requested":"opus","effort_requested":"","model":"claude-opus-5-5","effort":"medium",
 "input_tokens":56,"output_tokens":15598,"thinking_tokens":0,"cache_read_tokens":1686771,
 "cache_write_tokens":72708,"api_calls":27,"subagents":3,"peak_context_tokens":85128,
 "context_window":1000000,"cost_usd":1.2312,"cost_source":"claude-code","api_duration_ms":null,
 "started_at":"2026-12-22T10:00:00Z","ended_at":"2026-12-22T10:07:32Z","complete":true,
 "collected_at":"2026-12-22T10:08:00Z",
 "usage":[{"model":"claude-opus-5-5","input_tokens":56,"output_tokens":15598,"cache_read_tokens":1686771,
           "cache_write_tokens":72708,"api_calls":27,"peak_context_tokens":85128,"cost_usd":1.2312},
          {"model":"claude-haiku-5-5","input_tokens":3,"output_tokens":9,"cache_read_tokens":0,
           "cache_write_tokens":0,"api_calls":0,"peak_context_tokens":0,"cost_usd":null}]}
"""#

@Test func statsRunDecodesTheServerJSON() throws {
    let run = try JSON.decoder.decode(TaskRun.self, from: Data(runJSON.utf8))
    #expect(run.taskId == 521)
    #expect(run.agent == "claude")
    #expect(run.modelRequested == "opus")
    #expect(run.cacheReadTokens == 1_686_771)
    #expect(run.costUsd == 1.2312)
    #expect(run.apiDurationMs == nil)
    #expect(run.totalTokens == 1_775_133)
    #expect(run.duration == 452)
    #expect(run.usage.count == 2)
    #expect(run.usage[1].costUsd == nil)
    #expect(run.usage[0].totalTokens == 1_775_133)
}

@Test func statsRunWithNullUsageDecodesAsEmpty() throws {
    let json = runJSON.replacingOccurrences(of: #""usage":["#, with: #""usage_x":["#)
        .replacingOccurrences(of: #""collected_at":"2026-12-22T10:08:00Z","#, with: #""collected_at":"2026-12-22T10:08:00Z","usage":null,"#)
    let run = try JSON.decoder.decode(TaskRun.self, from: Data(json.utf8))
    #expect(run.usage.isEmpty)
}

@Test func statsResponseDecodesGroupsAndTotals() throws {
    let json = #"""
    {"totals":{"tasks":12,"input_tokens":10,"output_tokens":20,"cache_read_tokens":30,"cache_write_tokens":40,
               "cost_usd":null,"median_peak_context":68046,"max_peak_context":262012},
     "groups":[{"key":"2026-12-22","tasks":5,"input_tokens":1,"output_tokens":2,"cache_read_tokens":3,
                "cache_write_tokens":4,"cost_usd":2.5,"median_peak_context":1,"max_peak_context":2}]}
    """#
    let r = try JSON.decoder.decode(StatsResponse.self, from: Data(json.utf8))
    #expect(r.totals.key == nil)
    #expect(r.totals.costUsd == nil)
    #expect(r.totals.totalTokens == 100)
    #expect(r.groups[0].key == "2026-12-22")
    #expect(r.groups[0].costUsd == 2.5)
}

@Test func statsTopAndTasksDecode() throws {
    let top = #"""
    [{"task":{"id":9,"title":"Fix it","app":"claudio","project_title":"Stats"},
      "run_stats":{"agent":"claude","model":"claude-opus-5-5","effort":"medium","total_tokens":100,
                   "output_tokens":10,"peak_context_tokens":50000,"context_window":1000000,
                   "cost_usd":4.3,"duration_ms":60000,"runs":1}}]
    """#
    let rows = try JSON.decoder.decode([TopTask].self, from: Data(top.utf8))
    #expect(rows[0].task.projectTitle == "Stats")
    #expect(rows[0].runStats.peakContextTokens == 50_000)
    #expect(rows[0].id == 9)

    let page = #"""
    {"tasks":[{"task":{"id":3,"title":"T","app":"a"},
               "run_stats":{"agent":"agy","model":"gemini-4-neon","effort":"","total_tokens":5,"output_tokens":1,
                            "peak_context_tokens":0,"context_window":512000,"cost_usd":null,"duration_ms":0,"runs":1},
               "completed_at":"2026-12-22T10:00:00Z"}],"total":41}
    """#
    let p = try JSON.decoder.decode(StatsTasksPage.self, from: Data(page.utf8))
    #expect(p.total == 41)
    #expect(p.tasks[0].task.projectTitle == nil)
    #expect(p.tasks[0].runStats.costUsd == nil)
    #expect(p.tasks[0].completedAt != nil)
    #expect(p.tasks[0].task.status == nil)
    #expect(p.tasks[0].task.unfinishedStatus == nil)
}

@Test func statsTaskRefDecodesStatusAndIdentifiesUnfinishedTasks() throws {
    let json = #"""
    {"tasks":[
        {"task":{"id":1,"title":"Done","app":"claudio","status":"done"},
         "run_stats":{"agent":"claude","model":"claude-opus-5-5","effort":"medium","total_tokens":10,"output_tokens":1,"peak_context_tokens":0,"context_window":0,"cost_usd":null,"duration_ms":0,"runs":1}},
        {"task":{"id":2,"title":"Still going","app":"claudio","status":"running"},
         "run_stats":{"agent":"claude","model":"claude-opus-5-5","effort":"medium","total_tokens":10,"output_tokens":1,"peak_context_tokens":0,"context_window":0,"cost_usd":null,"duration_ms":0,"runs":1}},
        {"task":{"id":3,"title":"Stuck","app":"claudio","status":"needs_review"},
         "run_stats":{"agent":"claude","model":"claude-opus-5-5","effort":"medium","total_tokens":10,"output_tokens":1,"peak_context_tokens":0,"context_window":0,"cost_usd":null,"duration_ms":0,"runs":1}}
    ],"total":3}
    """#
    let p = try JSON.decoder.decode(StatsTasksPage.self, from: Data(json.utf8))
    #expect(p.tasks[0].task.status == "done")
    #expect(p.tasks[0].task.unfinishedStatus == nil)
    #expect(p.tasks[1].task.status == "running")
    #expect(p.tasks[1].task.unfinishedStatus == "running")
    #expect(p.tasks[2].task.unfinishedStatus == "needs_review")
}
