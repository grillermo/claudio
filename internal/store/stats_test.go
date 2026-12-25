package store

import (
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"claudio/internal/model"
)

// statsFixture builds two done tasks. A: app daisolar, claude, started Sun 2026-12-20 10:00Z,
// opus (in 10, out 100, cache read 1000, write 50, peak 80000, $1.5) and sonnet (in 5, out 50,
// read 500, peak 30000, $0.5); run cost $2, peak 80000. B: app claudio, agy, started Mon
// 2026-12-21 09:00Z, model gemini-4-neon (in 20, out 200, read 2000, peak 40000), cost unknown.
func statsFixture(t *testing.T) (s *Store, a, b model.Task) {
	t.Helper()
	s, _ = newStore(t)
	a = queuedTask(t, s, "daisolar")
	b = queuedTask(t, s, "claudio")
	if _, err := s.UpsertTaskRuns(a.ID, []model.TaskRun{claudeRun("a1", t0, opusUsage(), sonnetUsage())}); err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	agy := model.TaskRun{Agent: model.AgentAgy, Source: model.RunSourceAgyGenMetadata, SourceRef: "conv-1",
		Model: "gemini-4-neon", APICalls: 18, PeakContextTokens: 40000, ContextWindow: 512000,
		StartedAt: start, EndedAt: start.Add(5 * time.Minute), Complete: true,
		Usage: []model.TaskRunUsage{{Model: "gemini-4-neon", InputTokens: 20, OutputTokens: 200, CacheReadTokens: 2000, APICalls: 18, PeakContextTokens: 40000}}}
	if _, err := s.UpsertTaskRuns(b.ID, []model.TaskRun{agy}); err != nil {
		t.Fatal(err)
	}
	setStatusAt(t, s, a.ID, model.TaskStatusDone, t0.Add(time.Hour))
	setStatusAt(t, s, b.ID, model.TaskStatusDone, start.Add(time.Hour))
	return s, a, b
}

func keys(gs []model.StatsGroup) []string {
	out := []string{}
	for _, g := range gs {
		out = append(out, g.Key)
	}
	return out
}

func TestStatsTotals(t *testing.T) {
	s, _, _ := statsFixture(t)
	got, err := s.Stats(model.StatsFilter{})
	if err != nil {
		t.Fatal(err)
	}
	tot := got.Totals
	if tot.Tasks != 2 || tot.InputTokens != 35 || tot.OutputTokens != 350 || tot.CacheReadTokens != 3500 || tot.CacheWriteTokens != 50 {
		t.Fatalf("totals: %+v", tot)
	}
	if tot.CostUSD == nil || *tot.CostUSD != 2.0 {
		t.Fatalf("cost: %v, want 2 (the unknown cost of B adds nothing)", tot.CostUSD)
	}
	if tot.MedianPeakContext != 60000 || tot.MaxPeakContext != 80000 {
		t.Fatalf("peaks: median %d max %d, want 60000 and 80000", tot.MedianPeakContext, tot.MaxPeakContext)
	}
	if got.Groups == nil || len(got.Groups) != 0 {
		t.Fatalf("without group_by, groups is []: %#v", got.Groups)
	}
}

func TestStatsGroupBy(t *testing.T) {
	s, _, _ := statsFixture(t)
	for _, c := range []struct {
		groupBy string
		want    []string
	}{
		{model.GroupByDay, []string{"2026-12-20", "2026-12-21"}},
		{model.GroupByHour, []string{"2026-12-20T10:00:00Z", "2026-12-21T09:00:00Z"}},
		{model.GroupByWeek, []string{"2026-12-14", "2026-12-21"}}, // the 20th is a Sunday: its week starts Mon the 14th
		{model.GroupByAgent, []string{"agy", "claude"}},           // most tokens first
		{model.GroupByApp, []string{"claudio", "daisolar"}},
		{model.GroupByModel, []string{"gemini-4-neon", "claude-opus-5-5", "claude-sonnet-5-5"}},
	} {
		got, err := s.Stats(model.StatsFilter{GroupBy: c.groupBy})
		if err != nil {
			t.Fatalf("%s: %v", c.groupBy, err)
		}
		if !equalStrings(keys(got.Groups), c.want) {
			t.Errorf("group_by=%s keys %v, want %v", c.groupBy, keys(got.Groups), c.want)
		}
	}
	got, _ := s.Stats(model.StatsFilter{GroupBy: model.GroupByModel})
	opus := got.Groups[1]
	if opus.Tasks != 1 || opus.InputTokens != 10 || opus.CacheWriteTokens != 50 || *opus.CostUSD != 1.5 || opus.MaxPeakContext != 80000 {
		t.Fatalf("opus group: %+v (model grouping reads the usage rows)", opus)
	}
	if neon := got.Groups[0]; neon.CostUSD != nil {
		t.Fatalf("neon cost: %v, want nil (unknown)", *neon.CostUSD)
	}
}

