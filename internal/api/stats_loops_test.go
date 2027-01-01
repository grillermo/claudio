package api

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"claudio/internal/model"
)

func nearF(a, b float64) bool { return math.Abs(a-b) < 1e-6 }

func TestStatsLoopFilterLoopPartAndWeeklyPctHTTP(t *testing.T) {
	s, ts, now := newLoopServer(t)
	day := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	*now = day.Add(time.Hour)
	if _, err := s.Store.RecordWeeklyLimitReadings([]model.WeeklyLimitReading{
		{Account: "claude@grillermo.com", ReadAt: day, Pct: 10, ResetsAt: day.Add(72 * time.Hour), WeightUSD: 0},
		{Account: "claude@grillermo.com", ReadAt: day.Add(time.Hour), Pct: 20, ResetsAt: day.Add(72 * time.Hour), WeightUSD: 200},
	}); err != nil {
		t.Fatal(err)
	}

	lp, err := s.Store.CreateLoop(model.CreateLoopRequest{
		Name: "Sentry", Trigger: model.LoopTriggerEvent, App: "daisolar-chat", Prompt: "Check {{issue_id}}",
	})
	if err != nil {
		t.Fatal(err)
	}
	ev, _, err := s.Store.HandleLoopEvent(lp.Slug, model.LoopEventRequest{
		Key: "k1", Subject: "101", Vars: map[string]string{"issue_id": "101"},
	})
	if err != nil {
		t.Fatal(err)
	}
	decodeRuns(t, putJSON(t, fmt.Sprintf("%s/api/tasks/%d/runs", ts.URL, *ev.TaskID),
		model.PutRunsRequest{Runs: []model.TaskRun{apiRun("s1", day)}}))

	// GET /api/tasks/{id}/runs returns weekly_pct beside cost_usd.
	var taskRuns []model.TaskRun
	getJSON(t, fmt.Sprintf("%s/api/tasks/%d/runs", ts.URL, *ev.TaskID), &taskRuns)
	if len(taskRuns) != 1 || taskRuns[0].CostUSD == nil || *taskRuns[0].CostUSD != 2.0 ||
		taskRuns[0].WeeklyPct == nil || !nearF(*taskRuns[0].WeeklyPct, 0.1) {
		t.Fatalf("GET /api/tasks/{id}/runs: %+v", taskRuns)
	}

	// GET /api/stats?loop=<id>&group_by=loop_part
	var stats model.StatsResponse
	getJSON(t, fmt.Sprintf("%s/api/stats?loop=%d&group_by=loop_part", ts.URL, lp.ID), &stats)
	if stats.Totals.Tasks != 1 || stats.Totals.CostUSD == nil || *stats.Totals.CostUSD != 2.0 ||
		stats.Totals.WeeklyPct == nil || !nearF(*stats.Totals.WeeklyPct, 0.1) ||
		!stats.WeeklyLimit.Measured || len(stats.Groups) != 1 || stats.Groups[0].Key != model.LoopPartRun {
		t.Fatalf("GET /api/stats: %+v", stats)
	}

	// GET /api/stats/top?loop=any&metric=weekly_pct
	var top []model.TopTask
	getJSON(t, ts.URL+"/api/stats/top?loop=any&metric=weekly_pct", &top)
	if len(top) != 1 || top[0].Task.ID != *ev.TaskID || top[0].RunStats.WeeklyPct == nil || !nearF(*top[0].RunStats.WeeklyPct, 0.1) {
		t.Fatalf("GET /api/stats/top: %+v", top)
	}

	// Bad loop param -> 400 on all three routes.
	for _, path := range []string{"/api/stats?loop=bad", "/api/stats/top?loop=0", "/api/stats/tasks?loop=-1"} {
		if code := status(t, ts.URL+path); code != 400 {
			t.Errorf("GET %s = %d, want 400", path, code)
		}
	}
}

