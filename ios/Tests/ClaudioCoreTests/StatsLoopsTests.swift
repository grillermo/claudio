import Foundation
import Testing
import ClaudioCore

private let limitJSON = #"""
{"measured":true,"total_week_size":4000.0,"accounts":[
  {"account":"one@example.com","last_read_at":"2027-01-01T19:39:56Z","week_size":2000.0,"estimated":false},
  {"account":"two@example.com","last_read_at":"2027-01-01T19:39:56Z","week_size":2000.0,"estimated":true}]}
"""#

private func decode<T: Decodable>(_ type: T.Type, _ json: String) throws -> T {
    try JSON.decoder.decode(type, from: Data(json.utf8))
}

@Test func statsResponseDecodesPercentagesAndAccounts() throws {
    let r = try decode(StatsResponse.self, #"""
    {"totals":{"tasks":179,"tasks_without_pct":31,"input_tokens":1,"output_tokens":2,"cache_read_tokens":3,
               "cache_write_tokens":4,"cost_usd":142.5,"weekly_pct":7.125,"median_peak_context":1,"max_peak_context":2},
     "groups":[{"key":"agy","tasks":31,"tasks_without_pct":31,"input_tokens":1,"output_tokens":0,
                "cache_read_tokens":0,"cache_write_tokens":0,"cost_usd":null,"median_peak_context":0,"max_peak_context":0}],
     "weekly_limit":\#(limitJSON)}
    """#)
    #expect(r.totals.weeklyPct == 7.125)
    #expect(r.totals.tasksWithoutPct == 31)
    #expect(r.groups[0].weeklyPct == nil)
    #expect(r.weeklyLimit?.measured == true)
    #expect(r.weeklyLimit?.accounts.map(\.account) == ["one@example.com", "two@example.com"])
    #expect(r.weeklyLimit?.accounts.map(\.estimated) == [false, true])
}

@Test func statsResponseOfAnOlderServerHasNoWeeklyLimit() throws {
    let r = try decode(StatsResponse.self, #"""
    {"totals":{"tasks":1,"input_tokens":1,"output_tokens":2,"cache_read_tokens":3,"cache_write_tokens":4,
               "cost_usd":2.5,"median_peak_context":1,"max_peak_context":2},"groups":[]}
    """#)
    #expect(r.weeklyLimit == nil)
    #expect(r.totals.weeklyPct == nil)
    #expect(r.totals.tasksWithoutPct == nil)
    #expect(r.totals.costUsd == 2.5)
}

@Test func statsUnmeasuredLimitDecodesWithoutSizes() throws {
    let limit = try decode(WeeklyLimitStatus.self, #"""
    {"measured":false,"accounts":[{"account":"one@example.com","last_read_at":"2027-01-01T19:39:56Z","estimated":false}]}
    """#)
    #expect(!limit.measured)
    #expect(limit.totalWeekSize == nil)
    #expect(limit.accounts[0].weekSize == nil)
}

@Test func statsRunsAndTaskRowsDecodeTheirPercentage() throws {
    let stats = try decode(RunStats.self, #"""
    {"agent":"claude","model":"claude-opus-5-6","effort":"","total_tokens":100,"output_tokens":10,
     "peak_context_tokens":0,"context_window":0,"cost_usd":4.3,"weekly_pct":0.21,"duration_ms":1,"runs":1}
    """#)
    #expect(stats.weeklyPct == 0.21)
    let run = try decode(TaskRun.self, #"""
    {"id":7,"task_id":521,"attempt":1,"agent":"claude","source":"","source_ref":"","model_requested":"",
     "effort_requested":"","model":"claude-opus-5-6","effort":"","input_tokens":1,"output_tokens":1,"thinking_tokens":0,
     "cache_read_tokens":0,"cache_write_tokens":0,"api_calls":1,"subagents":0,"peak_context_tokens":0,"context_window":0,
     "cost_usd":1.5,"weekly_pct":0.05,"cost_source":"","api_duration_ms":null,"started_at":"2027-01-01T10:00:00Z",
     "ended_at":"2027-01-01T10:01:00Z","complete":true,"collected_at":"2027-01-01T10:02:00Z",
     "usage":[{"model":"claude-opus-5-6","input_tokens":1,"output_tokens":1,"cache_read_tokens":0,"cache_write_tokens":0,
               "api_calls":1,"peak_context_tokens":0,"cost_usd":1.5,"weekly_pct":0.05},
              {"model":"mystery","input_tokens":1,"output_tokens":1,"cache_read_tokens":0,"cache_write_tokens":0,
               "api_calls":1,"peak_context_tokens":0,"cost_usd":null}]}
    """#)
    #expect(run.weeklyPct == 0.05)
    #expect(run.usage.map(\.weeklyPct) == [0.05, nil])
}

@Test func statsLoopsDecodeTotalsAndRows() throws {
    let r = try decode(StatsLoopsResponse.self, #"""
    {"totals":{"runs":9,"tasks":24,"tasks_without_pct":1,"input_tokens":1,"output_tokens":1,"cache_read_tokens":1,
               "cache_write_tokens":1,"total_tokens":21600000,"cost_usd":74.0,"weekly_pct":3.7},
     "loops":[{"id":1,"slug":"app-updates","name":"App updates","enabled":true,"deleted":false,"runs":7,"tasks":22,
               "tasks_without_pct":0,"input_tokens":1,"output_tokens":1,"cache_read_tokens":1,"cache_write_tokens":1,
               "total_tokens":18700000,"cost_usd":64.0,"weekly_pct":3.2},
              {"id":2,"slug":"old","name":"Old","enabled":false,"deleted":true,"runs":2,"tasks":2,"tasks_without_pct":2,
               "input_tokens":1,"output_tokens":1,"cache_read_tokens":1,"cache_write_tokens":1,"total_tokens":2900000}],
     "weekly_limit":\#(limitJSON)}
    """#)
    #expect(r.totals.runs == 9)
    #expect(r.totals.weeklyPct == 3.7)
    #expect(r.loops.map(\.id) == [1, 2])
    #expect(r.loops[0].totals.totalTokens == 18_700_000)
    #expect(r.loops[1].deleted)
    #expect(r.loops[1].weeklyPct == nil)
}

@Test func statsLoopsDecodeWithNoLoops() throws {
    let r = try decode(StatsLoopsResponse.self, #"""
    {"totals":{"runs":0,"tasks":0,"tasks_without_pct":0,"input_tokens":0,"output_tokens":0,"cache_read_tokens":0,
               "cache_write_tokens":0,"total_tokens":0},
     "loops":[],"weekly_limit":{"measured":false,"accounts":[]}}
    """#)
    #expect(r.loops.isEmpty)
    #expect(r.totals == .empty)
}

@Test func statsLoopRunsPageDecodesTasksAndPlanning() throws {
    let p = try decode(StatsLoopRunsPage.self, #"""
    {"loop":{"id":1,"slug":"app-updates","name":"App updates","enabled":true,"deleted":false},"total":7,
     "runs":[{"id":42,"cause":"schedule","started_at":"2027-01-15T15:00:00Z","task_id":450,"tasks_count":3,
              "tasks_without_pct":0,"input_tokens":1,"output_tokens":1,"cache_read_tokens":1,"cache_write_tokens":1,
              "total_tokens":3400000,"cost_usd":11.6,"weekly_pct":0.58,
              "planning":{"passes":1,"input_tokens":1,"output_tokens":1,"cache_read_tokens":1,"cache_write_tokens":1,
                          "total_tokens":117000,"cost_usd":0.4,"weekly_pct":0.02},
              "tasks":[{"task":{"id":450,"title":"App updates","app":"server","status":"done"},"loop_part":"run",
                        "input_tokens":1,"output_tokens":1,"cache_read_tokens":1,"cache_write_tokens":1,
                        "total_tokens":1650000,"cost_usd":5.6,"weekly_pct":0.28,"agent":"claude",
                        "model":"claude-sonnet-5-6","runs":1}]},
             {"id":41,"cause":"event","subject":"7922990008","started_at":"2027-01-14T15:00:00Z","tasks_count":1,
              "tasks_without_pct":1,"input_tokens":1,"output_tokens":1,"cache_read_tokens":1,"cache_write_tokens":1,
              "total_tokens":900,"tasks":[]}],
     "weekly_limit":\#(limitJSON)}
    """#)
    #expect(p.total == 7)
    #expect(p.runs[0].subject == nil)
    #expect(p.runs[0].planning?.passes == 1)
    #expect(p.runs[0].tasks[0].loopPart == StatsLoopPart.run.rawValue)
    #expect(p.runs[0].tasks[0].weeklyPct == 0.28)
    #expect(p.runs[1].subject == "7922990008")
    #expect(p.runs[1].planning == nil)
    #expect(p.runs[1].weeklyPct == nil)
}
