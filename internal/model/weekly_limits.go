package model

import "time"

// WeeklyLimitReading is one 30-minute sample of an account's 7-day percentage from
// `cswap list --json`, paired with the PC Claude API-cost weight seen since the previous reading.
type WeeklyLimitReading struct {
	Account string    `json:"account"`
	ReadAt  time.Time `json:"read_at"`
	// Since is where the window WeightUSD covers starts: (Since, ReadAt]. Zero means the
	// account's previous reading. Equal to ReadAt it means the weight is unknown.
	Since     time.Time `json:"since,omitzero"`
	Pct       float64   `json:"pct"`
	ResetsAt  time.Time `json:"resets_at"`
	WeightUSD float64   `json:"weight_usd"`
}

// PutWeeklyLimitsRequest is the body of PUT /api/runner/weekly-limits.
type PutWeeklyLimitsRequest struct {
	Readings []WeeklyLimitReading `json:"readings"`
}

// WeeklyLimitAccount describes one Claude account currently counted toward 100% of the weekly
// limit (those read in the last 7 days).
type WeeklyLimitAccount struct {
	Account    string    `json:"account"`
	LastReadAt time.Time `json:"last_read_at"`
	WeekSize   *float64  `json:"week_size,omitempty"` // nil when no account has been measured yet
	Estimated  bool      `json:"estimated"`           // true when WeekSize is the average of other active accounts
}

// WeeklyLimitStatus reports which accounts currently make up 100% of the weekly limit, when
// each was last read, and whether a weekly limit size has been measured yet.
type WeeklyLimitStatus struct {
	Measured      bool                 `json:"measured"`
	TotalWeekSize *float64             `json:"total_week_size,omitempty"`
	Accounts      []WeeklyLimitAccount `json:"accounts"`
}