func TestStatsWeeklyPctIsOmittedUntilMeasuredAndCostStays(t *testing.T) {
	s, ts, now := newLoopServer(t)
	day := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	task, err := s.Store.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "go"})
	if err != nil {
		t.Fatal(err)
	}
	free := apiRun("s1", day)
	zero := 0.0
	free.CostUSD, free.Usage[0].CostUSD = &zero, &zero
	decodeRuns(t, putJSON(t, fmt.Sprintf("%s/api/tasks/%d/runs", ts.URL, task.ID),
		model.PutRunsRequest{Runs: []model.TaskRun{free}}))

	get := func() (totals, limit map[string]any) {
		t.Helper()
		var body struct {
			Totals      map[string]any `json:"totals"`
			WeeklyLimit map[string]any `json:"weekly_limit"`
		}
		getJSON(t, ts.URL+"/api/stats", &body)
		return body.Totals, body.WeeklyLimit
	}
	totals, limit := get()
	if _, ok := totals["weekly_pct"]; ok || totals["cost_usd"] != 0.0 || totals["tasks_without_pct"] != 0.0 {
		t.Fatalf("unmeasured totals: %v", totals)
	}
	if limit["measured"] != false || limit["accounts"] == nil {
		t.Fatalf("unmeasured weekly_limit: %v", limit)
	}

	*now = day.Add(time.Hour)
	if _, err := s.Store.RecordWeeklyLimitReadings([]model.WeeklyLimitReading{
		{Account: "claude@grillermo.com", ReadAt: day, Pct: 10, ResetsAt: day.Add(72 * time.Hour)},
		{Account: "claude@grillermo.com", ReadAt: day.Add(time.Hour), Pct: 20, ResetsAt: day.Add(72 * time.Hour), WeightUSD: 200},
	}); err != nil {
		t.Fatal(err)
	}
	if totals, _ = get(); totals["weekly_pct"] != 0.0 {
		t.Fatalf("a known zero cost is 0%%, not unknown: %v", totals)
	}
}

func TestGetStatsLoopsHTTP(t *testing.T) {
	s, ts, now := newLoopServer(t)
	day := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	*now = day.Add(time.Hour)
	if _, err := s.Store.RecordWeeklyLimitReadings([]model.WeeklyLimitReading{
		{Account: "claude@grillermo.com", ReadAt: day, Pct: 10, ResetsAt: day.Add(72 * time.Hour), WeightUSD: 0},
		{Account: "claude@grillermo.com", ReadAt: day.Add(time.Hour), Pct: 20, ResetsAt: day.Add(72 * time.Hour), WeightUSD: 200},
	}); err != nil {
		t.Fatal(err)
	}
	lp, err := s.Store.CreateLoop(model.CreateLoopRequest{
		Name: "App updates", Trigger: model.LoopTriggerSchedule,
		Schedule: &model.LoopSchedule{Kind: model.ScheduleDaily, Hour: 9}, App: "server", Prompt: "Check",
	})
	if err != nil {
		t.Fatal(err)
	}
	run, err := s.Store.RunLoopNow(lp.Slug, model.RunLoopRequest{})
	if err != nil {
		t.Fatal(err)
	}
	decodeRuns(t, putJSON(t, fmt.Sprintf("%s/api/tasks/%d/runs", ts.URL, run.Task.ID),
		model.PutRunsRequest{Runs: []model.TaskRun{apiRun("s1", day)}}))

	var got model.LoopStatsResponse
	getJSON(t, ts.URL+"/api/stats/loops", &got)
	if len(got.Loops) != 1 || got.Loops[0].ID != lp.ID || got.Loops[0].Runs != 1 ||
		got.Loops[0].WeeklyPct == nil || !nearF(*got.Loops[0].WeeklyPct, 0.1) ||
		got.Totals.WeeklyPct == nil || !nearF(*got.Totals.WeeklyPct, 0.1) ||
		got.Totals.CostUSD == nil || *got.Totals.CostUSD != 2.0 {
		t.Fatalf("GET /api/stats/loops: %+v", got)
	}
	if code := status(t, ts.URL+"/api/stats/loops?loop=bad"); code != 400 {
		t.Fatalf("bad loop filter = %d, want 400", code)
	}
}