// Runs of one hour share a key whatever their minute, hours are oldest first even when a later
// one has more tokens, and From cuts inside an hour.
func TestStatsGroupByHour(t *testing.T) {
	s, _ := newStore(t)
	at := func(h, m int) time.Time { return time.Date(2026, 12, 24, h, m, 0, 0, time.UTC) }
	for i, start := range []time.Time{at(8, 0), at(6, 59), at(6, 0), at(5, 30)} {
		task := queuedTask(t, s, "claudio")
		usage := opusUsage()
		usage.InputTokens = int64(1000 * (4 - i)) // the latest hour is the biggest
		if _, err := s.UpsertTaskRuns(task.ID, []model.TaskRun{claudeRun(fmt.Sprintf("h%d", i), start, usage)}); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		from  time.Time
		want  []string
		tasks []int
	}{
		{time.Time{}, []string{"2026-12-24T05:00:00Z", "2026-12-24T06:00:00Z", "2026-12-24T08:00:00Z"}, []int{1, 2, 1}},
		{at(6, 30), []string{"2026-12-24T06:00:00Z", "2026-12-24T08:00:00Z"}, []int{1, 1}},
		{at(9, 0), []string{}, []int{}},
	} {
		got, err := s.Stats(model.StatsFilter{GroupBy: model.GroupByHour, From: c.from})
		if err != nil {
			t.Fatal(err)
		}
		tasks := []int{}
		for _, g := range got.Groups {
			tasks = append(tasks, g.Tasks)
		}
		if !equalStrings(keys(got.Groups), c.want) || !slices.Equal(tasks, c.tasks) {
			t.Errorf("from %v: keys %v tasks %v, want %v %v", c.from, keys(got.Groups), tasks, c.want, c.tasks)
		}
	}
}

func TestStatsFilters(t *testing.T) {
	s, _, _ := statsFixture(t)
	tasks := func(f model.StatsFilter) int {
		t.Helper()
		got, err := s.Stats(f)
		if err != nil {
			t.Fatal(err)
		}
		return got.Totals.Tasks
	}
	mon := time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)
	if n := tasks(model.StatsFilter{From: mon}); n != 1 {
		t.Errorf("from monday: %d tasks, want 1", n)
	}
	if n := tasks(model.StatsFilter{To: mon}); n != 1 {
		t.Errorf("to monday (exclusive): %d tasks, want 1", n)
	}
	if n := tasks(model.StatsFilter{App: "claudio"}); n != 1 {
		t.Errorf("app: %d, want 1", n)
	}
	if n := tasks(model.StatsFilter{Agent: model.AgentAgy}); n != 1 {
		t.Errorf("agent: %d, want 1", n)
	}
	if n := tasks(model.StatsFilter{ProjectID: new(int64)}); n != 0 {
		t.Errorf("project 0: %d, want 0", n)
	}
	got, err := s.Stats(model.StatsFilter{Model: "claude-sonnet-5-5"})
	if err != nil {
		t.Fatal(err)
	}
	tot := got.Totals
	if tot.Tasks != 1 || tot.InputTokens != 5 || tot.OutputTokens != 50 || *tot.CostUSD != 0.5 || tot.MaxPeakContext != 30000 {
		t.Fatalf("model filter reads that model's usage rows only: %+v", tot)
	}
}

func TestStatsIgnoresNoneMarksAndRejectsBadGroupBy(t *testing.T) {
	s, _, _ := statsFixture(t)
	c := queuedTask(t, s, "claudio")
	if err := s.MarkRunsNone(c.ID); err != nil {
		t.Fatal(err)
	}
	got, err := s.Stats(model.StatsFilter{})
	if err != nil || got.Totals.Tasks != 2 {
		t.Fatalf("none marks are not counted: %+v, %v", got.Totals, err)
	}
	if _, err := s.Stats(model.StatsFilter{GroupBy: "year"}); !errors.Is(err, ErrInvalidFilter) {
		t.Fatalf("group_by=year: %v, want ErrInvalidFilter", err)
	}
}

