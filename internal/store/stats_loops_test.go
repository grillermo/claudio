package store

import (
	"database/sql/driver"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"claudio/internal/model"
)

// seedWeeklyLimit records a 10-point rise for one account so 100% of that week equals weekSize.
func seedWeeklyLimit(t *testing.T, s *Store, now *time.Time, at time.Time, account string, weekSize float64) {
	t.Helper()
	*now = at.Add(time.Hour)
	reset := at.Add(3 * 24 * time.Hour)
	if _, err := s.RecordWeeklyLimitReadings([]model.WeeklyLimitReading{
		{Account: account, ReadAt: at, Pct: 10, ResetsAt: reset, WeightUSD: 0},
		{Account: account, ReadAt: at.Add(time.Hour), Pct: 20, ResetsAt: reset, WeightUSD: weekSize * 0.10},
	}); err != nil {
		t.Fatal(err)
	}
}

func pricedPassRun(ref string, start time.Time, cost float64) model.TaskRun {
	c := cost
	return model.TaskRun{
		Agent: model.AgentClaude, Source: model.RunSourceClaudeResult, SourceRef: ref,
		Model: "claude-sonnet-5-6", APICalls: 3, CostUSD: &c, CostSource: model.CostSourceClaudeCode,
		StartedAt: start, EndedAt: start.Add(time.Minute), Complete: true,
		Usage: []model.TaskRunUsage{{
			Model: "claude-sonnet-5-6", InputTokens: 100, OutputTokens: 50, CacheReadTokens: 1000, CostUSD: &c,
		}},
	}
}