func TestGetStatsLoopRunsHTTP(t *testing.T) {
	s, ts, now := newLoopServer(t)
	day := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	*now = day.Add(time.Hour)
	if _, err := s.Store.RecordWeeklyLimitReadings([]model.WeeklyLimitReading{
		{Account: "claude@grillermo.com", ReadAt: day, Pct: 10, ResetsAt: day.Add(72 * time.Hour), WeightUSD: 0},
		{Account: "claude@grillermo.com", ReadAt: day.Add(time.Hour), Pct: 20, ResetsAt: day.Add(72 * time.Hour), WeightUSD: 200},
	}); err != nil {
		t.Fatal(err)
	}
	lp, err := s.Store.CreateLoop(model.CreateLoopRequest{
		Name: "App updates", Trigger: model.LoopTriggerSchedule,
		Schedule: &model.LoopSchedule{Kind: model.ScheduleDaily, Hour: 9}, App: "server", Prompt: "Check",
	})
	if err != nil {
		t.Fatal(err)
	}
	run, err := s.Store.RunLoopNow(lp.Slug, model.RunLoopRequest{})
	if err != nil {
		t.Fatal(err)
	}
	decodeRuns(t, putJSON(t, fmt.Sprintf("%s/api/tasks/%d/runs", ts.URL, run.Task.ID),
		model.PutRunsRequest{Runs: []model.TaskRun{apiRun("s1", day)}}))

	var page model.LoopRunsStatsPage
	getJSON(t, fmt.Sprintf("%s/api/stats/loops/%d/runs?limit=10&offset=0", ts.URL, lp.ID), &page)
	if page.Loop.ID != lp.ID || page.Total != 1 || len(page.Runs) != 1 ||
		len(page.Runs[0].Tasks) != 1 || page.Runs[0].WeeklyPct == nil || !nearF(*page.Runs[0].WeeklyPct, 0.1) {
		t.Fatalf("GET /api/stats/loops/{id}/runs: %+v", page)
	}
	if code := status(t, ts.URL+"/api/stats/loops/9999/runs"); code != 404 {
		t.Fatalf("unknown loop = %d, want 404", code)
	}
	for _, bad := range []string{"/api/stats/loops/abc/runs", fmt.Sprintf("/api/stats/loops/%d/runs?limit=0", lp.ID), fmt.Sprintf("/api/stats/loops/%d/runs?offset=-1", lp.ID)} {
		if code := status(t, ts.URL+bad); code != 400 {
			t.Errorf("GET %s = %d, want 400", bad, code)
		}
	}
}

func TestStatsLoopsRawJSONHasNoNullArraysOrUnmeasuredPct(t *testing.T) {
	s, ts, _ := newLoopServer(t)
	body := func(path string) string {
		t.Helper()
		var raw json.RawMessage
		getJSON(t, ts.URL+path, &raw)
		return string(raw)
	}
	check := func(path string, want ...string) {
		t.Helper()
		got := body(path)
		for _, w := range want {
			if !strings.Contains(got, w) {
				t.Errorf("GET %s lacks %s: %s", path, w, got)
			}
		}
		for _, bad := range []string{`"loops":null`, `"runs":null`, `"tasks":null`, `"accounts":null`, `"weekly_pct"`} {
			if strings.Contains(got, bad) {
				t.Errorf("GET %s has %s: %s", path, bad, got)
			}
		}
	}
	check("/api/stats/loops", `"loops":[]`)

	lp, err := s.Store.CreateLoop(model.CreateLoopRequest{
		Name: "App updates", Trigger: model.LoopTriggerSchedule,
		Schedule: &model.LoopSchedule{Kind: model.ScheduleDaily, Hour: 9}, App: "server", Prompt: "Check",
	})
	if err != nil {
		t.Fatal(err)
	}
	runs := fmt.Sprintf("/api/stats/loops/%d/runs", lp.ID)
	check(runs, `"runs":[]`, `"total":0`)
	run, err := s.Store.RunLoopNow(lp.Slug, model.RunLoopRequest{})
	if err != nil {
		t.Fatal(err)
	}
	day := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	decodeRuns(t, putJSON(t, fmt.Sprintf("%s/api/tasks/%d/runs", ts.URL, run.Task.ID),
		model.PutRunsRequest{Runs: []model.TaskRun{apiRun("s1", day)}}))
	check("/api/stats/loops", `"cost_usd":2`)
	check(runs, `"cost_usd":2`, `"total":1`)
	check(runs+"?offset=5", `"runs":[]`, `"total":1`)
	check(runs+"?loop=bad&limit=1000", `"total":1`)
}

