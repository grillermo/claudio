package store

import (
	"errors"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"claudio/internal/model"
)

func nearPct(a, b float64) bool { return math.Abs(a-b) < 1e-6 }

func TestWeeklyLimitNoSizeYetAndRisingReadings(t *testing.T) {
	s, now := newStore(t)
	base := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC) // Tue of week 2026-12-21
	reset := time.Date(2026, 12, 25, 20, 0, 0, 0, time.UTC)
	*now = base

	// Before any readings: not measured.
	st, err := s.WeeklyLimitStatus()
	if err != nil {
		t.Fatal(err)
	}
	if st.Measured || st.TotalWeekSize != nil || len(st.Accounts) != 0 {
		t.Fatalf("empty status: %+v", st)
	}
	sc, err := s.loadWeeklyScale()
	if err != nil {
		t.Fatal(err)
	}
	ten := 10.0
	if p := sc.pct(&ten, base); p != nil {
		t.Fatalf("pct before measurement = %v, want nil", *p)
	}

	// Reading 1 (baseline) and Reading 2 (+5 pts < 10): still not measured.
	st, err = s.RecordWeeklyLimitReadings([]model.WeeklyLimitReading{
		{Account: "a@example.com", ReadAt: base, Pct: 10, ResetsAt: reset, WeightUSD: 0},
		{Account: "a@example.com", ReadAt: base.Add(30 * time.Minute), Pct: 15, ResetsAt: reset, WeightUSD: 100},
	})
	if err != nil {
		t.Fatal(err)
	}
	*now = base.Add(30 * time.Minute)
	if st.Measured || st.TotalWeekSize != nil || len(st.Accounts) != 1 {
		t.Fatalf("below 10-pt rise: %+v", st)
	}

	// Reading 3 (+10 pts total, $200 total weight -> 100% = $2000).
	*now = base.Add(time.Hour)
	st, err = s.RecordWeeklyLimitReadings([]model.WeeklyLimitReading{
		{Account: "a@example.com", ReadAt: *now, Pct: 20, ResetsAt: reset, WeightUSD: 100},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !st.Measured || st.TotalWeekSize == nil || !nearPct(*st.TotalWeekSize, 2000) {
		t.Fatalf("after 10-pt rise: %+v, want total_week_size=2000", st)
	}
	if len(st.Accounts) != 1 || st.Accounts[0].Estimated || st.Accounts[0].WeekSize == nil || !nearPct(*st.Accounts[0].WeekSize, 2000) {
		t.Fatalf("accounts: %+v", st.Accounts)
	}
	sc, err = s.loadWeeklyScale()
	if err != nil {
		t.Fatal(err)
	}
	if p := sc.pct(&ten, base); p == nil || !nearPct(*p, 0.5) {
		t.Fatalf("pct($10 / 2000) = %v, want 0.5", p)
	}
}

func TestWeeklyLimitResetBetweenReadings(t *testing.T) {
	s, now := newStore(t)
	t1 := time.Date(2026, 12, 24, 19, 0, 0, 0, time.UTC)
	reset1 := time.Date(2026, 12, 24, 20, 0, 0, 0, time.UTC)
	reset2 := reset1.Add(7 * 24 * time.Hour)
	*now = t1.Add(2 * time.Hour)

	// Rise of 8 pts before reset (< 10), then reset with $999 cross-reset weight that must be ignored,
	// then a clean +10 pt rise with $250 weight -> week size must be 2500.
	st, err := s.RecordWeeklyLimitReadings([]model.WeeklyLimitReading{
		{Account: "a@example.com", ReadAt: t1, Pct: 20, ResetsAt: reset1, WeightUSD: 0},
		{Account: "a@example.com", ReadAt: t1.Add(30 * time.Minute), Pct: 28, ResetsAt: reset1, WeightUSD: 160},
		{Account: "a@example.com", ReadAt: t1.Add(90 * time.Minute), Pct: 5, ResetsAt: reset2, WeightUSD: 999},
		{Account: "a@example.com", ReadAt: t1.Add(2 * time.Hour), Pct: 15, ResetsAt: reset2, WeightUSD: 250},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !st.Measured || st.TotalWeekSize == nil || !nearPct(*st.TotalWeekSize, 2500) {
		t.Fatalf("after reset: %+v, want 2500", st)
	}

	// A pct drop even with the same resets_at also starts a new segment and discards its weight.
	t2 := t1.Add(4 * time.Hour)
	*now = t2.Add(time.Hour)
	st, err = s.RecordWeeklyLimitReadings([]model.WeeklyLimitReading{
		{Account: "a@example.com", ReadAt: t2, Pct: 2, ResetsAt: reset2, WeightUSD: 800},
		{Account: "a@example.com", ReadAt: t2.Add(30 * time.Minute), Pct: 12, ResetsAt: reset2, WeightUSD: 300},
	})
	if err != nil {
		t.Fatal(err)
	}
	// New segment measured 3000 > 2500, so max in this week becomes 3000 (not 800+300=11000).
	if !st.Measured || st.TotalWeekSize == nil || !nearPct(*st.TotalWeekSize, 3000) {
		t.Fatalf("after pct-drop reset: %+v, want 3000", st)
	}
}

func TestWeeklyLimitUnreadableAccountAndAverageFallback(t *testing.T) {
	s, now := newStore(t)
	w1 := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC) // week 2026-12-21
	reset1 := w1.Add(5 * 24 * time.Hour)
	*now = w1.Add(time.Hour)

	// Account A measures 2000; Account B is read in the same 7-day window with no 10-pt rise yet.
	// B takes the average of A (2000) with estimated=true, so total = 4000.
	st, err := s.RecordWeeklyLimitReadings([]model.WeeklyLimitReading{
		{Account: "a@example.com", ReadAt: w1, Pct: 10, ResetsAt: reset1, WeightUSD: 0},
		{Account: "a@example.com", ReadAt: w1.Add(time.Hour), Pct: 20, ResetsAt: reset1, WeightUSD: 200},
		{Account: "b@example.com", ReadAt: w1.Add(time.Hour), Pct: 3, ResetsAt: reset1, WeightUSD: 0},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !st.Measured || st.TotalWeekSize == nil || !nearPct(*st.TotalWeekSize, 4000) || len(st.Accounts) != 2 {
		t.Fatalf("with estimated B: %+v, want 4000 across 2 accounts", st)
	}
	if st.Accounts[0].Account != "a@example.com" || st.Accounts[0].Estimated {
		t.Fatalf("account A: %+v", st.Accounts[0])
	}
	if st.Accounts[1].Account != "b@example.com" || !st.Accounts[1].Estimated || !nearPct(*st.Accounts[1].WeekSize, 2000) {
		t.Fatalf("account B should be estimated 2000: %+v", st.Accounts[1])
	}

	// 8 days later (week 2026-12-28): B cannot be read (> 7 days stale), only A is read -> total drops to 2000.
	w2 := w1.Add(8 * 24 * time.Hour)
	reset2 := w2.Add(5 * 24 * time.Hour)
	*now = w2
	st, err = s.RecordWeeklyLimitReadings([]model.WeeklyLimitReading{
		{Account: "a@example.com", ReadAt: w2, Pct: 5, ResetsAt: reset2, WeightUSD: 0},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !st.Measured || st.TotalWeekSize == nil || !nearPct(*st.TotalWeekSize, 2000) || len(st.Accounts) != 1 {
		t.Fatalf("after B became unreadable: %+v, want 2000 across 1 account", st)
	}
}

func TestWeeklyLimitPastWeeksKeepSizeAndFourWeekRollingMax(t *testing.T) {
	s, now := newStore(t)
	w0 := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC) // week 2026-12-14 (before first measurement)
	w1 := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC) // week 2026-12-21
	w2 := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC) // week 2026-12-28
	w3 := time.Date(2027, 1, 6, 12, 0, 0, 0, time.UTC)   // week 2027-01-04
	w6 := time.Date(2027, 1, 27, 12, 0, 0, 0, time.UTC)  // week 2027-01-25 (5 weeks after w1)

	recordPair := func(acc string, at time.Time, deltaWeight float64) {
		t.Helper()
		*now = at.Add(time.Hour)
		reset := at.Add(3 * 24 * time.Hour)
		if _, err := s.RecordWeeklyLimitReadings([]model.WeeklyLimitReading{
			{Account: acc, ReadAt: at, Pct: 10, ResetsAt: reset, WeightUSD: 0},
			{Account: acc, ReadAt: at.Add(time.Hour), Pct: 20, ResetsAt: reset, WeightUSD: deltaWeight},
		}); err != nil {
			t.Fatal(err)
		}
	}

	// Week 1: only account A, size 2000.
	recordPair("a@example.com", w1, 200)
	// Week 2: A measures 1000 (other-machine use -> 4-week max keeps 2000!) and B joins with 3000 -> total 5000.
	recordPair("a@example.com", w2, 100)
	recordPair("b@example.com", w2, 300)
	// Week 3: A measures 1500 (still within 4 weeks of w1's 2000 -> keeps 2000); B measures 3000 -> total 5000.
	recordPair("a@example.com", w3, 150)
	recordPair("b@example.com", w3, 300)
	// Week 6 (5 weeks after w1, w1 aged out of 4-week window): only A is active and measures 1500 -> total 1500.
	recordPair("a@example.com", w6, 150)

	sc, err := s.loadWeeklyScale()
	if err != nil {
		t.Fatal(err)
	}
	cost := 10.0
	for _, tc := range []struct {
		name string
		at   time.Time
		want float64
	}{
		{"before first measurement uses w1 (2000)", w0, 0.5},
		{"w1 keeps 2000", w1, 0.5},
		{"w2 keeps 5000 (4w max kept A=2000 + B=3000)", w2, 0.2},
		{"w3 keeps 5000", w3, 0.2},
		{"w6 adapts to 1500 after w1 aged out", w6, 10.0 * 100.0 / 1500.0},
	} {
		got := sc.pct(&cost, tc.at)
		if got == nil || !nearPct(*got, tc.want) {
			t.Errorf("%s: got %v, want %.6f", tc.name, got, tc.want)
		}
	}
}

func TestRecordWeeklyLimitReadingsValidation(t *testing.T) {
	s, _ := newStore(t)
	now := time.Date(2027, 1, 1, 10, 0, 0, 0, time.UTC)
	reset := now.Add(24 * time.Hour)
	for _, bad := range [][]model.WeeklyLimitReading{
		nil,
		{{Account: "", ReadAt: now, Pct: 10, ResetsAt: reset}},
		{{Account: "a@x", ReadAt: time.Time{}, Pct: 10, ResetsAt: reset}},
		{{Account: "a@x", ReadAt: now, Pct: 10, ResetsAt: time.Time{}}},
		{{Account: "a@x", ReadAt: now, Pct: -1, ResetsAt: reset}},
		{{Account: "a@x", ReadAt: now, Pct: 10, ResetsAt: reset, WeightUSD: -5}},
	} {
		if _, err := s.RecordWeeklyLimitReadings(bad); !errors.Is(err, ErrInvalidWeeklyLimit) {
			t.Errorf("readings %+v: err = %v, want ErrInvalidWeeklyLimit", bad, err)
		}
	}
}

// record posts readings with the store clock just after the last of them.
func record(t *testing.T, s *Store, now *time.Time, rs ...model.WeeklyLimitReading) model.WeeklyLimitStatus {
	t.Helper()
	*now = rs[len(rs)-1].ReadAt.Add(time.Minute)
	st, err := s.RecordWeeklyLimitReadings(rs)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func wantTotal(t *testing.T, st model.WeeklyLimitStatus, want float64) {
	t.Helper()
	if st.TotalWeekSize == nil || !nearPct(*st.TotalWeekSize, want) {
		got := math.NaN()
		if st.TotalWeekSize != nil {
			got = *st.TotalWeekSize
		}
		t.Fatalf("total_week_size = %v, want %v", got, want)
	}
}

// reading is account a's sample at from+min whose weight covers (from+since, from+min].
func reading(from time.Time, min, since int, pct, weight float64) model.WeeklyLimitReading {
	return model.WeeklyLimitReading{
		Account: "a@example.com",
		ReadAt:  from.Add(time.Duration(min) * time.Minute),
		Since:   from.Add(time.Duration(since) * time.Minute),
		Pct:     pct, ResetsAt: from.Add(72 * time.Hour), WeightUSD: weight,
	}
}

var limitStart = time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)

// A PUT whose response was lost is followed by a reading whose window covers it again.
func TestWeeklyLimitLostResponseDoesNotCountWeightTwice(t *testing.T) {
	s, now := newStore(t)
	b := limitStart
	record(t, s, now, reading(b, 0, 0, 10, 0))
	record(t, s, now, reading(b, 30, 0, 15, 100)) // stored, response lost
	st := record(t, s, now, reading(b, 60, 0, 30, 400))
	wantTotal(t, st, 2000) // $400 / 20 points, not $500 / 20
	// The lost reading delivered again, late, changes nothing.
	record(t, s, now, reading(b, 30, 0, 15, 100))
	st = record(t, s, now, reading(b, 90, 60, 40, 200))
	wantTotal(t, st, 2000) // $600 / 30 points
}

func TestWeeklyLimitRetriedBatchIsIdempotent(t *testing.T) {
	s, now := newStore(t)
	b := limitStart
	rs := []model.WeeklyLimitReading{reading(b, 30, 0, 20, 200), reading(b, 0, 0, 10, 0)}
	*now = b.Add(time.Hour)
	for range 2 {
		st, err := s.RecordWeeklyLimitReadings(rs)
		if err != nil {
			t.Fatal(err)
		}
		wantTotal(t, st, 2000)
	}
}

// A reading whose weight window starts after the previous reading (the runner lost its place)
// cannot account for the points risen in between.
func TestWeeklyLimitGapInWeightStartsNewSegment(t *testing.T) {
	s, now := newStore(t)
	b := limitStart
	record(t, s, now, reading(b, 0, 0, 10, 0))
	st := record(t, s, now, reading(b, 60, 60, 30, 0))
	st = record(t, s, now, reading(b, 90, 60, 35, 50))
	if st.Measured {
		t.Fatalf("measured across a gap: %+v", st)
	}
	st = record(t, s, now, reading(b, 120, 90, 40, 150))
	wantTotal(t, st, 2000) // $200 / 10 points from the gap on
}

// A window reaching back across a reset carries weight of the old cycle.
func TestWeeklyLimitWindowAcrossResetIsNotMeasured(t *testing.T) {
	s, now := newStore(t)
	b := limitStart
	record(t, s, now, reading(b, 0, 0, 80, 0))
	record(t, s, now, reading(b, 30, 0, 2, 900)) // reset; response lost
	st := record(t, s, now, reading(b, 60, 0, 14, 1000))
	if st.Measured {
		t.Fatalf("measured with weight from before the reset: %+v", st)
	}
}

func TestWeeklyLimitLateReadingLeavesPastWeeks(t *testing.T) {
	s, now := newStore(t)
	b := limitStart // week 2026-12-21
	next := b.Add(7 * 24 * time.Hour)
	record(t, s, now, reading(b, 0, 0, 10, 0), reading(b, 30, 0, 20, 200))
	record(t, s, now, reading(next, 0, 0, 5, 0), reading(next, 30, 0, 15, 300))
	before, err := s.loadWeeklyScale()
	if err != nil {
		t.Fatal(err)
	}
	// Readings of the past week that arrive only now.
	late := reading(b, 60, 60, 1, 0)
	late.Account = "late@example.com"
	*now = next.Add(time.Hour)
	if _, err := s.RecordWeeklyLimitReadings([]model.WeeklyLimitReading{reading(b, 60, 30, 60, 5000), late}); err != nil {
		t.Fatal(err)
	}
	after, err := s.loadWeeklyScale()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(before.weeks, after.weeks) {
		t.Fatalf("weeks changed: %+v -> %+v", before.weeks, after.weeks)
	}
}

// An account's cached, older reading must not drop the accounts read after it.
func TestWeeklyLimitStaleReadingKeepsNewerAccounts(t *testing.T) {
	s, now := newStore(t)
	b := limitStart
	record(t, s, now, reading(b, 0, 0, 10, 0), reading(b, 30, 0, 20, 200))
	c := reading(b, 120, 120, 3, 0)
	c.Account = "c@example.com"
	record(t, s, now, c)
	stale := reading(b, 60, 60, 3, 0)
	stale.Account = "b@example.com"
	record(t, s, now, stale)
	sc, err := s.loadWeeklyScale()
	if err != nil {
		t.Fatal(err)
	}
	if len(sc.weeks) != 1 || !nearPct(sc.weeks[0].total, 6000) {
		t.Fatalf("weeks = %+v, want one of 6000", sc.weeks)
	}
}

func TestWeeklyLimitRejectsFutureReadings(t *testing.T) {
	s, now := newStore(t)
	*now = limitStart
	day := 24 * 60
	bad := reading(limitStart, day+1, day+1, 1, 0)
	if _, err := s.RecordWeeklyLimitReadings([]model.WeeklyLimitReading{bad}); !errors.Is(err, ErrInvalidWeeklyLimit) {
		t.Fatalf("a day and a minute ahead: err = %v, want ErrInvalidWeeklyLimit", err)
	}
	ok := reading(limitStart, day, day, 1, 0) // clock skew of a day is tolerated
	if _, err := s.RecordWeeklyLimitReadings([]model.WeeklyLimitReading{ok}); err != nil {
		t.Fatal(err)
	}
}

// Rows can end up ahead of the clock when the clock is stepped back.
func TestWeeklyLimitStatusIgnoresRowsAheadOfClock(t *testing.T) {
	s, now := newStore(t)
	ahead := limitStart.AddDate(1, 0, 0)
	record(t, s, now, reading(ahead, 0, 0, 10, 0), reading(ahead, 30, 0, 20, 200))
	*now = limitStart
	st, err := s.WeeklyLimitStatus()
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Accounts) != 0 {
		t.Fatalf("accounts = %+v, want none", st.Accounts)
	}
}

func TestWeeklyLimitRejectsUnusableNumbers(t *testing.T) {
	s, now := newStore(t)
	*now = limitStart
	for name, change := range map[string]func(*model.WeeklyLimitReading){
		"NaN pct":          func(r *model.WeeklyLimitReading) { r.Pct = math.NaN() },
		"Inf pct":          func(r *model.WeeklyLimitReading) { r.Pct = math.Inf(1) },
		"huge pct":         func(r *model.WeeklyLimitReading) { r.Pct = 1000.5 },
		"NaN weight":       func(r *model.WeeklyLimitReading) { r.WeightUSD = math.NaN() },
		"Inf weight":       func(r *model.WeeklyLimitReading) { r.WeightUSD = math.Inf(1) },
		"huge weight":      func(r *model.WeeklyLimitReading) { r.WeightUSD = 1e7 + 1 },
		"since after read": func(r *model.WeeklyLimitReading) { r.Since = r.ReadAt.Add(time.Millisecond) },
	} {
		r := reading(limitStart, 0, 0, 10, 1)
		change(&r)
		if _, err := s.RecordWeeklyLimitReadings([]model.WeeklyLimitReading{r}); !errors.Is(err, ErrInvalidWeeklyLimit) {
			t.Errorf("%s: err = %v, want ErrInvalidWeeklyLimit", name, err)
		}
	}
	record(t, s, now, reading(limitStart, 0, 0, 1000, 1e7))
}

// The queries across accounts run on the store's only connection, so they must not scan the
// ever-growing readings table.
func TestWeeklyLimitReadingQueriesUseTimeIndex(t *testing.T) {
	s, _ := newStore(t)
	for name, q := range map[string]struct {
		sql  string
		args []any
	}{
		"latest": {latestReadAtQuery, []any{1}},
		"active": {activeAccountsQuery, []any{1, 2}},
	} {
		rows, err := s.db.Query("EXPLAIN QUERY PLAN "+q.sql, q.args...)
		if err != nil {
			t.Fatal(err)
		}
		var plan []string
		for rows.Next() {
			var id, parent, unused int
			var detail string
			if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
				t.Fatal(err)
			}
			plan = append(plan, detail)
		}
		rows.Close()
		got := strings.Join(plan, "; ")
		if !strings.Contains(got, "SEARCH") || !strings.Contains(got, "INDEX weekly_limit_readings_time (read_at") {
			t.Errorf("%s: plan = %s", name, got)
		}
	}
}

func TestWeeklyLimitSurvivesReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	b := limitStart
	now := b
	s.Now = func() time.Time { return now }
	record(t, s, &now, reading(b, 0, 0, 10, 0), reading(b, 30, 0, 20, 200))
	s.Close()
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.Now = func() time.Time { return now }
	st, err := s.WeeklyLimitStatus()
	if err != nil {
		t.Fatal(err)
	}
	wantTotal(t, st, 2000)
}

// A runner that restarts and cannot read its place sends the reading it already sent, from
// cswap's cache, with an empty window. The stored weight and window must stay.
func TestWeeklyLimitEmptyWindowKeepsStoredWeight(t *testing.T) {
	s, now := newStore(t)
	b := limitStart
	record(t, s, now, reading(b, 0, 0, 10, 0))
	record(t, s, now, reading(b, 30, 0, 20, 200))
	st := record(t, s, now, reading(b, 30, 30, 20, 0))
	wantTotal(t, st, 2000)
	var weight float64
	var since int64
	if err := s.db.QueryRow(`SELECT weight_usd, since_at FROM weekly_limit_readings WHERE read_at=?`,
		b.Add(30*time.Minute).UnixMilli()).Scan(&weight, &since); err != nil {
		t.Fatal(err)
	}
	if weight != 200 || since != b.UnixMilli() {
		t.Fatalf("weight=%v since=%v, want 200 and %v", weight, since, b.UnixMilli())
	}
}
