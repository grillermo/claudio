package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"testing"
	"time"

	"claudio/internal/model"
)

// statsServer has two done tasks: A (claude, Sun 2026-12-20, $2) and B (agy, Mon 2026-12-21, no cost).
func statsServer(t *testing.T) (base string, a, b model.Task) {
	t.Helper()
	srv := newServer(t)
	a, b = markDone(t, srv.URL, "Solar sizing"), markDone(t, srv.URL, "Review UI")
	decodeRuns(t, putJSON(t, fmt.Sprintf("%s/api/tasks/%d/runs", srv.URL, a.ID),
		model.PutRunsRequest{Runs: []model.TaskRun{apiRun("a1", apiT0)}}))
	start := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	agy := model.TaskRun{Agent: model.AgentAgy, Source: model.RunSourceAgyGenMetadata, SourceRef: "c1", Model: "gemini-4-neon",
		APICalls: 18, PeakContextTokens: 40000, ContextWindow: 512000, StartedAt: start, EndedAt: start.Add(5 * time.Minute),
		Complete: true, Usage: []model.TaskRunUsage{{Model: "gemini-4-neon", InputTokens: 20, OutputTokens: 200, CacheReadTokens: 2000, PeakContextTokens: 40000}}}
	decodeRuns(t, putJSON(t, fmt.Sprintf("%s/api/tasks/%d/runs", srv.URL, b.ID), model.PutRunsRequest{Runs: []model.TaskRun{agy}}))
	return srv.URL, a, b
}

func status(t *testing.T, u string) int {
	t.Helper()
	r, err := http.Get(u)
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	return r.StatusCode
}

func TestGetStats(t *testing.T) {
	base, _, _ := statsServer(t)
	var got model.StatsResponse
	getJSON(t, base+"/api/stats?group_by=day", &got)
	if got.Totals.Tasks != 2 || len(got.Groups) != 2 || got.Groups[0].Key != "2026-12-20" || got.Groups[0].OutputTokens != 100 {
		t.Fatalf("stats: %+v", got)
	}
	getJSON(t, base+"/api/stats?agent=agy&from=2026-12-21&to=2026-12-22T00:00:00Z&group_by=agent", &got)
	if got.Totals.Tasks != 1 || len(got.Groups) != 1 || got.Groups[0].Key != "agy" {
		t.Fatalf("filtered stats: %+v", got)
	}
	getJSON(t, base+"/api/stats?model=claude-opus-5-5", &got)
	if got.Totals.Tasks != 1 || len(got.Groups) != 0 {
		t.Fatalf("model filter: %+v", got)
	}
	var raw map[string]json.RawMessage
	getJSON(t, base+"/api/stats", &raw)
	if string(raw["groups"]) != "[]" {
		t.Fatalf(`groups without group_by: %s, want []`, raw["groups"])
	}
}

func TestGetStatsByHourFromAnExactTime(t *testing.T) {
	base, _, b := statsServer(t) // B starts 2026-12-21 09:00Z
	var got model.StatsResponse
	getJSON(t, base+"/api/stats?group_by=hour", &got)
	if len(got.Groups) != 2 || got.Groups[0].Key != apiT0.UTC().Format("2006-01-02T15:00:00Z") || got.Groups[1].Key != "2026-12-21T09:00:00Z" {
		t.Fatalf("by hour: %+v", got.Groups)
	}
	getJSON(t, base+"/api/stats?group_by=hour&from=2026-12-21T09%3A00%3A00Z", &got)
	if got.Totals.Tasks != 1 || len(got.Groups) != 1 || got.Groups[0].Key != "2026-12-21T09:00:00Z" {
		t.Fatalf("from its start: %+v", got)
	}
	getJSON(t, base+"/api/stats?group_by=hour&from=2026-12-21T09%3A00%3A01Z", &got)
	if got.Totals.Tasks != 0 || len(got.Groups) != 0 {
		t.Fatalf("from a second later: %+v, want no runs", got)
	}
	var top []model.TopTask
	getJSON(t, base+"/api/stats/top?from=2026-12-21T08%3A59%3A59Z", &top)
	if len(top) != 1 || top[0].Task.ID != b.ID {
		t.Fatalf("top from an exact time: %+v", top)
	}
	var page model.StatsTasksPage
	getJSON(t, base+"/api/stats/tasks?from=2026-12-21T08%3A59%3A59Z", &page)
	if page.Total != 1 || page.Tasks[0].Task.ID != b.ID {
		t.Fatalf("tasks from an exact time: %+v", page)
	}
}

func TestStatsRoutesRejectBadParameters(t *testing.T) {
	base, _, _ := statsServer(t)
	for _, u := range []string{
		"/api/stats?group_by=year",
		"/api/stats?from=yesterday",
		"/api/stats?to=2026-13-40",
		"/api/stats?project_id=abc",
		"/api/stats/top?metric=karma",
		"/api/stats/top?metric=cost&limit=0",
		"/api/stats/top?metric=cost&limit=x",
		"/api/stats/tasks?limit=-1",
		"/api/stats/tasks?offset=-1",
		"/api/stats/tasks?offset=x",
		"/api/stats/tasks?all_statuses=maybe",
	} {
		if code := status(t, base+u); code != 400 {
			t.Errorf("GET %s: %d, want 400", u, code)
		}
	}
}

