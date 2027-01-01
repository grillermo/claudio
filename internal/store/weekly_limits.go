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

// ErrInvalidWeeklyLimit is returned by RecordWeeklyLimitReadings for invalid input.
var ErrInvalidWeeklyLimit = errors.New("invalid weekly limit reading")

const (
	// minWeeklyRisePct is the minimum percentage-point increase within one reset cycle
	// required before a week-size measurement is accepted (spec 7.4).
	minWeeklyRisePct = 10.0
	// weeklyActiveWindow is how recently an account must have been readable to count toward 100%.
	weeklyActiveWindow = 7 * 24 * time.Hour
	// resetJitterGrace tolerates minor clock/API jitter in Anthropic's resetsAt timestamp
	// within the same weekly cycle; an actual weekly reset shifts resetsAt by ~7 days.
	resetJitterGrace = time.Hour
	// maxReadingAhead is the clock skew tolerated in read_at. Anything later is rejected and,
	// if the clock was stepped back after storing it, ignored.
	maxReadingAhead = 24 * time.Hour
	// maxWeeklyPct and maxWeeklyWeightUSD bound a reading, far above any real one, so that no
	// sum or ratio of them can overflow to +Inf.
	maxWeeklyPct       = 1000.0
	maxWeeklyWeightUSD = 1e7
)

// The queries across accounts name their index: left to itself SQLite walks the (account,
// read_at) unique index, which reads the whole ever-growing table.
const (
	latestReadAtQuery = `SELECT MAX(read_at) FROM weekly_limit_readings
		INDEXED BY weekly_limit_readings_time WHERE read_at<=?`
	activeAccountsQuery = `SELECT account, MAX(read_at) FROM weekly_limit_readings
		INDEXED BY weekly_limit_readings_time
		WHERE read_at>=? AND read_at<=? GROUP BY account ORDER BY account ASC`
)

const weeklyLimitSchema = `
CREATE TABLE IF NOT EXISTS weekly_limit_readings (
	id          INTEGER PRIMARY KEY AUTOINCREMENT,
	account     TEXT NOT NULL,
	read_at     INTEGER NOT NULL,
	pct         REAL NOT NULL,
	resets_at   INTEGER NOT NULL,
	weight_usd  REAL NOT NULL DEFAULT 0,
	since_at    INTEGER NOT NULL DEFAULT 0, -- weight_usd covers (since_at, read_at]; 0: from the previous reading
	UNIQUE(account, read_at)
);
CREATE INDEX IF NOT EXISTS weekly_limit_readings_time ON weekly_limit_readings(read_at, account);

CREATE TABLE IF NOT EXISTS weekly_limits (
	week_start      TEXT NOT NULL,
	account         TEXT NOT NULL,
	measured_size   REAL,
	effective_size  REAL,
	estimated       INTEGER NOT NULL DEFAULT 0,
	last_read_at    INTEGER NOT NULL,
	updated_at      INTEGER NOT NULL,
	PRIMARY KEY (week_start, account)
);
`

func (s *Store) migrateWeeklyLimits() error {
	if _, err := s.db.Exec(weeklyLimitSchema); err != nil {
		return fmt.Errorf("weekly limits schema: %w", err)
	}
	return nil
}

// mondayOf returns t moved back to the Monday of its UTC calendar week, keeping the time of day.
func mondayOf(t time.Time) time.Time {
	u := t.UTC()
	return u.AddDate(0, 0, -((int(u.Weekday()) + 6) % 7))
}

// weekStart is the YYYY-MM-DD key of t's calendar week.
func weekStart(t time.Time) string { return mondayOf(t).Format("2006-01-02") }

// weekStartShift shifts a YYYY-MM-DD Monday key by deltaDays days.
func weekStartShift(week string, deltaDays int) string {
	t, err := time.ParseInLocation("2006-01-02", week, time.UTC)
	if err != nil {
		return week
	}
	return t.AddDate(0, 0, deltaDays).Format("2006-01-02")
}

