package store

import (
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"claudio/internal/lifecycle"
	"claudio/internal/model"
)

// ErrInvalidFilter is returned by the stats methods for a loop, group_by or metric they do not know.
var ErrInvalidFilter = errors.New("invalid stats filter")

// loopCond is the condition f.Loop puts on column, the loop_run_id of a task or of a pass; ""
// when there is none. A soft-deleted loop keeps its runs, so its id still selects them.
func loopCond(loop, column string) (string, []any, error) {
	switch loop {
	case "":
		return "", nil, nil
	case model.LoopFilterAny:
		return column + " IS NOT NULL", nil, nil
	case model.LoopFilterNone:
		return column + " IS NULL", nil, nil
	}
	id, err := strconv.ParseInt(loop, 10, 64)
	if err != nil || id <= 0 {
		return "", nil, fmt.Errorf("%w: loop must be any, none or a loop id", ErrInvalidFilter)
	}
	return column + " IN (SELECT id FROM loop_runs WHERE loop_id=?)", []any{id}, nil
}

// sharedConds are the conditions of f that task runs and orchestrator passes have in common, for
// sessions aliased r whose app and loop run are in the given columns.
func sharedConds(f model.StatsFilter, app, loopRun string) (conds []string, args []any, err error) {
	if !f.From.IsZero() {
		conds, args = append(conds, "r.started_at>=?"), append(args, f.From.UnixMilli())
	}
	if !f.To.IsZero() {
		conds, args = append(conds, "r.started_at<?"), append(args, f.To.UnixMilli())
	}
	if f.App != "" {
		conds, args = append(conds, app+"=?"), append(args, f.App)
	}
	if f.Agent != "" {
		conds, args = append(conds, "r.agent=?"), append(args, f.Agent)
	}
	cond, loopArgs, err := loopCond(f.Loop, loopRun)
	if err != nil {
		return nil, nil, err
	}
	if cond != "" {
		conds, args = append(conds, cond), append(args, loopArgs...)
	}
	return conds, args, nil
}

// runConds are the WHERE conditions of f on task_runs (alias r) and tasks (alias t), without
// the model filter, which depends on whether the query reads run rows or usage rows. Real
// runs only: the "none" mark is never counted.
func runConds(f model.StatsFilter) (conds []string, args []any, err error) {
	conds, args, err = sharedConds(f, "t.app", "t.loop_run_id")
	if err != nil {
		return nil, nil, err
	}
	conds = append(conds, "r.source!='none'")
	if f.ProjectID != nil {
		conds, args = append(conds, "t.project_id=?"), append(args, *f.ProjectID)
	}
	return conds, args, nil
}

// statRow is one session (or one usage row of a session) that passed the filter: a task's run,
// or an orchestrator pass.
type statRow struct {
	taskID                                     int64  // 0 for a pass, which is not a task
	sessionID, apiCalls                        int64  // of the session; task runs and passes number apart
	loopID, loopRunID                          int64  // 0 outside any loop
	part                                       string // model.LoopPart*; "" outside any loop
	app, agent, model                          string
	started                                    time.Time
	input, output, cacheRead, cacheWrite, peak int64
	cost                                       sql.NullFloat64
	// priced: the session itself has a cost. One unpriced model leaves the whole session without
	// one, and then without a percentage, even on its priced usage rows.
	priced bool
	// pct is the row's share of the weekly limit, decided once by loadStatRows: nil when the
	// session or the row is unpriced, or nothing is measured. Aggregations only add it up.
	pct *float64
}