// Every view of the loop statistics adds up over HTTP across three calendar weeks: one before the
// first measurement, one measured, and one where a second account doubles the weekly limit.
func TestStatsLoopsEndToEndInvariantsAcrossWeeksAndFilters(t *testing.T) {
	s, ts, now := newLoopServer(t)
	w0 := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC) // before the first measurement: uses w1's 2000
	w1 := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC) // 1 account: 2000
	w2 := time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC) // 2 accounts: 4000
	reading := func(account string, at time.Time, pct, weight float64) model.WeeklyLimitReading {
		return model.WeeklyLimitReading{Account: account, ReadAt: at, Pct: pct, ResetsAt: at.Add(72 * time.Hour), WeightUSD: weight}
	}
	put := func(readings ...model.WeeklyLimitReading) {
		t.Helper()
		decodeAs[model.WeeklyLimitStatus](t, putJSON(t, ts.URL+"/api/runner/weekly-limits",
			model.PutWeeklyLimitsRequest{Readings: readings}), 200)
	}
	first := reading("a@grillermo.com", w1, 10, 0)
	second := reading("a@grillermo.com", w1.Add(time.Hour), 20, 200)
	second.ResetsAt = first.ResetsAt
	*now = w1.Add(time.Hour)
	put(first, second)
	*now = w2.Add(time.Hour)
	put(reading("a@grillermo.com", w2, 5, 0), reading("b@grillermo.com", w2, 5, 0))

	lp1, err := s.Store.CreateLoop(model.CreateLoopRequest{
		Name: "App updates", Trigger: model.LoopTriggerSchedule,
		Schedule: &model.LoopSchedule{Kind: model.ScheduleDaily, Hour: 9}, App: "server", Prompt: "Check",
	})
	if err != nil {
		t.Fatal(err)
	}
	lp2, err := s.Store.CreateLoop(model.CreateLoopRequest{
		Name: "Sentry", Trigger: model.LoopTriggerEvent, App: "daisolar-chat", Prompt: "Check {{issue_id}}",
	})
	if err != nil {
		t.Fatal(err)
	}

	// lp1: a run in w1 ($2, 0.10% of 2000) and its planning pass in w2 ($4, 0.10% of 4000).
	*now = w1
	r1, err := s.Store.RunLoopNow(lp1.Slug, model.RunLoopRequest{})
	if err != nil {
		t.Fatal(err)
	}
	decodeRuns(t, putJSON(t, fmt.Sprintf("%s/api/tasks/%d/runs", ts.URL, r1.Task.ID),
		model.PutRunsRequest{Runs: []model.TaskRun{apiRun("u1", w1)}}))
	job, err := s.Store.QueueOrchestrate("server", model.OrchestrateRequest{Summary: "Plan", SourceTaskID: r1.Task.ID})
	if err != nil {
		t.Fatal(err)
	}
	pass := apiRun("p1", w2)
	pass.Source = model.RunSourceClaudeResult
	pass.CostUSD, pass.Usage[0].CostUSD = f64(4.0), f64(4.0)
	decodeAs[[]model.OrchestratorRun](t, putJSON(t, fmt.Sprintf("%s/api/orchestrate/jobs/%d/runs", ts.URL, job.ID),
		model.PutRunsRequest{Runs: []model.TaskRun{pass}}), 200)

	// lp2: a run in w0 ($2, 0.10% of the first measurement).
	*now = w0
	ev, _, err := s.Store.HandleLoopEvent(lp2.Slug, model.LoopEventRequest{
		Key: "k0", Subject: "900", Vars: map[string]string{"issue_id": "900"},
	})
	if err != nil {
		t.Fatal(err)
	}
	decodeRuns(t, putJSON(t, fmt.Sprintf("%s/api/tasks/%d/runs", ts.URL, *ev.TaskID),
		model.PutRunsRequest{Runs: []model.TaskRun{apiRun("u0", w0)}}))
	*now = w2.Add(2 * time.Hour)

	// val reads an optional number; a missing one fails the test where it is required.
	val := func(what string, p *float64) float64 {
		t.Helper()
		if p == nil {
			t.Errorf("%s is missing", what)
			return 0
		}
		return *p
	}
	stats := func(query string) model.StatsResponse {
		t.Helper()
		var out model.StatsResponse
		getJSON(t, ts.URL+"/api/stats?"+query, &out)
		return out
	}
	tokens := func(g model.StatsGroup) int64 {
		return g.InputTokens + g.OutputTokens + g.CacheReadTokens + g.CacheWriteTokens
	}

	// Past weeks keep their size: a late reading for w1 that would triple it changes nothing.
	late := reading("a@grillermo.com", w1.Add(2*time.Hour), 30, 500)
	late.ResetsAt = first.ResetsAt
	put(late)
	byDay := map[string]float64{}
	for _, g := range stats("loop=any&group_by=day").Groups {
		byDay[g.Key] = val("day "+g.Key, g.WeeklyPct)
	}
	if len(byDay) != 3 || !nearF(byDay["2026-12-16"], 0.1) || !nearF(byDay["2026-12-23"], 0.1) || !nearF(byDay["2026-12-30"], 0.1) {
		t.Errorf("weekly_pct by day: %v, want 0.1 on each of the three days", byDay)
	}

	// invariants checks, under one filter, that loops, runs, parts and stacked bars all add up.
	invariants := func(filter string, wantCost, wantPct float64) {
		t.Helper()
		var loops model.LoopStatsResponse
		getJSON(t, ts.URL+"/api/stats/loops?"+filter, &loops)
		whole := stats("loop=any&" + filter)
		cost, pct := val("totals cost_usd", loops.Totals.CostUSD), val("totals weekly_pct", loops.Totals.WeeklyPct)
		if !nearF(cost, wantCost) || !nearF(pct, wantPct) {
			t.Errorf("%q: totals cost %v pct %v, want %v %v", filter, cost, pct, wantCost, wantPct)
		}
		if !nearF(val("stats cost_usd", whole.Totals.CostUSD), cost) || !nearF(val("stats weekly_pct", whole.Totals.WeeklyPct), pct) ||
			tokens(whole.Totals) != loops.Totals.TotalTokens || whole.Totals.Tasks != loops.Totals.Tasks {
			t.Errorf("%q: stats?loop=any %+v != loops totals %+v", filter, whole.Totals, loops.Totals)
		}

		var sumCost, sumPct float64
		var sumRuns int
		var sumTokens int64
		bars := map[string]map[string]float64{} // group_by -> bucket -> weekly_pct summed over loops
		for _, lp := range loops.Loops {
			if lp.Runs == 0 {
				continue
			}
			lpCost, lpPct := val("row cost_usd", lp.CostUSD), val("row weekly_pct", lp.WeeklyPct)
			sumCost, sumPct, sumRuns, sumTokens = sumCost+lpCost, sumPct+lpPct, sumRuns+lp.Runs, sumTokens+lp.TotalTokens

			for _, by := range []string{model.GroupByHour, model.GroupByDay, model.GroupByWeek} {
				if bars[by] == nil {
					bars[by] = map[string]float64{}
				}
				for _, g := range stats(fmt.Sprintf("loop=%d&group_by=%s&%s", lp.ID, by, filter)).Groups {
					bars[by][g.Key] += val("bar weekly_pct", g.WeeklyPct)
				}
			}

			var partCost, partPct float64
			var partTokens int64
			for _, g := range stats(fmt.Sprintf("loop=%d&group_by=loop_part&%s", lp.ID, filter)).Groups {
				partCost += val("part cost_usd", g.CostUSD)
				partPct += val("part weekly_pct", g.WeeklyPct)
				partTokens += tokens(g)
			}
			if !nearF(partCost, lpCost) || !nearF(partPct, lpPct) || partTokens != lp.TotalTokens {
				t.Errorf("%q loop %d: parts %v %v %d != row %+v", filter, lp.ID, partCost, partPct, partTokens, lp)
			}

			// One run per page, so that the pages are summed too.
			var runCost, runPct float64
			var runTokens int64
			for offset := range lp.Runs {
				var page model.LoopRunsStatsPage
				getJSON(t, fmt.Sprintf("%s/api/stats/loops/%d/runs?limit=1&offset=%d&%s", ts.URL, lp.ID, offset, filter), &page)
				if page.Total != lp.Runs || len(page.Runs) != 1 {
					t.Fatalf("%q loop %d: page %+v, row has %d runs", filter, lp.ID, page, lp.Runs)
				}
				run := page.Runs[0]
				runCost += val("run cost_usd", run.CostUSD)
				runPct += val("run weekly_pct", run.WeeklyPct)
				runTokens += run.TotalTokens
				for _, task := range run.Tasks {
					val("run task cost_usd", task.CostUSD)
				}
				if run.Planning != nil {
					val("planning cost_usd", run.Planning.CostUSD)
				}
			}
			if !nearF(runCost, lpCost) || !nearF(runPct, lpPct) || runTokens != lp.TotalTokens {
				t.Errorf("%q loop %d: runs %v %v %d != row %+v", filter, lp.ID, runCost, runPct, runTokens, lp)
			}
		}
		if !nearF(sumCost, cost) || !nearF(sumPct, pct) || sumRuns != loops.Totals.Runs || sumTokens != loops.Totals.TotalTokens {
			t.Errorf("%q: loops %v %v %d %d != totals %+v", filter, sumCost, sumPct, sumRuns, sumTokens, loops.Totals)
		}
		for by, sum := range bars {
			groups := stats("loop=any&group_by=" + by + "&" + filter).Groups
			if len(groups) != len(sum) {
				t.Errorf("%q: %d %s bars, loops have %d", filter, len(groups), by, len(sum))
			}
			for _, g := range groups {
				if got := val("bar weekly_pct", g.WeeklyPct); !nearF(sum[g.Key], got) {
					t.Errorf("%q %s %s: stacked %v != loop=any %v", filter, by, g.Key, sum[g.Key], got)
				}
			}
		}
	}
	invariants("", 8, 0.3)
	invariants("from=2026-12-20", 6, 0.2)
	invariants("to=2026-12-20", 2, 0.1)
	invariants("app=server", 6, 0.2) // the pass was queued for server
	invariants("app=daisolar-chat", 2, 0.1)
	invariants("agent=claude&model=claude-opus-5-5", 7, 0.25) // by model, the usage rows' cost

	// Older apps read only cost_usd: it is still beside every percentage.
	var taskRuns []model.TaskRun
	getJSON(t, fmt.Sprintf("%s/api/tasks/%d/runs", ts.URL, r1.Task.ID), &taskRuns)
	if len(taskRuns) != 1 || len(taskRuns[0].Usage) != 1 {
		t.Fatalf("task runs: %+v", taskRuns)
	}
	val("task run cost_usd", taskRuns[0].CostUSD)
	val("usage row cost_usd", taskRuns[0].Usage[0].CostUSD)
	var top []model.TopTask
	getJSON(t, ts.URL+"/api/stats/top?loop=any", &top)
	var page model.StatsTasksPage
	getJSON(t, ts.URL+"/api/stats/tasks?loop=any&all_statuses=1", &page)
	if len(top) != 2 || len(page.Tasks) != 2 {
		t.Fatalf("top %+v, tasks %+v", top, page)
	}
	for i := range top {
		val("top cost_usd", top[i].RunStats.CostUSD)
		val("tasks cost_usd", page.Tasks[i].RunStats.CostUSD)
	}
}