func validateWeeklyLimitReading(r model.WeeklyLimitReading, now time.Time) (model.WeeklyLimitReading, error) {
	r.Account = strings.TrimSpace(r.Account)
	if r.Account == "" || len(r.Account) > 320 || strings.ContainsAny(r.Account, " \t\r\n") {
		return r, fmt.Errorf("%w: account is required", ErrInvalidWeeklyLimit)
	}
	if r.ReadAt.IsZero() || r.ResetsAt.IsZero() {
		return r, fmt.Errorf("%w: read_at and resets_at are required", ErrInvalidWeeklyLimit)
	}
	if r.ReadAt.After(now.Add(maxReadingAhead)) {
		return r, fmt.Errorf("%w: read_at is in the future", ErrInvalidWeeklyLimit)
	}
	// Written so that NaN fails too.
	if !(r.Pct >= 0 && r.Pct <= maxWeeklyPct) {
		return r, fmt.Errorf("%w: pct must be between 0 and %g", ErrInvalidWeeklyLimit, maxWeeklyPct)
	}
	if !(r.WeightUSD >= 0 && r.WeightUSD <= maxWeeklyWeightUSD) {
		return r, fmt.Errorf("%w: weight_usd must be between 0 and %g", ErrInvalidWeeklyLimit, maxWeeklyWeightUSD)
	}
	if r.Since.After(r.ReadAt) {
		return r, fmt.Errorf("%w: since must not be after read_at", ErrInvalidWeeklyLimit)
	}
	return r, nil
}