func TestStatsMedianOfOddCount(t *testing.T) {
	s, _, _ := statsFixture(t)
	c := queuedTask(t, s, "claudio")
	run := claudeRun("c1", t0.Add(48*time.Hour), opusUsage())
	run.PeakContextTokens = 50000
	if _, err := s.UpsertTaskRuns(c.ID, []model.TaskRun{run}); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Stats(model.StatsFilter{})
	if got.Totals.MedianPeakContext != 50000 { // 40000, 50000, 80000
		t.Fatalf("median = %d, want 50000", got.Totals.MedianPeakContext)
	}
}

func TestTopTasks(t *testing.T) {
	s, a, b := statsFixture(t)
	ids := func(metric string, f model.StatsFilter) []int64 {
		t.Helper()
		got, err := s.TopTasks(f, metric, 10)
		if err != nil {
			t.Fatalf("%s: %v", metric, err)
		}
		out := []int64{}
		for _, tt := range got {
			out = append(out, tt.Task.ID)
		}
		return out
	}
	eq := func(got []int64, want ...int64) bool { return slices.Equal(got, want) }
	if got := ids(model.MetricCost, model.StatsFilter{}); !eq(got, a.ID, b.ID) { // B's cost is unknown: last
		t.Errorf("cost: %v, want %d then %d", got, a.ID, b.ID)
	}
	if got := ids(model.MetricTokens, model.StatsFilter{}); !eq(got, b.ID, a.ID) {
		t.Errorf("tokens: %v", got)
	}
	if got := ids(model.MetricOutput, model.StatsFilter{}); !eq(got, b.ID, a.ID) {
		t.Errorf("output: %v", got)
	}
	if got := ids(model.MetricPeakContext, model.StatsFilter{}); !eq(got, a.ID, b.ID) {
		t.Errorf("peak_context: %v", got)
	}
	if got := ids(model.MetricDuration, model.StatsFilter{}); !eq(got, a.ID, b.ID) { // 10 min vs 5 min
		t.Errorf("duration: %v", got)
	}
	if got := ids(model.MetricTokens, model.StatsFilter{App: "claudio"}); !eq(got, b.ID) {
		t.Errorf("app filter: %v", got)
	}
	top, _ := s.TopTasks(model.StatsFilter{}, model.MetricCost, 1)
	if len(top) != 1 || top[0].Task.App != "daisolar" || top[0].RunStats.Model != "claude-opus-5-5" || top[0].RunStats.Runs != 1 {
		t.Fatalf("limit 1: %+v", top)
	}
	if _, err := s.TopTasks(model.StatsFilter{}, "karma", 10); !errors.Is(err, ErrInvalidFilter) {
		t.Fatalf("unknown metric: %v", err)
	}
}