// A page of loop runs holds at most 200, whatever limit asks for.
func TestGetStatsLoopRunsCapsTheLimit(t *testing.T) {
	s, ts, _ := newLoopServer(t)
	lp, err := s.Store.CreateLoop(model.CreateLoopRequest{
		Name: "App updates", Trigger: model.LoopTriggerSchedule,
		Schedule: &model.LoopSchedule{Kind: model.ScheduleDaily, Hour: 9}, App: "server", Prompt: "Check",
	})
	if err != nil {
		t.Fatal(err)
	}
	day := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	for i := range maxStatsTasks + 1 {
		run, err := s.Store.RunLoopNow(lp.Slug, model.RunLoopRequest{})
		if err != nil {
			t.Fatalf("run %d: %v", i, err)
		}
		if _, err := s.Store.UpsertTaskRuns(run.Task.ID, []model.TaskRun{apiRun(fmt.Sprint(i), day)}); err != nil {
			t.Fatal(err)
		}
		// A loop starts its next run only once this one is over: here, in needs_review.
		if _, err := s.Store.MarkMerged(run.Task.ID, model.MergedRequest{Error: "no session"}); err != nil {
			t.Fatal(err)
		}
	}
	var page model.LoopRunsStatsPage
	getJSON(t, fmt.Sprintf("%s/api/stats/loops/%d/runs?limit=1000", ts.URL, lp.ID), &page)
	if page.Total != 201 || len(page.Runs) != 200 {
		t.Fatalf("total %d, %d runs, want 201 and 200", page.Total, len(page.Runs))
	}
}
