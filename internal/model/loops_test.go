package model

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"
	_ "time/tzdata"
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

// Paraguay's clocks jumped from 00:00 to 01:00 on 2023-10-01, so that month has no midnight on the 1st.
func TestNextScheduleTimeMonthStartingInDSTGap(t *testing.T) {
	loc, err := time.LoadLocation("America/Asuncion")
	if err != nil {
		t.Fatal(err)
	}
	got := NextScheduleTime(LoopSchedule{Kind: ScheduleMonthly, Hour: 9, Day: 15}, time.Date(2023, 9, 20, 0, 0, 0, 0, loc))
	if want := time.Date(2023, 10, 15, 9, 0, 0, 0, loc); !got.Equal(want) {
		t.Fatalf("NextScheduleTime = %s, want %s", got, want)
	}
}

func TestValidateLoopVarValuesRejectsControlCharacters(t *testing.T) {
	for _, r := range []rune{'\n', '\r', '\t', '\v', '\f', 0, 0x1b, 0x7f, 0x85, '\u2028', '\u2029'} {
		if err := ValidateLoopVarValues(map[string]string{"v": "a" + string(r) + "b"}); err == nil {
			t.Errorf("value with %U should fail", r)
		}
	}
	if err := ValidateLoopVarValues(map[string]string{"v": "a b é 漢"}); err != nil {
		t.Fatalf("printable value rejected: %v", err)
	}
}

func TestNormalizeSchedule(t *testing.T) {
	valid := []struct{ in, want LoopSchedule }{
		{LoopSchedule{Kind: ScheduleDaily}, LoopSchedule{Kind: ScheduleDaily}},
		{LoopSchedule{Kind: ScheduleDaily, Hour: 23, Minute: 59}, LoopSchedule{Kind: ScheduleDaily, Hour: 23, Minute: 59}},
		{LoopSchedule{Kind: ScheduleWeekly, Weekdays: []int{6, 0, 6, 3, 0}}, LoopSchedule{Kind: ScheduleWeekly, Weekdays: []int{0, 3, 6}}},
		{LoopSchedule{Kind: ScheduleMonthly, Day: 1}, LoopSchedule{Kind: ScheduleMonthly, Day: 1}},
		{LoopSchedule{Kind: ScheduleMonthly, Day: 31}, LoopSchedule{Kind: ScheduleMonthly, Day: 31}},
	}
	for _, tc := range valid {
		got, err := NormalizeSchedule(tc.in)
		if err != nil || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("NormalizeSchedule(%+v) = %+v, %v; want %+v", tc.in, got, err, tc.want)
		}
	}
	for _, in := range []LoopSchedule{
		{},
		{Kind: "hourly"},
		{Kind: ScheduleDaily, Hour: -1},
		{Kind: ScheduleDaily, Hour: 24},
		{Kind: ScheduleDaily, Minute: -1},
		{Kind: ScheduleDaily, Minute: 60},
		{Kind: ScheduleDaily, Weekdays: []int{1}},
		{Kind: ScheduleDaily, Day: 1},
		{Kind: ScheduleWeekly},
		{Kind: ScheduleWeekly, Weekdays: []int{-1}},
		{Kind: ScheduleWeekly, Weekdays: []int{7}},
		{Kind: ScheduleWeekly, Weekdays: []int{1}, Day: 1},
		{Kind: ScheduleMonthly},
		{Kind: ScheduleMonthly, Day: 32},
		{Kind: ScheduleMonthly, Day: 1, Weekdays: []int{1}},
	} {
		if got, err := NormalizeSchedule(in); err == nil {
			t.Errorf("NormalizeSchedule(%+v) = %+v, want an error", in, got)
		}
	}
}

func TestValidLoopSlug(t *testing.T) {
	for in, want := range map[string]bool{
		"a": true, "app-updates": true, "loop-2027": true, "tasks-daily": true,
		"": false, "tasks": false, "App": false, "a--b": false, "-a": false, "a-": false,
		"a_b": false, "a b": false, "a/b": false, "é": false, "a\n": false,
	} {
		if got := ValidLoopSlug(in); got != want {
			t.Errorf("ValidLoopSlug(%q) = %v, want %v", in, got, want)
		}
	}
}
