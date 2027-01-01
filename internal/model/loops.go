package model

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	LoopTriggerSchedule = "schedule"
	LoopTriggerEvent    = "event"

	ScheduleDaily   = "daily"
	ScheduleWeekly  = "weekly"
	ScheduleMonthly = "monthly"

	LoopCauseSchedule = "schedule"
	LoopCauseEvent    = "event"
	LoopCauseManual   = "manual"

	LoopRunWaiting = "waiting"
	LoopRunStarted = "started"
	LoopRunSkipped = "skipped"
	LoopRunMissed  = "missed"

	LoopSkipStillOpen = "still_open"
	LoopSkipPaused    = "paused"
	LoopSkipCovered   = "covered"

	LoopEventResultStarted   = "started"
	LoopEventResultWaiting   = "waiting"
	LoopEventResultSkipped   = "skipped"
	LoopEventResultDuplicate = "duplicate"

	AddLoopTaskCreated      = "created"
	AddLoopTaskUpdated      = "updated"
	AddLoopTaskExists       = "exists"
	AddLoopTaskAlreadyTried = "already_tried"

	LoopTaskOutcomeCreated      = "created"
	LoopTaskOutcomeAlreadyTried = "already_tried"

	// How a task or an orchestrator pass belongs to its loop run (Task.LoopPart).
	LoopPartRun      = "run"       // the run's own task
	LoopPartCreated  = "created"   // made with add_loop_task, its deploy task included
	LoopPartFollowUp = "follow_up" // later work that came from a task of the run
	LoopPartPlanning = "planning"  // orchestrator passes only, never a task

	// MaxLoopVarLength caps each event/manual variable value (runes) because it goes into a prompt.
	MaxLoopVarLength = 200

	// LoopGraceWindow is how late a scheduled run may fire and still count as on time.
	LoopGraceWindow = 10 * time.Minute

	// LoopEventBlockWindow is how long an open event-loop run blocks newer events.
	LoopEventBlockWindow = 24 * time.Hour
)

// LoopSchedule configures when a schedule-triggered loop fires, in the server's local timezone.
type LoopSchedule struct {
	Kind     string `json:"kind"`               // "daily", "weekly", "monthly"
	Hour     int    `json:"hour"`               // 0..23
	Minute   int    `json:"minute"`             // 0..59
	Weekdays []int  `json:"weekdays,omitempty"` // 0=Sunday..6=Saturday; weekly only
	Day      int    `json:"day,omitempty"`      // 1..31; monthly only (clamped to month's last day)
}

// LoopRunBrief summarizes one run on Loop (last_run / open_run) for list and detail headers.
type LoopRunBrief struct {
	ID         int64     `json:"id"`
	Status     string    `json:"status"`           // waiting, started, skipped, missed
	Reason     string    `json:"reason,omitempty"` // still_open, paused, covered
	TaskID     *int64    `json:"task_id,omitempty"`
	TaskStatus string    `json:"task_status,omitempty"` // live task status
	CreatedAt  time.Time `json:"created_at"`
}

// Loop is a saved trigger plus action prompt.
type Loop struct {
	ID           int64         `json:"id"`
	Slug         string        `json:"slug"`
	Name         string        `json:"name"`
	Enabled      bool          `json:"enabled"`
	Trigger      string        `json:"trigger"`
	Schedule     *LoopSchedule `json:"schedule,omitempty"`
	App          string        `json:"app"`
	Prompt       string        `json:"prompt"`
	Placeholders []string      `json:"placeholders"`
	Model        string        `json:"model,omitempty"`
	TaskModel    string        `json:"task_model,omitempty"`
	NextRunAt    *time.Time    `json:"next_run_at,omitempty"`
	LastRun      *LoopRunBrief `json:"last_run,omitempty"`
	OpenRun      *LoopRunBrief `json:"open_run,omitempty"`
	CreatedAt    time.Time     `json:"created_at"`
	UpdatedAt    time.Time     `json:"updated_at"`
	DeletedAt    *time.Time    `json:"deleted_at,omitempty"`
}

func (l Loop) MarshalJSON() ([]byte, error) {
	type wire Loop
	if l.Placeholders == nil {
		l.Placeholders = []string{}
	}
	return json.Marshal(wire(l))
}

// LoopRunTask is a task created by a loop run via add_loop_task, with live task statuses.
type LoopRunTask struct {
	ID           int64     `json:"id"`
	TaskID       int64     `json:"task_id"`
	DeployTaskID *int64    `json:"deploy_task_id,omitempty"`
	App          string    `json:"app"`
	Title        string    `json:"title"`
	Subject      string    `json:"subject"`
	Fingerprint  string    `json:"fingerprint"`
	TaskStatus   string    `json:"task_status"`
	DeployStatus string    `json:"deploy_status,omitempty"`
	CreatedAt    time.Time `json:"created_at"`
}

