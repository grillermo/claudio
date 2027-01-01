package store

import (
	"cmp"
	"database/sql"
	"slices"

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
// then the id.
func compareLoopRows(a, b model.LoopStatsRow) int {
	pct := func(p *float64) float64 {
		if p == nil {
			return -1
		}
		return *p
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