// insertReading stores one reading, replacing an earlier delivery of it; one with an empty window
// (a runner that lost its place, sending cswap's cached reading again) keeps the stored weight
// and window. The runner keeps its
// place when a PUT fails, even if the server did store the readings, so a later window can cover
// an earlier one again: the covered reading's weight is set to 0, whichever of the two arrives
// first, and no usage is counted twice.
func (s *Store) insertReading(r model.WeeklyLimitReading) error {
	readMS := r.ReadAt.UnixMilli()
	var sinceMS int64
	if !r.Since.IsZero() {
		sinceMS = r.Since.UnixMilli()
	}
	var covered bool
	if err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM weekly_limit_readings
		WHERE account=? AND read_at>? AND since_at>0 AND since_at<?)`,
		r.Account, readMS, readMS).Scan(&covered); err != nil {
		return err
	}
	weight := r.WeightUSD
	if covered {
		weight = 0
	}
	if _, err := s.db.Exec(`INSERT INTO weekly_limit_readings(account, read_at, pct, resets_at, weight_usd, since_at)
		VALUES(?,?,?,?,?,?)
		ON CONFLICT(account, read_at) DO UPDATE SET
			pct=excluded.pct, resets_at=excluded.resets_at,
			weight_usd=CASE WHEN excluded.since_at=excluded.read_at THEN weight_usd ELSE excluded.weight_usd END,
			since_at=CASE WHEN excluded.since_at=excluded.read_at THEN since_at ELSE excluded.since_at END`,
		r.Account, readMS, r.Pct, r.ResetsAt.UnixMilli(), weight, sinceMS); err != nil {
		return err
	}
	if sinceMS == 0 {
		return nil
	}
	_, err := s.db.Exec(`UPDATE weekly_limit_readings SET weight_usd=0 WHERE account=? AND read_at>? AND read_at<?`,
		r.Account, sinceMS, readMS)
	return err
}

// RecordWeeklyLimitReadings stores readings from the runner, updates per-week account sizes
// (leaving past calendar weeks untouched), and returns the current WeeklyLimitStatus.
func (s *Store) RecordWeeklyLimitReadings(readings []model.WeeklyLimitReading) (model.WeeklyLimitStatus, error) {
	if len(readings) == 0 {
		return model.WeeklyLimitStatus{}, fmt.Errorf("%w: at least one reading required", ErrInvalidWeeklyLimit)
	}
	norm := make([]model.WeeklyLimitReading, len(readings))
	now := s.Now()
	for i, r := range readings {
		var err error
		if norm[i], err = validateWeeklyLimitReading(r, now); err != nil {
			return model.WeeklyLimitStatus{}, err
		}
	}
	// Process chronologically so batch uploads match sequential polling deterministically.
	slices.SortFunc(norm, func(a, b model.WeeklyLimitReading) int {
		if c := a.ReadAt.Compare(b.ReadAt); c != 0 {
			return c
		}
		return strings.Compare(a.Account, b.Account)
	})

	err := s.inTx(func(tx *Store) error {
		for _, r := range norm {
			if err := tx.insertReading(r); err != nil {
				return err
			}
			if err := tx.updateWeeklyLimitsAt(r.Account, r.ReadAt); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return model.WeeklyLimitStatus{}, err
	}
	return s.WeeklyLimitStatus()
}

type readingRow struct {
	readAt    time.Time
	pct       float64
	resetsAt  time.Time
	weightUSD float64
	since     time.Time // zero: the weight starts at the previous reading
}

// sameWeeklyCycle reports whether cur continues prev: no reset between them, and cur's weight
// reaches back to prev.
func sameWeeklyCycle(prev, cur readingRow) bool {
	if !cur.since.IsZero() && cur.since.After(prev.readAt) {
		return false
	}
	if cur.pct < prev.pct {
		return false
	}
	if !cur.readAt.Before(prev.resetsAt) {
		return false
	}
	diff := cur.resetsAt.Sub(prev.resetsAt)
	if diff < 0 {
		diff = -diff
	}
	return diff <= resetJitterGrace
}

// measureAccountSegment inspects account's contiguous same-week segment ending at readAt.
// Returns (size, true) when pct rose by at least minWeeklyRisePct with positive weight.
func (s *Store) measureAccountSegment(account string, readAt time.Time) (float64, bool, error) {
	since := readAt.Add(-14 * 24 * time.Hour).UnixMilli()
	rows, err := s.db.Query(`SELECT read_at, pct, resets_at, weight_usd, since_at FROM weekly_limit_readings
		WHERE account=? AND read_at>=? AND read_at<=? ORDER BY read_at ASC`,
		account, since, readAt.UnixMilli())
	if err != nil {
		return 0, false, err
	}
	defer rows.Close()
	var list []readingRow
	for rows.Next() {
		var r readingRow
		var readMS, resetMS, sinceMS int64
		if err := rows.Scan(&readMS, &r.pct, &resetMS, &r.weightUSD, &sinceMS); err != nil {
			return 0, false, err
		}
		r.readAt, r.resetsAt = time.UnixMilli(readMS), time.UnixMilli(resetMS)
		if sinceMS > 0 {
			r.since = time.UnixMilli(sinceMS)
		}
		list = append(list, r)
	}
	if err := rows.Err(); err != nil || len(list) < 2 {
		return 0, false, err
	}
	start := len(list) - 1
	for start > 0 && sameWeeklyCycle(list[start-1], list[start]) {
		start--
	}
	seg := list[start:]
	// A window reaching back before the segment holds weight from outside it, so the segment
	// can only start at that reading.
	for i := 1; i < len(seg); i++ {
		if !seg[i].since.IsZero() && seg[i].since.Before(seg[0].readAt) {
			seg, i = seg[i:], 0
		}
	}
	deltaPct := seg[len(seg)-1].pct - seg[0].pct
	if deltaPct < minWeeklyRisePct {
		return 0, false, nil
	}
	var deltaWeight float64
	for i := 1; i < len(seg); i++ {
		deltaWeight += seg[i].weightUSD
	}
	if deltaWeight <= 0 {
		return 0, false, nil
	}
	return deltaWeight * 100.0 / deltaPct, true, nil
}

// resolvedAccountSize returns the largest measured_size for account across the 4 calendar
// weeks ending at week ([week-21d, week]), falling back to the most recent earlier measurement
// if no measurement happened in those 4 weeks. ok is false if account has never been measured.
func (s *Store) resolvedAccountSize(account, week string) (float64, bool, error) {
	fourWeeksAgo := weekStartShift(week, -21)
	var maxSize sql.NullFloat64
	if err := s.db.QueryRow(`SELECT MAX(measured_size) FROM weekly_limits
		WHERE account=? AND week_start>=? AND week_start<=? AND measured_size IS NOT NULL`,
		account, fourWeeksAgo, week).Scan(&maxSize); err != nil {
		return 0, false, err
	}
	if maxSize.Valid && maxSize.Float64 > 0 {
		return maxSize.Float64, true, nil
	}
	var earlier sql.NullFloat64
	err := s.db.QueryRow(`SELECT measured_size FROM weekly_limits
		WHERE account=? AND week_start<? AND measured_size IS NOT NULL
		ORDER BY week_start DESC LIMIT 1`, account, fourWeeksAgo).Scan(&earlier)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	if earlier.Valid && earlier.Float64 > 0 {
		return earlier.Float64, true, nil
	}
	return 0, false, nil
}

// latestReadAt is the newest read_at of any account, up to maxReadingAhead past the clock.
func (s *Store) latestReadAt() (time.Time, error) {
	var ms int64
	err := s.db.QueryRow(latestReadAtQuery, s.Now().Add(maxReadingAhead).UnixMilli()).Scan(&ms)
	return time.UnixMilli(ms), err
}

type accountWeek struct {
	account  string
	lastRead time.Time
	size     *float64 // nil while no active account has been measured
	// estimated: size is the average of the other accounts, this one has no measurement yet.
	estimated bool
}

// activeAccountWeeks returns the accounts read between from and to, by name, with each one's
// size for the calendar week `week`. One never measured takes the average of the others.
func (s *Store) activeAccountWeeks(from, to time.Time, week string) ([]accountWeek, error) {
	rows, err := s.db.Query(activeAccountsQuery, from.UnixMilli(), to.UnixMilli())
	if err != nil {
		return nil, err
	}
	var out []accountWeek
	for rows.Next() {
		var a accountWeek
		var ms int64
		if err := rows.Scan(&a.account, &ms); err != nil {
			rows.Close()
			return nil, err
		}
		a.lastRead = time.UnixMilli(ms).UTC()
		out = append(out, a)
	}
	rows.Close() // before the next queries: there is only one connection
	if err := rows.Err(); err != nil {
		return nil, err
	}

	var sum float64
	var known int
	for i := range out {
		size, ok, err := s.resolvedAccountSize(out[i].account, week)
		if err != nil {
			return nil, err
		}
		if ok {
			out[i].size = &size
			sum += size
			known++
		}
	}
	if known == 0 {
		return out, nil
	}
	average := sum / float64(known)
	for i := range out {
		if out[i].size == nil {
			out[i].size, out[i].estimated = &average, true
		}
	}
	return out, nil
}

// updateWeeklyLimitsAt updates the calendar week of account's reading at readAt. Once any
// account has been read in a later week, that week is past and stays as it is (spec 7.4).
func (s *Store) updateWeeklyLimitsAt(account string, readAt time.Time) error {
	w := weekStart(readAt)
	asOf, err := s.latestReadAt()
	if err != nil {
		return err
	}
	if weekStart(asOf) > w {
		return nil
	}
	nowMS := s.Now().UnixMilli()

	// 1. Update this account's measured_size in week w if this segment reached >= 10 points.
	if measured, ok, err := s.measureAccountSegment(account, readAt); err != nil {
		return err
	} else if ok {
		var prev sql.NullFloat64
		err := s.db.QueryRow(`SELECT measured_size FROM weekly_limits WHERE week_start=? AND account=?`, w, account).Scan(&prev)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		best := measured
		if prev.Valid && prev.Float64 > best {
			best = prev.Float64
		}
		if _, err := s.db.Exec(`INSERT INTO weekly_limits(week_start, account, measured_size, effective_size, estimated, last_read_at, updated_at)
			VALUES(?,?,?,NULL,0,?,?)
			ON CONFLICT(week_start, account) DO UPDATE SET
				measured_size=excluded.measured_size, last_read_at=MAX(weekly_limits.last_read_at, excluded.last_read_at), updated_at=excluded.updated_at`,
			w, account, best, readAt.UnixMilli(), nowMS); err != nil {
			return err
		}
	}

	// 2. Size the accounts readable in the 7 days up to the latest reading, not up to readAt:
	// an account's cached, older reading must not drop the ones read after it.
	active, err := s.activeAccountWeeks(asOf.Add(-weeklyActiveWindow), asOf, w)
	if err != nil {
		return err
	}
	activeSet := map[string]bool{}
	for _, a := range active {
		activeSet[a.account] = true
	}

	// 3. Drop carried-over unmeasured accounts in week w that aged past 7 days.
	wRows, err := s.db.Query(`SELECT account FROM weekly_limits WHERE week_start=? AND measured_size IS NULL`, w)
	if err != nil {
		return err
	}
	var drop []string
	for wRows.Next() {
		var acc string
		if err := wRows.Scan(&acc); err != nil {
			wRows.Close()
			return err
		}
		if !activeSet[acc] {
			drop = append(drop, acc)
		}
	}
	wRows.Close()
	if err := wRows.Err(); err != nil {
		return err
	}
	for _, acc := range drop {
		if _, err := s.db.Exec(`DELETE FROM weekly_limits WHERE week_start=? AND account=?`, w, acc); err != nil {
			return err
		}
	}

	// 4. Upsert effective_size and estimated flag for every active account in week w.
	for _, a := range active {
		if _, err := s.db.Exec(`INSERT INTO weekly_limits(week_start, account, measured_size, effective_size, estimated, last_read_at, updated_at)
			VALUES(?,?,NULL,?,?,?,?)
			ON CONFLICT(week_start, account) DO UPDATE SET
				effective_size=excluded.effective_size, estimated=excluded.estimated,
				last_read_at=MAX(weekly_limits.last_read_at, excluded.last_read_at), updated_at=excluded.updated_at`,
			w, a.account, a.size, a.estimated, a.lastRead.UnixMilli(), nowMS); err != nil {
			return err
		}
	}
	return nil
}

// WeeklyLimitStatus returns the accounts readable within the last 7 days of Store.Now(),
// their latest reading time, their resolved week sizes, and whether a weekly limit is measured.
func (s *Store) WeeklyLimitStatus() (model.WeeklyLimitStatus, error) {
	now := s.Now()
	active, err := s.activeAccountWeeks(now.Add(-weeklyActiveWindow), now.Add(maxReadingAhead), weekStart(now))
	if err != nil {
		return model.WeeklyLimitStatus{}, err
	}
	status := model.WeeklyLimitStatus{Accounts: []model.WeeklyLimitAccount{}}
	var total float64
	for _, a := range active {
		if a.size != nil {
			total += *a.size
		}
		status.Accounts = append(status.Accounts, model.WeeklyLimitAccount{
			Account: a.account, LastReadAt: a.lastRead, WeekSize: a.size, Estimated: a.estimated,
		})
	}
	if total > 0 {
		status.Measured = true
		status.TotalWeekSize = &total
		return status, nil
	}
	// If no account was read in the last 7 days, check whether historical measurements exist.
	sc, err := s.loadWeeklyScale()
	if err != nil {
		return model.WeeklyLimitStatus{}, err
	}
	status.Measured = len(sc.weeks) > 0
	return status, nil
}

type weekTotal struct {
	weekStart string
	total     float64
}

type weeklyScale struct {
	weeks []weekTotal // sorted by weekStart ASC
}

// loadWeeklyScale loads every calendar week's total weekly limit size across counted accounts.
func (s *Store) loadWeeklyScale() (weeklyScale, error) {
	rows, err := s.db.Query(`SELECT week_start, SUM(effective_size)
		FROM weekly_limits
		WHERE effective_size IS NOT NULL
		GROUP BY week_start
		HAVING SUM(effective_size) > 0
		ORDER BY week_start ASC`)
	if err != nil {
		return weeklyScale{}, err
	}
	defer rows.Close()
	var sc weeklyScale
	for rows.Next() {
		var wt weekTotal
		if err := rows.Scan(&wt.weekStart, &wt.total); err != nil {
			return weeklyScale{}, err
		}
		sc.weeks = append(sc.weeks, wt)
	}
	return sc, rows.Err()
}

// pct converts a session's API-cost weight at timestamp at into percentage points of that
// week's total weekly limit. Weeks before the first measurement use the first one.
// Returns nil when cost is nil or no weekly limit has been measured yet.
func (sc weeklyScale) pct(cost *float64, at time.Time) *float64 {
	if cost == nil || len(sc.weeks) == 0 {
		return nil
	}
	w := weekStart(at)
	total := sc.weeks[0].total
	for _, wt := range sc.weeks {
		if wt.weekStart <= w {
			total = wt.total
		} else {
			break
		}
	}
	if total <= 0 {
		return nil
	}
	p := *cost * 100.0 / total
	return &p
}
