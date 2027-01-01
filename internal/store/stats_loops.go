package store

import (
	"cmp"
	"database/sql"
	"errors"
	"math"
	"slices"
	"strconv"
	"time"

	"claudio/internal/model"
)

// aggregateLoopTotals is aggregate for loop views: the same sums, plus the loop runs the rows
// come from and their total tokens.
func aggregateLoopTotals(rows []statRow) model.LoopStatsTotals {
	g := aggregate("", rows)
	runs := map[int64]bool{}
	for _, r := range rows {
		if r.loopRunID != 0 {
			runs[r.loopRunID] = true
		}
	}
	return model.LoopStatsTotals{
		Runs: len(runs), Tasks: g.Tasks, TasksWithoutPct: g.TasksWithoutPct,
		InputTokens: g.InputTokens, OutputTokens: g.OutputTokens,
		CacheReadTokens: g.CacheReadTokens, CacheWriteTokens: g.CacheWriteTokens,
		TotalTokens: g.InputTokens + g.OutputTokens + g.CacheReadTokens + g.CacheWriteTokens,
		CostUSD:     g.CostUSD, WeeklyPct: g.WeeklyPct,
	}
}

// compareLoopRows orders the largest weekly_pct first (unknown last), then the most tokens,
// then the id. Percentages are compared to 9 decimals, so that float rounding doesn't break a tie.
func compareLoopRows(a, b model.LoopStatsRow) int {
	pct := func(p *float64) float64 {
		if p == nil {
			return -1
		}
		return math.Round(*p*1e9) / 1e9
	}
	return cmp.Or(
		cmp.Compare(pct(b.WeeklyPct), pct(a.WeeklyPct)),
		cmp.Compare(b.TotalTokens, a.TotalTokens),
		cmp.Compare(a.ID, b.ID),
	)
}

// StatsLoops returns the usage of all loops passing f, and one row per loop, in the order of
// compareLoopRows. Active and paused loops stay in the list even without usage; a deleted one
// only appears when it has some under f. f.GroupBy is ignored. ErrInvalidFilter for an unknown
// f.Loop.
func (s *Store) StatsLoops(f model.StatsFilter) (model.LoopStatsResponse, error) {
	_, loopArgs, err := loopCond(f.Loop, "loop_run_id")
	if err != nil {
		return model.LoopStatsResponse{}, err
	}
	limit, err := s.WeeklyLimitStatus()
	if err != nil {
		return model.LoopStatsResponse{}, err
	}
	resp := model.LoopStatsResponse{Loops: []model.LoopStatsRow{}, WeeklyLimit: limit}
	if f.Loop == model.LoopFilterNone {
		return resp, nil
	}
	f.GroupBy = ""
	if f.Loop == "" {
		f.Loop = model.LoopFilterAny
	}
	rows, err := s.loadStatRows(f, true)
	if err != nil {
		return model.LoopStatsResponse{}, err
	}
	byLoop := map[int64][]statRow{}
	for _, r := range rows {
		byLoop[r.loopID] = append(byLoop[r.loopID], r)
	}
	resp.Totals = aggregateLoopTotals(rows)

	loops, err := s.db.Query(`SELECT id, slug, name, enabled, deleted_at FROM loops`)
	if err != nil {
		return model.LoopStatsResponse{}, err
	}
	defer loops.Close()
	for loops.Next() {
		var row model.LoopStatsRow
		var deletedAt sql.NullInt64
		if err := loops.Scan(&row.ID, &row.Slug, &row.Name, &row.Enabled, &deletedAt); err != nil {
			return model.LoopStatsResponse{}, err
		}
		row.Deleted = deletedAt.Valid
		matched := byLoop[row.ID]
		// A loop id filter leaves only that loop.
		if len(loopArgs) > 0 && loopArgs[0] != row.ID || row.Deleted && len(matched) == 0 {
			continue
		}
		row.LoopStatsTotals = aggregateLoopTotals(matched)
		resp.Loops = append(resp.Loops, row)
	}
	if err := loops.Err(); err != nil {
		return model.LoopStatsResponse{}, err
	}
	slices.SortFunc(resp.Loops, compareLoopRows)
	return resp, nil
}