// loadStatRows reads the rows Stats aggregates: usage rows when the filter or the grouping is
// by model (a session mixes models), session rows otherwise. includePasses adds orchestrator
// passes, which have no project and so are left out when f narrows to one. It also sets each
// row's pct.
func (s *Store) loadStatRows(f model.StatsFilter, includePasses bool) ([]statRow, error) {
	byModel := f.Model != "" || f.GroupBy == model.GroupByModel
	conds, args, err := runConds(f)
	if err != nil {
		return nil, err
	}
	// The counted columns come from u, the usage row, when reading by model.
	c, runUsage, passUsage := "r", "", ""
	if byModel {
		c = "u"
		runUsage = " JOIN task_run_usage u ON u.run_id=r.id"
		passUsage = " JOIN orchestrator_run_usage u ON u.run_id=r.id"
	}
	cols := strings.ReplaceAll(`r.id, r.api_calls, r.agent, #.model, r.started_at, #.input_tokens, #.output_tokens,
		#.cache_read_tokens, #.cache_write_tokens, #.peak_context_tokens, #.cost_usd,
		r.cost_usd IS NOT NULL`, "#", c)
	modelCond := func(conds []string, args []any) ([]string, []any) {
		if f.Model != "" {
			conds, args = append(conds, "u.model=?"), append(args, f.Model)
		}
		return conds, args
	}
	conds, args = modelCond(conds, args)
	out, err := s.queryStatRows(nil, `SELECT r.task_id, COALESCE(lr.loop_id, 0), COALESCE(lr.id, 0),
		CASE WHEN t.loop_run_id IS NULL THEN '' ELSE t.loop_part END,
		t.app, `+cols+` FROM task_runs r JOIN tasks t ON t.id=r.task_id
		LEFT JOIN loop_runs lr ON lr.id=t.loop_run_id`+runUsage+
		` WHERE `+strings.Join(conds, " AND "), args...)
	if err != nil {
		return nil, err
	}
	if includePasses && f.ProjectID == nil {
		conds, args, err = sharedConds(f, "r.app", "r.loop_run_id")
		if err != nil {
			return nil, err
		}
		conds, args = modelCond(append(conds, "1=1"), args)
		out, err = s.queryStatRows(out, `SELECT 0, COALESCE(lr.loop_id, 0), COALESCE(lr.id, 0),
			CASE WHEN r.loop_run_id IS NULL THEN '' ELSE '`+model.LoopPartPlanning+`' END,
			r.app, `+cols+` FROM orchestrator_runs r LEFT JOIN loop_runs lr ON lr.id=r.loop_run_id`+passUsage+
			` WHERE `+strings.Join(conds, " AND "), args...)
		if err != nil {
			return nil, err
		}
	}
	scale, err := s.loadWeeklyScale()
	if err != nil {
		return nil, err
	}
	for i := range out {
		if r := &out[i]; r.priced && r.cost.Valid {
			r.pct = scale.pct(&r.cost.Float64, r.started)
		}
	}
	return out, nil
}

// queryStatRows appends the rows of query to out. It closes them before returning, which frees
// the database's one connection.
func (s *Store) queryStatRows(out []statRow, query string, args ...any) ([]statRow, error) {
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var r statRow
		var started int64
		if err := rows.Scan(&r.taskID, &r.loopID, &r.loopRunID, &r.part, &r.app, &r.sessionID, &r.apiCalls, &r.agent, &r.model,
			&started, &r.input, &r.output,
			&r.cacheRead, &r.cacheWrite, &r.peak, &r.cost, &r.priced); err != nil {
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
	case model.GroupByHour:
		return r.started.Truncate(time.Hour).Format(time.RFC3339)
	case model.GroupByDay:
		return r.started.Format("2006-01-02")
	case model.GroupByWeek:
		return weekStart(r.started)
	case model.GroupByModel:
		return r.model
	case model.GroupByAgent:
		return r.agent
	case model.GroupByApp:
		return r.app
	case model.GroupByLoopPart:
		if r.part == "" {
			return model.LoopFilterNone
		}
		return r.part
	}
	return ""
}

