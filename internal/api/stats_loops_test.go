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
