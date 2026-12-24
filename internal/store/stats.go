package store

import (
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"claudio/internal/model"
)

// ErrInvalidFilter is returned by the stats methods for a group_by or metric they do not know.
var ErrInvalidFilter = errors.New("invalid stats filter")

// runConds are the WHERE conditions of f on task_runs (alias r) and tasks (alias t), without
// the model filter, which depends on whether the query reads run rows or usage rows. Real
// runs only: the "none" mark is never counted.
func runConds(f model.StatsFilter) (conds []string, args []any) {
	conds = []string{"r.source!='none'"}
	if !f.From.IsZero() {
		conds, args = append(conds, "r.started_at>=?"), append(args, f.From.UnixMilli())
	}
	if !f.To.IsZero() {
		conds, args = append(conds, "r.started_at<?"), append(args, f.To.UnixMilli())
	}
	if f.App != "" {
		conds, args = append(conds, "t.app=?"), append(args, f.App)
	}
	if f.ProjectID != nil {
		conds, args = append(conds, "t.project_id=?"), append(args, *f.ProjectID)
	}
	if f.Agent != "" {
		conds, args = append(conds, "r.agent=?"), append(args, f.Agent)
	}
	return conds, args
}

// statRow is one run (or one usage row of a run) that passed the filter.
type statRow struct {
	taskID                                     int64
	app, agent, model                          string
	started                                    time.Time
	input, output, cacheRead, cacheWrite, peak int64
	cost                                       sql.NullFloat64
}

// loadStatRows reads the rows Stats aggregates: usage rows when the filter or the grouping is
// by model (a run mixes models), run rows otherwise.
func (s *Store) loadStatRows(f model.StatsFilter) ([]statRow, error) {
	conds, args := runConds(f)
	var q string
	if f.Model != "" || f.GroupBy == model.GroupByModel {
		if f.Model != "" {
			conds, args = append(conds, "u.model=?"), append(args, f.Model)
		}
		q = `SELECT r.task_id, t.app, r.agent, u.model, r.started_at, u.input_tokens, u.output_tokens,
			u.cache_read_tokens, u.cache_write_tokens, u.peak_context_tokens, u.cost_usd
			FROM task_run_usage u JOIN task_runs r ON r.id=u.run_id JOIN tasks t ON t.id=r.task_id`
	} else {
		q = `SELECT r.task_id, t.app, r.agent, r.model, r.started_at, r.input_tokens, r.output_tokens,
			r.cache_read_tokens, r.cache_write_tokens, r.peak_context_tokens, r.cost_usd
			FROM task_runs r JOIN tasks t ON t.id=r.task_id`
	}
	rows, err := s.db.Query(q+` WHERE `+strings.Join(conds, " AND "), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []statRow
	for rows.Next() {
		var r statRow
		var started int64
		if err := rows.Scan(&r.taskID, &r.app, &r.agent, &r.model, &started, &r.input, &r.output,
			&r.cacheRead, &r.cacheWrite, &r.peak, &r.cost); err != nil {
			return nil, err
		}
		r.started = time.UnixMilli(started).UTC()
		out = append(out, r)
	}
	return out, rows.Err()
}

func (r statRow) tokens() int64 { return r.input + r.output + r.cacheRead + r.cacheWrite }

// statKey is the group a row belongs to.
func statKey(groupBy string, r statRow) string {
	switch groupBy {
	case model.GroupByDay:
		return r.started.Format("2006-01-02")
	case model.GroupByWeek:
		monday := r.started.AddDate(0, 0, -((int(r.started.Weekday()) + 6) % 7))
		return monday.Format("2006-01-02")
	case model.GroupByModel:
		return r.model
	case model.GroupByAgent:
		return r.agent
	case model.GroupByApp:
		return r.app
	}
	return ""
}

// aggregate sums rows into one group. Cost is nil when no row knows its cost.
func aggregate(key string, rows []statRow) model.StatsGroup {
	g := model.StatsGroup{Key: key}
	tasks := map[int64]bool{}
	var peaks []int64
	var cost float64
	known := false
	for _, r := range rows {
		tasks[r.taskID] = true
		g.InputTokens += r.input
		g.OutputTokens += r.output
		g.CacheReadTokens += r.cacheRead
		g.CacheWriteTokens += r.cacheWrite
		peaks = append(peaks, r.peak)
		if r.cost.Valid {
			cost += r.cost.Float64
			known = true
		}
	}
	g.Tasks = len(tasks)
	if known {
		g.CostUSD = &cost
	}
	if len(peaks) > 0 {
		slices.Sort(peaks)
		g.MaxPeakContext = peaks[len(peaks)-1]
		mid := len(peaks) / 2
		if len(peaks)%2 == 1 {
			g.MedianPeakContext = peaks[mid]
		} else {
			g.MedianPeakContext = (peaks[mid-1] + peaks[mid]) / 2
		}
	}
	return g
}

// Stats aggregates the runs that pass f: totals, and one group per f.GroupBy value (none when
// GroupBy is ""). Day and week groups come oldest first (UTC; a week is its Monday); the others
// most tokens first, then by key. ErrInvalidFilter for an unknown GroupBy.
func (s *Store) Stats(f model.StatsFilter) (model.StatsResponse, error) {
	if f.GroupBy != "" && !slices.Contains(model.GroupBys, f.GroupBy) {
		return model.StatsResponse{}, fmt.Errorf("%w: group_by must be one of %v", ErrInvalidFilter, model.GroupBys)
	}
	rows, err := s.loadStatRows(f)
	if err != nil {
		return model.StatsResponse{}, err
	}
	resp := model.StatsResponse{Totals: aggregate("", rows), Groups: []model.StatsGroup{}}
	if f.GroupBy == "" {
		return resp, nil
	}
	byKey := map[string][]statRow{}
	for _, r := range rows {
		k := statKey(f.GroupBy, r)
		byKey[k] = append(byKey[k], r)
	}
	for k, rs := range byKey {
		resp.Groups = append(resp.Groups, aggregate(k, rs))
	}
	timeline := f.GroupBy == model.GroupByDay || f.GroupBy == model.GroupByWeek
	slices.SortFunc(resp.Groups, func(a, b model.StatsGroup) int {
		if !timeline {
			ta := a.InputTokens + a.OutputTokens + a.CacheReadTokens + a.CacheWriteTokens
			tb := b.InputTokens + b.OutputTokens + b.CacheReadTokens + b.CacheWriteTokens
			if ta != tb {
				if ta > tb {
					return -1 // most tokens first
				}
				return 1
			}
		}
		return strings.Compare(a.Key, b.Key)
	})
	return resp, nil
}