// LoopSkippedTask is an add_loop_task call that returned already_tried, kept so the user can
// trigger "Create anyway" from the run's row.
type LoopSkippedTask struct {
	ID             int64     `json:"id"`
	App            string    `json:"app"`
	Title          string    `json:"title"`
	Subject        string    `json:"subject"`
	Fingerprint    string    `json:"fingerprint"`
	PriorTaskID    *int64    `json:"prior_task_id,omitempty"`
	NeedsApproval  bool      `json:"needs_approval"`
	ApprovalReason string    `json:"approval_reason,omitempty"`
	CreatedAt      time.Time `json:"created_at"`
}

// LoopRun is one firing record of a loop (including waiting, skipped, and missed runs).
type LoopRun struct {
	ID          int64             `json:"id"`
	LoopID      int64             `json:"loop_id"`
	Cause       string            `json:"cause"`
	ScheduledAt *time.Time        `json:"scheduled_at,omitempty"`
	EventKey    string            `json:"event_key,omitempty"`
	Subject     string            `json:"subject,omitempty"`
	Vars        map[string]string `json:"vars,omitempty"`
	OccurredAt  *time.Time        `json:"occurred_at,omitempty"`
	Status      string            `json:"status"`
	Reason      string            `json:"reason,omitempty"`
	TaskID      *int64            `json:"task_id,omitempty"`
	TaskStatus  string            `json:"task_status,omitempty"`
	TaskSummary string            `json:"task_summary,omitempty"`
	TaskError   string            `json:"task_error,omitempty"`
	Tasks       []LoopRunTask     `json:"tasks"`
	Skipped     []LoopSkippedTask `json:"skipped_tasks,omitempty"`
	CreatedAt   time.Time         `json:"created_at"`
	StartedAt   *time.Time        `json:"started_at,omitempty"`
}

func (r LoopRun) MarshalJSON() ([]byte, error) {
	type wire LoopRun
	if r.Tasks == nil {
		r.Tasks = []LoopRunTask{}
	}
	return json.Marshal(wire(r))
}

// LoopDetail is the response of GET /api/loops/{slug}.
type LoopDetail struct {
	Loop
	Runs []LoopRun `json:"runs"`
}

func (d LoopDetail) MarshalJSON() ([]byte, error) {
	// loopFields drops Loop.MarshalJSON, which would otherwise be promoted and lose runs.
	type loopFields Loop
	type wire struct {
		loopFields
		Runs []LoopRun `json:"runs"`
	}
	if d.Loop.Placeholders == nil {
		d.Loop.Placeholders = []string{}
	}
	runs := d.Runs
	if runs == nil {
		runs = []LoopRun{}
	}
	return json.Marshal(wire{loopFields: loopFields(d.Loop), Runs: runs})
}

// CreateLoopRequest is the body of POST /api/loops.
type CreateLoopRequest struct {
	Name      string        `json:"name"`
	Slug      string        `json:"slug,omitempty"`
	Enabled   *bool         `json:"enabled,omitempty"`
	Trigger   string        `json:"trigger"`
	Schedule  *LoopSchedule `json:"schedule,omitempty"`
	App       string        `json:"app"`
	Prompt    string        `json:"prompt"`
	Model     string        `json:"model,omitempty"`
	TaskModel string        `json:"task_model,omitempty"`
}

// UpdateLoopRequest is the body of PATCH /api/loops/{slug}. Slug is immutable.
type UpdateLoopRequest struct {
	Name      *string       `json:"name,omitempty"`
	Enabled   *bool         `json:"enabled,omitempty"`
	Trigger   *string       `json:"trigger,omitempty"`
	Schedule  *LoopSchedule `json:"schedule,omitempty"`
	App       *string       `json:"app,omitempty"`
	Prompt    *string       `json:"prompt,omitempty"`
	Model     *string       `json:"model,omitempty"`
	TaskModel *string       `json:"task_model,omitempty"`
}

// RunLoopRequest is the optional body of POST /api/loops/{slug}/run.
type RunLoopRequest struct {
	Vars    map[string]string `json:"vars,omitempty"`
	Subject string            `json:"subject,omitempty"`
}

// RunLoopResponse is the 200 body of POST /api/loops/{slug}/run.
type RunLoopResponse struct {
	Run  LoopRun `json:"run"`
	Task Task    `json:"task"`
}

