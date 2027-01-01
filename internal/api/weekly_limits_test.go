package api

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"claudio/internal/model"
)

func TestRunnerWeeklyLimitsRoutes(t *testing.T) {
	srv := newServer(t)
	var st model.WeeklyLimitStatus
	getJSON(t, srv.URL+"/api/runner/weekly-limits", &st)
	if st.Measured || st.TotalWeekSize != nil || st.Accounts == nil || len(st.Accounts) != 0 {
		t.Fatalf("initial status: %+v", st)
	}

	now := time.Now().UTC().Truncate(time.Second)
	prev := now.Add(-30 * time.Minute)
	reset := now.Add(5 * 24 * time.Hour)
	resp := putJSON(t, srv.URL+"/api/runner/weekly-limits", model.PutWeeklyLimitsRequest{
		Readings: []model.WeeklyLimitReading{
			{Account: "claude@grillermo.com", ReadAt: prev, Since: prev, Pct: 10, ResetsAt: reset},
			{Account: "claude@grillermo.com", ReadAt: now, Since: prev, Pct: 20, ResetsAt: reset, WeightUSD: 200},
		},
	})
	st = decodeAs[model.WeeklyLimitStatus](t, resp, 200)
	if !st.Measured || st.TotalWeekSize == nil || *st.TotalWeekSize != 2000 || len(st.Accounts) != 1 {
		t.Fatalf("put response: %+v", st)
	}

	// GET returns the same status so a restarted runner can seed last_read_at.
	var got model.WeeklyLimitStatus
	getJSON(t, srv.URL+"/api/runner/weekly-limits", &got)
	if !got.Measured || len(got.Accounts) != 1 || !got.Accounts[0].LastReadAt.Equal(now) {
		t.Fatalf("get response: %+v", got)
	}

	// Validation errors -> 422; bad JSON -> 400.
	for name, req := range map[string]model.PutWeeklyLimitsRequest{
		"empty": {},
		"since after read_at": {Readings: []model.WeeklyLimitReading{
			{Account: "a@b.com", ReadAt: prev, Since: now, ResetsAt: reset},
		}},
	} {
		resp := putJSON(t, srv.URL+"/api/runner/weekly-limits", req)
		resp.Body.Close()
		if resp.StatusCode != 422 {
			t.Fatalf("%s: status = %d, want 422", name, resp.StatusCode)
		}
	}
	req, err := http.NewRequest(http.MethodPut, srv.URL+"/api/runner/weekly-limits", strings.NewReader("{"))
	if err != nil {
		t.Fatal(err)
	}
	bad, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	bad.Body.Close()
	if bad.StatusCode != 400 {
		t.Fatalf("bad JSON status = %d, want 400", bad.StatusCode)
	}
}
