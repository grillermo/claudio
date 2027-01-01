package api

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"claudio/internal/model"
	"claudio/internal/store"
)

const (
	defaultTopLimit   = 20
	maxTopLimit       = 200
	defaultStatsTasks = 50
	maxStatsTasks     = 200
)

// parseStatsTime reads RFC 3339 or YYYY-MM-DD (midnight UTC); "" is the zero time.
func parseStatsTime(v string) (time.Time, error) {
	if v == "" {
		return time.Time{}, nil
	}
	if t, err := time.Parse(time.RFC3339, v); err == nil {
		return t, nil
	}
	t, err := time.ParseInLocation("2006-01-02", v, time.UTC)
	if err != nil {
		return time.Time{}, fmt.Errorf("%q is neither RFC 3339 nor YYYY-MM-DD", v)
	}
	return t, nil
}

// statsFilter reads from, to, app, project_id, agent, model, loop and group_by. The store
// validates loop and group_by.
func statsFilter(q url.Values) (model.StatsFilter, error) {
	f := model.StatsFilter{App: q.Get("app"), Agent: q.Get("agent"), Model: q.Get("model"),
		Loop: q.Get("loop"), GroupBy: q.Get("group_by")}
	var err error
	if f.From, err = parseStatsTime(q.Get("from")); err != nil {
		return f, fmt.Errorf("bad from: %w", err)
	}
	if f.To, err = parseStatsTime(q.Get("to")); err != nil {
		return f, fmt.Errorf("bad to: %w", err)
	}
	if v := q.Get("project_id"); v != "" {
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			return f, errors.New("bad project_id")
		}
		f.ProjectID = &id
	}
	return f, nil
}

// intParam reads an integer parameter of at least lo; def when absent.
func intParam(q url.Values, name string, def, lo int) (int, error) {
	v := q.Get(name)
	if v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < lo {
		return 0, fmt.Errorf("bad %s", name)
	}
	return n, nil
}

// boolParam reads an optional boolean parameter ("1"/"true" = true, ""/"0"/"false" = false).
func boolParam(q url.Values, name string) (bool, error) {
	switch q.Get(name) {
	case "", "0", "false":
		return false, nil
	case "1", "true":
		return true, nil
	default:
		return false, fmt.Errorf("bad %s", name)
	}
}

func writeStatsErr(w http.ResponseWriter, err error) {
	if errors.Is(err, store.ErrInvalidFilter) {
		writeErr(w, 400, strings.TrimPrefix(err.Error(), store.ErrInvalidFilter.Error()+": "))
		return
	}
	writeErr(w, 500, err.Error())
}

// getStats serves GET /api/stats?from=&to=&app=&project_id=&agent=&model=&loop=any|none|<id>
// &group_by=hour|day|week|model|agent|app|loop_part.
func (s *Server) getStats(w http.ResponseWriter, r *http.Request) {
	f, err := statsFilter(r.URL.Query())
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	resp, err := s.Store.Stats(f)
	if err != nil {
		writeStatsErr(w, err)
		return
	}
	writeJSON(w, 200, resp)
}

// getStatsLoops serves GET /api/stats/loops with the filters of /api/stats.
func (s *Server) getStatsLoops(w http.ResponseWriter, r *http.Request) {
	f, err := statsFilter(r.URL.Query())
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	resp, err := s.Store.StatsLoops(f)
	if err != nil {
		writeStatsErr(w, err)
		return
	}
	writeJSON(w, 200, resp)
}

// getStatsLoopRuns serves GET /api/stats/loops/{id}/runs?limit=50&offset=0 plus the filters of /api/stats.
func (s *Server) getStatsLoopRuns(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, 400, "bad loop id")
		return
	}
	q := r.URL.Query()
	f, err := statsFilter(q)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	limit, err := intParam(q, "limit", defaultStatsTasks, 1)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	offset, err := intParam(q, "offset", 0, 0)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	page, err := s.Store.StatsLoopRuns(id, f, min(limit, maxStatsTasks), offset)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, 404, err.Error())
		return
	}
	if err != nil {
		writeStatsErr(w, err)
		return
	}
	writeJSON(w, 200, page)
}

// getStatsTop serves GET /api/stats/top?metric=cost|weekly_pct|tokens|output|peak_context|duration&limit=20
// plus the filters of /api/stats.
func (s *Server) getStatsTop(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f, err := statsFilter(q)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	limit, err := intParam(q, "limit", defaultTopLimit, 1)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	metric := q.Get("metric")
	if metric == "" {
		metric = model.MetricCost
	}
	top, err := s.Store.TopTasks(f, metric, min(limit, maxTopLimit))
	if err != nil {
		writeStatsErr(w, err)
		return
	}
	writeJSON(w, 200, top)
}

// getStatsTasks serves GET /api/stats/tasks?q=&all_statuses=&limit=50&offset=0 plus the filters of
// /api/stats: tasks that have runs, newest first, with their run_stats. Without all_statuses=1,
// only done tasks are listed.
func (s *Server) getStatsTasks(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f, err := statsFilter(q)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if f.AllStatuses, err = boolParam(q, "all_statuses"); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	limit, err := intParam(q, "limit", defaultStatsTasks, 1)
	if err == nil {
		var offset int
		if offset, err = intParam(q, "offset", 0, 0); err == nil {
			var page model.StatsTasksPage
			if page, err = s.Store.StatsTasks(f, q.Get("q"), min(limit, maxStatsTasks), offset); err != nil {
				writeStatsErr(w, err)
				return
			}
			writeJSON(w, 200, page)
			return
		}
	}
	writeErr(w, 400, err.Error())
}