// StatsLoopRuns returns one page of the runs of loopID that have usage passing f, newest first,
// each with its totals, planning and tasks under f. The runs add up to the loop's row in
// StatsLoops, and each run's tasks and planning to the run. loopID replaces f.Loop. A soft-deleted
// loop still answers; ErrNotFound when there never was one.
func (s *Store) StatsLoopRuns(loopID int64, f model.StatsFilter, limit, offset int) (model.LoopRunsStatsPage, error) {
	page := model.LoopRunsStatsPage{Runs: []model.LoopRunStats{}}
	var deletedAt sql.NullInt64
	err := s.db.QueryRow(`SELECT id, slug, name, enabled, deleted_at FROM loops WHERE id=?`, loopID).
		Scan(&page.Loop.ID, &page.Loop.Slug, &page.Loop.Name, &page.Loop.Enabled, &deletedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return page, ErrNotFound
	}
	if err != nil {
		return page, err
	}
	page.Loop.Deleted = deletedAt.Valid
	if page.WeeklyLimit, err = s.WeeklyLimitStatus(); err != nil {
		return page, err
	}

	f.GroupBy, f.Loop = "", strconv.FormatInt(loopID, 10)
	rows, err := s.loadStatRows(f, true)
	if err != nil {
		return page, err
	}
	byRun := map[int64][]statRow{}
	for _, r := range rows {
		byRun[r.loopRunID] = append(byRun[r.loopRunID], r)
	}
	// Which runs count is only known from their rows, so the page is cut here, not in SQL.
	runs, err := s.loopRunsIn(loopID, byRun)
	if err != nil {
		return page, err
	}
	page.Total = len(runs)
	runs = runs[min(offset, len(runs)):]
	runs = runs[:min(limit, len(runs))]

	var taskIDs []int64
	seen := map[int64]bool{}
	for _, run := range runs {
		for _, r := range byRun[run.ID] {
			if r.taskID != 0 && !seen[r.taskID] {
				seen[r.taskID] = true
				taskIDs = append(taskIDs, r.taskID)
			}
		}
	}
	refs, err := s.taskRefs(taskIDs)
	if err != nil {
		return page, err
	}
	for _, run := range runs {
		fillLoopRun(&run, byRun[run.ID], refs)
		page.Runs = append(page.Runs, run)
	}
	return page, nil
}

// loopRunsIn returns the runs of loopID that are keys of in, without their usage, latest start
// first.
func (s *Store) loopRunsIn(loopID int64, in map[int64][]statRow) ([]model.LoopRunStats, error) {
	rows, err := s.db.Query(`SELECT id, cause, subject, task_id, COALESCE(started_at, created_at) AS at
		FROM loop_runs WHERE loop_id=? ORDER BY at DESC, id DESC`, loopID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.LoopRunStats
	for rows.Next() {
		var run model.LoopRunStats
		var taskID sql.NullInt64
		var at int64
		if err := rows.Scan(&run.ID, &run.Cause, &run.Subject, &taskID, &at); err != nil {
			return nil, err
		}
		if _, ok := in[run.ID]; !ok {
			continue
		}
		run.TaskID, run.StartedAt = nullPtr(taskID), time.UnixMilli(at).UTC()
		out = append(out, run)
	}
	return out, rows.Err()
}

// fillLoopRun sets the usage of run from its rows: totals, planning (the passes) and tasks.
func fillLoopRun(run *model.LoopRunStats, rows []statRow, refs map[int64]model.TaskRef) {
	t := aggregateLoopTotals(rows)
	run.TasksCount, run.TasksWithoutPct = t.Tasks, t.TasksWithoutPct
	run.InputTokens, run.OutputTokens = t.InputTokens, t.OutputTokens
	run.CacheReadTokens, run.CacheWriteTokens = t.CacheReadTokens, t.CacheWriteTokens
	run.TotalTokens, run.CostUSD, run.WeeklyPct = t.TotalTokens, t.CostUSD, t.WeeklyPct
	run.Tasks = []model.LoopRunTaskStats{}

	byTask := map[int64][]statRow{} // 0 holds the passes
	for _, r := range rows {
		byTask[r.taskID] = append(byTask[r.taskID], r)
	}
	for id, rs := range byTask {
		t := aggregateLoopTotals(rs)
		sessions := map[int64]bool{}
		for _, r := range rs {
			sessions[r.sessionID] = true
		}
		if id == 0 {
			run.Planning = &model.LoopPlanningStats{
				Passes:      len(sessions),
				InputTokens: t.InputTokens, OutputTokens: t.OutputTokens,
				CacheReadTokens: t.CacheReadTokens, CacheWriteTokens: t.CacheWriteTokens,
				TotalTokens: t.TotalTokens, CostUSD: t.CostUSD, WeeklyPct: t.WeeklyPct,
			}
			continue
		}
		// The agent and model of the session model.RunStatsOf takes them from, among those that
		// pass the filter. Under a model filter the model is that one, as are the numbers.
		main := slices.MinFunc(rs, func(a, b statRow) int {
			return cmp.Or(cmp.Compare(b.apiCalls, a.apiCalls), a.started.Compare(b.started),
				cmp.Compare(a.sessionID, b.sessionID))
		})
		run.Tasks = append(run.Tasks, model.LoopRunTaskStats{
			Task: refs[id], LoopPart: main.part,
			InputTokens: t.InputTokens, OutputTokens: t.OutputTokens,
			CacheReadTokens: t.CacheReadTokens, CacheWriteTokens: t.CacheWriteTokens,
			TotalTokens: t.TotalTokens, CostUSD: t.CostUSD, WeeklyPct: t.WeeklyPct,
			Agent: main.agent, Model: main.model, Runs: len(sessions),
		})
	}
	slices.SortFunc(run.Tasks, func(a, b model.LoopRunTaskStats) int {
		return cmp.Or(cmp.Compare(loopPartRank(a.LoopPart), loopPartRank(b.LoopPart)), cmp.Compare(a.Task.ID, b.Task.ID))
	})
}

// loopPartRank orders a run's tasks: the run itself, what it created, then follow-ups.
func loopPartRank(part string) int {
	return slices.Index([]string{model.LoopPartRun, model.LoopPartCreated, model.LoopPartFollowUp}, part)
}