// aggregate sums rows into one group. Cost is nil when no row knows its cost, and WeeklyPct
// also until a weekly limit is measured. Passes add usage but are not tasks: they count in
// neither task number nor the peak context.
func aggregate(key string, rows []statRow) model.StatsGroup {
	g := model.StatsGroup{Key: key}
	priced := map[int64]bool{} // every task, true once any of its rows has a cost
	var peaks []int64
	var cost, pct float64
	known, pctKnown := false, false
	for _, r := range rows {
		if r.taskID != 0 {
			priced[r.taskID] = priced[r.taskID] || (r.priced && r.cost.Valid)
			peaks = append(peaks, r.peak)
		}
		g.InputTokens += r.input
		g.OutputTokens += r.output
		g.CacheReadTokens += r.cacheRead
		g.CacheWriteTokens += r.cacheWrite
		if r.cost.Valid {
			cost += r.cost.Float64
			known = true
		}
		if r.pct != nil {
			pct += *r.pct
			pctKnown = true
		}
	}
	g.Tasks = len(priced)
	for _, ok := range priced {
		if !ok {
			g.TasksWithoutPct++
		}
	}
	if known {
		g.CostUSD = &cost
	}
	if pctKnown {
		g.WeeklyPct = &pct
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
// GroupBy is ""). Hour, day and week groups come oldest first (UTC; an hour is its
// RFC 3339 start, a week is its Monday); the others
// most tokens first, then by key. Orchestrator passes are included. ErrInvalidFilter for an
// unknown GroupBy or Loop.
func (s *Store) Stats(f model.StatsFilter) (model.StatsResponse, error) {
	if f.GroupBy != "" && !slices.Contains(model.GroupBys, f.GroupBy) {
		return model.StatsResponse{}, fmt.Errorf("%w: group_by must be one of %v", ErrInvalidFilter, model.GroupBys)
	}
	rows, err := s.loadStatRows(f, true)
	if err != nil {
		return model.StatsResponse{}, err
	}
	limit, err := s.WeeklyLimitStatus()
	if err != nil {
		return model.StatsResponse{}, err
	}
	resp := model.StatsResponse{Totals: aggregate("", rows), Groups: []model.StatsGroup{}, WeeklyLimit: limit}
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
	timeline := f.GroupBy == model.GroupByHour || f.GroupBy == model.GroupByDay || f.GroupBy == model.GroupByWeek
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

// taskRefs reads the TaskRef of each id.
func (s *Store) taskRefs(ids []int64) (map[int64]model.TaskRef, error) {
	out := map[int64]model.TaskRef{}
	if len(ids) == 0 {
		return out, nil
	}
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	rows, err := s.db.Query(`SELECT t.id, t.title, t.app, COALESCE(tp.title, ''), t.status, t.prev_status FROM tasks t
		LEFT JOIN projects tp ON tp.id=t.project_id
		WHERE t.id IN (`+strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var r model.TaskRef
		var status, prevStatus string
		if err := rows.Scan(&r.ID, &r.Title, &r.App, &r.ProjectTitle, &status, &prevStatus); err != nil {
			return nil, err
		}
		r.Status = string(lifecycle.DisplayStatus(lifecycle.Row{
			Status:     lifecycle.Status(status),
			PrevStatus: lifecycle.Status(prevStatus),
		}))
		out[r.ID] = r
	}
	return out, rows.Err()
}

// metricValue is what TopTasks sorts by. A task whose cost is unknown sorts after every known cost.
func metricValue(rs model.RunStats, metric string) float64 {
	switch metric {
	case model.MetricCost:
		if rs.CostUSD == nil {
			return -1
		}
		return *rs.CostUSD
	case model.MetricWeeklyPct:
		if rs.WeeklyPct == nil {
			return -1
		}
		return *rs.WeeklyPct
	case model.MetricTokens:
		return float64(rs.TotalTokens)
	case model.MetricOutput:
		return float64(rs.OutputTokens)
	case model.MetricPeakContext:
		return float64(rs.PeakContextTokens)
	}
	return float64(rs.DurationMS)
}

// TopTasks returns up to limit tasks that have runs passing f, highest metric first (task id
// breaks ties). Each task's RunStats covers all its runs. f.GroupBy is ignored. ErrInvalidFilter
// for an unknown metric or f.Loop. Orchestrator passes are not tasks and are left out.
func (s *Store) TopTasks(f model.StatsFilter, metric string, limit int) ([]model.TopTask, error) {
	if !slices.Contains(model.TopMetrics, metric) {
		return nil, fmt.Errorf("%w: metric must be one of %v", ErrInvalidFilter, model.TopMetrics)
	}
	f.GroupBy = ""
	rows, err := s.loadStatRows(f, false)
	if err != nil {
		return nil, err
	}
	var ids []int64
	seen := map[int64]bool{}
	for _, r := range rows {
		if !seen[r.taskID] {
			seen[r.taskID] = true
			ids = append(ids, r.taskID)
		}
	}
	stats, err := s.runStatsByTask(ids)
	if err != nil {
		return nil, err
	}
	refs, err := s.taskRefs(ids)
	if err != nil {
		return nil, err
	}
	out := make([]model.TopTask, 0, len(ids))
	for _, id := range ids {
		out = append(out, model.TopTask{Task: refs[id], RunStats: stats[id]})
	}
	slices.SortFunc(out, func(a, b model.TopTask) int {
		va, vb := metricValue(a.RunStats, metric), metricValue(b.RunStats, metric)
		switch {
		case va > vb:
			return -1
		case va < vb:
			return 1
		}
		return int(a.Task.ID - b.Task.ID)
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// likePattern turns a search word into a LIKE pattern that matches it literally anywhere
// (use with ESCAPE '\').
func likePattern(q string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return "%" + r.Replace(q) + "%"
}

// StatsTasks lists tasks that have at least one run passing f, newest first, with their
// RunStats. Without f.AllStatuses, only done tasks are listed (for the finished-task search);
// with f.AllStatuses, every status counted by Stats is included. q matches the title or app
// (case-insensitive, literal). Total counts every match, not only the page.
func (s *Store) StatsTasks(f model.StatsFilter, q string, limit, offset int) (model.StatsTasksPage, error) {
	conds, args, err := runConds(f)
	if err != nil {
		return model.StatsTasksPage{}, err
	}
	if f.Model != "" {
		conds, args = append(conds, `EXISTS (SELECT 1 FROM task_run_usage u WHERE u.run_id=r.id AND u.model=?)`), append(args, f.Model)
	}
	where := `EXISTS (SELECT 1 FROM task_runs r WHERE r.task_id=t.id AND ` + strings.Join(conds, " AND ") + `)`
	orderBy := `COALESCE(t.completed_at, (SELECT MAX(r.started_at) FROM task_runs r WHERE r.task_id=t.id AND r.source!='none'), t.started_at, t.created_at, 0) DESC, t.id DESC`
	if !f.AllStatuses {
		where = `t.status='done' AND ` + where
		orderBy = `COALESCE(t.completed_at, 0) DESC, t.id DESC`
	}
	if q = strings.TrimSpace(q); q != "" {
		where += ` AND (t.title LIKE ? ESCAPE '\' OR t.app LIKE ? ESCAPE '\')`
		args = append(args, likePattern(q), likePattern(q))
	}
	page := model.StatsTasksPage{Tasks: []model.StatsTask{}}
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM tasks t WHERE `+where, args...).Scan(&page.Total); err != nil {
		return page, err
	}
	rows, err := s.db.Query(`SELECT t.id, t.completed_at FROM tasks t WHERE `+where+`
		ORDER BY `+orderBy+` LIMIT ? OFFSET ?`, append(args, limit, offset)...)
	if err != nil {
		return page, err
	}
	var ids []int64
	completed := map[int64]*time.Time{}
	for rows.Next() {
		var id int64
		var at sql.NullInt64
		if err := rows.Scan(&id, &at); err != nil {
			rows.Close()
			return page, err
		}
		ids = append(ids, id)
		completed[id] = millis(at)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return page, err
	}
	rows.Close()
	stats, err := s.runStatsByTask(ids)
	if err != nil {
		return page, err
	}
	refs, err := s.taskRefs(ids)
	if err != nil {
		return page, err
	}
	for _, id := range ids {
		page.Tasks = append(page.Tasks, model.StatsTask{Task: refs[id], RunStats: stats[id], CompletedAt: completed[id]})
	}
	return page, nil
}