// LoopOpenConflict is the 409 body of POST /api/loops/{slug}/run when a run is already open.
type LoopOpenConflict struct {
	Error      string `json:"error"`
	OpenRunID  int64  `json:"open_run_id"`
	OpenTaskID *int64 `json:"open_task_id,omitempty"`
}

// LoopEventRequest is the body of POST /api/loops/{slug}/events.
type LoopEventRequest struct {
	Key        string            `json:"key"`
	Subject    string            `json:"subject,omitempty"`
	OccurredAt *time.Time        `json:"occurred_at,omitempty"`
	Vars       map[string]string `json:"vars,omitempty"`
}

// LoopEventResponse is the 200 body of POST /api/loops/{slug}/events.
type LoopEventResponse struct {
	Result string `json:"result"`
	Reason string `json:"reason,omitempty"`
	RunID  int64  `json:"run_id"`
	TaskID *int64 `json:"task_id,omitempty"`
}

// AddLoopTaskRequest is the body of POST /api/loops/tasks (behind add_loop_task).
type AddLoopTaskRequest struct {
	CallerTaskID   int64  `json:"caller_task_id"`
	App            string `json:"app"`
	Title          string `json:"title"`
	Prompt         string `json:"prompt"`
	DeployPrompt   string `json:"deploy_prompt,omitempty"`
	Subject        string `json:"subject"`
	Fingerprint    string `json:"fingerprint"`
	NeedsApproval  bool   `json:"needs_approval,omitempty"`
	ApprovalReason string `json:"approval_reason,omitempty"`
}

// AddLoopTaskResponse is the 200 body of POST /api/loops/tasks and create-anyway.
type AddLoopTaskResponse struct {
	Result       string `json:"result"`
	TaskID       *int64 `json:"task_id,omitempty"`
	DeployTaskID *int64 `json:"deploy_task_id,omitempty"`
	ProjectID    *int64 `json:"project_id,omitempty"`
	Message      string `json:"message,omitempty"`
}

// AttachLoopTask is one existing task to add to a loop as a past run.
type AttachLoopTask struct {
	TaskID  int64  `json:"task_id"`
	Subject string `json:"subject,omitempty"` // what the run was about, e.g. the Sentry issue number
	// EventKey is the key of the event that made the task. Without it, the server uses the
	// client_key the task, or the draft it replaced, was created with, while it still knows it.
	EventKey string `json:"event_key,omitempty"`
}

// AttachLoopTasksRequest is the body of POST /api/loops/{slug}/attach.
type AttachLoopTasksRequest struct {
	Tasks []AttachLoopTask `json:"tasks"`
}

// AttachLoopTasksResponse is its answer: the run of each task, in the order of the request, and how
// many of them are new. The others were attached before.
type AttachLoopTasksResponse struct {
	Attached int       `json:"attached"`
	Runs     []LoopRun `json:"runs"`
}

var (
	loopSlugPattern        = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)
	loopNonSlugChars       = regexp.MustCompile(`[^a-z0-9]+`)
	loopPlaceholderPattern = regexp.MustCompile(`\{\{([a-zA-Z_][a-zA-Z0-9_]*)\}\}`)
)

// Slugify turns a loop name into a lowercase hyphen-separated slug.
func Slugify(name string) string {
	s := strings.ToLower(strings.TrimSpace(name))
	s = loopNonSlugChars.ReplaceAllString(s, "-")
	return strings.Trim(s, "-")
}

// ValidLoopSlug reports whether s is a valid explicit slug (and not the reserved "tasks" path).
func ValidLoopSlug(s string) bool {
	return s != "tasks" && loopSlugPattern.MatchString(s)
}

// LoopPlaceholders returns the unique {{name}} placeholder names in prompt, in order of first appearance.
func LoopPlaceholders(prompt string) []string {
	matches := loopPlaceholderPattern.FindAllStringSubmatch(prompt, -1)
	out := make([]string, 0, len(matches))
	seen := map[string]bool{}
	for _, m := range matches {
		if !seen[m[1]] {
			seen[m[1]] = true
			out = append(out, m[1])
		}
	}
	return out
}

func isLineBreakOrControl(r rune) bool {
	return unicode.IsControl(r) || r == '\u2028' || r == '\u2029'
}

// ValidateLoopVarValues checks that every provided variable value is single-line and at most
// MaxLoopVarLength runes.
func ValidateLoopVarValues(vars map[string]string) error {
	for k, v := range vars {
		if strings.ContainsFunc(v, isLineBreakOrControl) {
			return fmt.Errorf("variable %q must be single-line, without control characters", k)
		}
		if utf8.RuneCountInString(v) > MaxLoopVarLength {
			return fmt.Errorf("variable %q exceeds %d characters", k, MaxLoopVarLength)
		}
	}
	return nil
}

