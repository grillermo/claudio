package store

import (
	"errors"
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