func TestStatsTasks(t *testing.T) {
	s, a, b := statsFixture(t)
	page, err := s.StatsTasks(model.StatsFilter{}, "", 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 2 || len(page.Tasks) != 2 || page.Tasks[0].Task.ID != b.ID || page.Tasks[1].Task.ID != a.ID {
		t.Fatalf("newest first: %+v", page)
	}
	if page.Tasks[0].CompletedAt == nil || page.Tasks[1].RunStats.TotalTokens != 15+150+1500+50 {
		t.Fatalf("row contents: %+v", page.Tasks)
	}
	second, _ := s.StatsTasks(model.StatsFilter{}, "", 1, 1)
	if second.Total != 2 || len(second.Tasks) != 1 || second.Tasks[0].Task.ID != a.ID {
		t.Fatalf("limit 1 offset 1: %+v", second)
	}
	// Search by app and by title; a literal % is not a wildcard.
	if got, _ := s.StatsTasks(model.StatsFilter{}, "daisol", 10, 0); got.Total != 1 || got.Tasks[0].Task.ID != a.ID {
		t.Errorf("search app: %+v", got)
	}
	if got, _ := s.StatsTasks(model.StatsFilter{}, "%", 10, 0); got.Total != 0 {
		t.Errorf("search %%: %+v", got)
	}
	if got, _ := s.StatsTasks(model.StatsFilter{Agent: model.AgentAgy}, "", 10, 0); got.Total != 1 || got.Tasks[0].Task.ID != b.ID {
		t.Errorf("agent filter: %+v", got)
	}
	if got, _ := s.StatsTasks(model.StatsFilter{Model: "claude-sonnet-5-5"}, "", 10, 0); got.Total != 1 || got.Tasks[0].Task.ID != a.ID {
		t.Errorf("model filter: %+v", got)
	}
	// A done task with no runs, and a running one with runs, are not listed.
	c := queuedTask(t, s, "claudio")
	setStatusAt(t, s, c.ID, model.TaskStatusDone, t0)
	d := queuedTask(t, s, "claudio")
	if _, err := s.UpsertTaskRuns(d.ID, []model.TaskRun{claudeRun("d", t0, opusUsage())}); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.StatsTasks(model.StatsFilter{}, "", 10, 0); got.Total != 2 {
		t.Errorf("only done tasks with runs: %+v", got)
	}
}

func TestStatsTasksAllStatuses(t *testing.T) {
	s, a, _ := statsFixture(t)
	// Add unfinished tasks that used opus at different times, plus a none-marked task.
	running := queuedTask(t, s, "daisolar")
	if _, err := s.UpsertTaskRuns(running.ID, []model.TaskRun{claudeRun("r1", t0.Add(2*time.Hour), opusUsage())}); err != nil {
		t.Fatal(err)
	}
	setStatusAt(t, s, running.ID, model.TaskStatusRunning, t0.Add(2*time.Hour))

	review := queuedTask(t, s, "daisolar")
	if _, err := s.UpsertTaskRuns(review.ID, []model.TaskRun{claudeRun("rv1", t0.Add(30*time.Minute), opusUsage())}); err != nil {
		t.Fatal(err)
	}
	setStatusAt(t, s, review.ID, model.TaskStatusNeedsReview, t0.Add(30*time.Minute))

	cancelled := queuedTask(t, s, "claudio")
	if _, err := s.UpsertTaskRuns(cancelled.ID, []model.TaskRun{claudeRun("c1", t0.Add(3*time.Hour), opusUsage())}); err != nil {
		t.Fatal(err)
	}
	setStatusAt(t, s, cancelled.ID, model.TaskStatusCancelled, t0.Add(3*time.Hour))

	noneMarked := queuedTask(t, s, "daisolar")
	if err := s.MarkRunsNone(noneMarked.ID); err != nil {
		t.Fatal(err)
	}

	// Without AllStatuses, only done tasks are returned (unchanged behavior).
	doneOnly, err := s.StatsTasks(model.StatsFilter{Model: "claude-opus-5-5"}, "", 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	if doneOnly.Total != 1 || len(doneOnly.Tasks) != 1 || doneOnly.Tasks[0].Task.ID != a.ID {
		t.Fatalf("without AllStatuses: %+v, want only done task %d", doneOnly, a.ID)
	}

	// With AllStatuses, every status with a real run is returned, newest first, with status set.
	allOpus, err := s.StatsTasks(model.StatsFilter{Model: "claude-opus-5-5", AllStatuses: true}, "", 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	wantOrder := []int64{cancelled.ID, running.ID, a.ID, review.ID}
	gotOrder := make([]int64, 0, len(allOpus.Tasks))
	statusByID := map[int64]string{}
	for _, row := range allOpus.Tasks {
		gotOrder = append(gotOrder, row.Task.ID)
		statusByID[row.Task.ID] = row.Task.Status
	}
	if allOpus.Total != 4 || !slices.Equal(gotOrder, wantOrder) {
		t.Fatalf("all statuses opus: total=%d order=%v, want 4 and %v", allOpus.Total, gotOrder, wantOrder)
	}
	if statusByID[a.ID] != model.TaskStatusDone || statusByID[running.ID] != model.TaskStatusRunning ||
		statusByID[review.ID] != model.TaskStatusNeedsReview || statusByID[cancelled.ID] != model.TaskStatusCancelled {
		t.Fatalf("statuses: %+v", statusByID)
	}

	// Total must equal the model group's Tasks count for any combination of filters.
	for _, f := range []model.StatsFilter{
		{},
		{App: "daisolar"},
		{From: t0.Add(time.Hour)},
		{From: t0, To: t0.Add(2 * time.Hour), App: "daisolar"},
	} {
		gf := f
		gf.GroupBy = model.GroupByModel
		stats, err := s.Stats(gf)
		if err != nil {
			t.Fatal(err)
		}
		for _, g := range stats.Groups {
			tf := f
			tf.Model = g.Key
			tf.AllStatuses = true
			page, err := s.StatsTasks(tf, "", 50, 0)
			if err != nil {
				t.Fatal(err)
			}
			if page.Total != g.Tasks {
				t.Errorf("filter %+v model %q: StatsTasks total=%d != StatsGroup.Tasks=%d", f, g.Key, page.Total, g.Tasks)
			}
		}
	}
}