// ValidateLoopVars validates var values and checks that every {{name}} placeholder in prompt
// has a non-blank value in vars.
func ValidateLoopVars(prompt string, vars map[string]string) error {
	if err := ValidateLoopVarValues(vars); err != nil {
		return err
	}
	for _, name := range LoopPlaceholders(prompt) {
		v, ok := vars[name]
		if !ok || strings.TrimSpace(v) == "" {
			return fmt.Errorf("missing variable %q", name)
		}
	}
	return nil
}

// RenderLoopPrompt replaces every {{name}} placeholder in prompt in a single pass.
func RenderLoopPrompt(prompt string, vars map[string]string) string {
	return loopPlaceholderPattern.ReplaceAllStringFunc(prompt, func(match string) string {
		name := match[2 : len(match)-2]
		if v, ok := vars[name]; ok {
			return v
		}
		return match
	})
}

// NormalizeSchedule validates and normalizes sched (sorting and deduplicating weekly weekdays).
func NormalizeSchedule(sched LoopSchedule) (LoopSchedule, error) {
	if sched.Hour < 0 || sched.Hour > 23 {
		return LoopSchedule{}, fmt.Errorf("schedule hour must be 0..23, got %d", sched.Hour)
	}
	if sched.Minute < 0 || sched.Minute > 59 {
		return LoopSchedule{}, fmt.Errorf("schedule minute must be 0..59, got %d", sched.Minute)
	}
	switch sched.Kind {
	case ScheduleDaily:
		if len(sched.Weekdays) > 0 || sched.Day != 0 {
			return LoopSchedule{}, fmt.Errorf("daily schedule must not set weekdays or day")
		}
		return LoopSchedule{Kind: ScheduleDaily, Hour: sched.Hour, Minute: sched.Minute}, nil
	case ScheduleWeekly:
		if len(sched.Weekdays) == 0 || sched.Day != 0 {
			return LoopSchedule{}, fmt.Errorf("weekly schedule requires weekdays (0..6) and no day")
		}
		days := make([]int, 0, len(sched.Weekdays))
		for _, d := range sched.Weekdays {
			if d < 0 || d > 6 {
				return LoopSchedule{}, fmt.Errorf("weekday must be 0..6, got %d", d)
			}
			if !slices.Contains(days, d) {
				days = append(days, d)
			}
		}
		slices.Sort(days)
		return LoopSchedule{Kind: ScheduleWeekly, Hour: sched.Hour, Minute: sched.Minute, Weekdays: days}, nil
	case ScheduleMonthly:
		if sched.Day < 1 || sched.Day > 31 || len(sched.Weekdays) > 0 {
			return LoopSchedule{}, fmt.Errorf("monthly schedule requires day 1..31 and no weekdays")
		}
		return LoopSchedule{Kind: ScheduleMonthly, Hour: sched.Hour, Minute: sched.Minute, Day: sched.Day}, nil
	default:
		return LoopSchedule{}, fmt.Errorf("schedule kind must be daily, weekly or monthly, got %q", sched.Kind)
	}
}

// NextScheduleTime returns the earliest scheduled firing strictly after `after`, in after.Location().
func NextScheduleTime(sched LoopSchedule, after time.Time) time.Time {
	loc := after.Location()
	y, m, d := after.Date()
	switch sched.Kind {
	case ScheduleDaily:
		cand := time.Date(y, m, d, sched.Hour, sched.Minute, 0, 0, loc)
		if cand.After(after) {
			return cand
		}
		return time.Date(y, m, d+1, sched.Hour, sched.Minute, 0, 0, loc)
	case ScheduleWeekly:
		for offset := 0; offset <= 7; offset++ {
			cand := time.Date(y, m, d+offset, sched.Hour, sched.Minute, 0, 0, loc)
			if slices.Contains(sched.Weekdays, int(cand.Weekday())) && cand.After(after) {
				return cand
			}
		}
	case ScheduleMonthly:
		for offset := 0; offset <= 2; offset++ {
			// Calendar math in UTC: a DST jump at midnight would move loc's 1st into the month before.
			first := time.Date(y, m+time.Month(offset), 1, 0, 0, 0, 0, time.UTC)
			lastDay := time.Date(first.Year(), first.Month()+1, 0, 0, 0, 0, 0, time.UTC).Day()
			day := min(sched.Day, lastDay)
			cand := time.Date(first.Year(), first.Month(), day, sched.Hour, sched.Minute, 0, 0, loc)
			if cand.After(after) {
				return cand
			}
		}
	}
	return time.Time{}
}