func TestGetStatsTop(t *testing.T) {
	base, a, b := statsServer(t)
	var top []model.TopTask
	getJSON(t, base+"/api/stats/top?metric=cost&limit=5", &top)
	if len(top) != 2 || top[0].Task.ID != a.ID || top[1].Task.ID != b.ID || top[0].RunStats.CostUSD == nil || *top[0].RunStats.CostUSD != 2.0 {
		t.Fatalf("top by cost: %+v", top)
	}
	getJSON(t, base+"/api/stats/top?metric=tokens&limit=1", &top)
	if len(top) != 1 || top[0].Task.ID != b.ID {
		t.Fatalf("top by tokens, limit 1: %+v", top)
	}
	getJSON(t, base+"/api/stats/top", &top) // metric defaults to cost
	if len(top) != 2 || top[0].Task.ID != a.ID {
		t.Fatalf("default metric: %+v", top)
	}
}

func TestGetStatsTasks(t *testing.T) {
	base, a, _ := statsServer(t)
	var page model.StatsTasksPage
	getJSON(t, base+"/api/stats/tasks", &page)
	if page.Total != 2 || len(page.Tasks) != 2 {
		t.Fatalf("page: %+v", page)
	}
	getJSON(t, base+"/api/stats/tasks?"+url.Values{"q": {"solar"}}.Encode(), &page)
	if page.Total != 1 || page.Tasks[0].Task.ID != a.ID {
		t.Fatalf("search: %+v", page)
	}
	getJSON(t, base+"/api/stats/tasks?limit=1&offset=1", &page)
	if page.Total != 2 || len(page.Tasks) != 1 {
		t.Fatalf("paging: %+v", page)
	}
}

func TestGetStatsTasksAllStatuses(t *testing.T) {
	base, a, _ := statsServer(t)
	// Create an unfinished (queued/running) task with an opus run.
	var unfinished model.Task
	resp := post(t, base+"/api/tasks", map[string]any{"app": "claudio", "title": "Still running", "prompt": "p"})
	if resp.StatusCode != 200 {
		t.Fatalf("create task: %d", resp.StatusCode)
	}
	if err := json.NewDecoder(resp.Body).Decode(&unfinished); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	decodeRuns(t, putJSON(t, fmt.Sprintf("%s/api/tasks/%d/runs", base, unfinished.ID),
		model.PutRunsRequest{Runs: []model.TaskRun{apiRun("u1", apiT0.Add(time.Hour))}}))

	// Without all_statuses, only the done opus task is returned.
	var page model.StatsTasksPage
	getJSON(t, base+"/api/stats/tasks?model=claude-opus-5-5", &page)
	if page.Total != 1 || len(page.Tasks) != 1 || page.Tasks[0].Task.ID != a.ID {
		t.Fatalf("without all_statuses: %+v", page)
	}

	// With all_statuses=1, both tasks are returned and the count equals the model group's tasks.
	var stats model.StatsResponse
	getJSON(t, base+"/api/stats?group_by=model", &stats)
	var opusTasks int
	for _, g := range stats.Groups {
		if g.Key == "claude-opus-5-5" {
			opusTasks = g.Tasks
		}
	}
	getJSON(t, base+"/api/stats/tasks?model=claude-opus-5-5&all_statuses=1", &page)
	if page.Total != opusTasks || page.Total != 2 || len(page.Tasks) != 2 {
		t.Fatalf("with all_statuses=1: total=%d (group=%d) tasks=%+v", page.Total, opusTasks, page.Tasks)
	}
	byID := map[int64]model.TaskRef{}
	for _, row := range page.Tasks {
		byID[row.Task.ID] = row.Task
	}
	if byID[unfinished.ID].Status == "" || byID[unfinished.ID].Status == model.TaskStatusDone {
		t.Fatalf("unfinished task should carry its non-done status: %+v", byID[unfinished.ID])
	}
	if byID[a.ID].Status != model.TaskStatusDone {
		t.Fatalf("done task should carry done status: %+v", byID[a.ID])
	}

	// Range filter applies equally to stats and stats/tasks?all_statuses=1.
	from := url.QueryEscape(apiT0.Add(30 * time.Minute).UTC().Format(time.RFC3339))
	getJSON(t, base+"/api/stats?group_by=model&from="+from, &stats)
	getJSON(t, base+"/api/stats/tasks?model=claude-opus-5-5&all_statuses=1&from="+from, &page)
	if page.Total != 1 || page.Tasks[0].Task.ID != unfinished.ID {
		t.Fatalf("range-filtered all_statuses: %+v", page)
	}
}

// Decision D9: the stats routes must not leak into the task views (agent, model_requested and
// model_observed are the exception made by task #673, account the one made by task #1421).
func TestTaskListsAndDetailsStayFreeOfRunData(t *testing.T) {
	base, a, _ := statsServer(t)
	var list []map[string]any
	getJSON(t, base+"/api/tasks?status=done", &list)
	var one map[string]any
	getJSON(t, fmt.Sprintf("%s/api/tasks/%d", base, a.ID), &one)
	for _, m := range append(list, one) {
		for _, k := range []string{"model", "effort", "run_stats", "runs", "usage"} {
			if _, ok := m[k]; ok {
				t.Errorf("task JSON has %q: %v", k, m)
			}
		}
	}
}
