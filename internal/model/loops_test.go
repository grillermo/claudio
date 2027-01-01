package model

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestSlugify(t *testing.T) {
	cases := map[string]string{
		"Sentry investigations": "sentry-investigations",
		"App updates":           "app-updates",
		"  My---Loop!! 2027  ":  "my-loop-2027",
		"!!!":                   "",
	}
	for in, want := range cases {
		if got := Slugify(in); got != want {
			t.Errorf("Slugify(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestLoopPlaceholdersAndRender(t *testing.T) {
	prompt := "Investigate {{issue_id}} in {{repo}} (again {{issue_id}})."
	got := LoopPlaceholders(prompt)
	if len(got) != 2 || got[0] != "issue_id" || got[1] != "repo" {
		t.Fatalf("placeholders = %v, want [issue_id repo]", got)
	}
	if empty := LoopPlaceholders("no vars here"); empty == nil || len(empty) != 0 {
		t.Fatalf("empty placeholders = %#v, want non-nil []string{}", empty)
	}

	// Single-pass rendering: a variable value containing {{repo}} is NOT re-expanded.
	rendered := RenderLoopPrompt(prompt, map[string]string{
		"issue_id": "{{repo}}",
		"repo":     "daisolar-chat",
	})
	want := "Investigate {{repo}} in daisolar-chat (again {{repo}})."
	if rendered != want {
		t.Fatalf("rendered = %q, want %q", rendered, want)
	}
}

func TestValidateLoopVars(t *testing.T) {
	prompt := "Investigate {{issue_id}}"
	if err := ValidateLoopVars(prompt, map[string]string{"issue_id": "7922990008"}); err != nil {
		t.Fatalf("valid vars rejected: %v", err)
	}
	if err := ValidateLoopVars(prompt, map[string]string{}); err == nil {
		t.Fatal("missing variable should fail")
	}
	if err := ValidateLoopVars(prompt, map[string]string{"issue_id": "   "}); err == nil {
		t.Fatal("blank variable should fail")
	}
	if err := ValidateLoopVars(prompt, map[string]string{"issue_id": "line1\nline2"}); err == nil {
		t.Fatal("multiline variable should fail")
	}
	if err := ValidateLoopVars(prompt, map[string]string{"issue_id": strings.Repeat("a", MaxLoopVarLength+1)}); err == nil {
		t.Fatal(">200 char variable should fail")
	}
	if err := ValidateLoopVars(prompt, map[string]string{"issue_id": strings.Repeat("é", MaxLoopVarLength)}); err != nil {
		t.Fatalf("200-rune variable should pass: %v", err)
	}
}

func TestNextScheduleTime(t *testing.T) {
	loc := time.FixedZone("CST", -6*3600)
	date := func(y int, m time.Month, d, h, min, sec int) time.Time {
		return time.Date(y, m, d, h, min, sec, 0, loc)
	}

	cases := []struct {
		name  string
		sched LoopSchedule
		after time.Time
		want  time.Time
	}{
		{
			name:  "daily before time today",
			sched: LoopSchedule{Kind: ScheduleDaily, Hour: 9, Minute: 0},
			after: date(2027, 1, 1, 8, 59, 59),
			want:  date(2027, 1, 1, 9, 0, 0),
		},
		{
			name:  "daily at exact time moves to tomorrow",
			sched: LoopSchedule{Kind: ScheduleDaily, Hour: 9, Minute: 0},
			after: date(2027, 1, 1, 9, 0, 0),
			want:  date(2027, 1, 2, 9, 0, 0),
		},
		{
			name:  "weekly picks next chosen weekday",
			sched: LoopSchedule{Kind: ScheduleWeekly, Hour: 10, Minute: 30, Weekdays: []int{int(time.Monday), int(time.Thursday)}},
			after: date(2027, 1, 1, 12, 0, 0),  // Friday Jan 1, 2027
			want:  date(2027, 1, 4, 10, 30, 0), // Monday Jan 4, 2027
		},
		{
			name:  "monthly day 31 clamps to Feb 28 in non-leap year",
			sched: LoopSchedule{Kind: ScheduleMonthly, Hour: 9, Minute: 0, Day: 31},
			after: date(2027, 1, 31, 9, 0, 0),
			want:  date(2027, 2, 28, 9, 0, 0),
		},
		{
			name:  "monthly day 31 clamps to Feb 29 in leap year",
			sched: LoopSchedule{Kind: ScheduleMonthly, Hour: 9, Minute: 0, Day: 31},
			after: date(2028, 1, 31, 9, 0, 0),
			want:  date(2028, 2, 29, 9, 0, 0),
		},
		{
			name:  "monthly day 31 returns to Mar 31 after Feb 28",
			sched: LoopSchedule{Kind: ScheduleMonthly, Hour: 9, Minute: 0, Day: 31},
			after: date(2027, 2, 28, 9, 0, 0),
			want:  date(2027, 3, 31, 9, 0, 0),
		},
		{
			name:  "monthly day 31 clamps to Apr 30",
			sched: LoopSchedule{Kind: ScheduleMonthly, Hour: 9, Minute: 0, Day: 31},
			after: date(2027, 3, 31, 9, 0, 0),
			want:  date(2027, 4, 30, 9, 0, 0),
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := NextScheduleTime(tc.sched, tc.after)
			if !got.Equal(tc.want) {
				t.Fatalf("NextScheduleTime = %s, want %s", got, tc.want)
			}
		})
	}
}

func TestLoopEventAndDetailJSONContract(t *testing.T) {
	ev := Event{Type: "loop.updated", Loop: &Loop{ID: 1, Slug: "sentry", Name: "Sentry", Trigger: LoopTriggerEvent}}
	b, err := json.Marshal(ev)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	lp := m["loop"].(map[string]any)
	if _, ok := lp["placeholders"].([]any); !ok {
		t.Fatalf("placeholders must marshal as JSON array: %s", b)
	}
	detailBytes, err := json.Marshal(LoopDetail{Loop: Loop{ID: 1, Slug: "sentry"}})
	if err != nil {
		t.Fatal(err)
	}
	var dm map[string]any
	if err := json.Unmarshal(detailBytes, &dm); err != nil {
		t.Fatal(err)
	}
	if _, ok := dm["runs"].([]any); !ok {
		t.Fatalf("runs must marshal as JSON array: %s", detailBytes)
	}
	if dm["slug"] != "sentry" {
		t.Fatalf("detail must carry the loop fields at top level: %s", detailBytes)
	}
	full, err := json.Marshal(LoopDetail{Loop: Loop{ID: 1}, Runs: []LoopRun{{ID: 12}}})
	if err != nil {
		t.Fatal(err)
	}
	var back LoopDetail
	if err := json.Unmarshal(full, &back); err != nil {
		t.Fatal(err)
	}
	if len(back.Runs) != 1 || back.Runs[0].ID != 12 || back.Runs[0].Tasks == nil {
		t.Fatalf("runs must round-trip with tasks as an array: %s", full)
	}
}