func TestStatsIncludesPassesLoopFilterLoopPartAndWeeklyPct(t *testing.T) {
	s, now := newStore(t)
	day1 := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC) // week 2026-12-21
	seedWeeklyLimit(t, s, now, day1, "claude@grillermo.com", 2000)

	// Loop 1: run task ($2, server), created task ($4, readitsoon), follow-up ($6, readitsoon), planning pass ($1, readitsoon).
	lp, runTask := startLoopRun(t, s, "App updates")
	if _, err := s.UpsertTaskRuns(runTask.ID, []model.TaskRun{claudeRun("r1", day1, opusUsage(), sonnetUsage())}); err != nil {
		t.Fatal(err)
	}
	added, _, err := s.AddLoopTask(model.AddLoopTaskRequest{
		CallerTaskID: runTask.ID, App: "readitsoon", Title: "Update readitsoon",
		Prompt: "update", Subject: "readitsoon", Fingerprint: "rails@8.1.2",
	})
	if err != nil {
		t.Fatal(err)
	}
	setStatusAt(t, s, runTask.ID, model.TaskStatusDone, day1.Add(time.Hour))
	createdCost := 4.0
	createdRun := claudeRun("c1", day1.Add(10*time.Minute), model.TaskRunUsage{
		Model: "claude-sonnet-5-6", InputTokens: 100, OutputTokens: 200, CacheReadTokens: 500, CostUSD: &createdCost, PeakContextTokens: 50000,
	})
	createdRun.CostUSD = &createdCost
	if _, err := s.UpsertTaskRuns(*added.TaskID, []model.TaskRun{createdRun}); err != nil {
		t.Fatal(err)
	}
	setStatusAt(t, s, *added.TaskID, model.TaskStatusDone, day1.Add(2*time.Hour))

	follow := addTask(t, s, model.CreateTaskRequest{App: "readitsoon", Title: "Fix warning", Prompt: "fix", SourceTaskID: *added.TaskID})
	followCost := 6.0
	followRun := claudeRun("f1", day1.Add(20*time.Minute), model.TaskRunUsage{
		Model: "claude-opus-5-6", InputTokens: 50, OutputTokens: 300, CostUSD: &followCost, PeakContextTokens: 60000,
	})
	followRun.CostUSD = &followCost
	if _, err := s.UpsertTaskRuns(follow.ID, []model.TaskRun{followRun}); err != nil {
		t.Fatal(err)
	}
	setStatusAt(t, s, follow.ID, model.TaskStatusDone, day1.Add(3*time.Hour))

	// Orchestrator pass belonging to the same loop run (failed job, or even a deleted job, still counts).
	job, err := s.QueueOrchestrate("readitsoon", model.OrchestrateRequest{Summary: "Plan follow-up", SourceTaskID: follow.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpsertOrchestratorRuns(job.ID, []model.TaskRun{pricedPassRun("p1", day1.Add(25*time.Minute), 1.0)}); err != nil {
		t.Fatal(err)
	}
	// Delete the orchestrate job row to prove stats never inner-joins orchestrate_jobs.
	if _, err := s.db.Exec(`DELETE FROM orchestrate_jobs WHERE id=?`, job.ID); err != nil {
		t.Fatal(err)
	}

	// Non-loop agy task (no cost/pct) + non-loop planning pass ($2).
	normal := queuedTask(t, s, "claudio")
	agy := model.TaskRun{
		Agent: model.AgentAgy, Source: model.RunSourceAgyGenMetadata, SourceRef: "agy-1", Model: "gemini-4-neon",
		APICalls: 5, PeakContextTokens: 40000, ContextWindow: 512000, StartedAt: day1.Add(30 * time.Minute),
		EndedAt: day1.Add(35 * time.Minute), Complete: true,
		Usage: []model.TaskRunUsage{{Model: "gemini-4-neon", InputTokens: 10, OutputTokens: 20}},
	}
	if _, err := s.UpsertTaskRuns(normal.ID, []model.TaskRun{agy}); err != nil {
		t.Fatal(err)
	}
	setStatusAt(t, s, normal.ID, model.TaskStatusDone, day1.Add(4*time.Hour))
	normalJob, err := s.QueueOrchestrate("claudio", model.OrchestrateRequest{Summary: "Normal plan"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpsertOrchestratorRuns(normalJob.ID, []model.TaskRun{pricedPassRun("p-normal", day1.Add(35*time.Minute), 2.0)}); err != nil {
		t.Fatal(err)
	}

	// 1. ListTaskRuns attaches weekly_pct beside cost_usd on both run and usage rows.
	runs, err := s.ListTaskRuns(runTask.ID)
	if err != nil || len(runs) != 1 || runs[0].CostUSD == nil || *runs[0].CostUSD != 2.0 ||
		runs[0].WeeklyPct == nil || !nearPct(*runs[0].WeeklyPct, 0.1) {
		t.Fatalf("ListTaskRuns: %+v, %v", runs, err)
	}
	if runs[0].Usage[0].WeeklyPct == nil || !nearPct(*runs[0].Usage[0].WeeklyPct, 0.075) {
		t.Fatalf("ListTaskRuns usage[0] (opus $1.5 / 2000): %+v", runs[0].Usage[0])
	}

	// 2. Unfiltered Stats includes both orchestrator passes in cost/pct/tokens, but tasks == 4 (passes excluded).
	all, err := s.Stats(model.StatsFilter{})
	if err != nil {
		t.Fatal(err)
	}
	// Total cost = 2 + 4 + 6 + 1 (loop pass) + 2 (normal pass) = $15 -> 0.75% of 2000.
	if all.Totals.Tasks != 4 || all.Totals.TasksWithoutPct != 1 ||
		all.Totals.CostUSD == nil || !nearPct(*all.Totals.CostUSD, 15.0) ||
		all.Totals.WeeklyPct == nil || !nearPct(*all.Totals.WeeklyPct, 0.75) {
		t.Fatalf("all stats totals: %+v", all.Totals)
	}
	if !all.WeeklyLimit.Measured || all.WeeklyLimit.TotalWeekSize == nil || !nearPct(*all.WeeklyLimit.TotalWeekSize, 2000) || len(all.WeeklyLimit.Accounts) != 1 {
		t.Fatalf("weekly_limit: %+v", all.WeeklyLimit)
	}

	// 3. loop=any vs loop=none add up to unfiltered totals.
	loopAny, err := s.Stats(model.StatsFilter{Loop: model.LoopFilterAny})
	if err != nil {
		t.Fatal(err)
	}
	loopNone, err := s.Stats(model.StatsFilter{Loop: model.LoopFilterNone})
	if err != nil {
		t.Fatal(err)
	}
	if loopAny.Totals.Tasks != 3 || !nearPct(*loopAny.Totals.CostUSD, 13.0) || !nearPct(*loopAny.Totals.WeeklyPct, 0.65) {
		t.Fatalf("loop=any: %+v", loopAny.Totals)
	}
	if loopNone.Totals.Tasks != 1 || loopNone.Totals.TasksWithoutPct != 1 || !nearPct(*loopNone.Totals.CostUSD, 2.0) || !nearPct(*loopNone.Totals.WeeklyPct, 0.1) {
		t.Fatalf("loop=none: %+v", loopNone.Totals)
	}

	// 4. group_by=loop_part for loop=<id> splits into run, created, follow_up, planning and adds up to loop totals.
	byPart, err := s.Stats(model.StatsFilter{Loop: fmt.Sprintf("%d", lp.ID), GroupBy: model.GroupByLoopPart})
	if err != nil {
		t.Fatal(err)
	}
	parts := map[string]model.StatsGroup{}
	var sumPct float64
	for _, g := range byPart.Groups {
		parts[g.Key] = g
		if g.WeeklyPct != nil {
			sumPct += *g.WeeklyPct
		}
	}
	if len(parts) != 4 || !nearPct(*parts[model.LoopPartRun].WeeklyPct, 0.1) ||
		!nearPct(*parts[model.LoopPartCreated].WeeklyPct, 0.2) ||
		!nearPct(*parts[model.LoopPartFollowUp].WeeklyPct, 0.3) ||
		!nearPct(*parts[model.LoopPartPlanning].WeeklyPct, 0.05) ||
		parts[model.LoopPartPlanning].Tasks != 0 ||
		!nearPct(sumPct, *byPart.Totals.WeeklyPct) {
		t.Fatalf("by loop_part: %+v (totals %+v)", parts, byPart.Totals)
	}

	// 5. TopTasks and StatsTasks filter by loop, exclude passes, and support metric=weekly_pct.
	top, err := s.TopTasks(model.StatsFilter{Loop: fmt.Sprintf("%d", lp.ID)}, model.MetricWeeklyPct, 10)
	if err != nil {
		t.Fatal(err)
	}
	gotIDs := []int64{}
	for _, row := range top {
		gotIDs = append(gotIDs, row.Task.ID)
		if row.RunStats.CostUSD == nil || row.RunStats.WeeklyPct == nil {
			t.Errorf("top task %d missing cost/weekly_pct: %+v", row.Task.ID, row.RunStats)
		}
	}
	if !slices.Equal(gotIDs, []int64{follow.ID, *added.TaskID, runTask.ID}) {
		t.Fatalf("top by weekly_pct = %v, want [%d %d %d]", gotIDs, follow.ID, *added.TaskID, runTask.ID)
	}
	page, err := s.StatsTasks(model.StatsFilter{Loop: model.LoopFilterNone}, "", 10, 0)
	if err != nil || page.Total != 1 || page.Tasks[0].Task.ID != normal.ID || page.Tasks[0].RunStats.WeeklyPct != nil {
		t.Fatalf("StatsTasks loop=none: %+v, %v", page, err)
	}

	// 6. Invalid loop filter returns ErrInvalidFilter.
	for _, bad := range []string{"0", "-2", "sentry", "all"} {
		if _, err := s.Stats(model.StatsFilter{Loop: bad}); !errors.Is(err, ErrInvalidFilter) {
			t.Errorf("loop=%q: err = %v, want ErrInvalidFilter", bad, err)
		}
	}
}

func TestStatsPassesFollowTheSameFiltersAsTaskRuns(t *testing.T) {
	s, now := newStore(t)
	// A Tuesday late enough that the pass below starts the next day.
	start := time.Date(2026, 12, 22, 23, 50, 0, 0, time.UTC)
	seedWeeklyLimit(t, s, now, start, "claude@grillermo.com", 2000)

	lp, runTask := startLoopRun(t, s, "App updates")
	if _, err := s.UpsertTaskRuns(runTask.ID, []model.TaskRun{claudeRun("r1", start, opusUsage(), sonnetUsage())}); err != nil {
		t.Fatal(err)
	}
	job, err := s.QueueOrchestrate("readitsoon", model.OrchestrateRequest{Summary: "Plan", SourceTaskID: runTask.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpsertOrchestratorRuns(job.ID, []model.TaskRun{pricedPassRun("p1", start.Add(20*time.Minute), 1.0)}); err != nil {
		t.Fatal(err)
	}

	stats := func(f model.StatsFilter) model.StatsResponse {
		t.Helper()
		resp, err := s.Stats(f)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}
	cost := func(f model.StatsFilter, want float64, tasks int) {
		t.Helper()
		g := stats(f).Totals
		var got float64
		if g.CostUSD != nil {
			got = *g.CostUSD
		}
		if !nearPct(got, want) || g.Tasks != tasks {
			t.Errorf("%+v: cost %v tasks %d, want %v %d", f, got, g.Tasks, want, tasks)
		}
	}
	project := int64(999)
	cost(model.StatsFilter{App: "readitsoon"}, 1, 0)
	cost(model.StatsFilter{App: "server"}, 2, 1)
	cost(model.StatsFilter{Agent: model.AgentAgy}, 0, 0)
	cost(model.StatsFilter{Agent: model.AgentClaude}, 3, 1)
	cost(model.StatsFilter{Model: "claude-sonnet-5-6"}, 1, 0) // only the pass used it
	cost(model.StatsFilter{From: start.Add(15 * time.Minute)}, 1, 0)
	cost(model.StatsFilter{To: start.Add(15 * time.Minute)}, 2, 1)
	cost(model.StatsFilter{ProjectID: &project}, 0, 0) // passes have no project

	days := stats(model.StatsFilter{GroupBy: model.GroupByDay}).Groups
	if len(days) != 2 || days[0].Key != "2026-12-22" || days[0].Tasks != 1 ||
		days[1].Key != "2026-12-23" || days[1].Tasks != 0 || days[1].CostUSD == nil || *days[1].CostUSD != 1 {
		t.Errorf("each session counts on the day it started: %+v", days)
	}
	var byModel float64
	for _, g := range stats(model.StatsFilter{GroupBy: model.GroupByModel}).Groups {
		byModel += *g.WeeklyPct
	}
	if !nearPct(byModel, 0.15) {
		t.Errorf("weekly_pct by model adds to %v, want 0.15", byModel)
	}

	// A deleted loop keeps its usage.
	if _, err := s.DeleteLoop(lp.Slug); err != nil {
		t.Fatal(err)
	}
	cost(model.StatsFilter{Loop: fmt.Sprint(lp.ID)}, 3, 1)
	cost(model.StatsFilter{Loop: model.LoopFilterAny}, 3, 1)
}

// A session with one unpriced model has no cost of its own but keeps priced usage rows. It has no
// percentage in any view, so that the totals don't change with the grouping.
func TestStatsSessionWithAnUnpricedModelHasNoWeeklyPctInAnyView(t *testing.T) {
	s, now := newStore(t)
	day := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	seedWeeklyLimit(t, s, now, day, "claude@grillermo.com", 2000)

	unpriced := model.TaskRunUsage{Model: "claude-unknown-1", InputTokens: 7}
	task := queuedTask(t, s, "claudio")
	run := claudeRun("r1", day, opusUsage(), unpriced)
	run.CostUSD = nil
	if _, err := s.UpsertTaskRuns(task.ID, []model.TaskRun{run}); err != nil {
		t.Fatal(err)
	}
	job, err := s.QueueOrchestrate("claudio", model.OrchestrateRequest{Summary: "Plan"})
	if err != nil {
		t.Fatal(err)
	}
	pass := pricedPassRun("p1", day, 1.0)
	pass.CostUSD = nil
	pass.Usage = append(pass.Usage, unpriced)
	if _, err := s.UpsertOrchestratorRuns(job.ID, []model.TaskRun{pass}); err != nil {
		t.Fatal(err)
	}

	for _, f := range []model.StatsFilter{
		{}, {GroupBy: model.GroupByApp}, {GroupBy: model.GroupByModel}, {GroupBy: model.GroupByLoopPart},
		{Model: "claude-opus-5-5"}, {Model: "claude-sonnet-5-6"},
	} {
		resp, err := s.Stats(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, g := range append(resp.Groups, resp.Totals) {
			if g.WeeklyPct != nil || g.TasksWithoutPct != g.Tasks {
				t.Errorf("%+v group %q: weekly_pct %v, %d of %d tasks without one", f, g.Key, g.WeeklyPct, g.TasksWithoutPct, g.Tasks)
			}
		}
	}
	// cost_usd still reports what the priced usage rows add up to.
	byModel, err := s.Stats(model.StatsFilter{GroupBy: model.GroupByModel})
	if err != nil || byModel.Totals.CostUSD == nil || !nearPct(*byModel.Totals.CostUSD, 2.5) {
		t.Errorf("cost_usd by model: %+v, %v", byModel.Totals, err)
	}

	runs, err := s.ListTaskRuns(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range runs[0].Usage {
		if u.WeeklyPct != nil {
			t.Errorf("usage row %s has weekly_pct %v", u.Model, *u.WeeklyPct)
		}
	}
	top, err := s.TopTasks(model.StatsFilter{Model: "claude-opus-5-5"}, model.MetricWeeklyPct, 10)
	if err != nil || len(top) != 1 || top[0].RunStats.WeeklyPct != nil {
		t.Errorf("top: %+v, %v", top, err)
	}
}

func TestStatsLoopsActivePausedDeletedAgyAndAddingUp(t *testing.T) {
	s, now := newStore(t)
	day1 := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	seedWeeklyLimit(t, s, now, day1, "claude@grillermo.com", 2000)

	// No loops and no usage -> empty list (UI hides section).
	empty, err := s.StatsLoops(model.StatsFilter{})
	if err != nil || len(empty.Loops) != 0 || empty.Totals.Runs != 0 || empty.Totals.WeeklyPct != nil {
		t.Fatalf("empty StatsLoops: %+v, %v", empty, err)
	}

	// Loop 1 (active, 2 runs: run 1 has $2 + created $4 + pass $1 = $7; run 2 is agy-only with no cost).
	lp1, run1Task := startLoopRun(t, s, "App updates")
	if _, err := s.UpsertTaskRuns(run1Task.ID, []model.TaskRun{claudeRun("u1", day1, opusUsage(), sonnetUsage())}); err != nil {
		t.Fatal(err)
	}
	added, _, err := s.AddLoopTask(model.AddLoopTaskRequest{
		CallerTaskID: run1Task.ID, App: "readitsoon", Title: "Update readitsoon", Prompt: "p", Subject: "readitsoon", Fingerprint: "a",
	})
	if err != nil {
		t.Fatal(err)
	}
	c4 := 4.0
	cr := claudeRun("u2", day1.Add(time.Hour), model.TaskRunUsage{Model: "claude-sonnet-5-6", InputTokens: 50, OutputTokens: 50, CostUSD: &c4})
	cr.CostUSD = &c4
	if _, err := s.UpsertTaskRuns(*added.TaskID, []model.TaskRun{cr}); err != nil {
		t.Fatal(err)
	}
	job, err := s.QueueOrchestrate("readitsoon", model.OrchestrateRequest{Summary: "Plan", SourceTaskID: *added.TaskID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpsertOrchestratorRuns(job.ID, []model.TaskRun{pricedPassRun("p1", day1.Add(2*time.Hour), 1.0)}); err != nil {
		t.Fatal(err)
	}
	setStatusAt(t, s, run1Task.ID, model.TaskStatusDone, day1.Add(3*time.Hour))

	// Run 2 of lp1 on agy (no cost).
	run2, err := s.RunLoopNow(lp1.Slug, model.RunLoopRequest{})
	if err != nil {
		t.Fatal(err)
	}
	agy := model.TaskRun{
		Agent: model.AgentAgy, Source: model.RunSourceAgyGenMetadata, SourceRef: "agy-run-2", Model: "gemini-4-neon",
		StartedAt: day1.Add(4 * time.Hour), EndedAt: day1.Add(5 * time.Hour), Complete: true,
		Usage: []model.TaskRunUsage{{Model: "gemini-4-neon", InputTokens: 100, OutputTokens: 200}},
	}
	if _, err := s.UpsertTaskRuns(run2.Task.ID, []model.TaskRun{agy}); err != nil {
		t.Fatal(err)
	}
	setStatusAt(t, s, run2.Task.ID, model.TaskStatusDone, day1.Add(5*time.Hour))

	// Run 3 of lp1 has no collected usage yet -> must NOT be counted.
	if _, err := s.RunLoopNow(lp1.Slug, model.RunLoopRequest{}); err != nil {
		t.Fatal(err)
	}

	// Loop 2 (paused, 0 runs) -> stays in the list.
	paused, err := s.CreateLoop(model.CreateLoopRequest{
		Name: "Paused loop", Trigger: model.LoopTriggerEvent, App: "claudio", Prompt: "Check",
	})
	if err != nil {
		t.Fatal(err)
	}
	off := false
	if _, err := s.UpdateLoop(paused.Slug, model.UpdateLoopRequest{Enabled: &off}); err != nil {
		t.Fatal(err)
	}

	// Loop 3 (deleted after 1 agy-only run -> appears with deleted=true, weekly_pct=nil, tasks_without_pct=1).
	lp3, run3Task := startLoopRun(t, s, "Old Sentry")
	agy3 := agy
	agy3.SourceRef = "agy-run-3"
	if _, err := s.UpsertTaskRuns(run3Task.ID, []model.TaskRun{agy3}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DeleteLoop(lp3.Slug); err != nil {
		t.Fatal(err)
	}

	// Loop 4 (deleted with NO usage) -> left out of the list.
	lp4, err := s.CreateLoop(model.CreateLoopRequest{
		Name: "Never ran", Trigger: model.LoopTriggerEvent, App: "claudio", Prompt: "Check",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DeleteLoop(lp4.Slug); err != nil {
		t.Fatal(err)
	}

	got, err := s.StatsLoops(model.StatsFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Loops) != 3 {
		t.Fatalf("want 3 loops (lp1, lp3 deleted, paused), got %+v", got.Loops)
	}
	// Sorted largest weekly_pct first, then tokens desc: lp1 (0.35%), lp3 (nil, 300 tokens), paused (nil, 0 tokens).
	if got.Loops[0].ID != lp1.ID || got.Loops[0].Runs != 2 || got.Loops[0].Tasks != 3 || got.Loops[0].TasksWithoutPct != 1 ||
		got.Loops[0].WeeklyPct == nil || !nearPct(*got.Loops[0].WeeklyPct, 0.35) {
		t.Fatalf("loops[0] (lp1): %+v", got.Loops[0])
	}
	if got.Loops[1].ID != lp3.ID || !got.Loops[1].Deleted || got.Loops[1].Runs != 1 ||
		got.Loops[1].TasksWithoutPct != 1 || got.Loops[1].WeeklyPct != nil {
		t.Fatalf("loops[1] (deleted agy-only lp3 must have nil weekly_pct): %+v", got.Loops[1])
	}
	if got.Loops[2].ID != paused.ID || got.Loops[2].Enabled || got.Loops[2].Deleted || got.Loops[2].Runs != 0 || got.Loops[2].WeeklyPct != nil {
		t.Fatalf("loops[2] (paused): %+v", got.Loops[2])
	}

	// Totals must equal GET /api/stats?loop=any under every filter.
	for _, f := range []model.StatsFilter{
		{},
		{App: "readitsoon"},
		{Agent: model.AgentAgy},
		{Model: "claude-sonnet-5-6"},
		{From: day1.Add(30 * time.Minute)},
	} {
		ls, err := s.StatsLoops(f)
		if err != nil {
			t.Fatal(err)
		}
		sf := f
		sf.Loop = model.LoopFilterAny
		st, err := s.Stats(sf)
		if err != nil {
			t.Fatal(err)
		}
		stTokens := st.Totals.InputTokens + st.Totals.OutputTokens + st.Totals.CacheReadTokens + st.Totals.CacheWriteTokens
		if ls.Totals.TotalTokens != stTokens || ls.Totals.Tasks != st.Totals.Tasks || ls.Totals.TasksWithoutPct != st.Totals.TasksWithoutPct {
			t.Errorf("filter %+v: StatsLoops totals %+v != Stats(loop=any) %+v", f, ls.Totals, st.Totals)
		}
		if (ls.Totals.WeeklyPct == nil) != (st.Totals.WeeklyPct == nil) ||
			(ls.Totals.WeeklyPct != nil && !nearPct(*ls.Totals.WeeklyPct, *st.Totals.WeeklyPct)) {
			t.Errorf("filter %+v: weekly_pct %v != %v", f, ls.Totals.WeeklyPct, st.Totals.WeeklyPct)
		}
	}

	// loop=none returns empty loops and zero totals.
	none, err := s.StatsLoops(model.StatsFilter{Loop: model.LoopFilterNone})
	if err != nil || len(none.Loops) != 0 || none.Totals.TotalTokens != 0 {
		t.Fatalf("loop=none: %+v, %v", none, err)
	}
}

// A session with one unpriced model has priced usage rows but no percentage in any loop view, and
// the loop rows, their parts and the totals agree with /api/stats under every filter.
func TestStatsLoopsUnpricedSessionAndAddingUp(t *testing.T) {
	s, now := newStore(t)
	day := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	seedWeeklyLimit(t, s, now, day, "claude@grillermo.com", 2000)

	unpricedRun := func(ref string) model.TaskRun {
		run := claudeRun(ref, day, opusUsage(), model.TaskRunUsage{Model: "claude-unknown-1", InputTokens: 7})
		run.CostUSD = nil
		return run
	}
	// Loop A has only the unpriced session; loop B has one too, beside a priced pass.
	lpA, taskA := startLoopRun(t, s, "Unpriced")
	if _, err := s.UpsertTaskRuns(taskA.ID, []model.TaskRun{unpricedRun("a1")}); err != nil {
		t.Fatal(err)
	}
	lpB, taskB := startLoopRun(t, s, "Mixed")
	if _, err := s.UpsertTaskRuns(taskB.ID, []model.TaskRun{unpricedRun("b1")}); err != nil {
		t.Fatal(err)
	}
	job, err := s.QueueOrchestrate("claudio", model.OrchestrateRequest{Summary: "Plan", SourceTaskID: taskB.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpsertOrchestratorRuns(job.ID, []model.TaskRun{pricedPassRun("p1", day, 1.0)}); err != nil {
		t.Fatal(err)
	}

	project := int64(999)
	filters := []model.StatsFilter{
		{}, {App: "server"}, {App: "claudio"}, {Agent: model.AgentClaude}, {ProjectID: &project},
		{Model: "claude-opus-5-5"}, {Model: "claude-sonnet-5-6"}, {Model: "claude-unknown-1"},
		{To: day}, {Loop: fmt.Sprint(lpA.ID)}, {Loop: fmt.Sprint(lpB.ID)}, {Loop: model.LoopFilterAny},
	}
	for _, f := range filters {
		got, err := s.StatsLoops(f)
		if err != nil {
			t.Fatal(err)
		}
		var runs, tasks, without int
		var tokens int64
		var cost, pct float64
		for _, row := range got.Loops {
			runs, tasks, without = runs+row.Runs, tasks+row.Tasks, without+row.TasksWithoutPct
			tokens += row.TotalTokens
			cost += deref(row.CostUSD)
			pct += deref(row.WeeklyPct)
			if row.ID == lpA.ID && (row.WeeklyPct != nil || row.TasksWithoutPct != row.Tasks) {
				t.Errorf("%+v loop A: %+v, want no weekly_pct", f, row)
			}

			one := f
			one.Loop, one.GroupBy = fmt.Sprint(row.ID), model.GroupByLoopPart
			st, err := s.Stats(one)
			if err != nil {
				t.Fatal(err)
			}
			var partTokens int64
			var partPct float64
			for _, g := range st.Groups {
				partTokens += g.InputTokens + g.OutputTokens + g.CacheReadTokens + g.CacheWriteTokens
				partPct += deref(g.WeeklyPct)
			}
			if partTokens != row.TotalTokens || !nearPct(partPct, deref(row.WeeklyPct)) {
				t.Errorf("%+v loop %d: parts %d tokens %v pct, row %+v", f, row.ID, partTokens, partPct, row)
			}
		}
		tot := got.Totals
		if runs != tot.Runs || tasks != tot.Tasks || without != tot.TasksWithoutPct || tokens != tot.TotalTokens ||
			!nearPct(cost, deref(tot.CostUSD)) || !nearPct(pct, deref(tot.WeeklyPct)) {
			t.Errorf("%+v: loops don't add up to totals %+v: %+v", f, tot, got.Loops)
		}
		sf := f
		if sf.Loop == "" {
			sf.Loop = model.LoopFilterAny
		}
		st, err := s.Stats(sf)
		if err != nil {
			t.Fatal(err)
		}
		g := st.Totals
		if tot.Tasks != g.Tasks || tot.TasksWithoutPct != g.TasksWithoutPct ||
			tot.TotalTokens != g.InputTokens+g.OutputTokens+g.CacheReadTokens+g.CacheWriteTokens ||
			(tot.CostUSD == nil) != (g.CostUSD == nil) || !nearPct(deref(tot.CostUSD), deref(g.CostUSD)) ||
			(tot.WeeklyPct == nil) != (g.WeeklyPct == nil) || !nearPct(deref(tot.WeeklyPct), deref(g.WeeklyPct)) {
			t.Errorf("%+v: StatsLoops totals %+v != Stats %+v", f, tot, g)
		}
	}

	// Only the pass is priced.
	all, err := s.StatsLoops(model.StatsFilter{})
	if err != nil || all.Totals.Runs != 2 || all.Totals.TasksWithoutPct != 2 || !nearPct(deref(all.Totals.WeeklyPct), 0.05) {
		t.Fatalf("totals: %+v, %v", all.Totals, err)
	}
	if _, err := s.StatsLoops(model.StatsFilter{Loop: "bad"}); !errors.Is(err, ErrInvalidFilter) {
		t.Errorf("loop=bad: err = %v, want ErrInvalidFilter", err)
	}
}

func deref(p *float64) float64 {
	if p == nil {
		return 0
	}
	return *p
}

// changingArg binds a different value at each query, as if a run were stored between the two
// queries of loadRuns.
type changingArg struct{ values []int64 }

func (a *changingArg) Value() (driver.Value, error) {
	v := a.values[0]
	if len(a.values) > 1 {
		a.values = a.values[1:]
	}
	return v, nil
}

// A usage row of a run that the first query did not read is skipped, not given to another run.
func TestLoadRunsSkipsUsageOfAnUnreadRun(t *testing.T) {
	s, _ := newStore(t)
	first, second := queuedTask(t, s, "claudio"), queuedTask(t, s, "claudio")
	if _, err := s.UpsertTaskRuns(first.ID, []model.TaskRun{claudeRun("r1", t0, opusUsage())}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpsertTaskRuns(second.ID, []model.TaskRun{claudeRun("r2", t0, sonnetUsage())}); err != nil {
		t.Fatal(err)
	}
	runs, err := s.loadRuns(`WHERE r.task_id<=?`, &changingArg{values: []int64{first.ID, second.ID}})
	if err != nil || len(runs) != 1 || len(runs[0].Usage) != 1 || runs[0].Usage[0].Model != "claude-opus-5-5" {
		t.Fatalf("loadRuns: %+v, %v", runs, err)
	}
}
